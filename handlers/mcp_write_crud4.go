package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"ledit/datasource"
	"ledit/ent"
	"ledit/ent/composition"
	"ledit/ent/effectpreset"
	"ledit/ent/generalsettings"
	"ledit/ent/theme"
	"ledit/ent/themeassignment"
	"ledit/render/effects"
)

// --- Themes ---

func mcpThemeView(t *ent.Theme) map[string]any {
	return map[string]any{
		"id": t.ID, "name": t.Name, "bg_color": t.BgColor, "accent_color": t.AccentColor,
		"text_color": t.TextColor, "title": t.Title, "font_size": t.FontSize,
		"built_in": t.BuiltIn, "is_default": t.IsDefault, "font_name": t.FontName,
	}
}

func (h *MCPHandler) toolListThemes(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Theme.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query themes")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpThemeView(r))
	}
	return map[string]any{"themes": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetTheme(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Theme.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("theme %d not found", args.ID)
	}
	return mcpThemeView(row), nil
}

type mcpThemeFields struct {
	name     string
	bg       string
	accent   string
	text     string
	title    string
	fontSize float64
	fontName string
}

func mcpValidateTheme(f mcpThemeFields, excludeID int, db *ent.Client, ctx context.Context) error {
	if f.name == "" || len([]rune(f.name)) > 64 {
		return fmt.Errorf("name is required and must be 64 characters or fewer")
	}
	if !hexColorRe.MatchString(f.bg) || !hexColorRe.MatchString(f.accent) || !hexColorRe.MatchString(f.text) {
		return fmt.Errorf("colors must be hex like #rrggbb")
	}
	if f.fontSize < 8 || f.fontSize > 100 {
		return fmt.Errorf("font_size must be between 8 and 100")
	}
	if len([]rune(f.title)) > 64 {
		return fmt.Errorf("title must be 64 characters or fewer")
	}
	if f.fontName != "" && ThemeFontPath(f.fontName) == "" {
		return fmt.Errorf("invalid font_name selection")
	}
	rows, err := db.Theme.Query().Where(theme.NameEQ(f.name)).All(ctx)
	if err != nil {
		return fmt.Errorf("failed to check theme names")
	}
	for _, t := range rows {
		if t.ID != excludeID {
			return fmt.Errorf("a theme named %q already exists", f.name)
		}
	}
	return nil
}

