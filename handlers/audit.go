package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"ledit/ent"
	"ledit/ent/apitoken"
	"ledit/ent/auditlog"
)

// ctxAuditRecorded marks a request whose audit event was already written by an
// explicit handler. The fallback middleware then skips it to avoid duplicates.
const (
	ctxAuditRecorded = "audit_recorded"
	ctxWebhookAuth   = "webhook_authenticated"
)

// auditEvent is the in-process description of one audit row. Handlers fill the
// business fields; the shared writer resolves actor/IP/request fields and
// redacts metadata.
type auditEvent struct {
	ActorType     string
	ActorID       string
	ActorUsername string
	ActorRole     string
	AuthMethod    string
	Action        string
	EntityType    string
	EntityID      string
	Summary       string
	Metadata      map[string]any
	Outcome       string
	HTTPStatus    int
}

// auditSpec maps a concrete route template + method to a stable semantic
// action/entity for the fallback middleware. Rich business context is added by
// explicit audit calls in the handler itself.
type auditSpec struct {
	action     string
	entityType string
}

var semanticAuditRoutes = map[string]auditSpec{
	"POST /setup":                                       {"auth.setup", "user"},
	"POST /login":                                       {"auth.login", "user"},
	"GET /logout":                                       {"auth.logout", "user"},
	"POST /forgot-password":                             {"auth.password.reset_request", "user"},
	"POST /reset-password":                              {"auth.password.reset", "user"},
	"GET /api/auth/oidc/login":                          {"auth.oidc.login.start", "user"},
	"GET /api/auth/oidc/callback":                       {"auth.oidc.login", "user"},
	"GET /api/auth/oidc/logout":                         {"auth.logout", "user"},
	"POST /api/auth/mobile/exchange":                    {"auth.mobile.exchange", "user"},
	"POST /auth/device/start":                           {"auth.device.start", "device"},
	"POST /auth/device/poll":                            {"auth.device.poll", "device"},
	"POST /auth/device/approve":                         {"auth.device.approve", "device"},
	"POST /auth/device/deny":                            {"auth.device.deny", "device"},
	"POST /settings/account/delete":                     {"account.delete", "user"},
	"DELETE /api/v1/me":                                 {"account.delete", "user"},
	"GET /api/v1/me/export":                             {"account.export", "user"},
	"POST /admin/password":                              {"auth.password.change", "user"},
	"POST /api/v1/feed/next":                            {"feed.next", "feed"},
	"POST /api/v1/feed/pause":                           {"feed.pause", "feed"},
	"POST /api/v1/feed/resume":                          {"feed.resume", "feed"},
	"POST /api/v1/feed/alarm/dismiss":                   {"feed.alarm.dismiss", "feed"},
	"POST /api/v1/incidents/:id/resolve":                {"incident.resolve", "incident"},
	"POST /api/v1/scenes/:id/preview":                   {"scene.preview", "scene"},
	"POST /api/v1/devices/:id/brightness":               {"device.brightness", "device"},
	"POST /api/v1/devices/:id/select":                   {"device.select", "device"},
	"POST /api/v1/devices/:id/message":                  {"device.message", "device"},
	"POST /api/v1/eventrules/:id/simulate":              {"eventrule.simulate", "eventrule"},
	"POST /api/v1/control/execute":                      {"control.execute", "control"},
	"POST /api/v1/guest/photo/:id/approve":              {"guest_photo.approve", "guest_photo"},
	"POST /api/v1/guest/photo/:id/reject":               {"guest_photo.reject", "guest_photo"},
	"POST /api/v1/device/discovery/:fingerprint/enroll": {"device.enroll", "device"},
	"POST /api/v1/device/discovery/:fingerprint/cancel": {"device.enroll.cancel", "device"},
	"POST /api/v1/timelapse/export":                     {"timelapse.export", "timelapse"},
	"POST /admin/api/timelapse/export":                  {"timelapse.export", "timelapse"},
	"POST /api/pixelart/:id/publish":                    {"pixelart.publish", "pixelart"},
	"POST /api/v1/push/devices":                         {"push.device.register", "push_device"},
	"DELETE /api/v1/push/devices":                       {"push.device.unregister", "push_device"},
	"GET /eink/toggle":                                  {"eink.toggle", "settings"},
	"GET /admin/eink/toggle":                            {"eink.toggle", "settings"},
	"POST /admin/settings/logs":                         {"log_settings.update", "log_settings"},
	"POST /admin/settings/email":                        {"email_settings.update", "email_settings"},
	"POST /admin/settings/ai":                           {"ai_settings.update", "ai_settings"},
	"POST /admin/settings/ai/test":                      {"ai_settings.test", "ai_settings"},
	"POST /admin/settings/alerts":                       {"alert_settings.update", "alert_settings"},
	"POST /admin/settings/alerts/test":                  {"alert_settings.test", "alert_settings"},
	"POST /admin/settings/umami":                        {"umami_settings.update", "umami_settings"},
	"POST /admin/webhook":                               {"webhook_settings.update", "webhook_settings"},
	"POST /admin/mqtt":                                  {"mqtt_settings.update", "mqtt_settings"},
	"POST /admin/telegram":                              {"telegram_settings.update", "telegram_settings"},
	"POST /admin/telegram/test":                         {"telegram_settings.test", "telegram_settings"},
	"PUT /admin/api/outbound/settings":                  {"outbound_settings.update", "outbound_settings"},
	"POST /admin/api/outbound/webhooks":                 {"outbound_webhook.create", "outbound_webhook"},
	"DELETE /admin/api/outbound/webhooks/:id":           {"outbound_webhook.delete", "outbound_webhook"},
	"POST /admin/api/outbound/webhooks/:id/test":        {"outbound_webhook.test", "outbound_webhook"},
	"POST /admin/api/backup/import":                     {"backup.import", "backup"},
	"POST /admin/api/artifacts/import":                  {"artifact.import", "artifact"},
	"POST /admin/artifacts/import":                      {"artifact.import", "artifact"},
	"POST /admin/artifacts/catalog/install":             {"artifact.install", "artifact"},
	"POST /admin/incidents/resolve":                     {"incident.resolve", "incident"},
	"POST /admin/incidents/resolve-all":                 {"incident.resolve_all", "incident"},
	"POST /admin/incidents/test":                        {"incident.test", "incident"},
	"POST /admin/firmware/releases":                     {"firmware_release.create", "firmware_release"},
	"POST /admin/firmware/releases/:id/delete":          {"firmware_release.delete", "firmware_release"},
	"POST /admin/firmware/settings":                     {"firmware_settings.update", "firmware"},
	"POST /admin/api-tokens":                            {"token.create", "api_token"},
	"POST /admin/api-tokens/:id/revoke":                 {"token.revoke", "api_token"},
	"POST /admin/api-tokens/:id/rotate":                 {"token.rotate", "api_token"},
	"POST /admin/api/guest-remotes":                     {"guest_token.create", "guest_token"},
	"POST /admin/api/guest-remotes/:id/revoke":          {"guest_token.revoke", "guest_token"},
	"DELETE /admin/api/guest-remotes/:id":               {"guest_token.delete", "guest_token"},
	"POST /admin/api/users":                             {"user.create", "user"},
	"DELETE /admin/api/users/:id":                       {"user.delete", "user"},
	"POST /admin/api/users/:id/role":                    {"user.role.update", "user"},
	"POST /admin/api/users/:id/password":                {"user.password.reset", "user"},
	"POST /admin/api/groups":                            {"group.create", "group"},
	"DELETE /admin/api/groups/:id":                      {"group.delete", "group"},
	"POST /admin/api/groups/:id/members":                {"group.member.add", "group"},
	"DELETE /admin/api/groups/:id/members/:deviceId":    {"group.member.remove", "group"},
	"POST /api/feed/priority":                           {"feed.priority", "feed"},
	"POST /api/webhook/notify":                          {"webhook.notify", "webhook"},
	"POST /api/incident":                                {"incident.ingest", "incident"},
	"POST /api/v1/guest/pause":                          {"guest.feed.pause", "feed"},
	"POST /api/v1/guest/resume":                         {"guest.feed.resume", "feed"},
	"POST /api/v1/guest/next":                           {"guest.feed.next", "feed"},
	"POST /api/v1/guest/message":                        {"guest.message.send", "feed"},
	"POST /api/v1/guest/photo":                          {"guest.photo.upload", "guest_photo"},
}

