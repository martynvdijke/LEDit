package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"ledit/datasource"
	"ledit/ent"
	"ledit/ent/generalsettings"
)

func mcpTrimString(p *string, def string) string {
	if p == nil {
		return def
	}
	return strings.TrimSpace(*p)
}

func mcpRawJSONString(raw json.RawMessage, fallback string) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return fallback, nil
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return "", fmt.Errorf("must be valid JSON")
	}
	return trimmed, nil
}

func mcpPlaylistView(pl *ent.Playlist) map[string]any {
	items := mcpJSONField(pl.Items)
	count := 0
	if arr, ok := items.([]any); ok {
		count = len(arr)
	}
	return map[string]any{
		"id": pl.ID, "name": pl.Name, "enabled": pl.Enabled, "item_count": count,
		"items": items, "schedule_windows": mcpJSONField(pl.ScheduleWindows),
	}
}

func (h *MCPHandler) toolGetPlaylist(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Playlist.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("playlist %d not found", args.ID)
	}
	return mcpPlaylistView(row), nil
}

func mcpValidatePlaylistFields(name, items, windows string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("name is required")
	}
	if _, err := datasource.ParsePlaylistItems(items); err != nil {
		return err
	}
	w, err := ParseScheduleWindows(windows)
	if err != nil {
		return err
	}
	return ValidateWindows(w)
}

func (h *MCPHandler) toolCreatePlaylist(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name            string          `json:"name"`
		Enabled         *bool           `json:"enabled"`
		Items           json.RawMessage `json:"items"`
		ScheduleWindows json.RawMessage `json:"schedule_windows"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	items, err := mcpRawJSONString(args.Items, "[]")
	if err != nil {
		return nil, fmt.Errorf("items: %v", err)
	}
	windows, err := mcpRawJSONString(args.ScheduleWindows, "[]")
	if err != nil {
		return nil, fmt.Errorf("schedule_windows: %v", err)
	}
	name := strings.TrimSpace(args.Name)
	if err := mcpValidatePlaylistFields(name, items, windows); err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.Playlist.Create().SetName(name).SetItems(items).SetScheduleWindows(windows).SetEnabled(enabled).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create playlist")
	}
	if gs, err := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); err == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddPlaylists(obj).Save(ctx)
	}
	if h.srv != nil {
		republishHASelectsForAll(h.srv)
	}
	return mcpPlaylistView(obj), nil
}

func (h *MCPHandler) toolUpdatePlaylist(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID              int             `json:"id"`
		Name            *string         `json:"name"`
		Enabled         *bool           `json:"enabled"`
		Items           json.RawMessage `json:"items"`
		ScheduleWindows json.RawMessage `json:"schedule_windows"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Playlist.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("playlist %d not found", args.ID)
	}
	name := mcpTrimString(args.Name, existing.Name)
	items, err := mcpRawJSONString(args.Items, existing.Items)
	if err != nil {
		return nil, fmt.Errorf("items: %v", err)
	}
	windows, err := mcpRawJSONString(args.ScheduleWindows, existing.ScheduleWindows)
	if err != nil {
		return nil, fmt.Errorf("schedule_windows: %v", err)
	}
	if err := mcpValidatePlaylistFields(name, items, windows); err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	if err := h.db.Playlist.UpdateOneID(args.ID).SetName(name).SetItems(items).SetScheduleWindows(windows).SetEnabled(enabled).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update playlist")
	}
	obj, _ := h.db.Playlist.Get(ctx, args.ID)
	if h.srv != nil {
		republishHASelectsForAll(h.srv)
	}
	return mcpPlaylistView(obj), nil
}

func (h *MCPHandler) toolDeletePlaylist(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.Playlist.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("playlist %d not found", args.ID)
	}
	if h.srv != nil {
		republishHASelectsForAll(h.srv)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Scenes ---

func mcpSceneView(sc *ent.Scene) map[string]any {
	return map[string]any{
		"id": sc.ID, "name": sc.Name, "enabled": sc.Enabled, "priority": sc.Priority,
		"ttl_seconds": sc.TTLSeconds, "triggers": mcpJSONField(sc.Triggers),
		"actions":    mcpJSONField(sc.Actions),
		"created_at": mcpTime(sc.CreatedAt), "updated_at": mcpTime(sc.UpdatedAt),
	}
}

func (h *MCPHandler) toolGetScene(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Scene.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("scene %d not found", args.ID)
	}
	return mcpSceneView(row), nil
}

