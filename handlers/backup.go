package handlers

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"ledit/ent"
)

const BundleVersion = "1.1"

const (
	maxUncompressedSize = 100 * 1024 * 1024
	maxZipEntries       = 1000
	// ponytail: per-file 10MB and total media 50MB caps to keep backup bounded; stream/chunk or raise limits if legit media exceeds this.
	mediaMaxFileSize  = 10 * 1024 * 1024
	mediaMaxTotalSize = 50 * 1024 * 1024
)

type Bundle struct {
	Version       string                      `json:"version"`
	LeditVersion  string                      `json:"ledit_version"`
	ExportedAt    string                      `json:"exported_at"`
	Entities      map[string][]map[string]any `json:"entities"`
	MediaManifest []MediaManifestEntry        `json:"media_manifest,omitempty"`
}

type MediaManifestEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type ValidationResult struct {
	Valid        bool     `json:"valid"`
	Error        string   `json:"error,omitempty"`
	DanglingRefs []string `json:"dangling_refs,omitempty"`
}

type DiffCounts struct {
	Create   int `json:"create"`
	Update   int `json:"update"`
	Skip     int `json:"skip"`
	Conflict int `json:"conflict"`
}
type DiffResult struct {
	PerType      map[string]DiffCounts       `json:"per_type"`
	Conflicts    map[string][]map[string]any `json:"conflicts,omitempty"`
	DanglingRefs []string                    `json:"dangling_refs,omitempty"`
}

type ImportResult struct {
	CompletedTypes []string              `json:"completed_types"`
	FailedType     string                `json:"failed_type,omitempty"`
	Error          string                `json:"error,omitempty"`
	PerType        map[string]DiffCounts `json:"per_type,omitempty"`
}

var importOrder = []string{
	"generalsettings",
	"aisettings",
	"emailsettings",
	"playlists",
	"device_groups",
	"device_settings",
	"displayrule",
	"wakealarm",
	"scenes",
	"matrixlayout",
	"composition",
	"pixelart",
}

var secretFields = map[string]bool{
	"api_key": true, "api_token": true, "token": true, "token_hash": true, "token_prefix": true,
	"password": true, "secret": true, "signing_secret": true, "config": true,
}

func stripSecrets(m map[string]any, includeSecrets bool) map[string]any {
	if includeSecrets {
		return m
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		lk := strings.ToLower(k)
		isSecret := false
		if secretFields[lk] {
			isSecret = true
		} else {
			for sf := range secretFields {
				if strings.Contains(lk, sf) {
					isSecret = true
					break
				}
			}
		}
		if isSecret {
			continue
		}
		out[k] = v
	}
	return out
}

func toMapSlice[T any](items []*T) []map[string]any {
	var out []map[string]any
	for _, it := range items {
		b, _ := json.Marshal(it)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		out = append(out, m)
	}
	return out
}

func mediaZipPath(fsPath string) string {
	return filepath.ToSlash(filepath.Join("media", strings.TrimPrefix(filepath.ToSlash(fsPath), "web/media/")))
}

func collectMediaManifest() ([]MediaManifestEntry, map[string]string) {
	// Returns manifest entries and map zipPath -> fsPath
	manifest := []MediaManifestEntry{}
	pathMap := map[string]string{}
	var total int64
	roots := []string{}
	// Discover whatever dirs exist under web/media (skip backups)
	if entries, err := os.ReadDir("web/media"); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			if e.Name() == "backups" {
				continue
			}
			roots = append(roots, filepath.Join("web/media", e.Name()))
		}
	}
	// fallback explicit list if web/media missing but subdirs exist
	if len(roots) == 0 {
		for _, r := range []string{"web/media/timelapse", "web/media/guest_uploads", "web/media/custom_images", "web/media/custom_videos"} {
			if _, err := os.Stat(r); err == nil {
				roots = append(roots, r)
			}
		}
	}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if info.Size() > mediaMaxFileSize {
				return nil
			}
			if total+info.Size() > mediaMaxTotalSize {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if int64(len(data)) > mediaMaxFileSize {
				return nil
			}
			h := sha256.Sum256(data)
			zp := mediaZipPath(path)
			manifest = append(manifest, MediaManifestEntry{Path: zp, SHA256: hex.EncodeToString(h[:])})
			pathMap[zp] = path
			total += int64(len(data))
			if len(manifest) >= maxZipEntries-1 {
				return fs.SkipAll
			}
			return nil
		})
	}
	return manifest, pathMap
}

