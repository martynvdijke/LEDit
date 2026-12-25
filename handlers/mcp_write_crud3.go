package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ledit/datasource"
	"ledit/ent"
	"ledit/ent/countdown"
	"ledit/ent/generalsettings"
	"ledit/ent/nowplayingsource"
	"ledit/ent/qrcode"
)

// --- Text slides ---

func mcpTextSlideView(t *ent.TextSlide) map[string]any {
	return map[string]any{"id": t.ID, "content": t.Content, "color": t.Color, "bg_color": t.BgColor, "font_size": t.FontSize}
}

func (h *MCPHandler) toolListTextSlides(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.TextSlide.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query text slides")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpTextSlideView(r))
	}
	return map[string]any{"text_slides": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetTextSlide(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.TextSlide.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("text slide %d not found", args.ID)
	}
	return mcpTextSlideView(row), nil
}

func mcpValidateTextSlide(content, color, bg string, fontSize int) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("content is required")
	}
	if len([]rune(content)) > 4096 {
		return fmt.Errorf("content must be 4096 characters or fewer")
	}
	for name, c := range map[string]string{"color": color, "bg_color": bg} {
		if c != "" && !hexColorRe.MatchString(c) {
			return fmt.Errorf("%s must be a hex color like #ffffff", name)
		}
	}
	if fontSize < 1 || fontSize > 512 {
		return fmt.Errorf("font_size must be between 1 and 512")
	}
	return nil
}

func (h *MCPHandler) toolCreateTextSlide(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Content  string `json:"content"`
		Color    string `json:"color"`
		BgColor  string `json:"bg_color"`
		FontSize *int   `json:"font_size"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	color := args.Color
	if color == "" {
		color = "#FFFFFF"
	}
	bg := args.BgColor
	if bg == "" {
		bg = "#000000"
	}
	fontSize := 32
	if args.FontSize != nil {
		fontSize = *args.FontSize
	}
	if err := mcpValidateTextSlide(args.Content, color, bg, fontSize); err != nil {
		return nil, err
	}
	obj, err := h.db.TextSlide.Create().SetContent(args.Content).SetColor(color).SetBgColor(bg).SetFontSize(fontSize).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create text slide")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddTextSlides(obj).Save(ctx)
	}
	return mcpTextSlideView(obj), nil
}

func (h *MCPHandler) toolUpdateTextSlide(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID       int     `json:"id"`
		Content  *string `json:"content"`
		Color    *string `json:"color"`
		BgColor  *string `json:"bg_color"`
		FontSize *int    `json:"font_size"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.TextSlide.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("text slide %d not found", args.ID)
	}
	content := existing.Content
	if args.Content != nil {
		content = *args.Content
	}
	color, bg, fontSize := existing.Color, existing.BgColor, existing.FontSize
	if args.Color != nil {
		color = *args.Color
	}
	if args.BgColor != nil {
		bg = *args.BgColor
	}
	if args.FontSize != nil {
		fontSize = *args.FontSize
	}
	if err := mcpValidateTextSlide(content, color, bg, fontSize); err != nil {
		return nil, err
	}
	if err := h.db.TextSlide.UpdateOneID(args.ID).SetContent(content).SetColor(color).SetBgColor(bg).SetFontSize(fontSize).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update text slide")
	}
	obj, _ := h.db.TextSlide.Get(ctx, args.ID)
	return mcpTextSlideView(obj), nil
}

