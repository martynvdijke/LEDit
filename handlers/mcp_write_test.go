package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ledit/ent"
	"ledit/ent/apitoken"
	"ledit/ent/greetingrule"
)

func mcpToolCallRawAs(t *testing.T, handler *MCPHandler, token, name string, args any) (map[string]any, mcpToolCallResult) {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	w := mcpDoRaw(handler, http.MethodPost, string(b), "Bearer "+token)
	if w.Code != http.StatusOK {
		t.Fatalf("tool %s: expected HTTP 200, got %d: %s", name, w.Code, w.Body.String())
	}
	env := decodeMCPEnvelope(t, w)
	if env.Error != nil {
		t.Fatalf("tool %s: unexpected RPC error %+v", name, env.Error)
	}
	var result mcpToolCallResult
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("tool %s: invalid result: %v", name, err)
	}
	return result.StructuredContent, result
}

func callMCPToolAs(t *testing.T, fx *mcpTestFixture, token, name string, args any) (map[string]any, mcpToolCallResult) {
	t.Helper()
	return mcpToolCallRawAs(t, fx.handler, token, name, args)
}

func newMCPWriteFixture(t *testing.T) (*mcpTestFixture, context.Context) {
	t.Helper()
	t.Setenv("MCP_WRITES", "enabled")
	fx := newMCPTestFixture(t)
	ctx := context.Background()
	if _, err := fx.srv.DB.GeneralSettings.Create().SetTimeout(1).SetRandom(false).Save(ctx); err != nil {
		t.Fatalf("create general settings: %v", err)
	}
	return fx, ctx
}

func createTestAPIToken(t *testing.T, db *ent.Client, role string) string {
	t.Helper()
	secret, prefix := generateAPIToken()
	if _, err := db.ApiToken.Create().SetName("test-" + role).SetTokenHash(hashAPIToken(secret)).
		SetTokenPrefix(prefix).SetOwnerID(1).SetCreatedAt(time.Now()).
		SetRole(apitoken.Role(role)).Save(context.Background()); err != nil {
		t.Fatalf("create api token: %v", err)
	}
	return secret
}

func TestMCP_WritesGate(t *testing.T) {
	fx := newMCPTestFixture(t)
	t.Setenv("MCP_WRITES", "")

	writeNames := map[string]bool{}
	for _, def := range mcpWriteToolDefinitions() {
		writeNames[def["name"].(string)] = true
	}
	if !writeNames["feed_next"] || !writeNames["create_playlist"] {
		t.Fatalf("write definitions missing expected tools: %v", writeNames)
	}
	for name := range writeNames {
		if _, ok := mcpWriteToolFuncs[name]; !ok {
			t.Errorf("write tool %q has no implementation", name)
		}
	}
	for name := range mcpWriteToolFuncs {
		if !writeNames[name] {
			t.Errorf("write implementation %q has no tool definition", name)
		}
	}

	for _, val := range []string{"", "0", "false", "no", "disabled"} {
		t.Setenv("MCP_WRITES", val)
		w := mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		env := decodeMCPEnvelope(t, w)
		var list struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		if err := json.Unmarshal(env.Result, &list); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		if len(list.Tools) != 8 {
			t.Errorf("MCP_WRITES=%q: expected 8 read-only tools, got %d", val, len(list.Tools))
		}
		for _, tool := range list.Tools {
			if writeNames[tool.Name] {
				t.Errorf("MCP_WRITES=%q: write tool %s exposed", val, tool.Name)
			}
		}

		w = mcpPostJSON(t, fx.handler, map[string]any{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{"name": "feed_next", "arguments": map[string]any{}},
		})
		env = decodeMCPEnvelope(t, w)
		if env.Error == nil {
			t.Errorf("MCP_WRITES=%q: expected unknown-tool error for feed_next", val)
		}
	}

	for _, val := range []string{"1", "true", "TRUE", "yes", "enabled", "Enabled"} {
		t.Setenv("MCP_WRITES", val)
		if !mcpWritesEnabled() {
			t.Errorf("MCP_WRITES=%q should enable writes", val)
		}
	}

	t.Setenv("MCP_WRITES", "enabled")
	w := mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	env := decodeMCPEnvelope(t, w)
	var list struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	found := false
	for _, tool := range list.Tools {
		if tool.Name == "feed_next" {
			found = true
		}
	}
	if !found {
		t.Errorf("MCP_WRITES=enabled: feed_next not listed")
	}
	if len(list.Tools) != 8+len(mcpWriteToolDefinitions()) {
		t.Errorf("expected %d tools, got %d", 8+len(mcpWriteToolDefinitions()), len(list.Tools))
	}
}

