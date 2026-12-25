package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
	"ledit/ent"
)

const mcpTestToken = "test-mcp-token-123"

type mcpTestFixture struct {
	handler *MCPHandler
	srv     *Server
}

func newMCPTestFixture(t *testing.T) *mcpTestFixture {
	t.Helper()
	t.Setenv("MCP_TOKEN", mcpTestToken)

	dsn := fmt.Sprintf("file:mcp_test_%d?mode=memory&cache=shared&_fk=1", time.Now().UnixNano())
	drv, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	db := ent.NewClient(ent.Driver(drv))
	ctx := context.Background()
	if err := db.Schema.Create(ctx); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	group, err := db.DeviceGroup.Create().
		SetName("Living Room Wall").
		SetDescription("Main display").
		SetContentMode("playlist").
		Save(ctx)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if _, err := db.DeviceSettings.Create().
		SetName("Wall 64x64").
		SetEnabled(true).
		SetWidth(64).SetHeight(64).
		SetGroupID(group.ID).
		SetPassword("supersecret-password").
		SetToken("supersecret-device-token").
		SetUsername("deviceuser").
		SetIP("10.0.0.50").
		SetContentMode("playlist").
		SetRefreshInterval(30).
		SetLastSeenAt(time.Now().UTC()).
		Save(ctx); err != nil {
		t.Fatalf("create device: %v", err)
	}
	if _, err := db.Playlist.Create().
		SetName("Evening Mix").
		SetEnabled(true).
		SetItems(`[{"source_type":"weather","source_id":1},{"source_type":"builtin","source_id":"clock"}]`).
		SetScheduleWindows(`[{"days":[1],"start":"08:00","end":"12:00","priority":1}]`).
		Save(ctx); err != nil {
		t.Fatalf("create playlist: %v", err)
	}
	if _, err := db.Scene.Create().
		SetName("Movie Night").
		SetEnabled(true).
		SetPriority(5).
		SetTTLSeconds(300).
		Save(ctx); err != nil {
		t.Fatalf("create scene: %v", err)
	}
	if _, err := db.Image.Create().SetPath("/data/media/poster.png").Save(ctx); err != nil {
		t.Fatalf("create image: %v", err)
	}
	if _, err := db.Video.Create().SetPath("/data/media/clip.mp4").Save(ctx); err != nil {
		t.Fatalf("create video: %v", err)
	}
	if _, err := db.Schedule.Create().
		SetName("Morning").
		SetTimeRange("07:00-09:00").
		SetEnabled(true).
		Save(ctx); err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	if _, err := db.Sonarr.Create().
		SetToken("sonarr-secret-token").
		SetURL("http://sonarr.local:8989/api?apikey=url-secret").
		Save(ctx); err != nil {
		t.Fatalf("create sonarr: %v", err)
	}
	if _, err := db.Calendar.Create().
		SetName("Work").
		SetURL("https://cal.example.com/ical/feed?token=calendar-secret").
		Save(ctx); err != nil {
		t.Fatalf("create calendar: %v", err)
	}
	if _, err := db.Incident.Create().
		SetFingerprint("alert-1").
		SetTitle("Disk full").
		SetMessage("Host storage above 90%").
		SetSeverity("critical").
		SetSource("monitoring").
		SetActive(true).
		SetExpiresAt(time.Now().UTC().Add(time.Hour)).
		Save(ctx); err != nil {
		t.Fatalf("create incident: %v", err)
	}

	srv := &Server{DB: db, Ctx: ctx}
	return &mcpTestFixture{handler: NewMCPHandlerWithServer(srv), srv: srv}
}

func mcpDoRaw(handler *MCPHandler, method, body, auth string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, "/api/mcp", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if auth != "" {
		c.Request.Header.Set("Authorization", auth)
	}
	handler.Handle(c)
	return w
}

func mcpPostRaw(handler *MCPHandler, body string) *httptest.ResponseRecorder {
	return mcpDoRaw(handler, http.MethodPost, body, "Bearer "+mcpTestToken)
}

func mcpPostJSON(t *testing.T, handler *MCPHandler, payload any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return mcpPostRaw(handler, string(b))
}

type mcpTestEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeMCPEnvelope(t *testing.T, w *httptest.ResponseRecorder) mcpTestEnvelope {
	t.Helper()
	var env mcpTestEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON-RPC envelope (%q): %v", w.Body.String(), err)
	}
	return env
}

type mcpToolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