func (h *MCPHandler) toolDeleteTextSlide(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.TextSlide.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("text slide %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Countdowns ---

func mcpCountdownView(c *ent.Countdown) map[string]any {
	return map[string]any{
		"id": c.ID, "name": c.Name, "target_time": mcpTime(c.TargetTime), "label": c.Label,
		"enabled": c.Enabled, "granularity": string(c.Granularity), "direction": string(c.Direction),
		"completion": string(c.Completion), "completion_message": c.CompletionMessage, "timezone": c.Timezone,
	}
}

func (h *MCPHandler) toolListCountdowns(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Countdown.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query countdowns")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpCountdownView(r))
	}
	return map[string]any{"countdowns": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetCountdown(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Countdown.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("countdown %d not found", args.ID)
	}
	return mcpCountdownView(row), nil
}

func mcpParseCountdownTarget(value, tz string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(value)); err == nil {
		return t, nil
	}
	return parseCountdownTime(countdownTimeLayout, strings.TrimSpace(value), strings.TrimSpace(tz))
}

func mcpValidateCountdown(name, target, tz, label, granularity, direction, completion, message string) (time.Time, error) {
	d := &countdownFormData{name: strings.TrimSpace(name), label: label, granularity: granularity, direction: direction, completion: completion, message: message, timezone: strings.TrimSpace(tz)}
	v := NewValidator().Required("Name", d.name).MaxLen("Label", d.label, 64).
		OneOf("Granularity", d.granularity, countdownGranularities...).
		OneOf("Direction", d.direction, countdownDirections...).
		OneOf("Completion", d.completion, countdownCompletions...)
	if d.completion == string(countdown.CompletionMessageText) {
		v.MaxLen("Completion message", d.message, 32)
		if strings.TrimSpace(d.message) == "" {
			v.Errors = append(v.Errors, ValidationError{Field: "Completion message", Message: "is required when completion is message"})
		}
	}
	if d.timezone != "" {
		if _, err := time.LoadLocation(d.timezone); err != nil {
			return time.Time{}, fmt.Errorf("timezone must be a valid IANA location")
		}
	}
	targetTime, err := mcpParseCountdownTarget(target, d.timezone)
	if err != nil {
		return time.Time{}, fmt.Errorf("target_time must be RFC3339 or YYYY-MM-DDTHH:MM with a valid timezone")
	}
	if !v.Valid() {
		return time.Time{}, fmt.Errorf("%s", v.Error())
	}
	return targetTime, nil
}

func (h *MCPHandler) toolCreateCountdown(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name              string `json:"name"`
		TargetTime        string `json:"target_time"`
		Label             string `json:"label"`
		Enabled           *bool  `json:"enabled"`
		Granularity       string `json:"granularity"`
		Direction         string `json:"direction"`
		Completion        string `json:"completion"`
		CompletionMessage string `json:"completion_message"`
		Timezone          string `json:"timezone"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	gran := args.Granularity
	if gran == "" {
		gran = string(countdown.GranularitySeconds)
	}
	dir := args.Direction
	if dir == "" {
		dir = string(countdown.DirectionDown)
	}
	comp := args.Completion
	if comp == "" {
		comp = string(countdown.CompletionNow)
	}
	target, err := mcpValidateCountdown(args.Name, args.TargetTime, args.Timezone, args.Label, gran, dir, comp, args.CompletionMessage)
	if err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.Countdown.Create().SetName(strings.TrimSpace(args.Name)).SetTargetTime(target).
		SetLabel(args.Label).SetEnabled(enabled).SetGranularity(countdown.Granularity(gran)).
		SetDirection(countdown.Direction(dir)).SetCompletion(countdown.Completion(comp)).
		SetCompletionMessage(args.CompletionMessage).SetTimezone(strings.TrimSpace(args.Timezone)).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create countdown")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddCountdowns(obj).Save(ctx)
	}
	return mcpCountdownView(obj), nil
}

func (h *MCPHandler) toolUpdateCountdown(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID                int     `json:"id"`
		Name              *string `json:"name"`
		TargetTime        *string `json:"target_time"`
		Label             *string `json:"label"`
		Enabled           *bool   `json:"enabled"`
		Granularity       *string `json:"granularity"`
		Direction         *string `json:"direction"`
		Completion        *string `json:"completion"`
		CompletionMessage *string `json:"completion_message"`
		Timezone          *string `json:"timezone"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Countdown.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("countdown %d not found", args.ID)
	}
	name := mcpTrimString(args.Name, existing.Name)
	label := existing.Label
	if args.Label != nil {
		label = *args.Label
	}
	tz := existing.Timezone
	if args.Timezone != nil {
		tz = *args.Timezone
	}
	targetRaw := existing.TargetTime.Format(time.RFC3339)
	if args.TargetTime != nil {
		targetRaw = *args.TargetTime
	}
	gran, dir, comp := string(existing.Granularity), string(existing.Direction), string(existing.Completion)
	if args.Granularity != nil {
		gran = *args.Granularity
	}
	if args.Direction != nil {
		dir = *args.Direction
	}
	if args.Completion != nil {
		comp = *args.Completion
	}
	msg := existing.CompletionMessage
	if args.CompletionMessage != nil {
		msg = *args.CompletionMessage
	}
	target, err := mcpValidateCountdown(name, targetRaw, tz, label, gran, dir, comp, msg)
	if err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	if err := h.db.Countdown.UpdateOneID(args.ID).SetName(name).SetTargetTime(target).SetLabel(label).SetEnabled(enabled).
		SetGranularity(countdown.Granularity(gran)).SetDirection(countdown.Direction(dir)).
		SetCompletion(countdown.Completion(comp)).SetCompletionMessage(msg).SetTimezone(strings.TrimSpace(tz)).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update countdown")
	}
	obj, _ := h.db.Countdown.Get(ctx, args.ID)
	return mcpCountdownView(obj), nil
}