func TestMCP_WriteRoleEnforcement(t *testing.T) {
	fx, _ := newMCPWriteFixture(t)
	viewer := createTestAPIToken(t, fx.srv.DB, "viewer")
	admin := createTestAPIToken(t, fx.srv.DB, "admin")

	// Viewer may call read tools.
	_, res := callMCPToolAs(t, fx, viewer, "list_devices", map[string]any{})
	if res.IsError {
		t.Fatalf("viewer read tool denied: %+v", res)
	}

	// Viewer mutation is denied with a clear tool error.
	_, res = callMCPToolAs(t, fx, viewer, "feed_pause", map[string]any{})
	if !res.IsError || !strings.Contains(res.Content[0].Text, "forbidden") {
		t.Fatalf("viewer write should be forbidden, got %+v", res)
	}
	_, res = callMCPToolAs(t, fx, viewer, "create_text_slide", map[string]any{"content": "nope"})
	if !res.IsError {
		t.Fatalf("viewer create should be denied, got %+v", res)
	}
	var count int
	count, _ = fx.srv.DB.TextSlide.Query().Count(context.Background())
	if count != 0 {
		t.Fatalf("viewer write must not persist, found %d text slides", count)
	}

	// Viewer cannot use a forged/revoked token.
	revoked := createTestAPIToken(t, fx.srv.DB, "admin")
	row, _ := fx.srv.DB.ApiToken.Query().Where(apitoken.TokenHashEQ(hashAPIToken(revoked))).Only(context.Background())
	now := time.Now()
	_, _ = fx.srv.DB.ApiToken.UpdateOneID(row.ID).SetRevokedAt(now).Save(context.Background())
	w := mcpDoRaw(fx.handler, http.MethodPost, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, "Bearer "+revoked)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token should be 401, got %d", w.Code)
	}

	// Admin API token can mutate.
	out, res := callMCPToolAs(t, fx, admin, "create_text_slide", map[string]any{"content": "hello admin"})
	if res.IsError {
		t.Fatalf("admin create denied: %+v", res)
	}
	if mcpNum(out["id"]) <= 0 {
		t.Fatalf("expected created id: %+v", out)
	}

	// Static MCP_TOKEN is operator/admin context.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_text_slide", map[string]any{"content": "hello operator"})
	if res.IsError || mcpNum(out["id"]) <= 0 {
		t.Fatalf("operator MCP_TOKEN create failed: %+v %+v", out, res)
	}
}

func TestMCP_WriteValidationAndUnknownArgs(t *testing.T) {
	fx, _ := newMCPWriteFixture(t)

	badCalls := []struct {
		name string
		args map[string]any
	}{
		{"set_device_brightness", map[string]any{"device_id": 1, "level": 101}},
		{"set_device_brightness", map[string]any{"device_id": 999, "level": 10}},
		{"set_device_brightness", map[string]any{"device_id": 1, "level": -1}},
		{"set_device_brightness", map[string]any{"device_id": 1, "level": 10, "unexpected": true}},
		{"send_device_message", map[string]any{"device_id": 1, "text": strings.Repeat("x", 300)}},
		{"select_device_content", map[string]any{"device_id": 1, "target": "playlist:999"}},
		{"resolve_incident", map[string]any{"id": 999}},
		{"create_playlist", map[string]any{"name": ""}},
		{"create_playlist", map[string]any{"name": "Bad items", "items": "not-an-array"}},
		{"create_scene", map[string]any{"name": ""}},
		{"create_alarm", map[string]any{"name": "Bad", "days": []int{7}, "start": "06:00", "end": "07:00", "wake_source_type": "systemstats", "wake_source_id": 0}},
		{"create_alarm", map[string]any{"name": "Bad", "days": []int{1}, "start": "06:00", "end": "06:00", "wake_source_type": "systemstats", "wake_source_id": 0}},
		{"create_device", map[string]any{"name": "Bad", "width": 0}},
		{"create_device", map[string]any{"name": "Bad", "width": 64, "height": 64, "content_mode": "bogus"}},
		{"create_qrcode", map[string]any{"content": ""}},
		{"create_qrcode", map[string]any{"content": "x", "quiet_zone": 99}},
		{"create_theme", map[string]any{"name": "Bad", "bg_color": "red"}},
		{"create_theme", map[string]any{"name": "BadFont", "font_size": 500}},
		{"create_effect", map[string]any{"name": "Bad", "effect": "no-such-effect"}},
		{"create_countdown", map[string]any{"name": "Bad", "target_time": "nope"}},
		{"create_greeting", map[string]any{"name": "Bad", "entity_path": "x", "message_template": "hi", "ttl_seconds": 2}},
		{"create_composition", map[string]any{"name": "Bad", "rows": 99}},
		{"create_matrix_layout", map[string]any{"name": "Bad", "rows": 2, "cols": 2, "bindings": "nope"}},
		{"create_input_binding", map[string]any{"action": map[string]any{"kind": "bogus"}}},
	}
	for _, tc := range badCalls {
		_, res := callMCPToolAs(t, fx, mcpTestToken, tc.name, tc.args)
		if !res.IsError {
			t.Errorf("%s %v: expected tool error, got success", tc.name, tc.args)
			continue
		}
		if len(res.Content) == 0 || strings.Contains(res.Content[0].Text, "goroutine") || strings.Contains(res.Content[0].Text, "sqlite") {
			t.Errorf("%s: error leaked internals: %+v", tc.name, res.Content)
		}
	}
}