func (h *MCPHandler) toolCreateTheme(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name        string   `json:"name"`
		BgColor     string   `json:"bg_color"`
		AccentColor string   `json:"accent_color"`
		TextColor   string   `json:"text_color"`
		Title       string   `json:"title"`
		FontSize    *float64 `json:"font_size"`
		FontName    string   `json:"font_name"`
		IsDefault   bool     `json:"is_default"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	f := mcpThemeFields{
		name: strings.TrimSpace(args.Name), bg: strings.TrimSpace(args.BgColor), accent: strings.TrimSpace(args.AccentColor),
		text: strings.TrimSpace(args.TextColor), title: strings.TrimSpace(args.Title), fontSize: 24, fontName: strings.TrimSpace(args.FontName),
	}
	if f.bg == "" {
		f.bg = "#282a36"
	}
	if f.accent == "" {
		f.accent = "#50fa7b"
	}
	if f.text == "" {
		f.text = "#8be9fd"
	}
	if f.title == "" {
		f.title = "CUSTOM"
	}
	if args.FontSize != nil {
		f.fontSize = *args.FontSize
	}
	if err := mcpValidateTheme(f, 0, h.db, ctx); err != nil {
		return nil, err
	}
	if args.IsDefault {
		if _, err := h.db.Theme.Update().Where(theme.IsDefaultEQ(true)).SetIsDefault(false).Save(ctx); err != nil {
			return nil, fmt.Errorf("failed to clear previous default theme")
		}
	}
	obj, err := h.db.Theme.Create().SetName(f.name).SetBgColor(f.bg).SetAccentColor(f.accent).SetTextColor(f.text).
		SetTitle(f.title).SetFontSize(f.fontSize).SetFontName(f.fontName).SetIsDefault(args.IsDefault).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create theme")
	}
	return mcpThemeView(obj), nil
}

func (h *MCPHandler) toolUpdateTheme(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID          int      `json:"id"`
		Name        *string  `json:"name"`
		BgColor     *string  `json:"bg_color"`
		AccentColor *string  `json:"accent_color"`
		TextColor   *string  `json:"text_color"`
		Title       *string  `json:"title"`
		FontSize    *float64 `json:"font_size"`
		FontName    *string  `json:"font_name"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Theme.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("theme %d not found", args.ID)
	}
	if existing.BuiltIn {
		return nil, fmt.Errorf("built-in themes cannot be edited")
	}
	f := mcpThemeFields{
		name: existing.Name, bg: existing.BgColor, accent: existing.AccentColor, text: existing.TextColor,
		title: existing.Title, fontSize: existing.FontSize, fontName: existing.FontName,
	}
	if args.Name != nil {
		f.name = strings.TrimSpace(*args.Name)
	}
	if args.BgColor != nil {
		f.bg = strings.TrimSpace(*args.BgColor)
	}
	if args.AccentColor != nil {
		f.accent = strings.TrimSpace(*args.AccentColor)
	}
	if args.TextColor != nil {
		f.text = strings.TrimSpace(*args.TextColor)
	}
	if args.Title != nil {
		f.title = strings.TrimSpace(*args.Title)
	}
	if args.FontSize != nil {
		f.fontSize = *args.FontSize
	}
	if args.FontName != nil {
		f.fontName = strings.TrimSpace(*args.FontName)
	}
	if err := mcpValidateTheme(f, args.ID, h.db, ctx); err != nil {
		return nil, err
	}
	if err := h.db.Theme.UpdateOneID(args.ID).SetName(f.name).SetBgColor(f.bg).SetAccentColor(f.accent).
		SetTextColor(f.text).SetTitle(f.title).SetFontSize(f.fontSize).SetFontName(f.fontName).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update theme")
	}
	obj, _ := h.db.Theme.Get(ctx, args.ID)
	return mcpThemeView(obj), nil
}

func (h *MCPHandler) toolDeleteTheme(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	t, err := h.db.Theme.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("theme %d not found", args.ID)
	}
	if t.BuiltIn {
		return nil, fmt.Errorf("built-in themes cannot be deleted")
	}
	if t.IsDefault {
		return nil, fmt.Errorf("set another theme as default before deleting this one")
	}
	if _, err := h.db.ThemeAssignment.Delete().Where(themeassignment.HasThemeWith(theme.ID(args.ID))).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to clear theme assignments")
	}
	if err := h.db.Theme.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to delete theme")
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

func (h *MCPHandler) toolSetDefaultTheme(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if _, err := h.db.Theme.Get(ctx, args.ID); err != nil {
		return nil, fmt.Errorf("theme %d not found", args.ID)
	}
	if _, err := h.db.Theme.Update().Where(theme.IsDefaultEQ(true)).SetIsDefault(false).Save(ctx); err != nil {
		return nil, fmt.Errorf("failed to clear old default theme")
	}
	if err := h.db.Theme.UpdateOneID(args.ID).SetIsDefault(true).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to set default theme")
	}
	return map[string]any{"status": "ok", "default_theme_id": args.ID}, nil
}

// --- Effect presets ---

func mcpEffectView(p *ent.EffectPreset) map[string]any {
	return map[string]any{
		"id": p.ID, "name": p.Name, "effect": p.Effect, "params": mcpJSONField(p.Params),
		"built_in": p.BuiltIn, "created_at": mcpTime(p.CreatedAt), "updated_at": mcpTime(p.UpdatedAt),
	}
}

func (h *MCPHandler) toolListEffects(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.EffectPreset.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query effect presets")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpEffectView(r))
	}
	return map[string]any{"effects": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetEffect(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.EffectPreset.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("effect preset %d not found", args.ID)
	}
	return mcpEffectView(row), nil
}