func (h *MCPHandler) toolDeleteCountdown(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.Countdown.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("countdown %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- AI digests ---

func mcpAIDigestView(a *ent.AIDigest) map[string]any {
	return map[string]any{"id": a.ID, "name": a.Name, "prompt": a.Prompt, "sources": mcpJSONField(a.Sources), "ttl_minutes": a.TTLMinutes, "enabled": a.Enabled}
}

func (h *MCPHandler) toolListAIDigests(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.AIDigest.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query AI digests")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpAIDigestView(r))
	}
	return map[string]any{"ai_digests": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetAIDigest(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.AIDigest.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("AI digest %d not found", args.ID)
	}
	return mcpAIDigestView(row), nil
}

func mcpParseStringArray(raw json.RawMessage, fallback string) (string, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return fallback, nil
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		return "", fmt.Errorf("must be a string array")
	}
	b, err := json.Marshal(names)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (h *MCPHandler) toolCreateAIDigest(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name       string          `json:"name"`
		Prompt     string          `json:"prompt"`
		Sources    json.RawMessage `json:"sources"`
		TTLMinutes *int            `json:"ttl_minutes"`
		Enabled    *bool           `json:"enabled"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	sources, err := mcpParseStringArray(args.Sources, "[]")
	if err != nil {
		return nil, fmt.Errorf("sources: %v", err)
	}
	ttl := 30
	if args.TTLMinutes != nil {
		if *args.TTLMinutes < 1 {
			return nil, fmt.Errorf("ttl_minutes must be >= 1")
		}
		ttl = *args.TTLMinutes
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.AIDigest.Create().SetName(name).SetPrompt(args.Prompt).SetSources(sources).SetTTLMinutes(ttl).SetEnabled(enabled).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create AI digest")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddAiDigests(obj).Save(ctx)
	}
	return mcpAIDigestView(obj), nil
}

func (h *MCPHandler) toolUpdateAIDigest(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID         int             `json:"id"`
		Name       *string         `json:"name"`
		Prompt     *string         `json:"prompt"`
		Sources    json.RawMessage `json:"sources"`
		TTLMinutes *int            `json:"ttl_minutes"`
		Enabled    *bool           `json:"enabled"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.AIDigest.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("AI digest %d not found", args.ID)
	}
	name := mcpTrimString(args.Name, existing.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	prompt := existing.Prompt
	if args.Prompt != nil {
		prompt = *args.Prompt
	}
	sources, err := mcpParseStringArray(args.Sources, existing.Sources)
	if err != nil {
		return nil, fmt.Errorf("sources: %v", err)
	}
	ttl := existing.TTLMinutes
	if args.TTLMinutes != nil {
		if *args.TTLMinutes < 1 {
			return nil, fmt.Errorf("ttl_minutes must be >= 1")
		}
		ttl = *args.TTLMinutes
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	if err := h.db.AIDigest.UpdateOneID(args.ID).SetName(name).SetPrompt(prompt).SetSources(sources).SetTTLMinutes(ttl).SetEnabled(enabled).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update AI digest")
	}
	datasource.InvalidateDigest(args.ID)
	obj, _ := h.db.AIDigest.Get(ctx, args.ID)
	return mcpAIDigestView(obj), nil
}

func (h *MCPHandler) toolDeleteAIDigest(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.AIDigest.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("AI digest %d not found", args.ID)
	}
	datasource.InvalidateDigest(args.ID)
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- QR codes ---

func mcpQrcodeView(q *ent.Qrcode) map[string]any {
	return map[string]any{
		"id": q.ID, "content": q.Content, "mode": string(q.Mode), "wifi_ssid": q.WifiSsid,
		"has_wifi_password": q.WifiPassword != "", "wifi_auth": string(q.WifiAuth), "caption": q.Caption,
		"error_correction": string(q.ErrorCorrection), "quiet_zone": q.QuietZone,
	}
}

func (h *MCPHandler) toolListQrcodes(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Qrcode.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query qrcodes")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpQrcodeView(r))
	}
	return map[string]any{"qrcodes": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetQrcode(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Qrcode.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("qrcode %d not found", args.ID)
	}
	return mcpQrcodeView(row), nil
}

type mcpQrcodeFields struct {
	content string
	mode    string
	ssid    string
	pass    string
	auth    string
	caption string
	ecc     string
	qz      int
}

func mcpValidateQrcodeFields(f mcpQrcodeFields) (*datasource.QRSource, error) {
	if f.mode == "" {
		f.mode = "text"
	}
	if f.auth == "" {
		f.auth = "WPA"
	}
	if f.ecc == "" {
		f.ecc = "M"
	}
	qs := &datasource.QRSource{
		Content: f.content, Mode: f.mode, WifiSSID: f.ssid, WifiPassword: f.pass,
		WifiAuth: f.auth, Caption: f.caption, ErrorCorrection: f.ecc, QuietZone: f.qz,
	}
	if err := qs.Validate(); err != nil {
		return nil, err
	}
	return qs, nil
}

func (h *MCPHandler) toolCreateQrcode(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Content         string `json:"content"`
		Mode            string `json:"mode"`
		WifiSSID        string `json:"wifi_ssid"`
		WifiPassword    string `json:"wifi_password"`
		WifiAuth        string `json:"wifi_auth"`
		Caption         string `json:"caption"`
		ErrorCorrection string `json:"error_correction"`
		QuietZone       *int   `json:"quiet_zone"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	qz := 4
	if args.QuietZone != nil {
		qz = *args.QuietZone
	}
	qs, err := mcpValidateQrcodeFields(mcpQrcodeFields{
		content: args.Content, mode: args.Mode, ssid: args.WifiSSID, pass: args.WifiPassword,
		auth: args.WifiAuth, caption: args.Caption, ecc: args.ErrorCorrection, qz: qz,
	})
	if err != nil {
		return nil, err
	}
	obj, err := h.db.Qrcode.Create().SetContent(qs.Content).SetMode(qrcode.Mode(qs.Mode)).
		SetWifiSsid(qs.WifiSSID).SetWifiPassword(qs.WifiPassword).SetWifiAuth(qrcode.WifiAuth(qs.WifiAuth)).
		SetCaption(qs.Caption).SetErrorCorrection(qrcode.ErrorCorrection(qs.ErrorCorrection)).SetQuietZone(qs.QuietZone).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create qrcode")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddQrcodes(obj).Save(ctx)
	}
	return mcpQrcodeView(obj), nil
}

func (h *MCPHandler) toolUpdateQrcode(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID              int     `json:"id"`
		Content         *string `json:"content"`
		Mode            *string `json:"mode"`
		WifiSSID        *string `json:"wifi_ssid"`
		WifiPassword    *string `json:"wifi_password"`
		WifiAuth        *string `json:"wifi_auth"`
		Caption         *string `json:"caption"`
		ErrorCorrection *string `json:"error_correction"`
		QuietZone       *int    `json:"quiet_zone"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Qrcode.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("qrcode %d not found", args.ID)
	}
	f := mcpQrcodeFields{
		content: existing.Content, mode: string(existing.Mode), ssid: existing.WifiSsid,
		pass: existing.WifiPassword, auth: string(existing.WifiAuth), caption: existing.Caption,
		ecc: string(existing.ErrorCorrection), qz: existing.QuietZone,
	}
	if args.Content != nil {
		f.content = *args.Content
	}
	if args.Mode != nil {
		f.mode = *args.Mode
	}
	if args.WifiSSID != nil {
		f.ssid = *args.WifiSSID
	}
	if args.WifiPassword != nil {
		f.pass = *args.WifiPassword
	}
	if args.WifiAuth != nil {
		f.auth = *args.WifiAuth
	}
	if args.Caption != nil {
		f.caption = *args.Caption
	}
	if args.ErrorCorrection != nil {
		f.ecc = *args.ErrorCorrection
	}
	if args.QuietZone != nil {
		f.qz = *args.QuietZone
	}
	qs, err := mcpValidateQrcodeFields(f)
	if err != nil {
		return nil, err
	}
	if err := h.db.Qrcode.UpdateOneID(args.ID).SetContent(qs.Content).SetMode(qrcode.Mode(qs.Mode)).
		SetWifiSsid(qs.WifiSSID).SetWifiPassword(qs.WifiPassword).SetWifiAuth(qrcode.WifiAuth(qs.WifiAuth)).
		SetCaption(qs.Caption).SetErrorCorrection(qrcode.ErrorCorrection(qs.ErrorCorrection)).SetQuietZone(qs.QuietZone).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update qrcode")
	}
	obj, _ := h.db.Qrcode.Get(ctx, args.ID)
	return mcpQrcodeView(obj), nil
}

