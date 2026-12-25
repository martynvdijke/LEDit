package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ledit/datasource"
	"ledit/ent"
	"ledit/ent/devicesettings"
	"ledit/ent/generalsettings"
	"ledit/render"
)

// --- Event rules ---

func mcpSanitizeThenActions(raw string) any {
	v := mcpJSONField(raw)
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	delete(m, "secret")
	if u, ok := m["url"].(string); ok {
		m["url"] = mcpSanitizeURL(u)
	}
	return m
}

func mcpEventRuleView(r *ent.DisplayRule) map[string]any {
	return map[string]any{
		"id": r.ID, "name": r.Name, "enabled": r.Enabled, "source_type": r.SourceType, "source_id": r.SourceID,
		"condition": mcpJSONField(r.Condition), "state_path": r.StatePath, "for_seconds": r.ForSeconds,
		"trigger_kind": r.TriggerKind, "sequence": r.Sequence, "check_interval_seconds": r.CheckIntervalSeconds,
		"cooldown_seconds": r.CooldownSeconds, "then_actions": mcpSanitizeThenActions(r.ThenActions),
	}
}

func (h *MCPHandler) toolListEventRules(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.DisplayRule.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query event rules")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpEventRuleView(r))
	}
	return map[string]any{"event_rules": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetEventRule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.DisplayRule.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("event rule %d not found", args.ID)
	}
	return mcpEventRuleView(row), nil
}

type mcpEventRuleFields struct {
	name         string
	sourceType   string
	sourceID     int
	condition    string
	statePath    string
	checkEvery   int
	cooldown     int
	forSeconds   int
	triggerKind  string
	sequence     string
	thenActions  string
	thenPreserve bool
}