// auditRouteKey identifies a route for lookups. Gin's FullPath is the route
// template (with :params), which is exactly what we want.
func auditRouteKey(method, route string) string {
	return method + " " + route
}

// isStateChangingRequest reports whether the request should be audited even
// though it uses GET (logout links, OIDC callback/logout, legacy eink toggle).
func isStateChangingRequest(method, route, path string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		switch route {
		case "/logout", "/api/auth/oidc/callback", "/api/auth/oidc/logout", "/api/auth/oidc/login",
			"/eink/toggle", "/admin/eink/toggle":
			return true
		}
		return path == "/eink/toggle"
	}
	return true
}

// AuditMiddleware is the safe fallback: after the response it writes a generic
// audit row for every mutating request (or state-changing GET) that did not
// already record an explicit event. It never reads or stores request bodies.
func (s *Server) AuditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		route := c.FullPath()
		method := c.Request.Method
		if !isStateChangingRequest(method, route, c.Request.URL.Path) {
			return
		}
		if c.GetBool(ctxAuditRecorded) {
			return
		}
		if s == nil || s.DB == nil {
			return
		}

		key := auditRouteKey(method, route)
		spec, ok := semanticAuditRoutes[key]
		action := spec.action
		entityType := spec.entityType
		if !ok {
			action, entityType = deriveAuditAction(method, route)
		}
		entityID := auditEntityID(c)
		status := c.Writer.Status()
		outcome := auditOutcomeForStatus(status)

		ev := auditEvent{
			Action:     action,
			EntityType: entityType,
			EntityID:   entityID,
			Outcome:    outcome,
			Metadata: map[string]any{
				"method":   method,
				"route":    route,
				"path":     c.Request.URL.Path,
				"status":   status,
				"params":   auditRouteParams(c),
				"fallback": true,
			},
		}
		if route == "" {
			ev.Metadata["route"] = c.Request.URL.Path
		}
		s.recordAudit(c, ev)
	}
}