func (h *MCPHandler) toolDeleteQrcode(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.Qrcode.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("qrcode %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Now playing sources ---

func mcpNowPlayingView(n *ent.NowPlayingSource) map[string]any {
	return map[string]any{
		"id": n.ID, "name": n.Name, "provider": string(n.Provider), "url": mcpSanitizeURL(n.URL),
		"has_token": n.Token != "", "username": n.Username, "show_album_art": n.ShowAlbumArt,
	}
}

func (h *MCPHandler) toolListNowPlayingSources(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.NowPlayingSource.Query().Order(ent.Asc(nowplayingsource.FieldID)).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query now playing sources")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpNowPlayingView(r))
	}
	return map[string]any{"now_playing_sources": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetNowPlayingSource(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.NowPlayingSource.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("now playing source %d not found", args.ID)
	}
	return mcpNowPlayingView(row), nil
}

func mcpValidateNowPlaying(in nowPlayingInput) error {
	if err := in.validate(); err != nil {
		return err
	}
	if len([]rune(in.Name)) > 64 {
		return fmt.Errorf("name must be 1-64 characters")
	}
	return nil
}

func (h *MCPHandler) toolCreateNowPlayingSource(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name         string `json:"name"`
		Provider     string `json:"provider"`
		URL          string `json:"url"`
		Token        string `json:"token"`
		Username     string `json:"username"`
		ShowAlbumArt *bool  `json:"show_album_art"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	show := true
	if args.ShowAlbumArt != nil {
		show = *args.ShowAlbumArt
	}
	in := nowPlayingInput{Name: strings.TrimSpace(args.Name), Provider: args.Provider, URL: args.URL, Token: args.Token, Username: args.Username, ShowAlbumArt: show}
	if in.Provider == "" {
		in.Provider = "jellyfin"
	}
	if err := mcpValidateNowPlaying(in); err != nil {
		return nil, err
	}
	obj, err := h.db.NowPlayingSource.Create().SetName(in.Name).SetProvider(nowplayingsource.Provider(in.Provider)).
		SetURL(in.URL).SetToken(in.Token).SetUsername(in.Username).SetShowAlbumArt(in.ShowAlbumArt).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create now playing source")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddNowPlayingSources(obj).Save(ctx)
	}
	return mcpNowPlayingView(obj), nil
}

func (h *MCPHandler) toolUpdateNowPlayingSource(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID           int     `json:"id"`
		Name         *string `json:"name"`
		Provider     *string `json:"provider"`
		URL          *string `json:"url"`
		Token        *string `json:"token"`
		Username     *string `json:"username"`
		ShowAlbumArt *bool   `json:"show_album_art"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.NowPlayingSource.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("now playing source %d not found", args.ID)
	}
	in := nowPlayingInput{
		Name: existing.Name, Provider: string(existing.Provider), URL: existing.URL,
		Token: existing.Token, Username: existing.Username, ShowAlbumArt: existing.ShowAlbumArt,
	}
	if args.Name != nil {
		in.Name = strings.TrimSpace(*args.Name)
	}
	if args.Provider != nil {
		in.Provider = *args.Provider
	}
	if args.URL != nil {
		in.URL = *args.URL
	}
	if args.Token != nil && *args.Token != "" {
		in.Token = *args.Token
	}
	if args.Username != nil {
		in.Username = *args.Username
	}
	if args.ShowAlbumArt != nil {
		in.ShowAlbumArt = *args.ShowAlbumArt
	}
	if err := mcpValidateNowPlaying(in); err != nil {
		return nil, err
	}
	if err := h.db.NowPlayingSource.UpdateOneID(args.ID).SetName(in.Name).SetProvider(nowplayingsource.Provider(in.Provider)).
		SetURL(in.URL).SetToken(in.Token).SetUsername(in.Username).SetShowAlbumArt(in.ShowAlbumArt).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update now playing source")
	}
	obj, _ := h.db.NowPlayingSource.Get(ctx, args.ID)
	return mcpNowPlayingView(obj), nil
}