func mcpValidateScenePayload(s *Server, ctx context.Context, name, triggersRaw, actionsRaw string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("name is required")
	}
	groups, err := parseSceneTriggers(triggersRaw)
	if err != nil {
		return err
	}
	for i, g := range groups {
		if g.Op != "all-of" && g.Op != "any-of" {
			return fmt.Errorf("trigger group %d: op must be all-of or any-of", i)
		}
		if len(g.Conditions) == 0 {
			return fmt.Errorf("trigger group %d: at least one condition required", i)
		}
		for j, cond := range g.Conditions {
			if strings.TrimSpace(cond.EntityID) == "" {
				return fmt.Errorf("group %d condition %d: entity_id is required", i, j)
			}
			if !validSceneOperator(cond.Operator) {
				return fmt.Errorf("group %d condition %d: invalid operator %q", i, j, cond.Operator)
			}
		}
	}
	actions, err := parseSceneActions(actionsRaw)
	if err != nil {
		return err
	}
	if len([]rune(actions.OverlayText)) > 200 {
		return fmt.Errorf("overlay_text must be 200 characters or fewer")
	}
	if actions.BrightnessLevel != nil && (*actions.BrightnessLevel < 0 || *actions.BrightnessLevel > 100) {
		return fmt.Errorf("brightness_level must be between 0 and 100")
	}
	if actions.PlaylistID != nil {
		if _, err := s.DB.Playlist.Get(ctx, *actions.PlaylistID); err != nil {
			return fmt.Errorf("playlist %d not found", *actions.PlaylistID)
		}
	}
	if actions.SourceType != "" {
		opts := s.bindingOptionsCtx(ctx)
		found := false
		for _, o := range opts[actions.SourceType] {
			if o.ID == actions.SourceID {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("source %s:%d not found", actions.SourceType, actions.SourceID)
		}
	}
	if len(actions.Controls) > 10 {
		return fmt.Errorf("too many controls (max 10)")
	}
	opts := s.bindingOptionsCtx(ctx)
	for i, ctrl := range actions.Controls {
		if strings.TrimSpace(ctrl.SourceType) == "" || strings.TrimSpace(ctrl.Action) == "" {
			return fmt.Errorf("controls[%d]: source_type and action are required", i)
		}
		found := false
		for _, o := range opts[ctrl.SourceType] {
			if o.ID == ctrl.SourceID {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("controls[%d]: source %s:%d not found", i, ctrl.SourceType, ctrl.SourceID)
		}
	}
	return nil
}

func (h *MCPHandler) toolCreateScene(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name       string          `json:"name"`
		Enabled    *bool           `json:"enabled"`
		Priority   int             `json:"priority"`
		TTLSeconds *int            `json:"ttl_seconds"`
		Triggers   json.RawMessage `json:"triggers"`
		Actions    json.RawMessage `json:"actions"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	triggers, err := mcpRawJSONString(args.Triggers, "[]")
	if err != nil {
		return nil, fmt.Errorf("triggers: %v", err)
	}
	actions, err := mcpRawJSONString(args.Actions, "{}")
	if err != nil {
		return nil, fmt.Errorf("actions: %v", err)
	}
	name := strings.TrimSpace(args.Name)
	s := h.server(ctx)
	if err := mcpValidateScenePayload(s, ctx, name, triggers, actions); err != nil {
		return nil, err
	}
	if args.TTLSeconds != nil && (*args.TTLSeconds < 0 || *args.TTLSeconds > 86400) {
		return nil, fmt.Errorf("ttl_seconds must be between 0 and 86400")
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	cre := h.db.Scene.Create().SetName(name).SetEnabled(enabled).SetPriority(args.Priority).SetTriggers(triggers).SetActions(actions)
	if args.TTLSeconds != nil {
		cre.SetTTLSeconds(*args.TTLSeconds)
	}
	obj, err := cre.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create scene (name may already exist)")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddScenes(obj).Save(ctx)
	}
	if h.srv != nil {
		republishHASelectsForAll(h.srv)
	}
	return mcpSceneView(obj), nil
}

func (h *MCPHandler) toolUpdateScene(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID         int             `json:"id"`
		Name       *string         `json:"name"`
		Enabled    *bool           `json:"enabled"`
		Priority   *int            `json:"priority"`
		TTLSeconds *int            `json:"ttl_seconds"`
		Triggers   json.RawMessage `json:"triggers"`
		Actions    json.RawMessage `json:"actions"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Scene.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("scene %d not found", args.ID)
	}
	name := mcpTrimString(args.Name, existing.Name)
	triggers, err := mcpRawJSONString(args.Triggers, existing.Triggers)
	if err != nil {
		return nil, fmt.Errorf("triggers: %v", err)
	}
	actions, err := mcpRawJSONString(args.Actions, existing.Actions)
	if err != nil {
		return nil, fmt.Errorf("actions: %v", err)
	}
	s := h.server(ctx)
	if err := mcpValidateScenePayload(s, ctx, name, triggers, actions); err != nil {
		return nil, err
	}
	if args.TTLSeconds != nil && (*args.TTLSeconds < 0 || *args.TTLSeconds > 86400) {
		return nil, fmt.Errorf("ttl_seconds must be between 0 and 86400")
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	priority := existing.Priority
	if args.Priority != nil {
		priority = *args.Priority
	}
	upd := h.db.Scene.UpdateOneID(args.ID).SetName(name).SetEnabled(enabled).SetPriority(priority).SetTriggers(triggers).SetActions(actions)
	if args.TTLSeconds != nil {
		upd.SetTTLSeconds(*args.TTLSeconds)
	}
	if err := upd.Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update scene")
	}
	obj, _ := h.db.Scene.Get(ctx, args.ID)
	if h.srv != nil {
		republishHASelectsForAll(h.srv)
	}
	return mcpSceneView(obj), nil
}