type mcpEffectParams struct {
	Speed     *float64 `json:"speed"`
	Intensity *float64 `json:"intensity"`
	Density   *float64 `json:"density"`
	Direction *string  `json:"direction"`
	Seed      *int64   `json:"seed"`
}

func mcpBuildEffectParams(effectName string, in *mcpEffectParams) (effects.Params, error) {
	desc, _, found := effects.Lookup(effectName)
	if !found {
		return effects.Params{}, fmt.Errorf("unknown effect %q", effectName)
	}
	params := desc.Defaults.StripPalette()
	if in != nil {
		if in.Speed != nil {
			params.Speed = *in.Speed
		}
		if in.Intensity != nil {
			params.Intensity = *in.Intensity
		}
		if in.Density != nil {
			params.Density = *in.Density
		}
		if in.Direction != nil {
			params.Direction = *in.Direction
		}
		if in.Seed != nil {
			params.Seed = *in.Seed
		}
	}
	params = params.StripPalette()
	if err := effects.Validate(effectName, params); err != nil {
		return effects.Params{}, fmt.Errorf("%s", effectValidationMessage(err))
	}
	return params, nil
}

func mcpEffectNameTaken(db *ent.Client, ctx context.Context, name string, exceptID int) (bool, error) {
	rows, err := db.EffectPreset.Query().Where(effectpreset.NameEQ(name)).All(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r.ID != exceptID {
			return true, nil
		}
	}
	return false, nil
}

func (h *MCPHandler) toolCreateEffect(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name   string           `json:"name"`
		Effect string           `json:"effect"`
		Params *json.RawMessage `json:"params"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(args.Name)
	if name == "" || len([]rune(name)) > 64 {
		return nil, fmt.Errorf("name is required and must be 64 characters or fewer")
	}
	var in *mcpEffectParams
	if args.Params != nil && strings.TrimSpace(string(*args.Params)) != "null" {
		var p mcpEffectParams
		dec := json.NewDecoder(strings.NewReader(string(*args.Params)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("params: %v", err)
		}
		in = &p
	}
	params, err := mcpBuildEffectParams(strings.TrimSpace(args.Effect), in)
	if err != nil {
		return nil, err
	}
	taken, err := mcpEffectNameTaken(h.db, ctx, name, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to check preset name")
	}
	if taken {
		return nil, fmt.Errorf("a preset with that name already exists")
	}
	rawParams, err := effects.MarshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize parameters")
	}
	obj, err := h.db.EffectPreset.Create().SetName(name).SetEffect(strings.TrimSpace(args.Effect)).SetParams(string(rawParams)).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create effect preset")
	}
	reloadEffectPresetCache(h.db)
	return mcpEffectView(obj), nil
}

func (h *MCPHandler) toolUpdateEffect(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID     int              `json:"id"`
		Name   *string          `json:"name"`
		Effect *string          `json:"effect"`
		Params *json.RawMessage `json:"params"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.EffectPreset.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("effect preset %d not found", args.ID)
	}
	if existing.BuiltIn {
		return nil, fmt.Errorf("built-in effect presets cannot be edited")
	}
	name := mcpTrimString(args.Name, existing.Name)
	if name == "" || len([]rune(name)) > 64 {
		return nil, fmt.Errorf("name is required and must be 64 characters or fewer")
	}
	effectName := mcpTrimString(args.Effect, existing.Effect)
	var in *mcpEffectParams
	if args.Params != nil && strings.TrimSpace(string(*args.Params)) != "null" {
		var p mcpEffectParams
		dec := json.NewDecoder(strings.NewReader(string(*args.Params)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("params: %v", err)
		}
		in = &p
	} else if args.Params == nil {
		// Keep existing parameters merged onto the same effect defaults.
		var p mcpEffectParams
		if existing.Params != "" && existing.Params != "{}" {
			if err := json.Unmarshal([]byte(existing.Params), &p); err != nil {
				return nil, fmt.Errorf("existing params invalid")
			}
		}
		in = &p
	}
	params, err := mcpBuildEffectParams(effectName, in)
	if err != nil {
		return nil, err
	}
	taken, err := mcpEffectNameTaken(h.db, ctx, name, args.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to check preset name")
	}
	if taken {
		return nil, fmt.Errorf("a preset with that name already exists")
	}
	rawParams, err := effects.MarshalParams(params)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize parameters")
	}
	if err := h.db.EffectPreset.UpdateOneID(args.ID).SetName(name).SetEffect(effectName).SetParams(string(rawParams)).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update effect preset")
	}
	reloadEffectPresetCache(h.db)
	obj, _ := h.db.EffectPreset.Get(ctx, args.ID)
	return mcpEffectView(obj), nil
}