func (h *MCPHandler) toolDeleteNowPlayingSource(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.NowPlayingSource.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("now playing source %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Greetings ---

func mcpGreetingView(g *ent.GreetingRule) map[string]any {
	return map[string]any{
		"id": g.ID, "name": g.Name, "entity_path": g.EntityPath, "match_value": g.MatchValue,
		"match_operator": g.MatchOperator, "message_template": g.MessageTemplate, "ttl_seconds": g.TTLSeconds,
		"cooldown_minutes": g.CooldownMinutes, "quiet_hours_start": g.QuietHoursStart, "quiet_hours_end": g.QuietHoursEnd,
		"enabled": g.Enabled, "last_triggered_at": mcpTimePtr(g.LastTriggeredAt),
	}
}

func (h *MCPHandler) toolListGreetings(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.GreetingRule.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query greeting rules")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpGreetingView(r))
	}
	return map[string]any{"greetings": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetGreeting(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.GreetingRule.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("greeting rule %d not found", args.ID)
	}
	return mcpGreetingView(row), nil
}

func (h *MCPHandler) toolCreateGreeting(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name            string  `json:"name"`
		EntityPath      string  `json:"entity_path"`
		MatchValue      string  `json:"match_value"`
		MatchOperator   string  `json:"match_operator"`
		MessageTemplate string  `json:"message_template"`
		TTLSeconds      *int    `json:"ttl_seconds"`
		CooldownMinutes *int    `json:"cooldown_minutes"`
		QuietHoursStart *string `json:"quiet_hours_start"`
		QuietHoursEnd   *string `json:"quiet_hours_end"`
		Enabled         *bool   `json:"enabled"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	mv := args.MatchValue
	if mv == "" {
		mv = "home"
	}
	mo := args.MatchOperator
	if mo == "" {
		mo = "eq"
	}
	ttl := 30
	if args.TTLSeconds != nil {
		ttl = *args.TTLSeconds
	}
	cooldown := 30
	if args.CooldownMinutes != nil {
		cooldown = *args.CooldownMinutes
	}
	if msg := validateGreetingInput(args.Name, args.EntityPath, mv, args.MessageTemplate, ttl, cooldown, args.QuietHoursStart, args.QuietHoursEnd); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	cre := h.db.GreetingRule.Create().SetName(args.Name).SetEntityPath(args.EntityPath).SetMatchValue(mv).
		SetMatchOperator(mo).SetMessageTemplate(args.MessageTemplate).SetTTLSeconds(ttl).
		SetCooldownMinutes(cooldown).SetEnabled(enabled)
	if args.QuietHoursStart != nil && *args.QuietHoursStart != "" {
		cre.SetQuietHoursStart(*args.QuietHoursStart)
	}
	if args.QuietHoursEnd != nil && *args.QuietHoursEnd != "" {
		cre.SetQuietHoursEnd(*args.QuietHoursEnd)
	}
	obj, err := cre.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create greeting rule")
	}
	return mcpGreetingView(obj), nil
}

func (h *MCPHandler) toolUpdateGreeting(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID              int     `json:"id"`
		Name            *string `json:"name"`
		EntityPath      *string `json:"entity_path"`
		MatchValue      *string `json:"match_value"`
		MatchOperator   *string `json:"match_operator"`
		MessageTemplate *string `json:"message_template"`
		TTLSeconds      *int    `json:"ttl_seconds"`
		CooldownMinutes *int    `json:"cooldown_minutes"`
		QuietHoursStart *string `json:"quiet_hours_start"`
		QuietHoursEnd   *string `json:"quiet_hours_end"`
		Enabled         *bool   `json:"enabled"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.GreetingRule.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("greeting rule %d not found", args.ID)
	}
	name := mcpTrimString(args.Name, existing.Name)
	entityPath := mcpTrimString(args.EntityPath, existing.EntityPath)
	mv := mcpTrimString(args.MatchValue, existing.MatchValue)
	mo := mcpTrimString(args.MatchOperator, existing.MatchOperator)
	msgTemplate := mcpTrimString(args.MessageTemplate, existing.MessageTemplate)
	ttl, cooldown := existing.TTLSeconds, existing.CooldownMinutes
	if args.TTLSeconds != nil {
		ttl = *args.TTLSeconds
	}
	if args.CooldownMinutes != nil {
		cooldown = *args.CooldownMinutes
	}
	qs, qe := existing.QuietHoursStart, existing.QuietHoursEnd
	if args.QuietHoursStart != nil {
		qs = args.QuietHoursStart
	}
	if args.QuietHoursEnd != nil {
		qe = args.QuietHoursEnd
	}
	if msg := validateGreetingInput(name, entityPath, mv, msgTemplate, ttl, cooldown, qs, qe); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	upd := h.db.GreetingRule.UpdateOneID(args.ID).SetName(name).SetEntityPath(entityPath).SetMatchValue(mv).
		SetMatchOperator(mo).SetMessageTemplate(msgTemplate).SetTTLSeconds(ttl).SetCooldownMinutes(cooldown).SetEnabled(enabled)
	if qs != nil && *qs != "" {
		upd.SetQuietHoursStart(*qs)
	} else {
		upd.ClearQuietHoursStart()
	}
	if qe != nil && *qe != "" {
		upd.SetQuietHoursEnd(*qe)
	} else {
		upd.ClearQuietHoursEnd()
	}
	obj, err := upd.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to update greeting rule")
	}
	return mcpGreetingView(obj), nil
}