func mcpParseEventRuleRefs(raw json.RawMessage, fallback string) (string, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return fallback, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func mcpValidateEventRuleFields(s *Server, ctx context.Context, f mcpEventRuleFields) error {
	if strings.TrimSpace(f.name) == "" {
		return fmt.Errorf("name is required")
	}
	if msg := validateStatePath(f.statePath); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	found := false
	for _, o := range s.bindingOptionsCtx(ctx)[f.sourceType] {
		if o.ID == f.sourceID {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("target %s:%d not found", f.sourceType, f.sourceID)
	}
	if f.checkEvery < 5 {
		return fmt.Errorf("check_interval_seconds must be >= 5")
	}
	if f.cooldown < 0 {
		return fmt.Errorf("cooldown_seconds must be >= 0")
	}
	triggerKind := normalizeTriggerKind(f.triggerKind)
	if !validTriggerKind(triggerKind) {
		return fmt.Errorf("invalid trigger_kind %q", f.triggerKind)
	}
	if triggerKind == triggerKindSequence {
		if f.forSeconds != 0 {
			return fmt.Errorf("for_seconds must be 0 for sequence triggers")
		}
		if strings.TrimSpace(f.sequence) == "" {
			return fmt.Errorf("sequence trigger requires an ordered list of steps")
		}
		if _, err := datasource.ParseSequence(f.sequence, f.checkEvery); err != nil {
			return fmt.Errorf("invalid sequence: %v", err)
		}
	} else {
		if strings.TrimSpace(f.sequence) != "" {
			return fmt.Errorf("sequence must be empty unless trigger_kind is sequence")
		}
		if _, err := datasource.ParseConditionNode(f.condition); err != nil {
			return fmt.Errorf("invalid condition: %v", err)
		}
		if err := datasource.ValidateHoldSeconds(f.forSeconds, f.checkEvery); err != nil {
			return fmt.Errorf("invalid for_seconds: %v", err)
		}
	}
	ta, err := ParseThenAction(f.thenActions)
	if err != nil {
		return fmt.Errorf("invalid then_actions: %v", err)
	}
	if !f.thenPreserve {
		switch ta.Kind {
		case "webhook", "mqtt", "http":
			return fmt.Errorf("then_actions kind %q is not permitted through MCP", ta.Kind)
		}
	}
	if msg := validateThenAction(ta); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func (h *MCPHandler) toolCreateEventRule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name                 string          `json:"name"`
		Enabled              *bool           `json:"enabled"`
		SourceType           string          `json:"source_type"`
		SourceID             int             `json:"source_id"`
		Condition            json.RawMessage `json:"condition"`
		StatePath            string          `json:"state_path"`
		CheckIntervalSeconds *int            `json:"check_interval_seconds"`
		CooldownSeconds      *int            `json:"cooldown_seconds"`
		ForSeconds           int             `json:"for_seconds"`
		TriggerKind          string          `json:"trigger_kind"`
		Sequence             string          `json:"sequence"`
		ThenActions          json.RawMessage `json:"then_actions"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	condition, err := mcpParseEventRuleRefs(args.Condition, "{}")
	if err != nil {
		return nil, fmt.Errorf("condition must be valid JSON")
	}
	thenActions, err := mcpParseEventRuleRefs(args.ThenActions, "{}")
	if err != nil {
		return nil, fmt.Errorf("then_actions must be valid JSON")
	}
	check := 30
	if args.CheckIntervalSeconds != nil {
		check = *args.CheckIntervalSeconds
	}
	cooldown := 0
	if args.CooldownSeconds != nil {
		cooldown = *args.CooldownSeconds
	}
	tk := strings.TrimSpace(args.TriggerKind)
	if tk == "" {
		tk = triggerKindCondition
	}
	f := mcpEventRuleFields{
		name: strings.TrimSpace(args.Name), sourceType: strings.TrimSpace(args.SourceType), sourceID: args.SourceID,
		condition: condition, statePath: strings.TrimSpace(args.StatePath), checkEvery: check, cooldown: cooldown,
		forSeconds: args.ForSeconds, triggerKind: tk, sequence: strings.TrimSpace(args.Sequence), thenActions: thenActions,
	}
	s := h.server(ctx)
	if err := mcpValidateEventRuleFields(s, ctx, f); err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.DisplayRule.Create().SetName(f.name).SetEnabled(enabled).SetSourceType(f.sourceType).SetSourceID(f.sourceID).
		SetCondition(f.condition).SetStatePath(f.statePath).SetCheckIntervalSeconds(f.checkEvery).SetCooldownSeconds(f.cooldown).
		SetForSeconds(f.forSeconds).SetTriggerKind(normalizeTriggerKind(f.triggerKind)).SetSequence(f.sequence).
		SetThenActions(f.thenActions).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create event rule")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddDisplayrules(obj).Save(ctx)
	}
	return mcpEventRuleView(obj), nil
}

func (h *MCPHandler) toolUpdateEventRule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID                   int             `json:"id"`
		Name                 *string         `json:"name"`
		Enabled              *bool           `json:"enabled"`
		SourceType           *string         `json:"source_type"`
		SourceID             *int            `json:"source_id"`
		Condition            json.RawMessage `json:"condition"`
		StatePath            *string         `json:"state_path"`
		CheckIntervalSeconds *int            `json:"check_interval_seconds"`
		CooldownSeconds      *int            `json:"cooldown_seconds"`
		ForSeconds           *int            `json:"for_seconds"`
		TriggerKind          *string         `json:"trigger_kind"`
		Sequence             *string         `json:"sequence"`
		ThenActions          json.RawMessage `json:"then_actions"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.DisplayRule.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("event rule %d not found", args.ID)
	}
	condition, err := mcpParseEventRuleRefs(args.Condition, existing.Condition)
	if err != nil {
		return nil, fmt.Errorf("condition must be valid JSON")
	}
	thenActions, err := mcpParseEventRuleRefs(args.ThenActions, existing.ThenActions)
	if err != nil {
		return nil, fmt.Errorf("then_actions must be valid JSON")
	}
	f := mcpEventRuleFields{
		name: mcpTrimString(args.Name, existing.Name), sourceType: mcpTrimString(args.SourceType, existing.SourceType),
		sourceID: existing.SourceID, condition: condition, statePath: mcpTrimString(args.StatePath, existing.StatePath),
		checkEvery: existing.CheckIntervalSeconds, cooldown: existing.CooldownSeconds, forSeconds: existing.ForSeconds,
		triggerKind: existing.TriggerKind, sequence: existing.Sequence, thenActions: thenActions,
	}
	if args.SourceID != nil {
		f.sourceID = *args.SourceID
	}
	if args.CheckIntervalSeconds != nil {
		f.checkEvery = *args.CheckIntervalSeconds
	}
	if args.CooldownSeconds != nil {
		f.cooldown = *args.CooldownSeconds
	}
	if args.ForSeconds != nil {
		f.forSeconds = *args.ForSeconds
	}
	if args.TriggerKind != nil {
		f.triggerKind = *args.TriggerKind
	}
	if args.Sequence != nil {
		f.sequence = strings.TrimSpace(*args.Sequence)
	}
	if len(args.ThenActions) == 0 || strings.TrimSpace(string(args.ThenActions)) == "null" {
		f.thenPreserve = true
	}
	s := h.server(ctx)
	if err := mcpValidateEventRuleFields(s, ctx, f); err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	if err := h.db.DisplayRule.UpdateOneID(args.ID).SetName(f.name).SetEnabled(enabled).SetSourceType(f.sourceType).SetSourceID(f.sourceID).
		SetCondition(f.condition).SetStatePath(f.statePath).SetCheckIntervalSeconds(f.checkEvery).SetCooldownSeconds(f.cooldown).
		SetForSeconds(f.forSeconds).SetTriggerKind(normalizeTriggerKind(f.triggerKind)).SetSequence(f.sequence).
		SetThenActions(f.thenActions).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update event rule")
	}
	obj, _ := h.db.DisplayRule.Get(ctx, args.ID)
	return mcpEventRuleView(obj), nil
}

func (h *MCPHandler) toolDeleteEventRule(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.DisplayRule.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("event rule %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Devices ---

func mcpDeviceView(d *ent.DeviceSettings) map[string]any {
	return map[string]any{
		"id": d.ID, "name": d.Name, "enabled": d.Enabled, "width": d.Width, "height": d.Height,
		"panel_cols": d.PanelCols, "panel_gap": d.PanelGap, "refresh_interval": d.RefreshInterval,
		"group_id": d.GroupID, "content_mode": d.ContentMode, "playlist_id": d.PlaylistID,
		"fallback_playlist_id":   d.FallbackPlaylistID,
		"scheduled_playlist_ids": mcpJSONField(d.ScheduledPlaylistIds),
		"brightness_enabled":     d.BrightnessEnabled, "brightness_schedules": mcpJSONField(d.BrightnessSchedules),
		"brightness_override": d.BrightnessOverride,
		"overlay_enabled":     d.OverlayEnabled, "overlay_position": d.OverlayPosition,
		"overlay_height": d.OverlayHeight, "overlay_text": d.OverlayText, "overlay_speed_px": d.OverlaySpeedPx,
		"overlay_bg": d.OverlayBg, "overlay_fg": d.OverlayFg,
		"last_seen_at": mcpTimePtr(d.LastSeenAt), "frames_served": d.FramesServed,
	}
}

func (h *MCPHandler) toolGetDevice(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.DeviceSettings.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("device %d not found", args.ID)
	}
	return mcpDeviceView(row), nil
}

type mcpDeviceFields struct {
	name           string
	width          int
	height         int
	panelCols      int
	panelGap       int
	enabled        bool
	refresh        int
	groupID        *int
	contentMode    string
	playlistID     *int
	fallbackID     *int
	scheduled      []int
	brightEnabled  bool
	brightRaw      string
	overlayEnabled bool
	overlayPos     string
	overlayHeight  int
	overlayText    string
	overlaySpeed   int
	overlayBg      string
	overlayFg      string
}

func mcpParseIntArray(raw json.RawMessage, fallback []int) ([]int, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return fallback, nil
	}
	var out []int
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("must be an integer array")
	}
	return out, nil
}