func (h *MCPHandler) toolDeleteEffect(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	p, err := h.db.EffectPreset.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("effect preset %d not found", args.ID)
	}
	if p.BuiltIn {
		return nil, fmt.Errorf("built-in effect presets cannot be deleted")
	}
	if err := h.db.EffectPreset.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to delete effect preset")
	}
	reloadEffectPresetCache(h.db)
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Compositions and layouts ---

func mcpCompositionView(c *ent.Composition) map[string]any {
	return map[string]any{
		"id": c.ID, "name": c.Name, "enabled": c.Enabled, "mode": c.Mode, "rows": c.Rows, "cols": c.Cols,
		"gap": c.Gap, "padding": c.Padding, "background": c.Background, "regions": mcpJSONField(c.Regions),
		"ttl_seconds": c.TTLSeconds, "created_at": mcpTime(c.CreatedAt), "updated_at": mcpTime(c.UpdatedAt),
	}
}

func (h *MCPHandler) toolListCompositions(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.listCompositions(ctx, raw, "")
}

func (h *MCPHandler) toolListLayouts(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.listCompositions(ctx, raw, "absolute")
}

func (h *MCPHandler) listCompositions(ctx context.Context, raw json.RawMessage, mode string) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	q := h.db.Composition.Query()
	if mode != "" {
		q = q.Where(composition.ModeEQ(mode))
	}
	rows, err := q.Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query compositions")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpCompositionView(r))
	}
	key := "compositions"
	if mode == "absolute" {
		key = "layouts"
	}
	return map[string]any{key: out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetComposition(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.getComposition(ctx, raw, false)
}

func (h *MCPHandler) toolGetLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.getComposition(ctx, raw, true)
}

func (h *MCPHandler) getComposition(ctx context.Context, raw json.RawMessage, layout bool) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.Composition.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("composition %d not found", args.ID)
	}
	if layout && row.Mode != "absolute" {
		return nil, fmt.Errorf("layout %d not found", args.ID)
	}
	return mcpCompositionView(row), nil
}

type mcpCompositionFields struct {
	name       string
	enabled    bool
	mode       string
	rows       int
	cols       int
	gap        int
	padding    int
	background string
	regions    string
	ttl        int
	canvasW    int
	canvasH    int
}

func mcpValidateComposition(f mcpCompositionFields, layout bool) error {
	if strings.TrimSpace(f.name) == "" {
		return fmt.Errorf("name is required")
	}
	if f.rows < 1 || f.rows > 8 || f.cols < 1 || f.cols > 8 {
		return fmt.Errorf("rows and cols must be between 1 and 8")
	}
	if layout {
		f.mode = "absolute"
		if err := validateRegionConfig(f.regions, f.canvasW, f.canvasH, f.rows, f.cols, f.gap, f.padding); err != nil {
			return err
		}
	} else {
		if f.mode != "grid" && f.mode != "absolute" {
			return fmt.Errorf("mode must be grid or absolute")
		}
		if f.gap < 0 || f.gap > 64 || f.padding < 0 || f.padding > 64 {
			return fmt.Errorf("gap and padding must be between 0 and 64")
		}
		if !datasource.ValidRegions(f.regions, f.rows, f.cols) {
			return fmt.Errorf("regions are invalid or reference cells outside the grid")
		}
	}
	if f.background != "" && !hexColorRe.MatchString(f.background) {
		return fmt.Errorf("background must be a hex color like #282a36")
	}
	if f.ttl < 0 || f.ttl > 86400 {
		return fmt.Errorf("ttl_seconds must be between 0 and 86400")
	}
	return nil
}