func TestMCP_OperationalWrites(t *testing.T) {
	fx, ctx := newMCPWriteFixture(t)

	// Feed controls.
	_, res := callMCPToolAs(t, fx, mcpTestToken, "feed_pause", map[string]any{})
	if res.IsError || !GlobalFeed.IsPaused() {
		t.Fatalf("feed_pause failed: %+v", res)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "feed_resume", map[string]any{})
	if res.IsError || GlobalFeed.IsPaused() {
		t.Fatalf("feed_resume failed: %+v", res)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "feed_next", map[string]any{})
	if res.IsError {
		t.Fatalf("feed_next failed: %+v", res)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "dismiss_feed_alarm", map[string]any{})
	if res.IsError {
		t.Fatalf("dismiss_feed_alarm failed: %+v", res)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "set_feed_priority", map[string]any{"title": "Alert", "message": "Hello"})
	if res.IsError {
		t.Fatalf("set_feed_priority failed: %+v", res)
	}

	// Device brightness/content/message.
	_, res = callMCPToolAs(t, fx, mcpTestToken, "set_device_brightness", map[string]any{"device_id": 1, "level": 42})
	if res.IsError {
		t.Fatalf("set_device_brightness failed: %+v", res)
	}
	dev, _ := fx.srv.DB.DeviceSettings.Get(ctx, 1)
	if dev.BrightnessOverride == nil || *dev.BrightnessOverride != 42 {
		t.Fatalf("brightness not persisted: %v", dev.BrightnessOverride)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "select_device_content", map[string]any{"device_id": 1, "target": "playlist:1"})
	if res.IsError {
		t.Fatalf("select_device_content failed: %+v", res)
	}
	dev, _ = fx.srv.DB.DeviceSettings.Get(ctx, 1)
	if dev.PlaylistID == nil || *dev.PlaylistID != 1 {
		t.Fatalf("playlist selection not persisted: %v", dev.PlaylistID)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "send_device_message", map[string]any{"device_id": 1, "text": "hello", "ttl_seconds": 5})
	if res.IsError {
		t.Fatalf("send_device_message failed: %+v", res)
	}

	// Incidents.
	_, res = callMCPToolAs(t, fx, mcpTestToken, "resolve_incident", map[string]any{"id": 1})
	if res.IsError {
		t.Fatalf("resolve_incident failed: %+v", res)
	}
	inc, _ := fx.srv.DB.Incident.Get(ctx, 1)
	if inc.Active {
		t.Fatal("incident still active after resolve_incident")
	}
	if _, err := fx.srv.DB.Incident.Create().SetFingerprint("alert-2").SetTitle("Second").SetMessage("x").
		SetSeverity("warning").SetSource("monitoring").SetActive(true).SetExpiresAt(time.Now().Add(time.Hour)).Save(ctx); err != nil {
		t.Fatalf("create second incident: %v", err)
	}
	out, res := callMCPToolAs(t, fx, mcpTestToken, "resolve_all_incidents", map[string]any{})
	if res.IsError || mcpNum(out["resolved_count"]) != 1 {
		t.Fatalf("resolve_all_incidents failed: %+v %+v", out, res)
	}

	// Scene preview with a resolvable playlist action.
	previewPL, err := fx.srv.DB.Playlist.Create().SetName("Preview Playlist").SetEnabled(true).
		SetItems(`[{"source_type":"clock","source_id":0}]`).SetScheduleWindows("[]").Save(ctx)
	if err != nil {
		t.Fatalf("create preview playlist: %v", err)
	}
	if _, err := fx.srv.DB.Scene.UpdateOneID(1).SetActions(fmt.Sprintf(`{"playlist_id":%d}`, previewPL.ID)).Save(ctx); err != nil {
		t.Fatalf("update scene actions: %v", err)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "preview_scene", map[string]any{"id": 1})
	if res.IsError {
		t.Fatalf("preview_scene failed: %+v", res)
	}

	// Event rule simulate.
	sys, err := fx.srv.DB.DisplayRule.Create().SetName("sim").SetEnabled(true).SetSourceType("systemstats").SetSourceID(0).
		SetCondition(`{"path":"cpu","operator":"exists"}`).SetStatePath("").SetCheckIntervalSeconds(30).SetCooldownSeconds(0).
		SetForSeconds(0).SetTriggerKind("condition").SetSequence("").SetThenActions("{}").Save(ctx)
	if err != nil {
		t.Fatalf("create rule fixture: %v", err)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "simulate_eventrule", map[string]any{"id": sys.ID})
	if res.IsError || mcpNum(out["rule_id"]) != sys.ID {
		t.Fatalf("simulate_eventrule failed: %+v %+v", out, res)
	}

	// Control execution against a local fake Home Assistant.
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	ha, err := fx.srv.DB.HomeAssistant.Create().SetToken("test-secret-token").SetURL(srv.URL).Save(ctx)
	if err != nil {
		t.Fatalf("create ha fixture: %v", err)
	}
	gs, _ := fx.srv.DB.GeneralSettings.Query().First(ctx)
	if _, err := fx.srv.DB.GeneralSettings.UpdateOneID(gs.ID).AddHomeAssistant(ha).Save(ctx); err != nil {
		t.Fatalf("attach ha fixture: %v", err)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "execute_control", map[string]any{
		"source_type": "homeassistant", "source_id": ha.ID, "action": "call_service",
		"params": map[string]string{"domain": "light", "service": "turn_on", "entity_id": "light.test"},
	})
	if res.IsError {
		t.Fatalf("execute_control failed: %+v", res)
	}
	if gotPath != "/api/services/light/turn_on" {
		t.Fatalf("unexpected HA path %q", gotPath)
	}

	// Guest photo approve and reject.
	dir := t.TempDir()
	approvedPath := filepath.Join(dir, "approved.png")
	rejectedPath := filepath.Join(dir, "rejected.png")
	for _, p := range []string{approvedPath, rejectedPath} {
		if err := os.WriteFile(p, []byte("fake-image"), 0o644); err != nil {
			t.Fatalf("write temp image: %v", err)
		}
	}
	ap, err := fx.srv.DB.GuestPhoto.Create().SetPath(approvedPath).SetStatus("pending").SetBytes(10).SetExpiresAt(time.Now().Add(time.Hour)).Save(ctx)
	if err != nil {
		t.Fatalf("create guest photo: %v", err)
	}
	rp, err := fx.srv.DB.GuestPhoto.Create().SetPath(rejectedPath).SetStatus("pending").SetBytes(10).SetExpiresAt(time.Now().Add(time.Hour)).Save(ctx)
	if err != nil {
		t.Fatalf("create guest photo: %v", err)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "approve_guest_photo", map[string]any{"id": ap.ID})
	if res.IsError || out["status"] != "approved" {
		t.Fatalf("approve_guest_photo failed: %+v %+v", out, res)
	}
	apRow, _ := fx.srv.DB.GuestPhoto.Get(ctx, ap.ID)
	if apRow.Status != "approved" {
		t.Fatalf("guest photo status = %s", apRow.Status)
	}
	if cnt, _ := fx.srv.DB.Image.Query().Count(ctx); cnt < 2 {
		t.Fatalf("approved photo not added to image library")
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "reject_guest_photo", map[string]any{"id": rp.ID})
	if res.IsError || out["status"] != "rejected" {
		t.Fatalf("reject_guest_photo failed: %+v %+v", out, res)
	}
	if _, err := os.Stat(rejectedPath); !os.IsNotExist(err) {
		t.Fatalf("rejected photo file not removed")
	}
}