func restoreMediaFiles(zr *zip.Reader, bundle Bundle) error {
	// Build expected hash map
	want := map[string]string{}
	for _, me := range bundle.MediaManifest {
		want[me.Path] = me.SHA256
	}
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "media/") {
			continue
		}
		clean := filepath.Clean(f.Name)
		if strings.Contains(clean, "..") {
			return fmt.Errorf("invalid_path")
		}
		// Cap per-file
		if f.UncompressedSize64 > mediaMaxFileSize {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		content, err := io.ReadAll(io.LimitReader(rc, mediaMaxFileSize+1))
		rc.Close()
		if err != nil {
			return err
		}
		if int64(len(content)) > mediaMaxFileSize {
			continue
		}
		if expected, ok := want[f.Name]; ok && expected != "" {
			h := sha256.Sum256(content)
			if hex.EncodeToString(h[:]) != expected {
				return fmt.Errorf("hash_mismatch: %s", f.Name)
			}
		}
		// Map zip path media/... -> filesystem web/media/...
		rel := strings.TrimPrefix(f.Name, "media/")
		fsPath := filepath.Join("web/media", filepath.FromSlash(rel))
		// Prevent traversal
		if !strings.HasPrefix(filepath.Clean(fsPath), filepath.Clean("web/media")) {
			return fmt.Errorf("invalid_path")
		}
		if err := os.MkdirAll(filepath.Dir(fsPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(fsPath, content, 0644); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) ExportBundle(includeSecrets, includeMedia bool) (Bundle, error) {
	ctx := s.Ctx
	entities := make(map[string][]map[string]any)
	if list, err := s.DB.GeneralSettings.Query().All(ctx); err == nil {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			ms = append(ms, stripSecrets(m, includeSecrets))
		}
		if len(ms) > 0 {
			entities["generalsettings"] = ms
		}
	}
	if list, err := s.DB.AISettings.Query().All(ctx); err == nil {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			ms = append(ms, stripSecrets(m, includeSecrets))
		}
		if len(ms) > 0 {
			entities["aisettings"] = ms
		}
	}
	if list, err := s.DB.EmailSettings.Query().All(ctx); err == nil {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			ms = append(ms, stripSecrets(m, includeSecrets))
		}
		if len(ms) > 0 {
			entities["emailsettings"] = ms
		}
	}
	if list, err := s.DB.Playlist.Query().All(ctx); err == nil {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			ms = append(ms, stripSecrets(m, includeSecrets))
		}
		if len(ms) > 0 {
			entities["playlists"] = ms
		}
	}
	if list, err := s.DB.DeviceGroup.Query().All(ctx); err == nil {
		if len(list) > 0 {
			entities["device_groups"] = toMapSlice(list)
		}
	}
	if list, err := s.DB.DeviceSettings.Query().All(ctx); err == nil {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if !includeSecrets {
				delete(m, "token")
			}
			ms = append(ms, m)
		}
		if len(ms) > 0 {
			entities["device_settings"] = ms
		}
	}
	if list, err := s.DB.DisplayRule.Query().All(ctx); err == nil {
		if len(list) > 0 {
			entities["displayrule"] = toMapSlice(list)
		}
	}
	if list, err := s.DB.WakeAlarm.Query().All(ctx); err == nil {
		if len(list) > 0 {
			entities["wakealarm"] = toMapSlice(list)
		}
	}
	if list, err := s.DB.Scene.Query().All(ctx); err == nil {
		if len(list) > 0 {
			entities["scenes"] = toMapSlice(list)
		}
	}
	if list, err := s.DB.MatrixLayout.Query().All(ctx); err == nil {
		if len(list) > 0 {
			entities["matrixlayout"] = toMapSlice(list)
		}
	}
	if list, err := s.DB.Composition.Query().All(ctx); err == nil {
		if len(list) > 0 {
			entities["composition"] = toMapSlice(list)
		}
	}
	if list, err := s.DB.PixelArt.Query().All(ctx); err == nil {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			ms = append(ms, stripSecrets(m, includeSecrets))
		}
		if len(ms) > 0 {
			entities["pixelart"] = ms
		}
	}
	// datasources (subset)
	if list, err := s.DB.Weather.Query().All(ctx); err == nil && len(list) > 0 {
		var ms []map[string]any
		for _, e := range list {
			b, _ := json.Marshal(e)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			ms = append(ms, stripSecrets(m, includeSecrets))
		}
		entities["weather"] = ms
	}
	if list, err := s.DB.Sonarr.Query().All(ctx); err == nil && len(list) > 0 {
		entities["sonarr"] = toMapSlice(list)
	}
	if list, err := s.DB.Radarr.Query().All(ctx); err == nil && len(list) > 0 {
		entities["radarr"] = toMapSlice(list)
	}
	bundle := Bundle{
		Version:      BundleVersion,
		LeditVersion: "v0.9.2",
		ExportedAt:   time.Now().UTC().Format(time.RFC3339),
		Entities:     entities,
	}
	if includeMedia {
		manifest, _ := collectMediaManifest()
		if manifest == nil {
			manifest = []MediaManifestEntry{}
		}
		bundle.MediaManifest = manifest
	}
	return bundle, nil
}

func parseVersionMajor(v string) (int, error) {
	parts := strings.Split(v, ".")
	if len(parts) == 0 {
		return 0, fmt.Errorf("invalid version")
	}
	return strconv.Atoi(parts[0])
}

func ValidateBundle(b Bundle) ValidationResult {
	curMajor, _ := parseVersionMajor(BundleVersion)
	bMajor, err := parseVersionMajor(b.Version)
	if err != nil {
		return ValidationResult{Valid: false, Error: "invalid_version"}
	}
	if bMajor > curMajor {
		return ValidationResult{Valid: false, Error: "unsupported_version"}
	}
	return ValidationResult{Valid: true}
}