func (h *MCPHandler) toolCreateComposition(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.createComposition(ctx, raw, false)
}

func (h *MCPHandler) toolCreateLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.createComposition(ctx, raw, true)
}

func (h *MCPHandler) createComposition(ctx context.Context, raw json.RawMessage, layout bool) (any, error) {
	var args struct {
		Name       string          `json:"name"`
		Enabled    *bool           `json:"enabled"`
		Mode       string          `json:"mode"`
		Rows       *int            `json:"rows"`
		Cols       *int            `json:"cols"`
		Gap        *int            `json:"gap"`
		Padding    *int            `json:"padding"`
		Background string          `json:"background"`
		Regions    json.RawMessage `json:"regions"`
		TTLSeconds *int            `json:"ttl_seconds"`
		CanvasW    *int            `json:"canvas_w"`
		CanvasH    *int            `json:"canvas_h"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	regions, err := mcpRawJSONString(args.Regions, "[]")
	if err != nil {
		return nil, fmt.Errorf("regions: %v", err)
	}
	f := mcpCompositionFields{
		name: strings.TrimSpace(args.Name), enabled: true, mode: "grid", rows: 2, cols: 2, gap: 2, padding: 0,
		background: "#282a36", regions: regions,
	}
	if args.Mode != "" {
		f.mode = strings.TrimSpace(args.Mode)
	}
	if args.Rows != nil {
		f.rows = *args.Rows
	}
	if args.Cols != nil {
		f.cols = *args.Cols
	}
	if args.Gap != nil {
		f.gap = *args.Gap
	}
	if args.Padding != nil {
		f.padding = *args.Padding
	}
	if args.Background != "" {
		f.background = strings.TrimSpace(args.Background)
	}
	if args.TTLSeconds != nil {
		f.ttl = *args.TTLSeconds
	}
	if args.CanvasW != nil {
		f.canvasW = *args.CanvasW
	}
	if args.CanvasH != nil {
		f.canvasH = *args.CanvasH
	}
	if args.Enabled != nil {
		f.enabled = *args.Enabled
	}
	if layout {
		f.mode = "absolute"
	}
	if err := mcpValidateComposition(f, layout); err != nil {
		return nil, err
	}
	obj, err := h.db.Composition.Create().SetName(f.name).SetMode(f.mode).SetRows(f.rows).SetCols(f.cols).
		SetGap(f.gap).SetPadding(f.padding).SetBackground(f.background).SetEnabled(f.enabled).
		SetRegions(f.regions).SetTTLSeconds(f.ttl).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create composition")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddCompositions(obj).Save(ctx)
	}
	return mcpCompositionView(obj), nil
}

func (h *MCPHandler) toolUpdateComposition(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.updateComposition(ctx, raw, false)
}

func (h *MCPHandler) toolUpdateLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.updateComposition(ctx, raw, true)
}

func (h *MCPHandler) updateComposition(ctx context.Context, raw json.RawMessage, layout bool) (any, error) {
	var args struct {
		ID         int             `json:"id"`
		Name       *string         `json:"name"`
		Enabled    *bool           `json:"enabled"`
		Mode       *string         `json:"mode"`
		Rows       *int            `json:"rows"`
		Cols       *int            `json:"cols"`
		Gap        *int            `json:"gap"`
		Padding    *int            `json:"padding"`
		Background *string         `json:"background"`
		Regions    json.RawMessage `json:"regions"`
		TTLSeconds *int            `json:"ttl_seconds"`
		CanvasW    *int            `json:"canvas_w"`
		CanvasH    *int            `json:"canvas_h"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Composition.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("composition %d not found", args.ID)
	}
	if layout && existing.Mode != "absolute" {
		return nil, fmt.Errorf("layout %d not found", args.ID)
	}
	regions, err := mcpRawJSONString(args.Regions, existing.Regions)
	if err != nil {
		return nil, fmt.Errorf("regions: %v", err)
	}
	f := mcpCompositionFields{
		name: mcpTrimString(args.Name, existing.Name), enabled: existing.Enabled, mode: existing.Mode,
		rows: existing.Rows, cols: existing.Cols, gap: existing.Gap, padding: existing.Padding,
		background: existing.Background, regions: regions, ttl: existing.TTLSeconds,
	}
	if args.Mode != nil {
		f.mode = strings.TrimSpace(*args.Mode)
	}
	if args.Rows != nil {
		f.rows = *args.Rows
	}
	if args.Cols != nil {
		f.cols = *args.Cols
	}
	if args.Gap != nil {
		f.gap = *args.Gap
	}
	if args.Padding != nil {
		f.padding = *args.Padding
	}
	if args.Background != nil {
		f.background = strings.TrimSpace(*args.Background)
	}
	if args.TTLSeconds != nil {
		f.ttl = *args.TTLSeconds
	}
	if args.CanvasW != nil {
		f.canvasW = *args.CanvasW
	}
	if args.CanvasH != nil {
		f.canvasH = *args.CanvasH
	}
	if args.Enabled != nil {
		f.enabled = *args.Enabled
	}
	if layout {
		f.mode = "absolute"
	}
	if err := mcpValidateComposition(f, layout); err != nil {
		return nil, err
	}
	if err := h.db.Composition.UpdateOneID(args.ID).SetName(f.name).SetMode(f.mode).SetRows(f.rows).SetCols(f.cols).
		SetGap(f.gap).SetPadding(f.padding).SetBackground(f.background).SetEnabled(f.enabled).
		SetRegions(f.regions).SetTTLSeconds(f.ttl).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update composition")
	}
	obj, _ := h.db.Composition.Get(ctx, args.ID)
	return mcpCompositionView(obj), nil
}