// auditRouteParams returns route params except ones that look like credentials.
func auditRouteParams(c *gin.Context) map[string]string {
	out := map[string]string{}
	for _, p := range c.Params {
		k := strings.ToLower(p.Key)
		if isSensitiveAuditKey(k) || k == "token" || k == "secret" || k == "code" {
			continue
		}
		out[p.Key] = p.Value
	}
	return out
}

func auditEntityID(c *gin.Context) string {
	for _, key := range []string{"id", "fingerprint", "deviceId"} {
		if v := c.Param(key); v != "" {
			return v
		}
	}
	return ""
}

func auditOutcomeForStatus(status int) string {
	switch {
	case status >= 200 && status < 400:
		return "success"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "denied"
	default:
		return "failure"
	}
}

// deriveAuditAction turns a route template into a stable dotted action and an
// entity type so the fallback never produces an empty action.
func deriveAuditAction(method, route string) (action, entityType string) {
	if route == "" {
		route = "/"
	}
	segs := strings.Split(strings.Trim(route, "/"), "/")
	// Drop leading API/admin namespace segments.
	for len(segs) > 0 {
		switch segs[0] {
		case "admin", "api", "v1", "v2":
			segs = segs[1:]
		default:
			goto trimmed
		}
	}
trimmed:
	if len(segs) == 0 {
		return "http." + strings.ToLower(method) + ".root", "system"
	}
	// Pick the first static resource segment as the entity; skip leading
	// param segments.
	first := ""
	for _, seg := range segs {
		if seg == "" || strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "*") {
			continue
		}
		first = seg
		break
	}
	if first == "" {
		first = "system"
	}
	entityType = singularAuditEntity(first)

	last := segs[len(segs)-1]
	if strings.HasPrefix(last, ":") || strings.HasPrefix(last, "*") {
		last = ""
	}
	// Remove a trailing "new"/"edit" page marker to the semantic verb.
	if last == "new" {
		return entityType + ".create", entityType
	}
	if last == "edit" {
		return entityType + ".update", entityType
	}
	if verb, ok := auditVerbForSegment(last); ok {
		return entityType + "." + verb, entityType
	}
	// A sub-resource after a param (e.g. /users/:id/role) becomes
	// "<entity>.<subresource>.update" / ".create".
	if last != "" && last != first && len(segs) > 1 {
		sub := singularAuditEntity(last)
		verb := auditMethodVerb(method)
		if method == http.MethodPost {
			verb = "update"
		}
		return entityType + "." + sub + "." + verb, entityType
	}
	return entityType + "." + auditMethodVerb(method), entityType
}