func (h *MCPHandler) toolDeleteScene(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.Scene.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("scene %d not found", args.ID)
	}
	if h.srv != nil {
		republishHASelectsForAll(h.srv)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Wake alarms ---

func mcpAlarmView(a *ent.WakeAlarm) map[string]any {
	return map[string]any{
		"id": a.ID, "name": a.Name, "enabled": a.Enabled, "days": mcpJSONField(a.Days),
		"start": a.Start, "end": a.End, "wake_source_type": a.WakeSourceType, "wake_source_id": a.WakeSourceID,
		"brightness_enabled": a.BrightnessEnabled, "brightness_start": a.BrightnessStart,
		"brightness_end": a.BrightnessEnd, "brightness_ramp_seconds": a.BrightnessRampSeconds,
		"created_at": mcpTime(a.CreatedAt), "updated_at": mcpTime(a.UpdatedAt),
	}
}

func (h *MCPHandler) toolListAlarms(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.WakeAlarm.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query alarms")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpAlarmView(r))
	}
	return map[string]any{"alarms": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetAlarm(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.WakeAlarm.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("alarm %d not found", args.ID)
	}
	return mcpAlarmView(row), nil
}

func mcpParseAlarmDays(raw json.RawMessage, fallback []int) ([]int, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return fallback, nil
	}
	var days []int
	if err := json.Unmarshal(raw, &days); err != nil {
		return nil, fmt.Errorf("days must be an integer array")
	}
	return days, nil
}