func (h *MCPHandler) toolDeleteComposition(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.deleteComposition(ctx, raw, false)
}

func (h *MCPHandler) toolDeleteLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.deleteComposition(ctx, raw, true)
}

func (h *MCPHandler) deleteComposition(ctx context.Context, raw json.RawMessage, layout bool) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.Composition.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("composition %d not found", args.ID)
	}
	if layout && existing.Mode != "absolute" {
		return nil, fmt.Errorf("layout %d not found", args.ID)
	}
	if err := h.db.Composition.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to delete composition")
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}

// --- Matrix layouts ---

func mcpMatrixLayoutView(m *ent.MatrixLayout) map[string]any {
	return map[string]any{
		"id": m.ID, "name": m.Name, "rows": m.Rows, "cols": m.Cols, "gap": m.Gap,
		"background": m.Background, "enabled": m.Enabled, "bindings": mcpJSONField(m.Bindings),
	}
}

func (h *MCPHandler) toolListMatrixLayouts(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.MatrixLayout.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to query matrix layouts")
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, mcpMatrixLayoutView(r))
	}
	return map[string]any{"matrix_layouts": out, "count": len(out), "total_matched": total}, nil
}

func (h *MCPHandler) toolGetMatrixLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	row, err := h.db.MatrixLayout.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("matrix layout %d not found", args.ID)
	}
	return mcpMatrixLayoutView(row), nil
}

func mcpValidateMatrixLayout(name string, rows, cols, gap int, background, bindings string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("name is required")
	}
	if rows < 1 || rows > 8 || cols < 1 || cols > 8 {
		return fmt.Errorf("rows and cols must be between 1 and 8")
	}
	if gap < 0 || gap > 64 {
		return fmt.Errorf("gap must be between 0 and 64")
	}
	if background != "" && !hexColorRe.MatchString(background) {
		return fmt.Errorf("background must be a hex color like #282a36")
	}
	if !datasource.ValidBindings(bindings, rows, cols) {
		return fmt.Errorf("bindings are invalid or reference cells outside the grid")
	}
	return nil
}