func auditMethodVerb(method string) string {
	switch method {
	case http.MethodPost:
		return "create"
	case http.MethodPut, http.MethodPatch:
		return "update"
	case http.MethodDelete:
		return "delete"
	default:
		return strings.ToLower(method)
	}
}

func auditVerbForSegment(seg string) (string, bool) {
	switch seg {
	case "delete", "remove":
		return "delete", true
	case "revoke":
		return "revoke", true
	case "rotate":
		return "rotate", true
	case "approve":
		return "approve", true
	case "reject":
		return "reject", true
	case "resolve":
		return "resolve", true
	case "resolve-all":
		return "resolve_all", true
	case "test":
		return "test", true
	case "duplicate":
		return "duplicate", true
	case "default":
		return "set_default", true
	case "assign":
		return "assign", true
	case "refresh":
		return "refresh", true
	case "install":
		return "install", true
	case "import":
		return "import", true
	case "export":
		return "export", true
	case "publish":
		return "publish", true
	case "generate":
		return "generate", true
	case "refine":
		return "refine", true
	case "simulate":
		return "simulate", true
	case "preview":
		return "preview", true
	case "toggle":
		return "toggle", true
	case "pause":
		return "pause", true
	case "resume":
		return "resume", true
	case "next":
		return "next", true
	case "priority":
		return "priority", true
	case "enroll":
		return "enroll", true
	case "cancel":
		return "cancel", true
	case "dismiss":
		return "dismiss", true
	case "fetch":
		return "fetch", true
	case "test-connection":
		return "test", true
	case "health":
		return "health", true
	case "members":
		return "member.update", true
	case "role":
		return "role.update", true
	case "password":
		return "password.reset", true
	case "settings":
		return "settings.update", true
	case "status":
		return "status.update", true
	case "select":
		return "select", true
	case "brightness":
		return "brightness", true
	case "message":
		return "message", true
	case "execute":
		return "execute", true
	}
	return "", false
}

func singularAuditEntity(seg string) string {
	if seg == "" {
		return "system"
	}
	// Normalize path segments to snake_case-ish identifiers.
	seg = strings.ToLower(seg)
	seg = strings.ReplaceAll(seg, "-", "_")
	switch seg {
	case "settings":
		return "settings"
	case "status":
		return "status"
	case "firmware":
		return "firmware"
	case "logs":
		return "log"
	case "users":
		return "user"
	case "api_tokens":
		return "api_token"
	case "guest_remotes":
		return "guest_token"
	case "timelapse":
		return "timelapse"
	case "pixelarts":
		return "pixelart"
	case "pixelart":
		return "pixelart"
	case "nowplaying":
		return "now_playing_source"
	case "now_playing":
		return "now_playing_source"
	case "matrixlayouts":
		return "matrix_layout"
	case "input_bindings":
		return "input_binding"
	case "textslides":
		return "text_slide"
	case "aidigests":
		return "ai_digest"
	case "eventrules":
		return "eventrule"
	case "datasources":
		return "datasource"
	case "qrcodes":
		return "qrcode"
	case "compositions":
		return "composition"
	case "layouts":
		return "layout"
	case "alarms":
		return "alarm"
	case "scenes":
		return "scene"
	case "playlists":
		return "playlist"
	case "devices":
		return "device"
	case "groups":
		return "group"
	case "themes":
		return "theme"
	case "effects":
		return "effect"
	case "schedules":
		return "schedule"
	case "greetings":
		return "greeting"
	case "plugins":
		return "plugin"
	case "firmware_releases":
		return "firmware_release"
	case "guest_photos":
		return "guest_photo"
	case "inbound":
		return "inbound"
	case "outbound":
		return "outbound"
	case "webhooks":
		return "outbound_webhook"
	case "backup":
		return "backup"
	case "artifacts":
		return "artifact"
	case "incidents":
		return "incident"
	case "alerts":
		return "alert"
	case "email":
		return "email_settings"
	case "ai":
		return "ai_settings"
	case "umami":
		return "umami_settings"
	case "webhook":
		return "webhook_settings"
	case "mqtt":
		return "mqtt_settings"
	case "telegram":
		return "telegram_settings"
	case "push":
		return "push_device"
	}
	if strings.HasSuffix(seg, "s") && len(seg) > 3 {
		return strings.TrimSuffix(seg, "s")
	}
	return seg
}