func mcpValidateDeviceFields(s *Server, ctx context.Context, f mcpDeviceFields) (string, error) {
	if f.name == "" {
		return "", fmt.Errorf("name is required")
	}
	if f.width < 1 || f.width > 512 || f.height < 1 || f.height > 512 {
		return "", fmt.Errorf("width and height must be between 1 and 512")
	}
	if f.panelCols < 1 || f.panelCols > 64 {
		return "", fmt.Errorf("panel_cols must be between 1 and 64")
	}
	if f.panelGap < 0 || f.panelGap > 256 {
		return "", fmt.Errorf("panel_gap must be between 0 and 256")
	}
	if err := render.ValidatePanelSpec(f.panelCols, f.panelGap, f.width, f.height); err != nil {
		return "", err
	}
	if f.refresh < 1 {
		return "", fmt.Errorf("refresh_interval must be >= 1")
	}
	switch f.contentMode {
	case "global", "playlist", "scheduled":
	default:
		return "", fmt.Errorf("content_mode must be one of global, playlist, scheduled")
	}
	if f.groupID != nil && *f.groupID > 0 {
		if _, err := s.DB.DeviceGroup.Get(ctx, *f.groupID); err != nil {
			return "", fmt.Errorf("group %d not found", *f.groupID)
		}
	}
	if f.playlistID != nil && *f.playlistID > 0 {
		if _, err := s.DB.Playlist.Get(ctx, *f.playlistID); err != nil {
			return "", fmt.Errorf("playlist %d not found", *f.playlistID)
		}
	}
	if f.fallbackID != nil && *f.fallbackID > 0 {
		if _, err := s.DB.Playlist.Get(ctx, *f.fallbackID); err != nil {
			return "", fmt.Errorf("fallback playlist %d not found", *f.fallbackID)
		}
	}
	if err := ValidateScheduledCandidates(f.scheduled); err != nil {
		return "", err
	}
	for _, pid := range f.scheduled {
		if _, err := s.DB.Playlist.Get(ctx, pid); err != nil {
			return "", fmt.Errorf("scheduled playlist %d not found", pid)
		}
	}
	windows, err := ParseBrightnessWindows(f.brightRaw)
	if err != nil {
		return "", fmt.Errorf("brightness_schedules: %v", err)
	}
	if err := ValidateBrightnessWindows(windows); err != nil {
		return "", err
	}
	if f.overlayPos != "top" && f.overlayPos != "bottom" {
		return "", fmt.Errorf("overlay_position must be top or bottom")
	}
	if f.overlayHeight < 1 || f.overlayHeight > f.height {
		return "", fmt.Errorf("overlay_height must be between 1 and height")
	}
	if len([]rune(f.overlayText)) > 256 {
		return "", fmt.Errorf("overlay_text must be 256 characters or fewer")
	}
	if f.overlaySpeed < 0 {
		return "", fmt.Errorf("overlay_speed_px must be >= 0")
	}
	if f.overlayBg != "" && !hexColorRe.MatchString(f.overlayBg) {
		return "", fmt.Errorf("overlay_bg must be a hex color like #000000")
	}
	if f.overlayFg != "" && !hexColorRe.MatchString(f.overlayFg) {
		return "", fmt.Errorf("overlay_fg must be a hex color like #ffffff")
	}
	b, _ := json.Marshal(f.scheduled)
	return string(b), nil
}