func (s *Server) ValidateBundleWithDB(b Bundle) ValidationResult {
	vr := ValidateBundle(b)
	if !vr.Valid {
		return vr
	}
	var dangling []string
	idSets := map[string]map[int]bool{}
	for typ, arr := range b.Entities {
		sm := map[int]bool{}
		for _, m := range arr {
			if idRaw, ok := m["id"]; ok {
				switch v := idRaw.(type) {
				case float64:
					sm[int(v)] = true
				case int:
					sm[v] = true
				}
			}
		}
		idSets[typ] = sm
	}
	ctx := s.Ctx
	if devs, ok := b.Entities["device_settings"]; ok {
		for _, d := range devs {
			check := func(field, target string) {
				raw, ok := d[field]
				if !ok || raw == nil {
					return
				}
				var id int
				switch v := raw.(type) {
				case float64:
					id = int(v)
				case int:
					id = v
				case string:
					if v == "" {
						return
					}
					id, _ = strconv.Atoi(v)
				default:
					return
				}
				if id == 0 {
					return
				}
				if idSets[target][id] {
					return
				}
				exists := false
				switch target {
				case "playlists":
					_, err := s.DB.Playlist.Get(ctx, id)
					exists = err == nil
				case "device_groups":
					_, err := s.DB.DeviceGroup.Get(ctx, id)
					exists = err == nil
				}
				if !exists {
					dangling = append(dangling, fmt.Sprintf("device_settings.%s -> %s:%d", field, target, id))
				}
			}
			check("playlist_id", "playlists")
			check("fallback_playlist_id", "playlists")
			check("group_id", "device_groups")
		}
	}
	if len(dangling) > 0 {
		return ValidationResult{Valid: false, Error: "dangling_ref", DanglingRefs: dangling}
	}
	return ValidationResult{Valid: true}
}

func (s *Server) DiffBundle(b Bundle) (DiffResult, error) {
	perType := map[string]DiffCounts{}
	conflicts := map[string][]map[string]any{}
	ctx := s.Ctx
	for typ, arr := range b.Entities {
		existing := map[int]map[string]any{}
		switch typ {
		case "playlists":
			list, _ := s.DB.Playlist.Query().All(ctx)
			for _, e := range list {
				bm, _ := json.Marshal(e)
				var m map[string]any
				_ = json.Unmarshal(bm, &m)
				if id, ok := m["id"].(float64); ok {
					existing[int(id)] = m
				}
			}
		case "device_settings":
			list, _ := s.DB.DeviceSettings.Query().All(ctx)
			for _, e := range list {
				bm, _ := json.Marshal(e)
				var m map[string]any
				_ = json.Unmarshal(bm, &m)
				switch v := m["id"].(type) {
				case float64:
					existing[int(v)] = m
				case int:
					existing[v] = m
				}
			}
		case "device_groups":
			list, _ := s.DB.DeviceGroup.Query().All(ctx)
			for _, e := range list {
				bm, _ := json.Marshal(e)
				var m map[string]any
				_ = json.Unmarshal(bm, &m)
				switch v := m["id"].(type) {
				case float64:
					existing[int(v)] = m
				case int:
					existing[v] = m
				}
			}
		case "generalsettings":
			list, _ := s.DB.GeneralSettings.Query().All(ctx)
			for _, e := range list {
				bm, _ := json.Marshal(e)
				var m map[string]any
				_ = json.Unmarshal(bm, &m)
				switch v := m["id"].(type) {
				case float64:
					existing[int(v)] = m
				case int:
					existing[v] = m
				}
			}
		}
		var dc DiffCounts
		for _, m := range arr {
			var id int
			if v, ok := m["id"]; ok {
				switch x := v.(type) {
				case float64:
					id = int(x)
				case int:
					id = x
				}
			}
			if id == 0 {
				dc.Create++
				continue
			}
			if ex, ok := existing[id]; ok {
				identical := true
				for k, v := range m {
					if k == "id" {
						continue
					}
					if fmt.Sprintf("%v", ex[k]) != fmt.Sprintf("%v", v) {
						identical = false
						break
					}
				}
				if identical {
					dc.Skip++
				} else {
					dc.Conflict++
					conflicts[typ] = append(conflicts[typ], m)
				}
			} else {
				dc.Create++
			}
		}
		perType[typ] = dc
	}
	return DiffResult{PerType: perType, Conflicts: conflicts}, nil
}