// trustedProxiesFromEnv parses LEDIT_TRUSTED_PROXIES (comma-separated IPs or
// CIDRs, or "all"/"*"). Defaults to loopback only so arbitrary X-Forwarded-For
// headers from the internet are not trusted.
func trustedProxiesFromEnv() []string {
	raw := strings.TrimSpace(os.Getenv("LEDIT_TRUSTED_PROXIES"))
	if raw == "" {
		return []string{"127.0.0.1", "::1"}
	}
	if raw == "*" || strings.EqualFold(raw, "all") {
		return []string{"0.0.0.0/0", "::/0"}
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// Accept IPs and CIDRs; net.ParseIP validates plain addresses.
		if strings.Contains(p, "/") {
			if _, _, err := net.ParseCIDR(p); err == nil {
				out = append(out, p)
			}
			continue
		}
		if ip := net.ParseIP(p); ip != nil {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{"127.0.0.1", "::1"}
	}
	return out
}

// auditClientIP returns the client address using Gin's trusted-proxy-aware
// ClientIP (configured from LEDIT_TRUSTED_PROXIES), falling back to the
// request remote address.
func (s *Server) auditClientIP(c *gin.Context) string {
	if ip := strings.TrimSpace(c.ClientIP()); ip != "" {
		return truncateAudit(ip, 100)
	}
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err == nil {
		return truncateAudit(host, 100)
	}
	return truncateAudit(c.Request.RemoteAddr, 100)
}

// resolveAuditActor identifies the caller from the session, guest token, API
// token or local-auth-disabled mode. Snapshots are strings so they survive
// account renames/deletions.
func (s *Server) resolveAuditActor(c *gin.Context) (actorType, actorID, username, role, authMethod string) {
	// Machine webhook authentication.
	if v, ok := c.Get(ctxWebhookAuth); ok {
		if okBool, _ := v.(bool); okBool {
			return "system", "", "webhook", "", "webhook"
		}
	}
	// Guest token (guest remote / photo / embed surfaces).
	if tok := currentGuestToken(c); tok != nil {
		label := tok.Label
		if label == "" {
			label = "guest"
		}
		return "guest", strconv.Itoa(tok.ID), "guest:" + label, "", "guest"
	}

	// Web session cookie.
	if s.DB != nil {
		if cookie, err := c.Cookie("session"); err == nil && cookie != "" {
			if sd, ok := lookupSession(s.DB, cookie); ok {
				at := "user"
				if sd.Role == "admin" {
					at = "admin"
				}
				return at, strconv.Itoa(sd.UserID), sd.Username, sd.Role, "session"
			}
		}
	}

	// Bearer API token (set by RequireAdmin/APITokenMiddleware, or looked up).
	authHeader := c.GetHeader("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		secret := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if secret != "" && s.DB != nil {
			if tok, err := s.DB.ApiToken.Query().
				Where(apitoken.TokenHashEQ(hashAPIToken(secret))).
				Only(c.Request.Context()); err == nil && tok.RevokedAt == nil &&
				(tok.ExpiresAt == nil || tok.ExpiresAt.After(time.Now())) {
				name := tok.Name
				if name == "" {
					name = "api-token"
				}
				return "api_token", strconv.Itoa(tok.ID), name, string(tok.Role), "bearer"
			}
		}
		// Invalid/expired bearer: keep the auth method attempt visible.
		return "anonymous", "", "", "", "bearer"
	}
	if v, ok := c.Get(ctxAPITokenID); ok {
		if id, ok := v.(int); ok && id > 0 {
			role := ""
			if rv, ok := c.Get(ctxAPITokenRole); ok {
				if rs, ok := rv.(string); ok {
					role = rs
				}
			}
			return "api_token", strconv.Itoa(id), "api-token", role, "bearer"
		}
	}

	// Auth disabled (local/loopback single-admin mode).
	if !authEnabled {
		return "admin", "0", "local", "admin", "loopback"
	}
	return "anonymous", "", "", "", "none"
}