func mcpIntPtrValue(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func (h *MCPHandler) toolCreateDevice(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name                   string          `json:"name"`
		Width                  *int            `json:"width"`
		Height                 *int            `json:"height"`
		PanelCols              *int            `json:"panel_cols"`
		PanelGap               *int            `json:"panel_gap"`
		Enabled                *bool           `json:"enabled"`
		RefreshInterval        *int            `json:"refresh_interval"`
		GroupID                *int            `json:"group_id"`
		ContentMode            string          `json:"content_mode"`
		PlaylistID             *int            `json:"playlist_id"`
		FallbackPlaylistID     *int            `json:"fallback_playlist_id"`
		ScheduledPlaylistIds   json.RawMessage `json:"scheduled_playlist_ids"`
		BrightnessEnabled      bool            `json:"brightness_enabled"`
		BrightnessSchedules    json.RawMessage `json:"brightness_schedules"`
		BrightnessSensorConfig json.RawMessage `json:"brightness_sensor_config"`
		OverlayEnabled         bool            `json:"overlay_enabled"`
		OverlayPosition        string          `json:"overlay_position"`
		OverlayHeight          *int            `json:"overlay_height"`
		OverlayText            string          `json:"overlay_text"`
		OverlaySpeedPx         int             `json:"overlay_speed_px"`
		OverlayBg              string          `json:"overlay_bg"`
		OverlayFg              string          `json:"overlay_fg"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	f := mcpDeviceFields{
		name: strings.TrimSpace(args.Name), width: 64, height: 64, panelCols: 1, panelGap: 0, enabled: true, refresh: 60,
		contentMode: "global", brightEnabled: args.BrightnessEnabled, overlayEnabled: args.OverlayEnabled,
		overlayPos: "bottom", overlayHeight: 8, overlayText: args.OverlayText, overlaySpeed: args.OverlaySpeedPx,
		overlayBg: "#000000", overlayFg: "#ffffff",
	}
	if args.Width != nil {
		f.width = *args.Width
	}
	if args.Height != nil {
		f.height = *args.Height
	}
	if args.PanelCols != nil {
		f.panelCols = *args.PanelCols
	}
	if args.PanelGap != nil {
		f.panelGap = *args.PanelGap
	}
	if args.Enabled != nil {
		f.enabled = *args.Enabled
	}
	if args.RefreshInterval != nil {
		f.refresh = *args.RefreshInterval
	}
	if args.GroupID != nil && *args.GroupID > 0 {
		f.groupID = args.GroupID
	}
	if args.ContentMode != "" {
		f.contentMode = strings.TrimSpace(args.ContentMode)
	}
	if args.PlaylistID != nil && *args.PlaylistID > 0 {
		f.playlistID = args.PlaylistID
	}
	if args.FallbackPlaylistID != nil && *args.FallbackPlaylistID > 0 {
		f.fallbackID = args.FallbackPlaylistID
	}
	sched, err := mcpParseIntArray(args.ScheduledPlaylistIds, nil)
	if err != nil {
		return nil, fmt.Errorf("scheduled_playlist_ids: %v", err)
	}
	f.scheduled = sched
	brightRaw, err := mcpRawJSONString(args.BrightnessSchedules, "[]")
	if err != nil {
		return nil, fmt.Errorf("brightness_schedules: %v", err)
	}
	f.brightRaw = brightRaw
	if args.OverlayPosition != "" {
		f.overlayPos = strings.TrimSpace(args.OverlayPosition)
	}
	if args.OverlayHeight != nil {
		f.overlayHeight = *args.OverlayHeight
	}
	if args.OverlayBg != "" {
		f.overlayBg = strings.TrimSpace(args.OverlayBg)
	}
	if args.OverlayFg != "" {
		f.overlayFg = strings.TrimSpace(args.OverlayFg)
	}
	s := h.server(ctx)
	schedJSON, err := mcpValidateDeviceFields(s, ctx, f)
	if err != nil {
		return nil, err
	}
	cre := h.db.DeviceSettings.Create().SetName(f.name).SetWidth(f.width).SetHeight(f.height).
		SetPanelCols(f.panelCols).SetPanelGap(f.panelGap).SetEnabled(f.enabled).SetRefreshInterval(f.refresh).
		SetContentMode(f.contentMode).SetScheduledPlaylistIds(schedJSON).SetBrightnessEnabled(f.brightEnabled).
		SetBrightnessSchedules(f.brightRaw).SetOverlayEnabled(f.overlayEnabled).SetOverlayPosition(f.overlayPos).
		SetOverlayHeight(f.overlayHeight).SetOverlayText(f.overlayText).SetOverlaySpeedPx(f.overlaySpeed).
		SetOverlayBg(f.overlayBg).SetOverlayFg(f.overlayFg)
	if f.groupID != nil {
		cre.SetGroupID(*f.groupID)
	}
	if f.playlistID != nil {
		cre.SetPlaylistID(*f.playlistID)
	}
	if f.fallbackID != nil {
		cre.SetFallbackPlaylistID(*f.fallbackID)
	}
	if len(args.BrightnessSensorConfig) > 0 && strings.TrimSpace(string(args.BrightnessSensorConfig)) != "null" && strings.TrimSpace(string(args.BrightnessSensorConfig)) != "{}" {
		var cfg SensorConfig
		if err := json.Unmarshal(args.BrightnessSensorConfig, &cfg); err != nil {
			return nil, fmt.Errorf("brightness_sensor_config: invalid JSON")
		}
		if err := ValidateSensorConfig(&cfg); err != nil {
			return nil, err
		}
		cre.SetBrightnessSensorConfig(string(args.BrightnessSensorConfig))
	}
	obj, err := cre.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create device")
	}
	return mcpDeviceView(obj), nil
}

func (h *MCPHandler) toolUpdateDevice(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID                   int             `json:"id"`
		Name                 *string         `json:"name"`
		Width                *int            `json:"width"`
		Height               *int            `json:"height"`
		PanelCols            *int            `json:"panel_cols"`
		PanelGap             *int            `json:"panel_gap"`
		Enabled              *bool           `json:"enabled"`
		RefreshInterval      *int            `json:"refresh_interval"`
		GroupID              *int            `json:"group_id"`
		ContentMode          *string         `json:"content_mode"`
		PlaylistID           *int            `json:"playlist_id"`
		FallbackPlaylistID   *int            `json:"fallback_playlist_id"`
		ScheduledPlaylistIds json.RawMessage `json:"scheduled_playlist_ids"`
		BrightnessEnabled    *bool           `json:"brightness_enabled"`
		BrightnessSchedules  json.RawMessage `json:"brightness_schedules"`
		OverlayEnabled       *bool           `json:"overlay_enabled"`
		OverlayPosition      *string         `json:"overlay_position"`
		OverlayHeight        *int            `json:"overlay_height"`
		OverlayText          *string         `json:"overlay_text"`
		OverlaySpeedPx       *int            `json:"overlay_speed_px"`
		OverlayBg            *string         `json:"overlay_bg"`
		OverlayFg            *string         `json:"overlay_fg"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.DeviceSettings.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("device %d not found", args.ID)
	}
	existingSched, _ := mcpParseIntArray(json.RawMessage(existing.ScheduledPlaylistIds), nil)
	sched, err := mcpParseIntArray(args.ScheduledPlaylistIds, existingSched)
	if err != nil {
		return nil, fmt.Errorf("scheduled_playlist_ids: %v", err)
	}
	brightRaw, err := mcpRawJSONString(args.BrightnessSchedules, existing.BrightnessSchedules)
	if err != nil {
		return nil, fmt.Errorf("brightness_schedules: %v", err)
	}
	f := mcpDeviceFields{
		name: mcpTrimString(args.Name, existing.Name), width: existing.Width, height: existing.Height,
		panelCols: existing.PanelCols, panelGap: existing.PanelGap, enabled: existing.Enabled,
		refresh: existing.RefreshInterval, groupID: existing.GroupID, contentMode: existing.ContentMode,
		playlistID: existing.PlaylistID, fallbackID: existing.FallbackPlaylistID, scheduled: sched,
		brightEnabled: existing.BrightnessEnabled, brightRaw: brightRaw,
		overlayEnabled: existing.OverlayEnabled, overlayPos: existing.OverlayPosition,
		overlayHeight: existing.OverlayHeight, overlayText: existing.OverlayText,
		overlaySpeed: existing.OverlaySpeedPx, overlayBg: existing.OverlayBg, overlayFg: existing.OverlayFg,
	}
	if args.Width != nil {
		f.width = *args.Width
	}
	if args.Height != nil {
		f.height = *args.Height
	}
	if args.PanelCols != nil {
		f.panelCols = *args.PanelCols
	}
	if args.PanelGap != nil {
		f.panelGap = *args.PanelGap
	}
	if args.Enabled != nil {
		f.enabled = *args.Enabled
	}
	if args.RefreshInterval != nil {
		f.refresh = *args.RefreshInterval
	}
	if args.GroupID != nil {
		if *args.GroupID == 0 {
			f.groupID = nil
		} else {
			f.groupID = args.GroupID
		}
	}
	if args.ContentMode != nil {
		f.contentMode = strings.TrimSpace(*args.ContentMode)
	}
	if args.PlaylistID != nil {
		if *args.PlaylistID == 0 {
			f.playlistID = nil
		} else {
			f.playlistID = args.PlaylistID
		}
	}
	if args.FallbackPlaylistID != nil {
		if *args.FallbackPlaylistID == 0 {
			f.fallbackID = nil
		} else {
			f.fallbackID = args.FallbackPlaylistID
		}
	}
	if args.BrightnessEnabled != nil {
		f.brightEnabled = *args.BrightnessEnabled
	}
	if args.OverlayEnabled != nil {
		f.overlayEnabled = *args.OverlayEnabled
	}
	if args.OverlayPosition != nil {
		f.overlayPos = strings.TrimSpace(*args.OverlayPosition)
	}
	if args.OverlayHeight != nil {
		f.overlayHeight = *args.OverlayHeight
	}
	if args.OverlayText != nil {
		f.overlayText = *args.OverlayText
	}
	if args.OverlaySpeedPx != nil {
		f.overlaySpeed = *args.OverlaySpeedPx
	}
	if args.OverlayBg != nil {
		f.overlayBg = strings.TrimSpace(*args.OverlayBg)
	}
	if args.OverlayFg != nil {
		f.overlayFg = strings.TrimSpace(*args.OverlayFg)
	}
	s := h.server(ctx)
	schedJSON, err := mcpValidateDeviceFields(s, ctx, f)
	if err != nil {
		return nil, err
	}
	upd := h.db.DeviceSettings.UpdateOneID(args.ID).SetName(f.name).SetWidth(f.width).SetHeight(f.height).
		SetPanelCols(f.panelCols).SetPanelGap(f.panelGap).SetEnabled(f.enabled).SetRefreshInterval(f.refresh).
		SetContentMode(f.contentMode).SetScheduledPlaylistIds(schedJSON).SetBrightnessEnabled(f.brightEnabled).
		SetBrightnessSchedules(f.brightRaw).SetOverlayEnabled(f.overlayEnabled).SetOverlayPosition(f.overlayPos).
		SetOverlayHeight(f.overlayHeight).SetOverlayText(f.overlayText).SetOverlaySpeedPx(f.overlaySpeed).
		SetOverlayBg(f.overlayBg).SetOverlayFg(f.overlayFg)
	if f.groupID != nil {
		upd.SetGroupID(*f.groupID)
	} else {
		upd.ClearGroupID()
	}
	if f.playlistID != nil {
		upd.SetPlaylistID(*f.playlistID)
	} else {
		upd.ClearPlaylistID()
	}
	if f.fallbackID != nil {
		upd.SetFallbackPlaylistID(*f.fallbackID)
	} else {
		upd.ClearFallbackPlaylistID()
	}
	if err := upd.Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update device")
	}
	obj, _ := h.db.DeviceSettings.Get(ctx, args.ID)
	return mcpDeviceView(obj), nil
}

