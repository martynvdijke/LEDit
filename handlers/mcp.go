package handlers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"ledit/ent"
	"ledit/ent/apitoken"
)

const (
	mcpServerName       = "ledit-mcp"
	mcpServerVersion    = "1.0.0"
	mcpLatestProtocol   = "2025-11-25"
	mcpMaxRequestBody   = 4 << 20
	mcpDefaultListLimit = 100
	mcpMaxListLimit     = 500
)

// MCPHandler serves a Model Context Protocol server over Streamable HTTP at
// /api/mcp. It authenticates bearer tokens: the shared MCP_TOKEN secret
// (operator/admin context) and existing role-bearing API tokens. Read tools
// are always available; mutating tools are opt-in via MCP_WRITES and require
// an admin identity. All exposed data is global and secret-free.
type MCPHandler struct {
	db  *ent.Client
	srv *Server
}

func NewMCPHandler(db *ent.Client) *MCPHandler {
	return &MCPHandler{db: db}
}

// NewMCPHandlerWithServer builds an MCP handler backed by the full server so
// gated write tools can reuse the same core services as the REST/admin layer.
func NewMCPHandlerWithServer(s *Server) *MCPHandler {
	return &MCPHandler{db: s.DB, srv: s}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var rpcNullID = json.RawMessage("null")

// Handle is the HTTP entry point for /api/mcp. It implements JSON-RPC 2.0
// requests used by MCP Streamable HTTP: POST carries requests and
// notifications; other methods are rejected with 405 and Allow: POST.
func (h *MCPHandler) Handle(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		c.Header("Allow", "POST")
		c.JSON(http.StatusMethodNotAllowed, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "method not allowed; use POST"},
		})
		return
	}

	// Authenticate before reading the body or touching the database.
	identity, ok := h.authenticate(c)
	if !ok {
		c.Header("WWW-Authenticate", "Bearer")
		c.JSON(http.StatusUnauthorized, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32001, Message: "unauthorized"},
		})
		return
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, mcpMaxRequestBody+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "failed to read request body"},
		})
		return
	}
	if len(body) > mcpMaxRequestBody {
		c.JSON(http.StatusRequestEntityTooLarge, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "request body too large"},
		})
		return
	}

	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32600, Message: "JSON-RPC batch requests are not supported"},
		})
		return
	}

	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      rpcNullID,
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		id := req.ID
		if len(id) == 0 {
			id = rpcNullID
		}
		c.JSON(http.StatusBadRequest, rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32600, Message: "invalid JSON-RPC request"},
		})
		return
	}

	// JSON-RPC notifications have no id and expect no response body.
	if len(req.ID) == 0 {
		c.Status(http.StatusAccepted)
		c.Writer.WriteHeaderNow()
		return
	}

	c.Header("MCP-Protocol-Version", mcpNegotiateProtocol(req))
	c.Header("Cache-Control", "no-store")

	ctx := context.WithValue(c.Request.Context(), mcpIdentityKey{}, identity)
	result, rpcErr := h.dispatch(ctx, req)
	if rpcErr != nil {
		c.JSON(http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr})
		return
	}
	c.JSON(http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
}

type mcpIdentity struct {
	Role        string
	ViaMCPToken bool
	TokenID     int
	OwnerID     int
	Label       string
}

type mcpIdentityKey struct{}

func mcpIdentityFromContext(ctx context.Context) (mcpIdentity, bool) {
	id, ok := ctx.Value(mcpIdentityKey{}).(mcpIdentity)
	return id, ok
}

// mcpBearerSecret extracts the bearer credential from the Authorization
// header. Cookies, sessions and CSRF are never considered for MCP.
func mcpBearerSecret(c *gin.Context) (string, bool) {
	auth := c.GetHeader("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return "", false
	}
	secret := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	if secret == "" {
		return "", false
	}
	return secret, true
}