// recordAudit writes one audit row and, when called from an explicit handler,
// marks the request as already audited so the fallback middleware skips it.
func (s *Server) recordAudit(c *gin.Context, ev auditEvent) {
	if s == nil || s.DB == nil || c == nil {
		return
	}
	c.Set(ctxAuditRecorded, true)

	actorType, actorID, username, role, authMethod := s.resolveAuditActor(c)
	if ev.ActorType != "" {
		actorType = ev.ActorType
	}
	if ev.ActorID != "" {
		actorID = ev.ActorID
	}
	if ev.ActorUsername != "" {
		username = ev.ActorUsername
	}
	if ev.ActorRole != "" {
		role = ev.ActorRole
	}
	if ev.AuthMethod != "" {
		authMethod = ev.AuthMethod
	}

	status := c.Writer.Status()
	if ev.HTTPStatus > 0 {
		status = ev.HTTPStatus
	}
	outcome := ev.Outcome
	if outcome == "" {
		outcome = auditOutcomeForStatus(status)
	}

	metadata := ev.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	if _, ok := metadata["method"]; !ok && c.Request != nil {
		metadata["method"] = c.Request.Method
	}
	if _, ok := metadata["route"]; !ok && c.FullPath() != "" {
		metadata["route"] = c.FullPath()
	}
	if _, ok := metadata["status"]; !ok {
		metadata["status"] = status
	}
	clean := sanitizeAuditMetadata(metadata)
	metaBytes, err := json.Marshal(clean)
	if err != nil {
		metaBytes = []byte("{}")
	}
	if len(metaBytes) > 8192 {
		metaBytes = []byte(`{"truncated":true}`)
	}

	summary := ev.Summary
	if summary == "" {
		who := username
		if who == "" {
			who = actorType
		}
		summary = strings.TrimSpace(fmt.Sprintf("%s %s", who, ev.Action))
		if ev.EntityType != "" {
			summary += " " + ev.EntityType
			if ev.EntityID != "" {
				summary += " #" + ev.EntityID
			}
		}
	}

	userAgent := ""
	if c.Request != nil {
		userAgent = c.Request.UserAgent()
	}

	_, err = s.DB.AuditLog.Create().
		SetCreatedAt(time.Now().UTC()).
		SetActorType(truncateAudit(actorType, 64)).
		SetActorID(truncateAudit(actorID, 128)).
		SetActorUsername(truncateAudit(username, 128)).
		SetActorRole(truncateAudit(role, 64)).
		SetAuthMethod(truncateAudit(authMethod, 64)).
		SetIP(s.auditClientIP(c)).
		SetUserAgent(truncateAudit(userAgent, 256)).
		SetAction(truncateAudit(ev.Action, 160)).
		SetEntityType(truncateAudit(ev.EntityType, 100)).
		SetEntityID(truncateAudit(ev.EntityID, 128)).
		SetSummary(truncateAudit(summary, 500)).
		SetMetadata(string(metaBytes)).
		SetOutcome(auditlog.Outcome(auditOutcomeValue(outcome))).
		SetHTTPStatus(status).
		SetHTTPMethod(truncateAudit(c.Request.Method, 16)).
		SetRoute(truncateAudit(c.FullPath(), 256)).
		Save(context.Background())
	if err != nil {
		slog.Warn("failed to write audit log", "action", ev.Action, "error", err)
	}
}

func auditOutcomeValue(v string) string {
	switch v {
	case "success", "failure", "denied":
		return v
	default:
		return "failure"
	}
}