func (h *MCPHandler) toolDeleteDevice(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if _, err := h.db.DeviceSettings.Get(ctx, args.ID); err != nil {
		return nil, fmt.Errorf("device %d not found", args.ID)
	}
	if err := h.db.DeviceSettings.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to delete device")
	}
	ClearDeviceMqtt(args.ID)
	clearHADiscoveryForDevice(args.ID)
	StopTransportDevice(args.ID)
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Device groups ---

func mcpDeviceGroupView(g *ent.DeviceGroup) map[string]any {
	return map[string]any{
		"id": g.ID, "name": g.Name, "description": g.Description, "created_at": mcpTime(g.CreatedAt),
		"content_mode": g.ContentMode, "playlist_id": g.PlaylistID, "fallback_playlist_id": g.FallbackPlaylistID,
		"scheduled_playlist_ids": mcpJSONField(g.ScheduledPlaylistIds),
		"brightness_enabled":     g.BrightnessEnabled, "brightness_schedules": mcpJSONField(g.BrightnessSchedules),
		"brightness_override": g.BrightnessOverride,
		"overlay_enabled":     g.OverlayEnabled, "overlay_position": g.OverlayPosition,
		"overlay_height": g.OverlayHeight, "overlay_text": g.OverlayText, "overlay_speed_px": g.OverlaySpeedPx,
		"overlay_bg": g.OverlayBg, "overlay_fg": g.OverlayFg,
	}
}