func mcpValidateAlarmFields(s *Server, ctx context.Context, name string, days []int, start, end, srcType string, srcID, bStart, bEnd, bRamp int) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("name is required")
	}
	if len(days) == 0 {
		return fmt.Errorf("select at least one day")
	}
	seen := map[int]bool{}
	for _, d := range days {
		if d < 0 || d > 6 {
			return fmt.Errorf("day %d out of range 0-6", d)
		}
		if seen[d] {
			return fmt.Errorf("duplicate day %d", d)
		}
		seen[d] = true
	}
	if _, err := parseHM(start); err != nil {
		return fmt.Errorf("invalid start time (HH:MM)")
	}
	if _, err := parseHM(end); err != nil {
		return fmt.Errorf("invalid end time (HH:MM)")
	}
	if start == end {
		return fmt.Errorf("start and end must differ")
	}
	if strings.TrimSpace(srcType) == "" {
		return fmt.Errorf("wake_source_type is required")
	}
	found := false
	for _, o := range s.bindingOptionsCtx(ctx)[srcType] {
		if o.ID == srcID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("wake source %s:%d not found", srcType, srcID)
	}
	if bStart < 0 || bStart > 100 || bEnd < 0 || bEnd > 100 {
		return fmt.Errorf("brightness must be between 0 and 100")
	}
	if bRamp < 0 || bRamp > 3600 {
		return fmt.Errorf("brightness_ramp_seconds must be between 0 and 3600")
	}
	return nil
}

func mcpDaysJSON(days []int) string {
	b, _ := json.Marshal(days)
	return string(b)
}

func (h *MCPHandler) toolCreateAlarm(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name                  string          `json:"name"`
		Enabled               *bool           `json:"enabled"`
		Days                  json.RawMessage `json:"days"`
		Start                 string          `json:"start"`
		End                   string          `json:"end"`
		WakeSourceType        string          `json:"wake_source_type"`
		WakeSourceID          *int            `json:"wake_source_id"`
		BrightnessEnabled     bool            `json:"brightness_enabled"`
		BrightnessStart       int             `json:"brightness_start"`
		BrightnessEnd         int             `json:"brightness_end"`
		BrightnessRampSeconds int             `json:"brightness_ramp_seconds"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	days, err := mcpParseAlarmDays(args.Days, nil)
	if err != nil {
		return nil, err
	}
	if args.WakeSourceID == nil {
		return nil, fmt.Errorf("wake_source_id is required")
	}
	s := h.server(ctx)
	if err := mcpValidateAlarmFields(s, ctx, strings.TrimSpace(args.Name), days, args.Start, args.End, args.WakeSourceType, *args.WakeSourceID, args.BrightnessStart, args.BrightnessEnd, args.BrightnessRampSeconds); err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.WakeAlarm.Create().SetName(strings.TrimSpace(args.Name)).SetEnabled(enabled).SetDays(mcpDaysJSON(days)).
		SetStart(args.Start).SetEnd(args.End).SetWakeSourceType(args.WakeSourceType).SetWakeSourceID(*args.WakeSourceID).
		SetBrightnessEnabled(args.BrightnessEnabled).SetBrightnessStart(args.BrightnessStart).SetBrightnessEnd(args.BrightnessEnd).
		SetBrightnessRampSeconds(args.BrightnessRampSeconds).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create alarm")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddWakealarms(obj).Save(ctx)
	}
	return mcpAlarmView(obj), nil
}

func (h *MCPHandler) toolUpdateAlarm(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID                    int             `json:"id"`
		Name                  *string         `json:"name"`
		Enabled               *bool           `json:"enabled"`
		Days                  json.RawMessage `json:"days"`
		Start                 *string         `json:"start"`
		End                   *string         `json:"end"`
		WakeSourceType        *string         `json:"wake_source_type"`
		WakeSourceID          *int            `json:"wake_source_id"`
		BrightnessEnabled     *bool           `json:"brightness_enabled"`
		BrightnessStart       *int            `json:"brightness_start"`
		BrightnessEnd         *int            `json:"brightness_end"`
		BrightnessRampSeconds *int            `json:"brightness_ramp_seconds"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.WakeAlarm.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("alarm %d not found", args.ID)
	}
	existingDays, _ := parseAlarmDays(existing.Days)
	days, err := mcpParseAlarmDays(args.Days, existingDays)
	if err != nil {
		return nil, err
	}
	name := mcpTrimString(args.Name, existing.Name)
	start, end := existing.Start, existing.End
	if args.Start != nil {
		start = *args.Start
	}
	if args.End != nil {
		end = *args.End
	}
	srcType, srcID := existing.WakeSourceType, existing.WakeSourceID
	if args.WakeSourceType != nil {
		srcType = *args.WakeSourceType
	}
	if args.WakeSourceID != nil {
		srcID = *args.WakeSourceID
	}
	bStart, bEnd, bRamp := existing.BrightnessStart, existing.BrightnessEnd, existing.BrightnessRampSeconds
	if args.BrightnessStart != nil {
		bStart = *args.BrightnessStart
	}
	if args.BrightnessEnd != nil {
		bEnd = *args.BrightnessEnd
	}
	if args.BrightnessRampSeconds != nil {
		bRamp = *args.BrightnessRampSeconds
	}
	s := h.server(ctx)
	if err := mcpValidateAlarmFields(s, ctx, name, days, start, end, srcType, srcID, bStart, bEnd, bRamp); err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	bEnabled := existing.BrightnessEnabled
	if args.BrightnessEnabled != nil {
		bEnabled = *args.BrightnessEnabled
	}
	if err := h.db.WakeAlarm.UpdateOneID(args.ID).SetName(name).SetEnabled(enabled).SetDays(mcpDaysJSON(days)).
		SetStart(start).SetEnd(end).SetWakeSourceType(srcType).SetWakeSourceID(srcID).
		SetBrightnessEnabled(bEnabled).SetBrightnessStart(bStart).SetBrightnessEnd(bEnd).
		SetBrightnessRampSeconds(bRamp).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update alarm")
	}
	obj, _ := h.db.WakeAlarm.Get(ctx, args.ID)
	return mcpAlarmView(obj), nil
}