func (s *Server) ImportBundle(b Bundle, includeSecrets bool) ImportResult {
	if vr := s.ValidateBundleWithDB(b); !vr.Valid {
		return ImportResult{FailedType: "validation", Error: vr.Error}
	}
	completed := []string{}
	perType := map[string]DiffCounts{}
	for _, typ := range importOrder {
		arr, ok := b.Entities[typ]
		if !ok || len(arr) == 0 {
			continue
		}
		if err := s.importType(typ, arr, includeSecrets); err != nil {
			return ImportResult{CompletedTypes: completed, FailedType: typ, Error: err.Error(), PerType: perType}
		}
		completed = append(completed, typ)
		perType[typ] = DiffCounts{Create: len(arr)}
	}
	for typ, arr := range b.Entities {
		found := false
		for _, o := range importOrder {
			if o == typ {
				found = true
				break
			}
		}
		if found {
			continue
		}
		if len(arr) == 0 {
			continue
		}
		if err := s.importType(typ, arr, includeSecrets); err != nil {
			return ImportResult{CompletedTypes: completed, FailedType: typ, Error: err.Error(), PerType: perType}
		}
		completed = append(completed, typ)
	}
	return ImportResult{CompletedTypes: completed, PerType: perType}
}

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		i, _ := strconv.Atoi(x)
		return i
	}
	return 0
}