func (h *MCPHandler) toolGetDeviceGroup(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.DeviceGroup.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("device group %d not found", args.ID)
	}
	return mcpDeviceGroupView(row), nil
}

type mcpGroupFields struct {
	name           string
	description    string
	contentMode    string
	playlistID     *int
	fallbackID     *int
	scheduled      []int
	brightEnabled  bool
	brightRaw      string
	overlayEnabled bool
	overlayPos     string
	overlayHeight  int
	overlayText    string
	overlaySpeed   int
	overlayBg      string
	overlayFg      string
}

func mcpValidateGroupFields(s *Server, ctx context.Context, f mcpGroupFields, excludeID int) (string, error) {
	name := strings.TrimSpace(f.name)
	if name == "" || len(name) > 64 {
		return "", fmt.Errorf("name must be 1-64 chars")
	}
	if len(f.description) > 256 {
		return "", fmt.Errorf("description max 256")
	}
	rows, err := s.DB.DeviceGroup.Query().All(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to check group names")
	}
	for _, g := range rows {
		if g.ID != excludeID && strings.EqualFold(g.Name, name) {
			return "", fmt.Errorf("duplicate group name")
		}
	}
	switch f.contentMode {
	case "global", "playlist", "scheduled":
	default:
		return "", fmt.Errorf("content_mode must be one of global, playlist, scheduled")
	}
	if f.playlistID != nil && *f.playlistID > 0 {
		if _, err := s.DB.Playlist.Get(ctx, *f.playlistID); err != nil {
			return "", fmt.Errorf("playlist %d not found", *f.playlistID)
		}
	}
	if f.fallbackID != nil && *f.fallbackID > 0 {
		if _, err := s.DB.Playlist.Get(ctx, *f.fallbackID); err != nil {
			return "", fmt.Errorf("fallback playlist %d not found", *f.fallbackID)
		}
	}
	if err := ValidateScheduledCandidates(f.scheduled); err != nil {
		return "", err
	}
	for _, pid := range f.scheduled {
		if _, err := s.DB.Playlist.Get(ctx, pid); err != nil {
			return "", fmt.Errorf("scheduled playlist %d not found", pid)
		}
	}
	windows, err := ParseBrightnessWindows(f.brightRaw)
	if err != nil {
		return "", fmt.Errorf("brightness_schedules: %v", err)
	}
	if err := ValidateBrightnessWindows(windows); err != nil {
		return "", err
	}
	if f.overlayPos != "top" && f.overlayPos != "bottom" {
		return "", fmt.Errorf("overlay_position must be top or bottom")
	}
	if f.overlayHeight < 1 {
		return "", fmt.Errorf("overlay_height must be >= 1")
	}
	if len([]rune(f.overlayText)) > 256 {
		return "", fmt.Errorf("overlay_text must be 256 characters or fewer")
	}
	if f.overlaySpeed < 0 {
		return "", fmt.Errorf("overlay_speed_px must be >= 0")
	}
	if f.overlayBg != "" && !hexColorRe.MatchString(f.overlayBg) {
		return "", fmt.Errorf("overlay_bg must be a hex color")
	}
	if f.overlayFg != "" && !hexColorRe.MatchString(f.overlayFg) {
		return "", fmt.Errorf("overlay_fg must be a hex color")
	}
	b, _ := json.Marshal(f.scheduled)
	return string(b), nil
}