func callMCPTool(t *testing.T, handler *MCPHandler, name string, args any) (map[string]any, mcpToolCallResult) {
	t.Helper()
	w := mcpPostJSON(t, handler, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	})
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

func mcpSlice(t *testing.T, v any) []map[string]any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T", v)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected object item, got %T", item)
		}
		out = append(out, m)
	}
	return out
}

func mcpNum(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return -1
}

func TestMCP_Auth(t *testing.T) {
	fx := newMCPTestFixture(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	cases := []struct {
		name string
		auth string
	}{
		{"missing", ""},
		{"wrong", "Bearer wrong-token"},
		{"wrong scheme", "Basic abc"},
		{"empty bearer", "Bearer "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := mcpDoRaw(fx.handler, http.MethodPost, body, tc.auth)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d: %s", w.Code, w.Body.String())
			}
			if got := w.Header().Get("WWW-Authenticate"); got != "Bearer" {
				t.Errorf("WWW-Authenticate = %q, want Bearer", got)
			}
			var env map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("invalid JSON body: %v", err)
			}
			if env["jsonrpc"] != "2.0" {
				t.Errorf("jsonrpc = %v", env["jsonrpc"])
			}
			idVal, ok := env["id"]
			if !ok || idVal != nil {
				t.Errorf("expected id:null, got present=%v value=%v", ok, idVal)
			}
			errObj, _ := env["error"].(map[string]any)
			if mcpNum(errObj["code"]) != -32001 || errObj["message"] != "unauthorized" {
				t.Errorf("unexpected error object: %+v", errObj)
			}
		})
	}

	// Auth happens before body access: malformed JSON is still 401.
	if w := mcpDoRaw(fx.handler, http.MethodPost, `{bad-json`, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("unauthorized malformed body: expected 401, got %d", w.Code)
	}

	// Unset token disables the endpoint even with a matching header.
	t.Setenv("MCP_TOKEN", "")
	if w := mcpDoRaw(fx.handler, http.MethodPost, body, "Bearer "+mcpTestToken); w.Code != http.StatusUnauthorized {
		t.Errorf("unset MCP_TOKEN: expected 401, got %d", w.Code)
	}
	t.Setenv("MCP_TOKEN", mcpTestToken)
	if w := mcpPostRaw(fx.handler, body); w.Code != http.StatusOK {
		t.Fatalf("valid token: expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestMCP_InitializePingAndToolsList(t *testing.T) {
	fx := newMCPTestFixture(t)

	w := mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("initialize: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("MCP-Protocol-Version"); got != "2025-03-26" {
		t.Errorf("MCP-Protocol-Version = %q, want 2025-03-26", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	env := decodeMCPEnvelope(t, w)
	if env.Error != nil {
		t.Fatalf("initialize RPC error: %+v", env.Error)
	}
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools struct {
				ListChanged bool `json:"listChanged"`
			} `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	if err := json.Unmarshal(env.Result, &init); err != nil {
		t.Fatalf("decode initialize result: %v", err)
	}
	if init.ProtocolVersion != "2025-03-26" {
		t.Errorf("protocolVersion = %q", init.ProtocolVersion)
	}
	if init.ServerInfo.Name != "ledit-mcp" || init.ServerInfo.Version != "1.0.0" {
		t.Errorf("serverInfo = %+v", init.ServerInfo)
	}
	if init.Capabilities.Tools.ListChanged {
		t.Error("capabilities.tools.listChanged should be false")
	}
	if init.Instructions == "" {
		t.Error("expected non-empty instructions")
	}

	// Unknown revision negotiates the latest default.
	w = mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	env = decodeMCPEnvelope(t, w)
	if err := json.Unmarshal(env.Result, &init); err != nil {
		t.Fatalf("decode second initialize: %v", err)
	}
	if init.ProtocolVersion != mcpLatestProtocol {
		t.Errorf("unknown version negotiated %q, want %q", init.ProtocolVersion, mcpLatestProtocol)
	}
	if got := w.Header().Get("MCP-Protocol-Version"); got != mcpLatestProtocol {
		t.Errorf("MCP-Protocol-Version = %q, want %q", got, mcpLatestProtocol)
	}

	// Notification: no id -> 202 with empty body.
	wn := mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if wn.Code != http.StatusAccepted {
		t.Errorf("notification: expected 202, got %d", wn.Code)
	}
	if wn.Body.Len() != 0 {
		t.Errorf("notification: expected empty body, got %q", wn.Body.String())
	}

	wp := mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	penv := decodeMCPEnvelope(t, wp)
	if penv.Error != nil {
		t.Fatalf("ping RPC error: %+v", penv.Error)
	}
	if strings.TrimSpace(string(penv.Result)) != "{}" {
		t.Errorf("ping result = %s, want {}", penv.Result)
	}

	wl := mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":4,"method":"tools/list"}`)
	lenv := decodeMCPEnvelope(t, wl)
	if lenv.Error != nil {
		t.Fatalf("tools/list RPC error: %+v", lenv.Error)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(lenv.Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
		if tool.Description == "" {
			t.Errorf("tool %s has empty description", tool.Name)
		}
		if tool.InputSchema["type"] != "object" {
			t.Errorf("tool %s schema type = %v", tool.Name, tool.InputSchema["type"])
		}
	}
	for _, want := range []string{
		"list_device_groups", "list_devices", "list_playlists", "list_scenes",
		"list_media", "list_schedules", "list_feeds", "list_incidents",
	} {
		if !names[want] {
			t.Errorf("tools/list missing %s", want)
		}
	}
	if len(list.Tools) != 8 {
		t.Errorf("expected 8 tools, got %d", len(list.Tools))
	}
}

func TestMCP_ToolsReturnDataWithoutSecrets(t *testing.T) {
	fx := newMCPTestFixture(t)

	// list_device_groups
	out, res := callMCPTool(t, fx.handler, "list_device_groups", map[string]any{})
	if res.IsError {
		t.Fatalf("list_device_groups error: %+v", res)
	}
	groups := mcpSlice(t, out["device_groups"])
	if len(groups) != 1 || groups[0]["name"] != "Living Room Wall" || mcpNum(groups[0]["device_count"]) != 1 {
		t.Fatalf("unexpected device groups: %+v", groups)
	}
	if len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "\n") {
		t.Errorf("expected pretty-printed content text, got %+v", res.Content)
	}

	// list_devices
	out, res = callMCPTool(t, fx.handler, "list_devices", map[string]any{})
	if res.IsError {
		t.Fatalf("list_devices error: %+v", res)
	}
	devices := mcpSlice(t, out["devices"])
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}
	d := devices[0]
	if d["name"] != "Wall 64x64" || mcpNum(d["width"]) != 64 || d["group_name"] != "Living Room Wall" || d["content_mode"] != "playlist" {
		t.Errorf("unexpected device: %+v", d)
	}
	deviceText := res.Content[0].Text
	for _, secret := range []string{"supersecret-password", "supersecret-device-token", "deviceuser", "10.0.0.50", `"password"`, `"token"`, `"username"`} {
		if strings.Contains(deviceText, secret) {
			t.Errorf("list_devices leaked %q: %s", secret, deviceText)
		}
	}
	out, _ = callMCPTool(t, fx.handler, "list_devices", map[string]any{"group_id": 999})
	if mcpNum(out["count"]) != 0 {
		t.Errorf("group_id filter failed: %+v", out)
	}
	out, _ = callMCPTool(t, fx.handler, "list_devices", map[string]any{"enabled": false})
	if mcpNum(out["count"]) != 0 {
		t.Errorf("enabled=false filter failed: %+v", out)
	}
	out, _ = callMCPTool(t, fx.handler, "list_devices", map[string]any{"enabled": true})
	if mcpNum(out["count"]) != 1 || mcpNum(out["total_matched"]) != 1 {
		t.Errorf("enabled=true filter failed: %+v", out)
	}

	// list_playlists
	out, res = callMCPTool(t, fx.handler, "list_playlists", map[string]any{})
	if res.IsError {
		t.Fatalf("list_playlists error: %+v", res)
	}
	playlists := mcpSlice(t, out["playlists"])
	if len(playlists) != 1 || playlists[0]["name"] != "Evening Mix" || mcpNum(playlists[0]["item_count"]) != 2 {
		t.Fatalf("unexpected playlists: %+v", playlists)
	}
	if items, ok := playlists[0]["items"].([]any); !ok || len(items) != 2 {
		t.Errorf("expected parsed playlist items, got %+v", playlists[0]["items"])
	}
	if windows, ok := playlists[0]["schedule_windows"].([]any); !ok || len(windows) != 1 {
		t.Errorf("expected parsed schedule windows, got %+v", playlists[0]["schedule_windows"])
	}
	out, _ = callMCPTool(t, fx.handler, "list_playlists", map[string]any{"enabled": false})
	if mcpNum(out["count"]) != 0 {
		t.Errorf("playlists enabled filter failed: %+v", out)
	}

	// list_scenes
	out, res = callMCPTool(t, fx.handler, "list_scenes", map[string]any{})
	if res.IsError {
		t.Fatalf("list_scenes error: %+v", res)
	}
	scenes := mcpSlice(t, out["scenes"])
	if len(scenes) != 1 || scenes[0]["name"] != "Movie Night" || mcpNum(scenes[0]["priority"]) != 5 || mcpNum(scenes[0]["ttl_seconds"]) != 300 {
		t.Errorf("unexpected scenes: %+v", scenes)
	}

	// list_media
	out, res = callMCPTool(t, fx.handler, "list_media", map[string]any{})
	if res.IsError {
		t.Fatalf("list_media error: %+v", res)
	}
	if mcpNum(out["count"]) != 2 || mcpNum(out["total_matched"]) != 2 {
		t.Errorf("unexpected media counts: %+v", out)
	}
	out, _ = callMCPTool(t, fx.handler, "list_media", map[string]any{"type": "image"})
	media := mcpSlice(t, out["media"])
	if len(media) != 1 || media[0]["type"] != "image" || media[0]["path"] != "/data/media/poster.png" {
		t.Errorf("unexpected image media: %+v", media)
	}
	out, _ = callMCPTool(t, fx.handler, "list_media", map[string]any{"type": "video"})
	media = mcpSlice(t, out["media"])
	if len(media) != 1 || media[0]["type"] != "video" || media[0]["path"] != "/data/media/clip.mp4" {
		t.Errorf("unexpected video media: %+v", media)
	}
	out, _ = callMCPTool(t, fx.handler, "list_media", map[string]any{"limit": 1})
	if mcpNum(out["count"]) != 1 || mcpNum(out["total_matched"]) != 2 {
		t.Errorf("media limit failed: %+v", out)
	}
	if _, res := callMCPTool(t, fx.handler, "list_media", map[string]any{"type": "audio"}); !res.IsError {
		t.Errorf("expected tool error for invalid media type")
	}

	// list_schedules
	out, res = callMCPTool(t, fx.handler, "list_schedules", map[string]any{})
	if res.IsError {
		t.Fatalf("list_schedules error: %+v", res)
	}
	schedules := mcpSlice(t, out["schedules"])
	if len(schedules) != 1 || schedules[0]["name"] != "Morning" || schedules[0]["time_range"] != "07:00-09:00" {
		t.Errorf("unexpected schedules: %+v", schedules)
	}

	// list_feeds
	out, res = callMCPTool(t, fx.handler, "list_feeds", map[string]any{})
	if res.IsError {
		t.Fatalf("list_feeds error: %+v", res)
	}
	feeds := mcpSlice(t, out["feeds"])
	if len(feeds) != 2 {
		t.Fatalf("expected 2 feeds, got %d: %+v", len(feeds), feeds)
	}
	feedText := res.Content[0].Text
	for _, secret := range []string{"sonarr-secret-token", "url-secret", "calendar-secret", "apikey"} {
		if strings.Contains(feedText, secret) {
			t.Errorf("list_feeds leaked %q: %s", secret, feedText)
		}
	}
	byType := map[string]map[string]any{}
	for _, f := range feeds {
		byType[f["type"].(string)] = f
	}
	if byType["sonarr"]["url"] != "http://sonarr.local:8989/api" {
		t.Errorf("unexpected sanitized sonarr url: %v", byType["sonarr"]["url"])
	}
	if byType["calendar"]["url"] != "https://cal.example.com/ical/feed" || byType["calendar"]["name"] != "Work" {
		t.Errorf("unexpected calendar feed: %+v", byType["calendar"])
	}
	out, _ = callMCPTool(t, fx.handler, "list_feeds", map[string]any{"type": "calendar"})
	if mcpNum(out["count"]) != 1 {
		t.Errorf("feed type filter failed: %+v", out)
	}

	// list_incidents
	out, res = callMCPTool(t, fx.handler, "list_incidents", map[string]any{})
	if res.IsError {
		t.Fatalf("list_incidents error: %+v", res)
	}
	incidents := mcpSlice(t, out["incidents"])
	if len(incidents) != 1 || incidents[0]["title"] != "Disk full" || incidents[0]["severity"] != "critical" || incidents[0]["active"] != true {
		t.Errorf("unexpected incidents: %+v", incidents)
	}
	out, _ = callMCPTool(t, fx.handler, "list_incidents", map[string]any{"active": false})
	if mcpNum(out["count"]) != 0 {
		t.Errorf("incidents active=false filter failed: %+v", out)
	}
}

func TestMCP_ErrorsAndLimits(t *testing.T) {
	fx := newMCPTestFixture(t)

	// Malformed JSON.
	w := mcpPostRaw(fx.handler, `{not-json`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("malformed JSON: expected 400, got %d", w.Code)
	}
	if env := decodeMCPEnvelope(t, w); env.Error == nil || env.Error.Code != -32700 {
		t.Errorf("malformed JSON: expected -32700, got %+v", env.Error)
	}

	// Invalid JSON-RPC version and batch requests.
	w = mcpPostRaw(fx.handler, `{"jsonrpc":"1.0","id":1,"method":"ping"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("invalid version: expected 400, got %d", w.Code)
	}
	if env := decodeMCPEnvelope(t, w); env.Error == nil || env.Error.Code != -32600 {
		t.Errorf("invalid version: expected -32600, got %+v", env.Error)
	}
	w = mcpPostRaw(fx.handler, `[]`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("batch: expected 400, got %d", w.Code)
	}
	if env := decodeMCPEnvelope(t, w); env.Error == nil || env.Error.Code != -32600 {
		t.Errorf("batch: expected -32600, got %+v", env.Error)
	}

	// Oversized body.
	big := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", mcpMaxRequestBody) + `"}}`
	w = mcpPostRaw(fx.handler, big)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: expected 413, got %d", w.Code)
	}

	// Unknown method and unknown/missing tool.
	w = mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":4,"method":"does/not/exist"}`)
	if w.Code != http.StatusOK {
		t.Errorf("unknown method: expected 200, got %d", w.Code)
	}
	if env := decodeMCPEnvelope(t, w); env.Error == nil || env.Error.Code != -32601 {
		t.Errorf("unknown method: expected -32601, got %+v", env.Error)
	}
	w = mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nope"}}`)
	if env := decodeMCPEnvelope(t, w); env.Error == nil || env.Error.Code != -32602 {
		t.Errorf("unknown tool: expected -32602, got %+v", env.Error)
	}
	w = mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{}}`)
	if env := decodeMCPEnvelope(t, w); env.Error == nil || env.Error.Code != -32602 {
		t.Errorf("missing tool name: expected -32602, got %+v", env.Error)
	}

	// Bad tool arguments are returned as an MCP tool error, not an RPC error.
	w = mcpPostRaw(fx.handler, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_devices","arguments":"bad"}}`)
	env := decodeMCPEnvelope(t, w)
	if env.Error != nil {
		t.Fatalf("invalid arguments should be tool error, got RPC error %+v", env.Error)
	}
	var toolErr mcpToolCallResult
	if err := json.Unmarshal(env.Result, &toolErr); err != nil {
		t.Fatalf("decode tool error: %v", err)
	}
	if !toolErr.IsError || len(toolErr.Content) == 0 || !strings.Contains(toolErr.Content[0].Text, "invalid tool arguments") {
		t.Errorf("expected tool error for invalid arguments, got %+v", toolErr)
	}

	// Non-POST methods return 405 with Allow: POST.
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		w = mcpDoRaw(fx.handler, method, ``, "Bearer "+mcpTestToken)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s: expected 405, got %d", method, w.Code)
		}
		if got := w.Header().Get("Allow"); got != "POST" {
			t.Errorf("%s: Allow = %q, want POST", method, got)
		}
	}

	// Limit defaults and cap.
	if got := clampMCPLimit(0); got != mcpDefaultListLimit {
		t.Errorf("clampMCPLimit(0) = %d", got)
	}
	if got := clampMCPLimit(9999); got != mcpMaxListLimit {
		t.Errorf("clampMCPLimit(9999) = %d", got)
	}
}

func TestMCP_RouteRegistered(t *testing.T) {
	t.Setenv("MCP_TOKEN", "route-secret")
	t.Setenv("LEDIT_AUTH_DISABLE", "")
	srv := newTestServerForRoles(t)

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer route-secret")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	env := decodeMCPEnvelope(t, w)
	if env.Error != nil {
		t.Fatalf("POST /api/mcp RPC error: %+v", env.Error)
	}

	// Existing session auth is irrelevant: missing MCP bearer is 401.
	req = httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("POST /api/mcp without token: expected 401, got %d", w.Code)
	}

	// Non-POST hits the handler's 405 instead of a route 404.
	req = httptest.NewRequest(http.MethodGet, "/api/mcp", nil)
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET /api/mcp: got %d Allow=%q", w.Code, w.Header().Get("Allow"))
	}
}