func (s *Server) importType(typ string, arr []map[string]any, includeSecrets bool) error {
	ctx := s.Ctx
	for _, m := range arr {
		if v, ok := m["__fail"]; ok && v == true {
			return fmt.Errorf("simulated failure for %s", typ)
		}
	}
	switch typ {
	case "playlists":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			items, _ := m["items"].(string)
			if items == "" {
				if v, ok := m["items"]; ok {
					if b, _ := json.Marshal(v); string(b) != "null" {
						items = string(b)
					}
				}
			}
			sched := "[]"
			if v, ok := m["schedule_windows"]; ok && v != nil {
				switch sv := v.(type) {
				case string:
					if sv != "" {
						sched = sv
					}
				default:
					if b, _ := json.Marshal(v); string(b) != "null" {
						sched = string(b)
					}
				}
			}
			enabled := true
			if v, ok := m["enabled"]; ok {
				if bv, ok := v.(bool); ok {
					enabled = bv
				}
			}
			if id != 0 {
				if ex, err := s.DB.Playlist.Get(ctx, id); err == nil {
					_, err := s.DB.Playlist.UpdateOne(ex).SetName(name).SetEnabled(enabled).SetItems(items).SetScheduleWindows(sched).Save(ctx)
					if err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.Playlist.Create().SetName(name).SetEnabled(enabled).SetItems(items).SetScheduleWindows(sched).Save(ctx); err != nil {
				return err
			}
		}
	case "device_settings":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			token, _ := m["token"].(string)
			contentMode, _ := m["content_mode"].(string)
			if contentMode == "" {
				contentMode = "global"
			}
			transport, _ := m["transport"].(string)
			if transport == "" {
				transport = "websocket"
			}
			wledHost, _ := m["wled_host"].(string)
			wledPort := toInt(m["wled_port"])
			if wledPort == 0 {
				wledPort = 4048
			}
			wledRealtimeMode, _ := m["wled_realtime_mode"].(string)
			if wledRealtimeMode == "" {
				wledRealtimeMode = "ddp"
			}
			wledChannel := toInt(m["wled_channel"])
			artnetHost, _ := m["artnet_host"].(string)
			artnetPort := toInt(m["artnet_port"])
			if artnetPort == 0 {
				artnetPort = 6454
			}
			artnetUniverse := toInt(m["artnet_universe"])
			outputFps := toInt(m["output_fps"])
			if outputFps == 0 {
				outputFps = 20
			}
			outputColorOrder, _ := m["output_color_order"].(string)
			if outputColorOrder == "" {
				outputColorOrder = "RGB"
			}
			outputGamma := 1.0
			if v, ok := m["output_gamma"]; ok && v != nil {
				switch x := v.(type) {
				case float64:
					outputGamma = x
				case int:
					outputGamma = float64(x)
				case string:
					if f, err := strconv.ParseFloat(x, 64); err == nil {
						outputGamma = f
					}
				}
			}
			outputMatrixLayout, _ := m["output_matrix_layout"].(string)
			if outputMatrixLayout == "" {
				outputMatrixLayout = "row-major"
			}
			applyDeviceTransport := func(upd *ent.DeviceSettingsUpdateOne, cre *ent.DeviceSettingsCreate) {
				if upd != nil {
					upd.SetTransport(transport).SetWledHost(wledHost).SetWledPort(wledPort).SetWledRealtimeMode(wledRealtimeMode).SetWledChannel(wledChannel).SetArtnetHost(artnetHost).SetArtnetPort(artnetPort).SetArtnetUniverse(artnetUniverse).SetOutputFps(outputFps).SetOutputColorOrder(outputColorOrder).SetOutputGamma(outputGamma).SetOutputMatrixLayout(outputMatrixLayout)
				}
				if cre != nil {
					cre.SetTransport(transport).SetWledHost(wledHost).SetWledPort(wledPort).SetWledRealtimeMode(wledRealtimeMode).SetWledChannel(wledChannel).SetArtnetHost(artnetHost).SetArtnetPort(artnetPort).SetArtnetUniverse(artnetUniverse).SetOutputFps(outputFps).SetOutputColorOrder(outputColorOrder).SetOutputGamma(outputGamma).SetOutputMatrixLayout(outputMatrixLayout)
				}
			}
			if id != 0 {
				if ex, err := s.DB.DeviceSettings.Get(ctx, id); err == nil {
					upd := s.DB.DeviceSettings.UpdateOne(ex).SetName(name).SetContentMode(contentMode)
					applyDeviceTransport(upd, nil)
					if includeSecrets && token != "" {
						upd.SetToken(token)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			cre := s.DB.DeviceSettings.Create().SetName(name).SetContentMode(contentMode)
			applyDeviceTransport(nil, cre)
			if token != "" {
				cre.SetToken(token)
			} else {
				cre.SetToken(generateDeviceToken())
			}
			if _, err := cre.Save(ctx); err != nil {
				return err
			}
		}
	case "device_groups":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			if id != 0 {
				if ex, err := s.DB.DeviceGroup.Get(ctx, id); err == nil {
					if _, err := s.DB.DeviceGroup.UpdateOne(ex).SetName(name).Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.DeviceGroup.Create().SetName(name).Save(ctx); err != nil {
				return err
			}
		}
	case "generalsettings":
		for _, m := range arr {
			timeout := 60.0
			if v, ok := m["timeout"]; ok {
				if f, ok := v.(float64); ok {
					timeout = f
				}
			}
			random := false
			if v, ok := m["random"]; ok {
				if b, ok := v.(bool); ok {
					random = b
				}
			}
			// Try upsert: if any exists update, else create
			list, _ := s.DB.GeneralSettings.Query().All(ctx)
			if len(list) > 0 {
				if _, err := s.DB.GeneralSettings.UpdateOne(list[0]).SetTimeout(timeout).SetRandom(random).Save(ctx); err != nil {
					return err
				}
			} else {
				if _, err := s.DB.GeneralSettings.Create().SetTimeout(timeout).SetRandom(random).Save(ctx); err != nil {
					return err
				}
			}
		}
	case "aisettings":
		for _, m := range arr {
			provider, _ := m["provider"].(string)
			apiKey, _ := m["api_key"].(string)
			model, _ := m["model"].(string)
			list, _ := s.DB.AISettings.Query().All(ctx)
			if len(list) > 0 {
				upd := s.DB.AISettings.UpdateOne(list[0]).SetProvider(provider).SetModel(model)
				if apiKey != "" || includeSecrets {
					upd.SetAPIKey(apiKey)
				}
				if _, err := upd.Save(ctx); err != nil {
					return err
				}
			} else {
				cre := s.DB.AISettings.Create().SetProvider(provider).SetModel(model).SetAPIKey(apiKey)
				if _, err := cre.Save(ctx); err != nil {
					return err
				}
			}
		}
	case "wakealarm":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			days, _ := m["days"].(string)
			if days == "" {
				days = "[]"
			}
			start, _ := m["start"].(string)
			if start == "" {
				start = "00:00"
			}
			end, _ := m["end"].(string)
			if end == "" {
				end = "00:00"
			}
			wakeType, _ := m["wake_source_type"].(string)
			wakeID := toInt(m["wake_source_id"])
			enabled := true
			if v, ok := m["enabled"].(bool); ok {
				enabled = v
			}
			bEnabled := false
			if v, ok := m["brightness_enabled"].(bool); ok {
				bEnabled = v
			}
			bStart := toInt(m["brightness_start"])
			bEnd := 100
			if _, ok := m["brightness_end"]; ok {
				bEnd = toInt(m["brightness_end"])
			}
			bRamp := 600
			if _, ok := m["brightness_ramp_seconds"]; ok {
				bRamp = toInt(m["brightness_ramp_seconds"])
			}
			if id != 0 {
				if ex, err := s.DB.WakeAlarm.Get(ctx, id); err == nil {
					_, err := s.DB.WakeAlarm.UpdateOne(ex).
						SetName(name).SetEnabled(enabled).SetDays(days).SetStart(start).SetEnd(end).
						SetWakeSourceType(wakeType).SetWakeSourceID(wakeID).
						SetBrightnessEnabled(bEnabled).SetBrightnessStart(bStart).SetBrightnessEnd(bEnd).
						SetBrightnessRampSeconds(bRamp).Save(ctx)
					if err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.WakeAlarm.Create().
				SetName(name).SetEnabled(enabled).SetDays(days).SetStart(start).SetEnd(end).
				SetWakeSourceType(wakeType).SetWakeSourceID(wakeID).
				SetBrightnessEnabled(bEnabled).SetBrightnessStart(bStart).SetBrightnessEnd(bEnd).
				SetBrightnessRampSeconds(bRamp).Save(ctx); err != nil {
				return err
			}
		}
	case "scenes":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			triggers, _ := m["triggers"].(string)
			if triggers == "" {
				triggers = "[]"
			}
			actions, _ := m["actions"].(string)
			if actions == "" {
				actions = "{}"
			}
			priority := toInt(m["priority"])
			enabled := true
			if v, ok := m["enabled"].(bool); ok {
				enabled = v
			}
			var ttl *int
			if v, ok := m["ttl_seconds"]; ok && v != nil {
				tv := toInt(v)
				ttl = &tv
			}
			if id != 0 {
				if ex, err := s.DB.Scene.Get(ctx, id); err == nil {
					upd := s.DB.Scene.UpdateOne(ex).SetName(name).SetEnabled(enabled).SetPriority(priority).SetTriggers(triggers).SetActions(actions)
					if ttl != nil {
						upd.SetTTLSeconds(*ttl)
					} else {
						upd.ClearTTLSeconds()
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			cre := s.DB.Scene.Create().SetName(name).SetEnabled(enabled).SetPriority(priority).SetTriggers(triggers).SetActions(actions)
			if ttl != nil {
				cre.SetTTLSeconds(*ttl)
			}
			if _, err := cre.Save(ctx); err != nil {
				return err
			}
		}
	case "composition":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			mode, _ := m["mode"].(string)
			if mode == "" {
				mode = "grid"
			}
			rows := toInt(m["rows"])
			if rows == 0 {
				rows = 1
			}
			cols := toInt(m["cols"])
			if cols == 0 {
				cols = 1
			}
			background, _ := m["background"].(string)
			if background == "" {
				background = "#282a36"
			}
			regions, _ := m["regions"].(string)
			if regions == "" {
				regions = "[]"
			}
			enabled := true
			if v, ok := m["enabled"].(bool); ok {
				enabled = v
			}
			gap := toInt(m["gap"])
			padding := toInt(m["padding"])
			ttl := toInt(m["ttl_seconds"])
			if id != 0 {
				if ex, err := s.DB.Composition.Get(ctx, id); err == nil {
					if _, err := s.DB.Composition.UpdateOne(ex).
						SetName(name).SetMode(mode).SetRows(rows).SetCols(cols).
						SetGap(gap).SetPadding(padding).SetBackground(background).
						SetRegions(regions).SetEnabled(enabled).SetTTLSeconds(ttl).
						Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.Composition.Create().
				SetName(name).SetMode(mode).SetRows(rows).SetCols(cols).
				SetGap(gap).SetPadding(padding).SetBackground(background).
				SetRegions(regions).SetEnabled(enabled).SetTTLSeconds(ttl).
				Save(ctx); err != nil {
				return err
			}
		}
	case "pixelart":
		for _, m := range arr {
			id := toInt(m["id"])
			name, _ := m["name"].(string)
			frames, _ := m["frames"].(string)
			if frames == "" {
				frames = "{}"
			}
			apiToken, _ := m["api_token"].(string)
			if id != 0 {
				if ex, err := s.DB.PixelArt.Get(ctx, id); err == nil {
					upd := s.DB.PixelArt.UpdateOne(ex).SetName(name).SetFrames(frames)
					if includeSecrets {
						upd.SetAPIToken(apiToken)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			cre := s.DB.PixelArt.Create().SetName(name).SetFrames(frames)
			if includeSecrets && apiToken != "" {
				cre.SetAPIToken(apiToken)
			}
			if _, err := cre.Save(ctx); err != nil {
				return err
			}
		}
	case "immich":
		for _, m := range arr {
			id := toInt(m["id"])
			url, _ := m["url"].(string)
			token, _ := m["token"].(string)
			config, _ := m["config"].(string)
			if id != 0 {
				if ex, err := s.DB.Immich.Get(ctx, id); err == nil {
					upd := s.DB.Immich.UpdateOne(ex).SetURL(url).SetConfig(config)
					if includeSecrets || token != "" {
						if token != "" || includeSecrets {
							upd.SetToken(token)
						}
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			cre := s.DB.Immich.Create().SetURL(url).SetToken(token).SetConfig(config)
			if _, err := cre.Save(ctx); err != nil {
				return err
			}
		}
	case "qbittorrent":
		for _, m := range arr {
			id := toInt(m["id"])
			url, _ := m["url"].(string)
			token, _ := m["token"].(string)
			if id != 0 {
				if ex, err := s.DB.Qbittorrent.Get(ctx, id); err == nil {
					upd := s.DB.Qbittorrent.UpdateOne(ex).SetURL(url)
					if token != "" || includeSecrets {
						upd.SetToken(token)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.Qbittorrent.Create().SetURL(url).SetToken(token).Save(ctx); err != nil {
				return err
			}
		}
	case "sabnzbd":
		for _, m := range arr {
			id := toInt(m["id"])
			url, _ := m["url"].(string)
			token, _ := m["token"].(string)
			if id != 0 {
				if ex, err := s.DB.Sabnzbd.Get(ctx, id); err == nil {
					upd := s.DB.Sabnzbd.UpdateOne(ex).SetURL(url)
					if token != "" || includeSecrets {
						upd.SetToken(token)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.Sabnzbd.Create().SetURL(url).SetToken(token).Save(ctx); err != nil {
				return err
			}
		}
	case "overseerr":
		for _, m := range arr {
			id := toInt(m["id"])
			url, _ := m["url"].(string)
			token, _ := m["token"].(string)
			if id != 0 {
				if ex, err := s.DB.Overseerr.Get(ctx, id); err == nil {
					upd := s.DB.Overseerr.UpdateOne(ex).SetURL(url)
					if token != "" || includeSecrets {
						upd.SetToken(token)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.Overseerr.Create().SetURL(url).SetToken(token).Save(ctx); err != nil {
				return err
			}
		}
	case "uptimekuma":
		for _, m := range arr {
			id := toInt(m["id"])
			url, _ := m["url"].(string)
			token, _ := m["token"].(string)
			if id != 0 {
				if ex, err := s.DB.UptimeKuma.Get(ctx, id); err == nil {
					upd := s.DB.UptimeKuma.UpdateOne(ex).SetURL(url)
					if token != "" || includeSecrets {
						upd.SetToken(token)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.UptimeKuma.Create().SetURL(url).SetToken(token).Save(ctx); err != nil {
				return err
			}
		}
	case "speedtest":
		for _, m := range arr {
			id := toInt(m["id"])
			url, _ := m["url"].(string)
			token, _ := m["token"].(string)
			if id != 0 {
				if ex, err := s.DB.Speedtest.Get(ctx, id); err == nil {
					upd := s.DB.Speedtest.UpdateOne(ex).SetURL(url)
					if token != "" || includeSecrets {
						upd.SetToken(token)
					}
					if _, err := upd.Save(ctx); err != nil {
						return err
					}
					continue
				}
			}
			if _, err := s.DB.Speedtest.Create().SetURL(url).SetToken(token).Save(ctx); err != nil {
				return err
			}
		}
	default:
		slog.Warn("importType not implemented", "type", typ)
	}
	return nil
}

func (s *Server) BackupExportHandler(c *gin.Context) {
	if !s.IsAuthenticated(c) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	includeSecrets := c.Query("include_secrets") == "true"
	includeMedia := c.Query("include_media") == "true"
	bundle, err := s.ExportBundle(includeSecrets, includeMedia)
	if err != nil {
		internalError(c, err)
		return
	}
	slog.Info("backup export", "include_secrets", includeSecrets, "include_media", includeMedia)
	if s.LogStore != nil {
		s.LogStore.Submit(time.Now(), "info", "backup", fmt.Sprintf("backup export include_secrets=%v", includeSecrets), "")
	}
	if includeMedia {
		_, pathMap := collectMediaManifest()
		// Re-collect to ensure manifest matches what we zip (ExportBundle already did one scan;
		// reuse pathMap from fresh scan to avoid skew, but bundle.MediaManifest is authoritative)
		buf := new(bytes.Buffer)
		zw := zip.NewWriter(buf)
		fw, _ := zw.Create("bundle.json")
		enc := json.NewEncoder(fw)
		enc.SetIndent("", "  ")
		_ = enc.Encode(bundle)
		for _, me := range bundle.MediaManifest {
			fsPath, ok := pathMap[me.Path]
			if !ok {
				continue
			}
			data, err := os.ReadFile(fsPath)
			if err != nil {
				continue
			}
			if int64(len(data)) > mediaMaxFileSize {
				continue
			}
			mf, _ := zw.Create(me.Path)
			_, _ = mf.Write(data)
		}
		zw.Close()
		filename := fmt.Sprintf("ledit-backup-%s.json.zip", time.Now().Format("20060102"))
		if includeSecrets {
			filename = strings.Replace(filename, ".zip", "-WITH-SECRETS.zip", 1)
		}
		s.recordAudit(c, auditEvent{
			Action: "backup.export", EntityType: "backup", Outcome: "success",
			Summary:  "exported backup archive",
			Metadata: map[string]any{"include_secrets": includeSecrets, "include_media": includeMedia, "format": "zip"},
		})
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		c.Data(http.StatusOK, "application/zip", buf.Bytes())
		return
	}
	filename := fmt.Sprintf("ledit-backup-%s.json", time.Now().Format("20060102"))
	if includeSecrets {
		filename = strings.Replace(filename, ".json", "-WITH-SECRETS.json", 1)
	}
	s.recordAudit(c, auditEvent{
		Action: "backup.export", EntityType: "backup", Outcome: "success",
		Summary:  "exported backup JSON bundle",
		Metadata: map[string]any{"include_secrets": includeSecrets, "include_media": includeMedia, "format": "json"},
	})
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.JSON(http.StatusOK, bundle)
}

func (s *Server) BackupImportHandler(c *gin.Context) {
	if !s.IsAuthenticated(c) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	dryRun := c.Query("dry_run") == "true"
	includeSecrets := c.Query("include_secrets") == "true"
	limited := io.LimitReader(c.Request.Body, maxUncompressedSize+1024)
	data, err := io.ReadAll(limited)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "read_failed"})
		return
	}
	if len(data) > maxUncompressedSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bundle_too_large"})
		return
	}
	var bundle Bundle
	var zipReader *zip.Reader
	if len(data) >= 2 && data[0] == 0x50 && data[1] == 0x4B {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		zipReader = zr
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_zip"})
			return
		}
		if len(zr.File) > maxZipEntries {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bundle_too_large"})
			return
		}
		var total uint64
		for _, f := range zr.File {
			clean := filepath.Clean(f.Name)
			if strings.Contains(clean, "..") {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_path"})
				return
			}
			if clean != "bundle.json" && !strings.HasPrefix(clean, "media/") {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_path"})
				return
			}
			total += f.UncompressedSize64
			if total > maxUncompressedSize {
				c.JSON(http.StatusBadRequest, gin.H{"error": "bundle_too_large"})
				return
			}
		}
		found := false
		for _, f := range zr.File {
			if f.Name == "bundle.json" {
				rc, _ := f.Open()
				bdata, _ := io.ReadAll(io.LimitReader(rc, maxUncompressedSize))
				rc.Close()
				if err := json.Unmarshal(bdata, &bundle); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
					return
				}
				found = true
				break
			}
		}
		if !found {
			c.JSON(http.StatusBadRequest, gin.H{"error": "missing_bundle"})
			return
		}
		if !dryRun && len(bundle.MediaManifest) > 0 {
			// Verify hashes pre-import (reuse restore helper's verification without writing)
			want := map[string]string{}
			for _, me := range bundle.MediaManifest {
				want[me.Path] = me.SHA256
			}
			for _, f := range zr.File {
				if !strings.HasPrefix(f.Name, "media/") {
					continue
				}
				expected := want[f.Name]
				if expected == "" {
					continue
				}
				rc, _ := f.Open()
				content, _ := io.ReadAll(io.LimitReader(rc, mediaMaxFileSize+1))
				rc.Close()
				h := sha256.Sum256(content)
				if hex.EncodeToString(h[:]) != expected {
					c.JSON(http.StatusBadRequest, gin.H{"error": "hash_mismatch"})
					return
				}
			}
		}
	} else {
		// try multipart file
		if c.Request.Header.Get("Content-Type") != "" && strings.Contains(c.Request.Header.Get("Content-Type"), "multipart/form-data") {
			file, _, err := c.Request.FormFile("file")
			if err == nil {
				defer file.Close()
				bdata, _ := io.ReadAll(io.LimitReader(file, maxUncompressedSize))
				if len(bdata) >= 2 && bdata[0] == 0x50 && bdata[1] == 0x4B {
					zr, _ := zip.NewReader(bytes.NewReader(bdata), int64(len(bdata)))
					for _, f := range zr.File {
						if f.Name == "bundle.json" {
							rc, _ := f.Open()
							bd, _ := io.ReadAll(rc)
							rc.Close()
							_ = json.Unmarshal(bd, &bundle)
							break
						}
					}
				} else if err := json.Unmarshal(bdata, &bundle); err != nil {
					_ = json.Unmarshal(data, &bundle)
				}
			} else if err := json.Unmarshal(data, &bundle); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
				return
			}
		} else {
			if err := json.Unmarshal(data, &bundle); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json"})
				return
			}
		}
	}
	if vr := s.ValidateBundleWithDB(bundle); !vr.Valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": vr.Error, "dangling_refs": vr.DanglingRefs})
		return
	}
	diff, _ := s.DiffBundle(bundle)
	if dryRun {
		slog.Info("backup dry-run")
		c.JSON(http.StatusOK, gin.H{"valid": true, "diff": diff, "dangling_refs": diff.DanglingRefs})
		return
	}
	result := s.ImportBundle(bundle, includeSecrets)
	if result.FailedType != "" && result.FailedType != "validation" {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "import failed", "completed_types": result.CompletedTypes, "failed_type": result.FailedType})
		return
	}
	if result.FailedType == "validation" {
		c.JSON(http.StatusBadRequest, gin.H{"error": result.Error})
		return
	}
	var mediaWarning string
	if zipReader != nil && len(bundle.MediaManifest) > 0 {
		if err := restoreMediaFiles(zipReader, bundle); err != nil {
			// Pre-verify already rejected hash_mismatch/invalid_path before ImportBundle;
			// post-commit media errors must not abort the already-committed DB import.
			mediaWarning = err.Error()
			slog.Warn("backup media restore warning (DB already committed)", "error", err)
		}
	}
	slog.Info("backup import", "completed", result.CompletedTypes)
	s.recordAudit(c, auditEvent{
		Action: "backup.import", EntityType: "backup", Outcome: "success",
		Summary:  "imported backup bundle",
		Metadata: map[string]any{"dry_run": false, "include_secrets": includeSecrets, "completed_types": result.CompletedTypes},
	})
	resp := gin.H{"imported": true, "completed_types": result.CompletedTypes, "per_type": result.PerType}
	if mediaWarning != "" {
		resp["media_warning"] = mediaWarning
	}
	c.JSON(http.StatusOK, resp)
}

// Bundle version bump procedure:
// - Minor bump when adding new entity/column to export (additive).
// - Major bump when removing/renaming entity or making import incompatible.
// - Update importOrder and secretFields when schema changes.

func (s *Server) AdminBackupPage(c *gin.Context) {
	s.renderPage(c, 200, "backup.html", gin.H{"active": "backup"})
}
