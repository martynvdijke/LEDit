package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// mcpWritesEnabled is the opt-in gate for every mutating MCP tool. Read-only
// tools remain available regardless of this flag.
func mcpWritesEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MCP_WRITES"))) {
	case "1", "true", "yes", "enabled":
		return true
	default:
		return false
	}
}

// decodeMCPStrict decodes tool arguments rejecting unknown fields and trailing
// values so malformed or unexpected input never silently mutates anything.
func decodeMCPStrict(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid tool arguments: %v", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("invalid tool arguments: unexpected trailing data")
	}
	return nil
}

func mcpForbidden(err error) bool {
	return err != nil && strings.Contains(err.Error(), "forbidden")
}

// mcpRequireAdmin enforces the operator/admin role for mutations.
func mcpRequireAdmin(ctx context.Context) error {
	id, ok := mcpIdentityFromContext(ctx)
	if !ok {
		return fmt.Errorf("unauthorized")
	}
	if id.Role != "admin" {
		return fmt.Errorf("forbidden: admin role required")
	}
	return nil
}

// mcpRequireViewer allows both viewer and admin for read-only helpers.
func mcpRequireViewer(ctx context.Context) error {
	id, ok := mcpIdentityFromContext(ctx)
	if !ok {
		return fmt.Errorf("unauthorized")
	}
	if id.Role != "admin" && id.Role != "viewer" {
		return fmt.Errorf("forbidden")
	}
	return nil
}

// mcpWriteToolKinds marks whether a gated tool is mutating. A missing entry is
// treated as mutating (fail closed).
var mcpReadOnlyWriteTools = map[string]bool{
	"list_alarms":              true,
	"get_alarm":                true,
	"get_playlist":             true,
	"get_scene":                true,
	"get_schedule":             true,
	"list_event_rules":         true,
	"get_event_rule":           true,
	"get_device":               true,
	"get_device_group":         true,
	"list_text_slides":         true,
	"get_text_slide":           true,
	"list_countdowns":          true,
	"get_countdown":            true,
	"list_ai_digests":          true,
	"get_ai_digest":            true,
	"list_qrcodes":             true,
	"get_qrcode":               true,
	"list_now_playing_sources": true,
	"get_now_playing_source":   true,
	"list_greetings":           true,
	"get_greeting":             true,
	"list_input_bindings":      true,
	"get_input_binding":        true,
	"list_themes":              true,
	"get_theme":                true,
	"list_effects":             true,
	"get_effect":               true,
	"list_compositions":        true,
	"get_composition":          true,
	"list_layouts":             true,
	"get_layout":               true,
	"list_matrix_layouts":      true,
	"get_matrix_layout":        true,
}

func (h *MCPHandler) callWriteTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool, error) {
	fn, ok := mcpWriteToolFuncs[name]
	if !ok {
		return nil, false, nil
	}
	if mcpReadOnlyWriteTools[name] {
		if err := mcpRequireViewer(ctx); err != nil {
			return nil, true, err
		}
	} else {
		if err := mcpRequireAdmin(ctx); err != nil {
			return nil, true, err
		}
	}
	out, err := fn(h, ctx, rawArgs)
	return out, true, err
}

func (h *MCPHandler) server(ctx context.Context) *Server {
	if h.srv != nil {
		return h.srv
	}
	return &Server{DB: h.db, Ctx: ctx}
}

func mcpJSONValue(raw json.RawMessage) any {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	return v
}

func mcpJSONString(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fallback
	}
	return string(b)
}