func TestMCP_ContentCRUD(t *testing.T) {
	fx, ctx := newMCPWriteFixture(t)

	// Playlists create/update/get/delete.
	out, res := callMCPToolAs(t, fx, mcpTestToken, "create_playlist", map[string]any{
		"name": "MCP Playlist", "items": []any{map[string]any{"source_type": "clock", "source_id": 0}},
		"schedule_windows": []any{map[string]any{"days": []int{1}, "start": "08:00", "end": "12:00", "priority": 1}},
	})
	if res.IsError {
		t.Fatalf("create_playlist: %+v", res)
	}
	plID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_playlist", map[string]any{"id": plID, "enabled": false})
	if res.IsError || out["enabled"] != false {
		t.Fatalf("update_playlist: %+v %+v", out, res)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "get_playlist", map[string]any{"id": plID})
	if res.IsError || out["name"] != "MCP Playlist" {
		t.Fatalf("get_playlist: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_playlist", map[string]any{"id": plID}); res.IsError {
		t.Fatalf("delete_playlist: %+v", res)
	}
	if _, err := fx.srv.DB.Playlist.Get(ctx, plID); err == nil {
		t.Fatal("playlist still exists after delete")
	}

	// Scenes.
	sceneArgs := map[string]any{
		"name": "MCP Scene", "priority": 3, "ttl_seconds": 60,
		"triggers": []any{map[string]any{"op": "all-of", "conditions": []any{map[string]any{"entity_id": "binary_sensor.presence", "operator": "==", "value": "on"}}}},
		"actions":  map[string]any{"playlist_id": 1, "overlay_text": "hello"},
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_scene", sceneArgs)
	if res.IsError {
		t.Fatalf("create_scene: %+v", res)
	}
	scID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_scene", map[string]any{"id": scID, "priority": 7})
	if res.IsError || mcpNum(out["priority"]) != 7 {
		t.Fatalf("update_scene: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_scene", map[string]any{"id": scID}); res.IsError {
		t.Fatalf("get_scene: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_scene", map[string]any{"id": scID}); res.IsError {
		t.Fatalf("delete_scene: %+v", res)
	}

	// Wake alarms.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_alarm", map[string]any{
		"name": "MCP Alarm", "days": []int{1, 2, 3, 4, 5}, "start": "06:30", "end": "07:00",
		"wake_source_type": "systemstats", "wake_source_id": 0,
	})
	if res.IsError {
		t.Fatalf("create_alarm: %+v", res)
	}
	alID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "list_alarms", map[string]any{})
	if res.IsError || mcpNum(out["count"]) != 1 {
		t.Fatalf("list_alarms: %+v %+v", out, res)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_alarm", map[string]any{"id": alID, "enabled": false})
	if res.IsError || out["enabled"] != false {
		t.Fatalf("update_alarm: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_alarm", map[string]any{"id": alID}); res.IsError {
		t.Fatalf("get_alarm: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_alarm", map[string]any{"id": alID}); res.IsError {
		t.Fatalf("delete_alarm: %+v", res)
	}

	// Schedules.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_schedule", map[string]any{"name": "MCP Schedule", "time_range": "09:00-17:00"})
	if res.IsError {
		t.Fatalf("create_schedule: %+v", res)
	}
	sID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_schedule", map[string]any{"id": sID, "time_range": "10:00-18:00"})
	if res.IsError || out["time_range"] != "10:00-18:00" {
		t.Fatalf("update_schedule: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_schedule", map[string]any{"id": sID}); res.IsError {
		t.Fatalf("get_schedule: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_schedule", map[string]any{"id": sID}); res.IsError {
		t.Fatalf("delete_schedule: %+v", res)
	}

	// Event rules.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_event_rule", map[string]any{
		"name": "MCP Rule", "source_type": "systemstats", "source_id": 0,
		"condition":              map[string]any{"path": "cpu", "operator": "exists"},
		"check_interval_seconds": 30, "then_actions": map[string]any{"kind": "none"},
	})
	if res.IsError {
		t.Fatalf("create_event_rule: %+v", res)
	}
	rID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_event_rule", map[string]any{"id": rID, "enabled": false})
	if res.IsError || out["enabled"] != false {
		t.Fatalf("update_event_rule: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_event_rules", map[string]any{}); res.IsError {
		t.Fatalf("list_event_rules: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_event_rule", map[string]any{"id": rID}); res.IsError {
		t.Fatalf("get_event_rule: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_event_rule", map[string]any{"id": rID}); res.IsError {
		t.Fatalf("delete_event_rule: %+v", res)
	}

	// Devices (secret-free settings).
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_device", map[string]any{
		"name": "MCP Device", "width": 32, "height": 32, "group_id": 1, "content_mode": "playlist", "playlist_id": 1,
	})
	if res.IsError {
		t.Fatalf("create_device: %+v", res)
	}
	devID := mcpNum(out["id"])
	text := fmt.Sprintf("%v", out)
	for _, secret := range []string{"password", "token", "username"} {
		if strings.Contains(text, secret) {
			t.Errorf("create_device leaked %q: %v", secret, text)
		}
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_device", map[string]any{"id": devID, "width": 64, "enabled": false})
	if res.IsError || mcpNum(out["width"]) != 64 || out["enabled"] != false {
		t.Fatalf("update_device: %+v %+v", out, res)
	}
	_, res = callMCPToolAs(t, fx, mcpTestToken, "get_device", map[string]any{"id": devID})
	if res.IsError {
		t.Fatalf("get_device: %+v", res)
	}
	if strings.Contains(res.Content[0].Text, "supersecret") {
		t.Errorf("get_device leaked secret: %s", res.Content[0].Text)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_device", map[string]any{"id": devID}); res.IsError {
		t.Fatalf("delete_device: %+v", res)
	}

	// Device groups + membership + feed control.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_device_group", map[string]any{
		"name": "MCP Group", "description": "Group via MCP", "content_mode": "playlist", "playlist_id": 1,
	})
	if res.IsError {
		t.Fatalf("create_device_group: %+v", res)
	}
	gID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_device", map[string]any{"name": "Member Device"})
	if res.IsError {
		t.Fatalf("create member device: %+v", res)
	}
	memberID := mcpNum(out["id"])
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "add_device_group_member", map[string]any{"group_id": gID, "device_id": memberID}); res.IsError {
		t.Fatalf("add_device_group_member: %+v", res)
	}
	devRow, _ := fx.srv.DB.DeviceSettings.Get(ctx, memberID)
	if devRow.GroupID == nil || *devRow.GroupID != gID {
		t.Fatalf("member not assigned to group")
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "control_device_group_feed", map[string]any{"group_id": gID, "action": "resume"}); res.IsError {
		t.Fatalf("control_device_group_feed: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "control_device_group_feed", map[string]any{"group_id": gID, "action": "priority", "title": "T", "message": "M"}); res.IsError {
		t.Fatalf("control_device_group_feed priority: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "remove_device_group_member", map[string]any{"group_id": gID, "device_id": memberID}); res.IsError {
		t.Fatalf("remove_device_group_member: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_device_group", map[string]any{"id": gID, "description": "Updated"}); res.IsError {
		t.Fatalf("update_device_group: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_device_group", map[string]any{"id": gID}); res.IsError {
		t.Fatalf("get_device_group: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_device_group", map[string]any{"id": gID}); res.IsError {
		t.Fatalf("delete_device_group: %+v", res)
	}

	// Text slides.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_text_slide", map[string]any{"content": "Hello"})
	if res.IsError {
		t.Fatalf("create_text_slide: %+v", res)
	}
	tsID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_text_slide", map[string]any{"id": tsID, "font_size": 40})
	if res.IsError || mcpNum(out["font_size"]) != 40 {
		t.Fatalf("update_text_slide: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_text_slides", map[string]any{}); res.IsError {
		t.Fatalf("list_text_slides: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_text_slide", map[string]any{"id": tsID}); res.IsError {
		t.Fatalf("delete_text_slide: %+v", res)
	}

	// Countdowns.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_countdown", map[string]any{
		"name": "Launch", "target_time": "2030-01-01T12:00:00Z", "granularity": "minutes",
	})
	if res.IsError {
		t.Fatalf("create_countdown: %+v", res)
	}
	cdID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_countdown", map[string]any{"id": cdID, "label": "Liftoff"})
	if res.IsError || out["label"] != "Liftoff" {
		t.Fatalf("update_countdown: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_countdown", map[string]any{"id": cdID}); res.IsError {
		t.Fatalf("get_countdown: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_countdown", map[string]any{"id": cdID}); res.IsError {
		t.Fatalf("delete_countdown: %+v", res)
	}

	// AI digests.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_ai_digest", map[string]any{"name": "Daily", "sources": []string{"Feed A"}, "ttl_minutes": 45})
	if res.IsError {
		t.Fatalf("create_ai_digest: %+v", res)
	}
	adID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_ai_digest", map[string]any{"id": adID, "ttl_minutes": 60})
	if res.IsError || mcpNum(out["ttl_minutes"]) != 60 {
		t.Fatalf("update_ai_digest: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_ai_digests", map[string]any{}); res.IsError {
		t.Fatalf("list_ai_digests: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_ai_digest", map[string]any{"id": adID}); res.IsError {
		t.Fatalf("delete_ai_digest: %+v", res)
	}

	// QR codes (Wi-Fi password never returned).
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_qrcode", map[string]any{
		"content": "wifi-setup", "mode": "wifi", "wifi_ssid": "MyNet", "wifi_password": "topsecretwifi",
	})
	if res.IsError {
		t.Fatalf("create_qrcode: %+v", res)
	}
	qrID := mcpNum(out["id"])
	if strings.Contains(res.Content[0].Text, "topsecretwifi") {
		t.Errorf("create_qrcode leaked wifi password: %s", res.Content[0].Text)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "get_qrcode", map[string]any{"id": qrID})
	if res.IsError || out["has_wifi_password"] != true || strings.Contains(res.Content[0].Text, "topsecretwifi") {
		t.Fatalf("get_qrcode redaction failed: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_qrcodes", map[string]any{}); res.IsError {
		t.Fatalf("list_qrcodes: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_qrcode", map[string]any{"id": qrID, "caption": "Wifi"}); res.IsError {
		t.Fatalf("update_qrcode: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_qrcode", map[string]any{"id": qrID}); res.IsError {
		t.Fatalf("delete_qrcode: %+v", res)
	}

	// Now playing sources (token never returned).
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_now_playing_source", map[string]any{
		"name": "Living Room", "provider": "plex", "url": "http://plex.local?token=urltok", "token": "nowplaying-secret-token",
	})
	if res.IsError {
		t.Fatalf("create_now_playing_source: %+v", res)
	}
	npID := mcpNum(out["id"])
	if strings.Contains(res.Content[0].Text, "nowplaying-secret-token") || strings.Contains(res.Content[0].Text, "urltok") {
		t.Errorf("create_now_playing_source leaked secret: %s", res.Content[0].Text)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "get_now_playing_source", map[string]any{"id": npID})
	if res.IsError || out["has_token"] != true || strings.Contains(res.Content[0].Text, "nowplaying-secret-token") {
		t.Fatalf("get_now_playing_source redaction failed: %+v %+v", out, res)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_now_playing_source", map[string]any{"id": npID, "username": "user1"})
	if res.IsError || out["username"] != "user1" {
		t.Fatalf("update_now_playing_source: %+v %+v", out, res)
	}
	if strings.Contains(res.Content[0].Text, "nowplaying-secret-token") {
		t.Errorf("update_now_playing_source leaked token")
	}
	npRow, _ := fx.srv.DB.NowPlayingSource.Get(ctx, npID)
	if npRow.Token != "nowplaying-secret-token" {
		t.Fatalf("update without token clobbered existing token")
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_now_playing_source", map[string]any{"id": npID}); res.IsError {
		t.Fatalf("delete_now_playing_source: %+v", res)
	}

	// Greetings.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_greeting", map[string]any{
		"name": "Welcome", "entity_path": "person.alex", "message_template": "Welcome home", "ttl_seconds": 30, "cooldown_minutes": 10,
	})
	if res.IsError {
		t.Fatalf("create_greeting: %+v", res)
	}
	grID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_greeting", map[string]any{"id": grID, "match_value": "home2"})
	if res.IsError || out["match_value"] != "home2" {
		t.Fatalf("update_greeting: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_greetings", map[string]any{}); res.IsError {
		t.Fatalf("list_greetings: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_greeting", map[string]any{"id": grID}); res.IsError {
		t.Fatalf("delete_greeting: %+v", res)
	}
	if cnt, _ := fx.srv.DB.GreetingRule.Query().Where(greetingrule.ID(grID)).Count(ctx); cnt != 0 {
		t.Fatal("greeting not deleted")
	}

	// Input bindings.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_input_binding", map[string]any{
		"device_id": 1, "source": "", "event": "press", "match": "", "action": map[string]any{"kind": "notification", "message": "hi"},
	})
	if res.IsError {
		t.Fatalf("create_input_binding: %+v", res)
	}
	ibID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_input_binding", map[string]any{"id": ibID, "enabled": false, "order": 5})
	if res.IsError || out["enabled"] != false {
		t.Fatalf("update_input_binding: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_input_binding", map[string]any{"id": ibID}); res.IsError {
		t.Fatalf("get_input_binding: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_input_binding", map[string]any{"id": ibID}); res.IsError {
		t.Fatalf("delete_input_binding: %+v", res)
	}

	// Themes, default selection, immutability.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_theme", map[string]any{"name": "MCP Theme", "bg_color": "#112233", "accent_color": "#445566", "text_color": "#ffffff"})
	if res.IsError {
		t.Fatalf("create_theme: %+v", res)
	}
	thID := mcpNum(out["id"])
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_theme", map[string]any{"id": thID, "title": "MCP"}); res.IsError {
		t.Fatalf("update_theme: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "set_default_theme", map[string]any{"id": thID}); res.IsError {
		t.Fatalf("set_default_theme: %+v", res)
	}
	builtin, _ := fx.srv.DB.Theme.Create().SetName("Builtin").SetBuiltIn(true).Save(ctx)
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_theme", map[string]any{"id": builtin.ID, "title": "Nope"}); !res.IsError {
		t.Fatal("built-in theme should not be editable")
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_theme", map[string]any{"id": thID}); !res.IsError {
		t.Fatal("default theme should not be deletable")
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_theme", map[string]any{"id": builtin.ID}); !res.IsError {
		t.Fatal("built-in theme should not be deletable")
	}
	// Clear default via another theme then delete the test theme.
	if _, err := fx.srv.DB.Theme.Update().SetIsDefault(false).Save(ctx); err != nil {
		t.Fatalf("clear default theme: %v", err)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_theme", map[string]any{"id": thID}); res.IsError {
		t.Fatalf("delete_theme: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_themes", map[string]any{}); res.IsError {
		t.Fatalf("list_themes: %+v", res)
	}

	// Effect presets.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_effect", map[string]any{"name": "MCP Effect", "effect": "plasma"})
	if res.IsError {
		t.Fatalf("create_effect: %+v", res)
	}
	efID := mcpNum(out["id"])
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_effect", map[string]any{"id": efID, "params": map[string]any{"speed": 1.5}}); res.IsError {
		t.Fatalf("update_effect: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_effect", map[string]any{"id": efID}); res.IsError {
		t.Fatalf("get_effect: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_effects", map[string]any{}); res.IsError {
		t.Fatalf("list_effects: %+v", res)
	}
	builtinEff, _ := fx.srv.DB.EffectPreset.Create().SetName("Builtin Eff").SetEffect("plasma").SetBuiltIn(true).Save(ctx)
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_effect", map[string]any{"id": builtinEff.ID}); !res.IsError {
		t.Fatal("built-in effect should not be deletable")
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_effect", map[string]any{"id": efID}); res.IsError {
		t.Fatalf("delete_effect: %+v", res)
	}

	// Compositions and layouts.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_composition", map[string]any{
		"name": "MCP Comp", "rows": 2, "cols": 2, "mode": "grid", "regions": []any{},
	})
	if res.IsError {
		t.Fatalf("create_composition: %+v", res)
	}
	cpID := mcpNum(out["id"])
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_composition", map[string]any{"id": cpID, "background": "#101010"}); res.IsError {
		t.Fatalf("update_composition: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_composition", map[string]any{"id": cpID}); res.IsError {
		t.Fatalf("get_composition: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_compositions", map[string]any{}); res.IsError {
		t.Fatalf("list_compositions: %+v", res)
	}
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_layout", map[string]any{
		"name": "MCP Layout", "rows": 2, "cols": 2, "regions": []any{},
	})
	if res.IsError {
		t.Fatalf("create_layout: %+v", res)
	}
	lyID := mcpNum(out["id"])
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "update_layout", map[string]any{"id": lyID, "padding": 4}); res.IsError {
		t.Fatalf("update_layout: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_layout", map[string]any{"id": lyID}); res.IsError {
		t.Fatalf("get_layout: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_layouts", map[string]any{}); res.IsError {
		t.Fatalf("list_layouts: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_layout", map[string]any{"id": lyID}); res.IsError {
		t.Fatalf("delete_layout: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_composition", map[string]any{"id": cpID}); res.IsError {
		t.Fatalf("delete_composition: %+v", res)
	}

	// Matrix layouts.
	out, res = callMCPToolAs(t, fx, mcpTestToken, "create_matrix_layout", map[string]any{
		"name": "MCP Matrix", "rows": 2, "cols": 3, "bindings": []any{},
	})
	if res.IsError {
		t.Fatalf("create_matrix_layout: %+v", res)
	}
	mlID := mcpNum(out["id"])
	out, res = callMCPToolAs(t, fx, mcpTestToken, "update_matrix_layout", map[string]any{"id": mlID, "gap": 4})
	if res.IsError || mcpNum(out["gap"]) != 4 {
		t.Fatalf("update_matrix_layout: %+v %+v", out, res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "get_matrix_layout", map[string]any{"id": mlID}); res.IsError {
		t.Fatalf("get_matrix_layout: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "list_matrix_layouts", map[string]any{}); res.IsError {
		t.Fatalf("list_matrix_layouts: %+v", res)
	}
	if _, res = callMCPToolAs(t, fx, mcpTestToken, "delete_matrix_layout", map[string]any{"id": mlID}); res.IsError {
		t.Fatalf("delete_matrix_layout: %+v", res)
	}
}