func (h *MCPHandler) toolCreateDeviceGroup(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name                 string          `json:"name"`
		Description          string          `json:"description"`
		ContentMode          string          `json:"content_mode"`
		PlaylistID           *int            `json:"playlist_id"`
		FallbackPlaylistID   *int            `json:"fallback_playlist_id"`
		ScheduledPlaylistIds json.RawMessage `json:"scheduled_playlist_ids"`
		BrightnessEnabled    bool            `json:"brightness_enabled"`
		BrightnessSchedules  json.RawMessage `json:"brightness_schedules"`
		OverlayEnabled       bool            `json:"overlay_enabled"`
		OverlayPosition      string          `json:"overlay_position"`
		OverlayHeight        *int            `json:"overlay_height"`
		OverlayText          string          `json:"overlay_text"`
		OverlaySpeedPx       int             `json:"overlay_speed_px"`
		OverlayBg            string          `json:"overlay_bg"`
		OverlayFg            string          `json:"overlay_fg"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	sched, err := mcpParseIntArray(args.ScheduledPlaylistIds, nil)
	if err != nil {
		return nil, fmt.Errorf("scheduled_playlist_ids: %v", err)
	}
	brightRaw, err := mcpRawJSONString(args.BrightnessSchedules, "[]")
	if err != nil {
		return nil, fmt.Errorf("brightness_schedules: %v", err)
	}
	f := mcpGroupFields{
		name: strings.TrimSpace(args.Name), description: args.Description, contentMode: "global",
		playlistID: args.PlaylistID, fallbackID: args.FallbackPlaylistID, scheduled: sched,
		brightEnabled: args.BrightnessEnabled, brightRaw: brightRaw, overlayEnabled: args.OverlayEnabled,
		overlayPos: "bottom", overlayHeight: 8, overlayText: args.OverlayText, overlaySpeed: args.OverlaySpeedPx,
		overlayBg: "#000000", overlayFg: "#ffffff",
	}
	if args.ContentMode != "" {
		f.contentMode = strings.TrimSpace(args.ContentMode)
	}
	if args.OverlayPosition != "" {
		f.overlayPos = strings.TrimSpace(args.OverlayPosition)
	}
	if args.OverlayHeight != nil {
		f.overlayHeight = *args.OverlayHeight
	}
	if args.OverlayBg != "" {
		f.overlayBg = strings.TrimSpace(args.OverlayBg)
	}
	if args.OverlayFg != "" {
		f.overlayFg = strings.TrimSpace(args.OverlayFg)
	}
	s := h.server(ctx)
	schedJSON, err := mcpValidateGroupFields(s, ctx, f, 0)
	if err != nil {
		return nil, err
	}
	cre := h.db.DeviceGroup.Create().SetName(f.name).SetDescription(f.description).SetCreatedAt(time.Now()).
		SetContentMode(f.contentMode).SetScheduledPlaylistIds(schedJSON).SetBrightnessEnabled(f.brightEnabled).
		SetBrightnessSchedules(f.brightRaw).SetOverlayEnabled(f.overlayEnabled).SetOverlayPosition(f.overlayPos).
		SetOverlayHeight(f.overlayHeight).SetOverlayText(f.overlayText).SetOverlaySpeedPx(f.overlaySpeed).
		SetOverlayBg(f.overlayBg).SetOverlayFg(f.overlayFg)
	if f.playlistID != nil && *f.playlistID > 0 {
		cre.SetPlaylistID(*f.playlistID)
	}
	if f.fallbackID != nil && *f.fallbackID > 0 {
		cre.SetFallbackPlaylistID(*f.fallbackID)
	}
	obj, err := cre.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create device group")
	}
	return mcpDeviceGroupView(obj), nil
}

func (h *MCPHandler) toolUpdateDeviceGroup(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID                   int             `json:"id"`
		Name                 *string         `json:"name"`
		Description          *string         `json:"description"`
		ContentMode          *string         `json:"content_mode"`
		PlaylistID           *int            `json:"playlist_id"`
		FallbackPlaylistID   *int            `json:"fallback_playlist_id"`
		ScheduledPlaylistIds json.RawMessage `json:"scheduled_playlist_ids"`
		BrightnessEnabled    *bool           `json:"brightness_enabled"`
		BrightnessSchedules  json.RawMessage `json:"brightness_schedules"`
		OverlayEnabled       *bool           `json:"overlay_enabled"`
		OverlayPosition      *string         `json:"overlay_position"`
		OverlayHeight        *int            `json:"overlay_height"`
		OverlayText          *string         `json:"overlay_text"`
		OverlaySpeedPx       *int            `json:"overlay_speed_px"`
		OverlayBg            *string         `json:"overlay_bg"`
		OverlayFg            *string         `json:"overlay_fg"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.DeviceGroup.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("device group %d not found", args.ID)
	}
	existingSched, _ := mcpParseIntArray(json.RawMessage(existing.ScheduledPlaylistIds), nil)
	sched, err := mcpParseIntArray(args.ScheduledPlaylistIds, existingSched)
	if err != nil {
		return nil, fmt.Errorf("scheduled_playlist_ids: %v", err)
	}
	brightRaw, err := mcpRawJSONString(args.BrightnessSchedules, existing.BrightnessSchedules)
	if err != nil {
		return nil, fmt.Errorf("brightness_schedules: %v", err)
	}
	f := mcpGroupFields{
		name: mcpTrimString(args.Name, existing.Name), description: existing.Description, contentMode: existing.ContentMode,
		playlistID: existing.PlaylistID, fallbackID: existing.FallbackPlaylistID, scheduled: sched,
		brightEnabled: existing.BrightnessEnabled, brightRaw: brightRaw, overlayEnabled: existing.OverlayEnabled,
		overlayPos: existing.OverlayPosition, overlayHeight: existing.OverlayHeight, overlayText: existing.OverlayText,
		overlaySpeed: existing.OverlaySpeedPx, overlayBg: existing.OverlayBg, overlayFg: existing.OverlayFg,
	}
	if args.Description != nil {
		f.description = *args.Description
	}
	if args.ContentMode != nil {
		f.contentMode = strings.TrimSpace(*args.ContentMode)
	}
	if args.PlaylistID != nil {
		if *args.PlaylistID == 0 {
			f.playlistID = nil
		} else {
			f.playlistID = args.PlaylistID
		}
	}
	if args.FallbackPlaylistID != nil {
		if *args.FallbackPlaylistID == 0 {
			f.fallbackID = nil
		} else {
			f.fallbackID = args.FallbackPlaylistID
		}
	}
	if args.BrightnessEnabled != nil {
		f.brightEnabled = *args.BrightnessEnabled
	}
	if args.OverlayEnabled != nil {
		f.overlayEnabled = *args.OverlayEnabled
	}
	if args.OverlayPosition != nil {
		f.overlayPos = strings.TrimSpace(*args.OverlayPosition)
	}
	if args.OverlayHeight != nil {
		f.overlayHeight = *args.OverlayHeight
	}
	if args.OverlayText != nil {
		f.overlayText = *args.OverlayText
	}
	if args.OverlaySpeedPx != nil {
		f.overlaySpeed = *args.OverlaySpeedPx
	}
	if args.OverlayBg != nil {
		f.overlayBg = strings.TrimSpace(*args.OverlayBg)
	}
	if args.OverlayFg != nil {
		f.overlayFg = strings.TrimSpace(*args.OverlayFg)
	}
	s := h.server(ctx)
	schedJSON, err := mcpValidateGroupFields(s, ctx, f, args.ID)
	if err != nil {
		return nil, err
	}
	upd := h.db.DeviceGroup.UpdateOneID(args.ID).SetName(f.name).SetDescription(f.description).
		SetContentMode(f.contentMode).SetScheduledPlaylistIds(schedJSON).SetBrightnessEnabled(f.brightEnabled).
		SetBrightnessSchedules(f.brightRaw).SetOverlayEnabled(f.overlayEnabled).SetOverlayPosition(f.overlayPos).
		SetOverlayHeight(f.overlayHeight).SetOverlayText(f.overlayText).SetOverlaySpeedPx(f.overlaySpeed).
		SetOverlayBg(f.overlayBg).SetOverlayFg(f.overlayFg)
	if f.playlistID != nil && *f.playlistID > 0 {
		upd.SetPlaylistID(*f.playlistID)
	} else {
		upd.ClearPlaylistID()
	}
	if f.fallbackID != nil && *f.fallbackID > 0 {
		upd.SetFallbackPlaylistID(*f.fallbackID)
	} else {
		upd.ClearFallbackPlaylistID()
	}
	if err := upd.Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update device group")
	}
	obj, _ := h.db.DeviceGroup.Get(ctx, args.ID)
	return mcpDeviceGroupView(obj), nil
}