// authenticate resolves a bearer token to an MCP identity. An unset/empty
// MCP_TOKEN keeps the endpoint disabled, preserving the existing behaviour.
// The static MCP_TOKEN maps to operator/admin context. Valid, unrevoked,
// unexpired API tokens are also accepted with their stored role so a viewer
// token can never perform a mutation.
func (h *MCPHandler) authenticate(c *gin.Context) (mcpIdentity, bool) {
	expected := strings.TrimSpace(os.Getenv("MCP_TOKEN"))
	if expected == "" {
		return mcpIdentity{}, false
	}
	provided, ok := mcpBearerSecret(c)
	if !ok {
		return mcpIdentity{}, false
	}
	got := sha256.Sum256([]byte(provided))
	want := sha256.Sum256([]byte(expected))
	if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
		return mcpIdentity{Role: "admin", ViaMCPToken: true, Label: "mcp_token"}, true
	}
	if h.db == nil {
		return mcpIdentity{}, false
	}
	tok, err := h.db.ApiToken.Query().
		Where(apitoken.TokenHashEQ(hashAPIToken(provided))).
		Only(c.Request.Context())
	if err != nil || tok.RevokedAt != nil || (tok.ExpiresAt != nil && !tok.ExpiresAt.After(time.Now())) {
		return mcpIdentity{}, false
	}
	_, _ = h.db.ApiToken.UpdateOneID(tok.ID).SetLastUsedAt(time.Now()).Save(c.Request.Context())
	role := string(tok.Role)
	if role != "admin" && role != "viewer" {
		role = "viewer"
	}
	return mcpIdentity{
		Role:    role,
		TokenID: tok.ID,
		OwnerID: tok.OwnerID,
		Label:   "api_token",
	}, true
}

// mcpSupportedLegacyProtocols lists the MCP revisions this server's initialize
// handshake supports. Unknown or older revisions negotiate to the latest.
var mcpSupportedLegacyProtocols = []string{
	"2024-11-05",
	"2025-03-26",
	"2025-06-18",
	"2025-11-25",
}

func mcpSupportedProtocol(version string) bool {
	for _, v := range mcpSupportedLegacyProtocols {
		if version == v {
			return true
		}
	}
	return false
}

func mcpNegotiateProtocol(req rpcRequest) string {
	if req.Method == "initialize" && len(req.Params) > 0 {
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			return params.ProtocolVersion
		}
	}
	return mcpLatestProtocol
}

func (h *MCPHandler) dispatch(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		version := mcpLatestProtocol
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) == nil && mcpSupportedProtocol(params.ProtocolVersion) {
			version = params.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    mcpServerName,
				"version": mcpServerVersion,
			},
			"instructions": "Read-only access to this LEDit installation: device groups, devices, playlists, scenes, media library, schedules, datasources/feeds and incidents. Secrets (passwords, device tokens, API tokens, sessions and user credentials) are never returned.",
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{"tools": mcpToolDefinitions()}, nil

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "tools/call requires a tool name"}
		}
		if !mcpToolExists(params.Name) {
			return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}
		}
		result, err := h.callTool(ctx, params.Name, params.Arguments)
		if err != nil {
			return mcpToolErrorResult(err.Error()), nil
		}
		return mcpToolResult(result), nil

	case "notifications/initialized", "notifications/cancelled":
		return map[string]any{}, nil

	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			return map[string]any{}, nil
		}
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
}

func mcpToolErrorResult(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": message}},
		"isError": true,
	}
}

func mcpToolResult(v any) map[string]any {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpToolErrorResult("failed to encode tool result")
	}
	return map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(b)}},
		"structuredContent": v,
	}
}

func mcpInputSchema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func mcpLimitSchema() map[string]any {
	return map[string]any{
		"type":        "integer",
		"minimum":     1,
		"maximum":     mcpMaxListLimit,
		"description": "Maximum number of items to return (default 100, max 500).",
	}
}

func mcpReadToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_device_groups",
			"description": "List LED matrix device groups with content mode, playlist bindings and device counts.",
			"inputSchema": mcpInputSchema(map[string]any{
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_devices",
			"description": "List configured LED matrix devices with non-secret settings (name, size, group, content mode, playlist bindings, liveness). Passwords, tokens and connection credentials are never returned.",
			"inputSchema": mcpInputSchema(map[string]any{
				"group_id": map[string]any{"type": "integer", "minimum": 1, "description": "Only devices in this device group."},
				"enabled":  map[string]any{"type": "boolean", "description": "Filter by enabled state."},
				"limit":    mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_playlists",
			"description": "List playlists with their enabled state, item count, items and schedule windows.",
			"inputSchema": mcpInputSchema(map[string]any{
				"enabled": map[string]any{"type": "boolean", "description": "Filter by enabled state."},
				"limit":   mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_scenes",
			"description": "List ambient scenes with enabled state, priority and TTL.",
			"inputSchema": mcpInputSchema(map[string]any{
				"enabled": map[string]any{"type": "boolean", "description": "Filter by enabled state."},
				"limit":   mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_media",
			"description": "List uploaded image and video media library entries, optionally filtered by type.",
			"inputSchema": mcpInputSchema(map[string]any{
				"type": map[string]any{
					"type":        "string",
					"enum":        []string{"all", "image", "video"},
					"description": "Media type to return (default all).",
				},
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_schedules",
			"description": "List configured schedules with their time range and enabled state.",
			"inputSchema": mcpInputSchema(map[string]any{
				"enabled": map[string]any{"type": "boolean", "description": "Filter by enabled state."},
				"limit":   mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_feeds",
			"description": "List configured datasources/feeds (Sonarr, Radarr, calendars, RSS, weather, Home Assistant, plugins, etc.) with type, id, name, sanitized URL and enabled state. Credentials and query-string secrets are never returned.",
			"inputSchema": mcpInputSchema(map[string]any{
				"type":  map[string]any{"type": "string", "description": "Optional datasource type filter (for example sonarr, calendar, rss_feed, datasource_plugin)."},
				"limit": mcpLimitSchema(),
			}),
		},
		{
			"name":        "list_incidents",
			"description": "List raised incidents (active and historical) with severity, source, status and timestamps.",
			"inputSchema": mcpInputSchema(map[string]any{
				"active": map[string]any{"type": "boolean", "description": "Filter by active state."},
				"limit":  mcpLimitSchema(),
			}),
		},
	}
}

func mcpToolDefinitions() []map[string]any {
	tools := mcpReadToolDefinitions()
	if mcpWritesEnabled() {
		tools = append(tools, mcpWriteToolDefinitions()...)
	}
	return tools
}

func mcpToolExists(name string) bool {
	for _, t := range mcpToolDefinitions() {
		if t["name"] == name {
			return true
		}
	}
	return false
}

func decodeMCPArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	return nil
}

func clampMCPLimit(limit int) int {
	if limit <= 0 {
		return mcpDefaultListLimit
	}
	if limit > mcpMaxListLimit {
		return mcpMaxListLimit
	}
	return limit
}

func (h *MCPHandler) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, error) {
	switch name {
	case "list_device_groups":
		return h.toolListDeviceGroups(ctx, rawArgs)
	case "list_devices":
		return h.toolListDevices(ctx, rawArgs)
	case "list_playlists":
		return h.toolListPlaylists(ctx, rawArgs)
	case "list_scenes":
		return h.toolListScenes(ctx, rawArgs)
	case "list_media":
		return h.toolListMedia(ctx, rawArgs)
	case "list_schedules":
		return h.toolListSchedules(ctx, rawArgs)
	case "list_feeds":
		return h.toolListFeeds(ctx, rawArgs)
	case "list_incidents":
		return h.toolListIncidents(ctx, rawArgs)
	default:
		if mcpWritesEnabled() {
			if out, handled, err := h.callWriteTool(ctx, name, rawArgs); handled {
				return out, err
			}
		}
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

func mcpTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func mcpTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func mcpJSONField(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []any{}
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return raw
	}
	return v
}

// mcpSanitizeURL strips credentials, query strings and fragments so secrets
// embedded in feed URLs (tokens, signatures, API keys) never leak.
func mcpSanitizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

type mcpDeviceGroup struct {
	ID                 int    `json:"id"`
	Name               string `json:"name"`
	Description        string `json:"description"`
	CreatedAt          string `json:"created_at"`
	ContentMode        string `json:"content_mode"`
	PlaylistID         *int   `json:"playlist_id,omitempty"`
	FallbackPlaylistID *int   `json:"fallback_playlist_id,omitempty"`
	BrightnessEnabled  bool   `json:"brightness_enabled"`
	OverlayEnabled     bool   `json:"overlay_enabled"`
	DeviceCount        int    `json:"device_count"`
}

func (h *MCPHandler) toolListDeviceGroups(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.DeviceGroup.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		slog.Warn("mcp: list_device_groups", "error", err)
		return nil, fmt.Errorf("failed to query device groups")
	}
	devices, err := h.db.DeviceSettings.Query().All(ctx)
	if err != nil {
		slog.Warn("mcp: list_device_groups devices", "error", err)
		return nil, fmt.Errorf("failed to query devices")
	}
	counts := map[int]int{}
	for _, d := range devices {
		if d.GroupID != nil {
			counts[*d.GroupID]++
		}
	}
	total := len(rows)
	limit := clampMCPLimit(args.Limit)
	if len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]mcpDeviceGroup, 0, len(rows))
	for _, g := range rows {
		out = append(out, mcpDeviceGroup{
			ID:                 g.ID,
			Name:               g.Name,
			Description:        g.Description,
			CreatedAt:          mcpTime(g.CreatedAt),
			ContentMode:        g.ContentMode,
			PlaylistID:         g.PlaylistID,
			FallbackPlaylistID: g.FallbackPlaylistID,
			BrightnessEnabled:  g.BrightnessEnabled,
			OverlayEnabled:     g.OverlayEnabled,
			DeviceCount:        counts[g.ID],
		})
	}
	return map[string]any{
		"device_groups": out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpDevice struct {
	ID                 int    `json:"id"`
	Name               string `json:"name"`
	Enabled            bool   `json:"enabled"`
	Width              int    `json:"width"`
	Height             int    `json:"height"`
	PanelCols          int    `json:"panel_cols"`
	PanelGap           int    `json:"panel_gap"`
	GroupID            *int   `json:"group_id,omitempty"`
	GroupName          string `json:"group_name"`
	ContentMode        string `json:"content_mode"`
	PlaylistID         *int   `json:"playlist_id,omitempty"`
	FallbackPlaylistID *int   `json:"fallback_playlist_id,omitempty"`
	RefreshInterval    int    `json:"refresh_interval"`
	LastSeenAt         string `json:"last_seen_at,omitempty"`
	FramesServed       int    `json:"frames_served"`
	Transport          string `json:"transport"`
	FirmwareVersion    string `json:"firmware_version,omitempty"`
	BrightnessEnabled  bool   `json:"brightness_enabled"`
	OverlayEnabled     bool   `json:"overlay_enabled"`
}

func (h *MCPHandler) toolListDevices(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		GroupID *int  `json:"group_id"`
		Enabled *bool `json:"enabled"`
		Limit   int   `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.DeviceSettings.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		slog.Warn("mcp: list_devices", "error", err)
		return nil, fmt.Errorf("failed to query devices")
	}
	groups, err := h.db.DeviceGroup.Query().All(ctx)
	if err != nil {
		slog.Warn("mcp: list_devices groups", "error", err)
		return nil, fmt.Errorf("failed to query device groups")
	}
	groupNames := map[int]string{}
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}
	matched := make([]*ent.DeviceSettings, 0, len(rows))
	for _, d := range rows {
		if args.GroupID != nil && (d.GroupID == nil || *d.GroupID != *args.GroupID) {
			continue
		}
		if args.Enabled != nil && d.Enabled != *args.Enabled {
			continue
		}
		matched = append(matched, d)
	}
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]mcpDevice, 0, len(matched))
	for _, d := range matched {
		gn := ""
		if d.GroupID != nil {
			gn = groupNames[*d.GroupID]
		}
		out = append(out, mcpDevice{
			ID:                 d.ID,
			Name:               d.Name,
			Enabled:            d.Enabled,
			Width:              d.Width,
			Height:             d.Height,
			PanelCols:          d.PanelCols,
			PanelGap:           d.PanelGap,
			GroupID:            d.GroupID,
			GroupName:          gn,
			ContentMode:        d.ContentMode,
			PlaylistID:         d.PlaylistID,
			FallbackPlaylistID: d.FallbackPlaylistID,
			RefreshInterval:    d.RefreshInterval,
			LastSeenAt:         mcpTimePtr(d.LastSeenAt),
			FramesServed:       d.FramesServed,
			Transport:          d.Transport,
			FirmwareVersion:    d.FirmwareVersion,
			BrightnessEnabled:  d.BrightnessEnabled,
			OverlayEnabled:     d.OverlayEnabled,
		})
	}
	return map[string]any{
		"devices":       out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpPlaylist struct {
	ID              int    `json:"id"`
	Name            string `json:"name"`
	Enabled         bool   `json:"enabled"`
	ItemCount       int    `json:"item_count"`
	Items           any    `json:"items"`
	ScheduleWindows any    `json:"schedule_windows"`
}

func (h *MCPHandler) toolListPlaylists(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Enabled *bool `json:"enabled"`
		Limit   int   `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Playlist.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		slog.Warn("mcp: list_playlists", "error", err)
		return nil, fmt.Errorf("failed to query playlists")
	}
	matched := make([]*ent.Playlist, 0, len(rows))
	for _, pl := range rows {
		if args.Enabled != nil && pl.Enabled != *args.Enabled {
			continue
		}
		matched = append(matched, pl)
	}
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]mcpPlaylist, 0, len(matched))
	for _, pl := range matched {
		items := mcpJSONField(pl.Items)
		count := 0
		if arr, ok := items.([]any); ok {
			count = len(arr)
		}
		out = append(out, mcpPlaylist{
			ID:              pl.ID,
			Name:            pl.Name,
			Enabled:         pl.Enabled,
			ItemCount:       count,
			Items:           items,
			ScheduleWindows: mcpJSONField(pl.ScheduleWindows),
		})
	}
	return map[string]any{
		"playlists":     out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpScene struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Priority   int    `json:"priority"`
	TTLSeconds *int   `json:"ttl_seconds,omitempty"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

func (h *MCPHandler) toolListScenes(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Enabled *bool `json:"enabled"`
		Limit   int   `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Scene.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		slog.Warn("mcp: list_scenes", "error", err)
		return nil, fmt.Errorf("failed to query scenes")
	}
	matched := make([]*ent.Scene, 0, len(rows))
	for _, sc := range rows {
		if args.Enabled != nil && sc.Enabled != *args.Enabled {
			continue
		}
		matched = append(matched, sc)
	}
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]mcpScene, 0, len(matched))
	for _, sc := range matched {
		out = append(out, mcpScene{
			ID:         sc.ID,
			Name:       sc.Name,
			Enabled:    sc.Enabled,
			Priority:   sc.Priority,
			TTLSeconds: sc.TTLSeconds,
			CreatedAt:  mcpTime(sc.CreatedAt),
			UpdatedAt:  mcpTime(sc.UpdatedAt),
		})
	}
	return map[string]any{
		"scenes":        out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpMediaItem struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Path string `json:"path"`
}

func (h *MCPHandler) toolListMedia(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Type  string `json:"type"`
		Limit int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	kind := strings.ToLower(strings.TrimSpace(args.Type))
	if kind == "" {
		kind = "all"
	}
	if kind != "all" && kind != "image" && kind != "video" {
		return nil, fmt.Errorf("type must be all, image, or video")
	}
	out := make([]mcpMediaItem, 0)
	total := 0
	if kind == "all" || kind == "image" {
		rows, err := h.db.Image.Query().Order(ent.Asc("id")).All(ctx)
		if err != nil {
			slog.Warn("mcp: list_media images", "error", err)
			return nil, fmt.Errorf("failed to query images")
		}
		total += len(rows)
		for _, img := range rows {
			out = append(out, mcpMediaItem{ID: img.ID, Type: "image", Path: img.Path})
		}
	}
	if kind == "all" || kind == "video" {
		rows, err := h.db.Video.Query().Order(ent.Asc("id")).All(ctx)
		if err != nil {
			slog.Warn("mcp: list_media videos", "error", err)
			return nil, fmt.Errorf("failed to query videos")
		}
		total += len(rows)
		for _, vid := range rows {
			out = append(out, mcpMediaItem{ID: vid.ID, Type: "video", Path: vid.Path})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].ID < out[j].ID
	})
	limit := clampMCPLimit(args.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{
		"media":         out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpSchedule struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	TimeRange string `json:"time_range"`
	Enabled   bool   `json:"enabled"`
}

func (h *MCPHandler) toolListSchedules(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Enabled *bool `json:"enabled"`
		Limit   int   `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Schedule.Query().Order(ent.Asc("id")).All(ctx)
	if err != nil {
		slog.Warn("mcp: list_schedules", "error", err)
		return nil, fmt.Errorf("failed to query schedules")
	}
	matched := make([]*ent.Schedule, 0, len(rows))
	for _, sc := range rows {
		if args.Enabled != nil && sc.Enabled != *args.Enabled {
			continue
		}
		matched = append(matched, sc)
	}
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]mcpSchedule, 0, len(matched))
	for _, sc := range matched {
		out = append(out, mcpSchedule{
			ID:        sc.ID,
			Name:      sc.Name,
			TimeRange: sc.TimeRange,
			Enabled:   sc.Enabled,
		})
	}
	return map[string]any{
		"schedules":     out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}

type mcpFeed struct {
	Type     string `json:"type"`
	ID       int    `json:"id"`
	Name     string `json:"name,omitempty"`
	URL      string `json:"url,omitempty"`
	Provider string `json:"provider,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
}

func mcpEnabled(v bool) *bool { return &v }

func mcpCollect[T any](ctx context.Context, out *[]mcpFeed, query func(context.Context) ([]T, error), fn func(T) mcpFeed) {
	rows, err := query(ctx)
	if err != nil {
		slog.Warn("mcp: list_feeds query", "error", err)
		return
	}
	for _, r := range rows {
		*out = append(*out, fn(r))
	}
}

func (h *MCPHandler) toolListFeeds(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Type  string `json:"type"`
		Limit int    `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	feeds := make([]mcpFeed, 0)

	// Token/URL datasources. Only the URL (sanitized) is exposed, never tokens.
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Sonarr, error) { return h.db.Sonarr.Query().All(ctx) }, func(r *ent.Sonarr) mcpFeed {
		return mcpFeed{Type: "sonarr", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Radarr, error) { return h.db.Radarr.Query().All(ctx) }, func(r *ent.Radarr) mcpFeed {
		return mcpFeed{Type: "radarr", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.F1, error) { return h.db.F1.Query().All(ctx) }, func(r *ent.F1) mcpFeed {
		return mcpFeed{Type: "f1", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Weather, error) { return h.db.Weather.Query().All(ctx) }, func(r *ent.Weather) mcpFeed {
		return mcpFeed{Type: "weather", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.HomeAssistant, error) { return h.db.HomeAssistant.Query().All(ctx) }, func(r *ent.HomeAssistant) mcpFeed {
		return mcpFeed{Type: "home_assistant", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Untappd, error) { return h.db.Untappd.Query().All(ctx) }, func(r *ent.Untappd) mcpFeed {
		return mcpFeed{Type: "untappd", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Crypto, error) { return h.db.Crypto.Query().All(ctx) }, func(r *ent.Crypto) mcpFeed {
		return mcpFeed{Type: "crypto", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Stock, error) { return h.db.Stock.Query().All(ctx) }, func(r *ent.Stock) mcpFeed {
		return mcpFeed{Type: "stock", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Jellyfin, error) { return h.db.Jellyfin.Query().All(ctx) }, func(r *ent.Jellyfin) mcpFeed {
		return mcpFeed{Type: "jellyfin", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Immich, error) { return h.db.Immich.Query().All(ctx) }, func(r *ent.Immich) mcpFeed {
		return mcpFeed{Type: "immich", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Qbittorrent, error) { return h.db.Qbittorrent.Query().All(ctx) }, func(r *ent.Qbittorrent) mcpFeed {
		return mcpFeed{Type: "qbittorrent", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Sabnzbd, error) { return h.db.Sabnzbd.Query().All(ctx) }, func(r *ent.Sabnzbd) mcpFeed {
		return mcpFeed{Type: "sabnzbd", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Overseerr, error) { return h.db.Overseerr.Query().All(ctx) }, func(r *ent.Overseerr) mcpFeed {
		return mcpFeed{Type: "overseerr", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.UptimeKuma, error) { return h.db.UptimeKuma.Query().All(ctx) }, func(r *ent.UptimeKuma) mcpFeed {
		return mcpFeed{Type: "uptime_kuma", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Speedtest, error) { return h.db.Speedtest.Query().All(ctx) }, func(r *ent.Speedtest) mcpFeed {
		return mcpFeed{Type: "speedtest", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.AdGuard, error) { return h.db.AdGuard.Query().All(ctx) }, func(r *ent.AdGuard) mcpFeed {
		return mcpFeed{Type: "adguard", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Frigate, error) { return h.db.Frigate.Query().All(ctx) }, func(r *ent.Frigate) mcpFeed {
		return mcpFeed{Type: "frigate", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Zigbee2MQTT, error) { return h.db.Zigbee2MQTT.Query().All(ctx) }, func(r *ent.Zigbee2MQTT) mcpFeed {
		return mcpFeed{Type: "zigbee2mqtt", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Transmission, error) { return h.db.Transmission.Query().All(ctx) }, func(r *ent.Transmission) mcpFeed {
		return mcpFeed{Type: "transmission", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Proxmox, error) { return h.db.Proxmox.Query().All(ctx) }, func(r *ent.Proxmox) mcpFeed {
		return mcpFeed{Type: "proxmox", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Waste, error) { return h.db.Waste.Query().All(ctx) }, func(r *ent.Waste) mcpFeed {
		return mcpFeed{Type: "waste", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.AirQuality, error) { return h.db.AirQuality.Query().All(ctx) }, func(r *ent.AirQuality) mcpFeed {
		return mcpFeed{Type: "air_quality", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Parcel, error) { return h.db.Parcel.Query().All(ctx) }, func(r *ent.Parcel) mcpFeed {
		return mcpFeed{Type: "parcel", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.GitHub, error) { return h.db.GitHub.Query().All(ctx) }, func(r *ent.GitHub) mcpFeed {
		return mcpFeed{Type: "github", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.PiHole, error) { return h.db.PiHole.Query().All(ctx) }, func(r *ent.PiHole) mcpFeed {
		return mcpFeed{Type: "pihole", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.SunMoon, error) { return h.db.SunMoon.Query().All(ctx) }, func(r *ent.SunMoon) mcpFeed {
		return mcpFeed{Type: "sunmoon", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Transit, error) { return h.db.Transit.Query().All(ctx) }, func(r *ent.Transit) mcpFeed {
		return mcpFeed{Type: "transit", ID: r.ID, URL: mcpSanitizeURL(r.URL), Provider: string(r.Provider)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Uptime, error) { return h.db.Uptime.Query().All(ctx) }, func(r *ent.Uptime) mcpFeed {
		return mcpFeed{Type: "uptime", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.GenericAPI, error) { return h.db.GenericAPI.Query().All(ctx) }, func(r *ent.GenericAPI) mcpFeed {
		return mcpFeed{Type: "generic_api", ID: r.ID, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Sports, error) { return h.db.Sports.Query().All(ctx) }, func(r *ent.Sports) mcpFeed {
		return mcpFeed{Type: "sports", ID: r.ID, URL: mcpSanitizeURL(r.URL), Provider: string(r.Provider)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.NowPlayingSource, error) {
		return h.db.NowPlayingSource.Query().All(ctx)
	}, func(r *ent.NowPlayingSource) mcpFeed {
		return mcpFeed{Type: "now_playing_source", ID: r.ID, Name: r.Name, URL: mcpSanitizeURL(r.URL), Provider: string(r.Provider)}
	})

	// Named URL datasources.
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Calendar, error) { return h.db.Calendar.Query().All(ctx) }, func(r *ent.Calendar) mcpFeed {
		return mcpFeed{Type: "calendar", ID: r.ID, Name: r.Name, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.GoogleCalendar, error) { return h.db.GoogleCalendar.Query().All(ctx) }, func(r *ent.GoogleCalendar) mcpFeed {
		return mcpFeed{Type: "google_calendar", ID: r.ID, Name: r.Name, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.RssFeed, error) { return h.db.RssFeed.Query().All(ctx) }, func(r *ent.RssFeed) mcpFeed {
		return mcpFeed{Type: "rss_feed", ID: r.ID, Name: r.Name, URL: mcpSanitizeURL(r.URL)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.NewsFeed, error) { return h.db.NewsFeed.Query().All(ctx) }, func(r *ent.NewsFeed) mcpFeed {
		return mcpFeed{Type: "news_feed", ID: r.ID, Name: r.Name, URL: mcpSanitizeURL(r.URL)}
	})

	// Named / enabled non-URL datasources.
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Countdown, error) { return h.db.Countdown.Query().All(ctx) }, func(r *ent.Countdown) mcpFeed {
		return mcpFeed{Type: "countdown", ID: r.ID, Name: r.Name, Enabled: mcpEnabled(r.Enabled)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.AIDigest, error) { return h.db.AIDigest.Query().All(ctx) }, func(r *ent.AIDigest) mcpFeed {
		return mcpFeed{Type: "ai_digest", ID: r.ID, Name: r.Name, Enabled: mcpEnabled(r.Enabled)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.MatrixLayout, error) { return h.db.MatrixLayout.Query().All(ctx) }, func(r *ent.MatrixLayout) mcpFeed {
		return mcpFeed{Type: "matrix_layout", ID: r.ID, Name: r.Name, Enabled: mcpEnabled(r.Enabled)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.Composition, error) { return h.db.Composition.Query().All(ctx) }, func(r *ent.Composition) mcpFeed {
		return mcpFeed{Type: "composition", ID: r.ID, Name: r.Name, Enabled: mcpEnabled(r.Enabled)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.PixelArt, error) { return h.db.PixelArt.Query().All(ctx) }, func(r *ent.PixelArt) mcpFeed {
		return mcpFeed{Type: "pixel_art", ID: r.ID, Name: r.Name, Enabled: mcpEnabled(r.Enabled)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.TextSlide, error) { return h.db.TextSlide.Query().All(ctx) }, func(r *ent.TextSlide) mcpFeed {
		return mcpFeed{Type: "text_slide", ID: r.ID, Name: mcpTruncate(r.Content, 64)}
	})
	mcpCollect(ctx, &feeds, func(ctx context.Context) ([]*ent.DatasourcePlugin, error) {
		return h.db.DatasourcePlugin.Query().All(ctx)
	}, func(r *ent.DatasourcePlugin) mcpFeed {
		return mcpFeed{Type: "datasource_plugin", ID: r.ID, Name: r.Name, Kind: string(r.Kind), Enabled: mcpEnabled(r.Enabled)}
	})

	typeFilter := strings.ToLower(strings.TrimSpace(args.Type))
	matched := make([]mcpFeed, 0, len(feeds))
	for _, f := range feeds {
		if typeFilter != "" && f.Type != typeFilter {
			continue
		}
		matched = append(matched, f)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Type != matched[j].Type {
			return matched[i].Type < matched[j].Type
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return map[string]any{
		"feeds":         matched,
		"count":         len(matched),
		"total_matched": total,
	}, nil
}

func mcpTruncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

type mcpIncident struct {
	ID          int    `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	Severity    string `json:"severity"`
	Source      string `json:"source"`
	Active      bool   `json:"active"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	ResolvedAt  string `json:"resolved_at,omitempty"`
	ExpiresAt   string `json:"expires_at"`
}

func (h *MCPHandler) toolListIncidents(ctx context.Context, rawArgs json.RawMessage) (any, error) {
	var args struct {
		Active *bool `json:"active"`
		Limit  int   `json:"limit"`
	}
	if err := decodeMCPArgs(rawArgs, &args); err != nil {
		return nil, err
	}
	rows, err := h.db.Incident.Query().Order(ent.Desc("created_at")).All(ctx)
	if err != nil {
		slog.Warn("mcp: list_incidents", "error", err)
		return nil, fmt.Errorf("failed to query incidents")
	}
	matched := make([]*ent.Incident, 0, len(rows))
	for _, inc := range rows {
		if args.Active != nil && inc.Active != *args.Active {
			continue
		}
		matched = append(matched, inc)
	}
	total := len(matched)
	limit := clampMCPLimit(args.Limit)
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out := make([]mcpIncident, 0, len(matched))
	for _, inc := range matched {
		out = append(out, mcpIncident{
			ID:          inc.ID,
			Fingerprint: inc.Fingerprint,
			Title:       inc.Title,
			Message:     inc.Message,
			Severity:    inc.Severity,
			Source:      inc.Source,
			Active:      inc.Active,
			CreatedAt:   mcpTime(inc.CreatedAt),
			UpdatedAt:   mcpTime(inc.UpdatedAt),
			ResolvedAt:  mcpTimePtr(inc.ResolvedAt),
			ExpiresAt:   mcpTime(inc.ExpiresAt),
		})
	}
	return map[string]any{
		"incidents":     out,
		"count":         len(out),
		"total_matched": total,
	}, nil
}