func (h *MCPHandler) toolCreateMatrixLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		Name       string          `json:"name"`
		Rows       *int            `json:"rows"`
		Cols       *int            `json:"cols"`
		Gap        *int            `json:"gap"`
		Background string          `json:"background"`
		Enabled    *bool           `json:"enabled"`
		Bindings   json.RawMessage `json:"bindings"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	bindings, err := mcpRawJSONString(args.Bindings, "[]")
	if err != nil {
		return nil, fmt.Errorf("bindings: %v", err)
	}
	rows, cols, gap := 2, 2, 2
	if args.Rows != nil {
		rows = *args.Rows
	}
	if args.Cols != nil {
		cols = *args.Cols
	}
	if args.Gap != nil {
		gap = *args.Gap
	}
	background := "#282a36"
	if args.Background != "" {
		background = strings.TrimSpace(args.Background)
	}
	name := strings.TrimSpace(args.Name)
	if err := mcpValidateMatrixLayout(name, rows, cols, gap, background, bindings); err != nil {
		return nil, err
	}
	enabled := true
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	obj, err := h.db.MatrixLayout.Create().SetName(name).SetRows(rows).SetCols(cols).SetGap(gap).
		SetBackground(background).SetEnabled(enabled).SetBindings(bindings).Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to create matrix layout")
	}
	if gs, gerr := h.db.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(ctx); gerr == nil {
		_, _ = h.db.GeneralSettings.UpdateOne(gs).AddMatrixLayouts(obj).Save(ctx)
	}
	return mcpMatrixLayoutView(obj), nil
}

func (h *MCPHandler) toolUpdateMatrixLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID         int             `json:"id"`
		Name       *string         `json:"name"`
		Rows       *int            `json:"rows"`
		Cols       *int            `json:"cols"`
		Gap        *int            `json:"gap"`
		Background *string         `json:"background"`
		Enabled    *bool           `json:"enabled"`
		Bindings   json.RawMessage `json:"bindings"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	existing, err := h.db.MatrixLayout.Get(ctx, args.ID)
	if err != nil {
		return nil, fmt.Errorf("matrix layout %d not found", args.ID)
	}
	bindings, err := mcpRawJSONString(args.Bindings, existing.Bindings)
	if err != nil {
		return nil, fmt.Errorf("bindings: %v", err)
	}
	name := mcpTrimString(args.Name, existing.Name)
	rows, cols, gap, background := existing.Rows, existing.Cols, existing.Gap, existing.Background
	if args.Rows != nil {
		rows = *args.Rows
	}
	if args.Cols != nil {
		cols = *args.Cols
	}
	if args.Gap != nil {
		gap = *args.Gap
	}
	if args.Background != nil {
		background = strings.TrimSpace(*args.Background)
	}
	if err := mcpValidateMatrixLayout(name, rows, cols, gap, background, bindings); err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if args.Enabled != nil {
		enabled = *args.Enabled
	}
	if err := h.db.MatrixLayout.UpdateOneID(args.ID).SetName(name).SetRows(rows).SetCols(cols).SetGap(gap).
		SetBackground(background).SetEnabled(enabled).SetBindings(bindings).Exec(ctx); err != nil {
		return nil, fmt.Errorf("failed to update matrix layout")
	}
	obj, _ := h.db.MatrixLayout.Get(ctx, args.ID)
	return mcpMatrixLayoutView(obj), nil
}

func (h *MCPHandler) toolDeleteMatrixLayout(ctx context.Context, raw json.RawMessage) (any, error) {
	var args struct {
		ID int `json:"id"`
	}
	if err := decodeMCPStrict(raw, &args); err != nil {
		return nil, err
	}
	if args.ID <= 0 {
		return nil, fmt.Errorf("id must be a positive integer")
	}
	if err := h.db.MatrixLayout.DeleteOneID(args.ID).Exec(ctx); err != nil {
		return nil, fmt.Errorf("matrix layout %d not found", args.ID)
	}
	return map[string]any{"status": "deleted", "id": args.ID}, nil
}