func (h *MCPHandler) toolDeleteDeviceGroup(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.DeviceGroup.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("device group %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

func (h *MCPHandler) toolAddDeviceGroupMember(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		GroupID  int `json:"group_id"`
		DeviceID int `json:"device_id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.GroupID <= 0 || args.DeviceID <= 0 {
		return nil, fmt.Errorf("group_id and device_id must be positive integers")
	}
	if _, err := h.db.DeviceGroup.Get(ctx, args.GroupID); err != nil {
		return nil, fmt.Errorf("device group %d not found", args.GroupID)
	}
	dev, err := h.db.DeviceSettings.Get(ctx, args.DeviceID)
	if err != nil {
		return nil, fmt.Errorf("device %d not found", args.DeviceID)
	}
	cnt, _ := h.db.DeviceSettings.Query().Where(devicesettings.GroupIDEQ(args.GroupID)).Count(ctx)
	if cnt >= MaxDevicesPerGroup && (dev.GroupID == nil || *dev.GroupID != args.GroupID) {
		return nil, fmt.Errorf("group member cap exceeded")
	}
	if err := h.db.DeviceSettings.UpdateOneID(args.DeviceID).SetGroupID(args.GroupID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to add group member")
	}
	return map[string]any{"status": "added", "group_id": args.GroupID, "device_id": args.DeviceID}, nil
}

func (h *MCPHandler) toolRemoveDeviceGroupMember(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		GroupID  int `json:"group_id"`
		DeviceID int `json:"device_id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.GroupID <= 0 || args.DeviceID <= 0 {
		return nil, fmt.Errorf("group_id and device_id must be positive integers")
	}
	dev, err := h.db.DeviceSettings.Get(ctx, args.DeviceID)
	if err != nil {
		return nil, fmt.Errorf("device %d not found", args.DeviceID)
	}
	if dev.GroupID == nil || *dev.GroupID != args.GroupID {
		return nil, fmt.Errorf("device %d is not a member of group %d", args.DeviceID, args.GroupID)
	}
	if err := h.db.DeviceSettings.UpdateOneID(args.DeviceID).ClearGroupID().Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to remove group member")
	}
	return map[string]any{"status": "removed", "group_id": args.GroupID, "device_id": args.DeviceID}, nil
}

func (h *MCPHandler) toolControlDeviceGroupFeed(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		GroupID int    `json:"group_id"`
		Action  string `json:"action"`
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.GroupID <= 0 {
		return nil, fmt.Errorf("group_id must be a positive integer")
	}
	if _, err := h.db.DeviceGroup.Get(ctx, args.GroupID); err != nil {
		return nil, fmt.Errorf("device group %d not found", args.GroupID)
	}
	switch args.Action {
	case "pause", "resume", "next":
	case "priority":
		if strings.TrimSpace(args.Message) == "" {
			return nil, fmt.Errorf("message is required for priority action")
		}
	default:
		return nil, fmt.Errorf("action must be one of pause, resume, next, priority")
	}
	s := h.server(ctx)
	members, _ := h.db.DeviceSettings.Query().Where(devicesettings.GroupIDEQ(args.GroupID)).All(ctx)
	sent, offline := 0, 0
	for _, m := range members {
		fc, ok := getDeviceFeed(m.ID)
		if !ok {
			offline++
			continue
		}
		switch args.Action {
		case "pause":
			fc.Pause()
		case "resume":
			fc.Resume()
		case "next":
			fc.Next()
		case "priority":
			s.AddNotification(strings.TrimSpace(args.Title), strings.TrimSpace(args.Message))
		}
		sent++
	}
	return map[string]any{"status": "ok", "total": len(members), "sent": sent, "offline": offline}, nil
}