func truncateAudit(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

var sensitiveAuditKeyRe = regexp.MustCompile(`(?i)(pass(word)?|secret|token|api[_-]?key|authorization|cookie|session|hash|credential|private[_-]?key|otp|client[_-]?secret|bearer)`)

func isSensitiveAuditKey(k string) bool {
	return sensitiveAuditKeyRe.MatchString(k)
}

// sanitizeAuditMetadata drops/redacts any key that could carry a credential.
// Values are bounded and nested maps/slices are sanitized recursively.
func sanitizeAuditMetadata(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if isSensitiveAuditKey(k) {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = sanitizeAuditValue(v, 0)
	}
	return out
}

func sanitizeAuditValue(v any, depth int) any {
	if depth > 4 {
		return "[TRUNCATED]"
	}
	switch val := v.(type) {
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return val
	case string:
		return truncateAudit(val, 500)
	case []string:
		out := make([]any, 0, len(val))
		for _, s := range val {
			out = append(out, truncateAudit(s, 200))
		}
		return out
	case []int:
		return val
	case []any:
		out := make([]any, 0, len(val))
		for _, item := range val {
			out = append(out, sanitizeAuditValue(item, depth+1))
		}
		return out
	case map[string]any:
		return sanitizeAuditMetadata(val)
	case map[string]string:
		m := make(map[string]any, len(val))
		for k, s := range val {
			if isSensitiveAuditKey(k) {
				m[k] = "[REDACTED]"
				continue
			}
			m[k] = truncateAudit(s, 500)
		}
		return m
	case json.RawMessage:
		return truncateAudit(string(val), 500)
	default:
		return truncateAudit(fmt.Sprint(val), 200)
	}
}

// setAuditActorHint lets a handler that just authenticated (login, OIDC,
// mobile exchange) provide the actor snapshot to the explicit event without
// the writer re-deriving it from an incomplete request context.
func actorTypeForRole(role string) string {
	if role == "admin" {
		return "admin"
	}
	return "user"
}

func idString(id int) string {
	if id == 0 {
		return ""
	}
	return strconv.Itoa(id)
}

// auditListResponse is the JSON shape returned by /admin/api/audit.
type auditListResponse struct {
	Items   []auditLogView `json:"items"`
	Total   int            `json:"total"`
	Limit   int            `json:"limit"`
	Offset  int            `json:"offset"`
	HasMore bool           `json:"has_more"`
}

type auditLogView struct {
	ID            int       `json:"id"`
	CreatedAt     time.Time `json:"created_at"`
	ActorType     string    `json:"actor_type"`
	ActorID       string    `json:"actor_id"`
	ActorUsername string    `json:"actor_username"`
	ActorRole     string    `json:"actor_role"`
	AuthMethod    string    `json:"auth_method"`
	IP            string    `json:"ip"`
	UserAgent     string    `json:"user_agent"`
	Action        string    `json:"action"`
	EntityType    string    `json:"entity_type"`
	EntityID      string    `json:"entity_id"`
	Summary       string    `json:"summary"`
	Metadata      string    `json:"metadata"`
	Outcome       string    `json:"outcome"`
	HTTPStatus    int       `json:"http_status"`
	HTTPMethod    string    `json:"http_method"`
	Route         string    `json:"route"`
}

func auditViewFromEnt(e *ent.AuditLog) auditLogView {
	return auditLogView{
		ID:            e.ID,
		CreatedAt:     e.CreatedAt,
		ActorType:     e.ActorType,
		ActorID:       e.ActorID,
		ActorUsername: e.ActorUsername,
		ActorRole:     e.ActorRole,
		AuthMethod:    e.AuthMethod,
		IP:            e.IP,
		UserAgent:     e.UserAgent,
		Action:        e.Action,
		EntityType:    e.EntityType,
		EntityID:      e.EntityID,
		Summary:       e.Summary,
		Metadata:      e.Metadata,
		Outcome:       string(e.Outcome),
		HTTPStatus:    e.HTTPStatus,
		HTTPMethod:    e.HTTPMethod,
		Route:         e.Route,
	}
}