func (h *MCPHandler) toolDeleteGreeting(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.GreetingRule.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("greeting rule %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Input bindings ---

func mcpInputBindingView(b *ent.InputBinding) map[string]any {
	return map[string]any{
		"id": b.ID, "device_id": b.DeviceID, "source": b.Source, "event": b.Event, "match": b.Match,
		"action": mcpJSONField(b.Action), "enabled": b.Enabled, "order": b.Order,
	}
}

func (h *MCPHandler) toolListInputBindings(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.InputBinding.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query input bindings")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpInputBindingView(r))
	}
	return map[string]any{"input_bindings": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetInputBinding(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.InputBinding.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("input binding %d not found", args.ID)
	}
	return mcpInputBindingView(row), nil
}

func mcpActionString(raw json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", fmt.Errorf("action is required")
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return "", fmt.Errorf("action must be an object")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (h *MCPHandler) validateInputBinding(ctx context.Context, deviceID *int, source, event, match, action string) error {
	if deviceID != nil {
		if *deviceID <= 0 {
			return fmt.Errorf("device_id must be a positive integer")
		}
		if _, err := h.db.DeviceSettings.Get(ctx, *deviceID); err != nil {
			return fmt.Errorf("device %d not found", *deviceID)
		}
	}
	s := h.server(ctx)
	in := inputBindingInput{DeviceID: deviceID, Source: source, Event: event, Match: match, Action: action}
	if msg := s.validateInputBindingPayload(in); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func (h *MCPHandler) toolCreateInputBinding(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		DeviceID *int            `json:"device_id"`
		Source   string          `json:"source"`
		Event    string          `json:"event"`
		Match    string          `json:"match"`
		Action   json.RawMessage `json:"action"`
		Enabled  *bool           `json:"enabled"`
		Order    *int            `json:"order"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	action, err := mcpActionString(args.Action)
	if err != nil {
		return nil, err
	}
	if err := h.validateInputBinding(ctx, args.DeviceID, args.Source, args.Event, args.Match, action); err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	order := 0
	if args.Order != nil {
		order = *args.Order
	}
	obj, err := h.db.InputBinding.Create().SetNillableDeviceID(args.DeviceID).
		SetSource(strings.TrimSpace(args.Source)).SetEvent(strings.TrimSpace(args.Event)).
		SetMatch(strings.TrimSpace(args.Match)).SetAction(action).SetEnabled(enabled).SetOrder(order).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create input binding")
	}
	return mcpInputBindingView(obj), nil
}

func (h *MCPHandler) toolUpdateInputBinding(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID       int             `json:"id"`
		DeviceID *int            `json:"device_id"`
		Source   *string         `json:"source"`
		Event    *string         `json:"event"`
		Match    *string         `json:"match"`
		Action   json.RawMessage `json:"action"`
		Enabled  *bool           `json:"enabled"`
		Order    *int            `json:"order"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.InputBinding.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("input binding %d not found", args.ID)
	}
	action := existing.Action
	if len(args.Action) > 0 && strings.TrimSpace(string(args.Action)) != "null" {
		action, err = mcpActionString(args.Action)
		if err != nil {
			return nil, err
		}
	}
	deviceID := existing.DeviceID
	if args.DeviceID != nil {
		if *args.DeviceID == 0 {
			deviceID = nil
		} else {
			deviceID = args.DeviceID
		}
	}
	source, event, match := existing.Source, existing.Event, existing.Match
	if args.Source != nil {
		source = strings.TrimSpace(*args.Source)
	}
	if args.Event != nil {
		event = strings.TrimSpace(*args.Event)
	}
	if args.Match != nil {
		match = strings.TrimSpace(*args.Match)
	}
	if err := h.validateInputBinding(ctx, deviceID, source, event, match, action); err != nil {
		return nil, err
	}
	upd := h.db.InputBinding.UpdateOneID(args.ID).SetNillableDeviceID(deviceID).
		SetSource(source).SetEvent(event).SetMatch(match).SetAction(action)
	if args.Enabled != nil {
		upd.SetEnabled(*args.Enabled)
	}
	if args.Order != nil {
		upd.SetOrder(*args.Order)
	}
	obj, err := upd.Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to update input binding")
	}
	return mcpInputBindingView(obj), nil
}

func (h *MCPHandler) toolDeleteInputBinding(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.InputBinding.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("input binding %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}