func (h *MCPHandler) toolDeleteAlarm(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.WakeAlarm.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("alarm %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Schedules ---

func mcpScheduleView(sc *ent.Schedule) map[string]any {
	return map[string]any{"id": sc.ID, "name": sc.Name, "time_range": sc.TimeRange, "enabled": sc.Enabled}
}

func (h *MCPHandler) toolGetSchedule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Schedule.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("schedule %d not found", args.ID)
	}
	return mcpScheduleView(row), nil
}

func mcpValidTimeRange(tr string) error {
	parts := strings.Split(strings.TrimSpace(tr), "-")
	if len(parts) != 2 {
		return fmt.Errorf("time_range must be HH:MM-HH:MM")
	}
	if _, err := parseHM(parts[0]); err != nil {
		return fmt.Errorf("time_range must be HH:MM-HH:MM")
	}
	if _, err := parseHM(parts[1]); err != nil {
		return fmt.Errorf("time_range must be HH:MM-HH:MM")
	}
	return nil
}

func (h *MCPHandler) toolCreateSchedule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name      string `json:"name"`
		TimeRange string `json:"time_range"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if err := mcpValidTimeRange(args.TimeRange); err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.Schedule.Create().SetName(name).SetTimeRange(strings.TrimSpace(args.TimeRange)).SetEnabled(enabled).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create schedule")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddSchedules(obj).Save(ctx)
	}
	return mcpScheduleView(obj), nil
}

func (h *MCPHandler) toolUpdateSchedule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID        int     `json:"id"`
		Name      *string `json:"name"`
		TimeRange *string `json:"time_range"`
		Enabled   *bool   `json:"enabled"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Schedule.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("schedule %d not found", args.ID)
	}
	name := mcpTrimString(args.Name, existing.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	tr := existing.TimeRange
	if args.TimeRange != nil {
		tr = strings.TrimSpace(*args.TimeRange)
	}
	if err := mcpValidTimeRange(tr); err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	if err := h.db.Schedule.UpdateOneID(args.ID).SetName(name).SetTimeRange(tr).SetEnabled(enabled).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update schedule")
	}
	obj, _ := h.db.Schedule.Get(ctx, args.ID)
	return mcpScheduleView(obj), nil
}

func (h *MCPHandler) toolDeleteSchedule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.Schedule.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("schedule %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}
