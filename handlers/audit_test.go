package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	"entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"
	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
	"ledit/ent"
	"ledit/ent/auditlog"
	"ledit/ent/user"
)

var auditTestDBCounter int64

// newAuditTestServer builds a full Server on a unique in-memory SQLite DB.
func newAuditTestServer(t *testing.T) *Server {
	t.Helper()
	t.Setenv("LEDIT_AUTH_DISABLE", "")
	authMu.Lock()
	sessions = map[string]sessionData{}
	authMu.Unlock()
	authEnabled = true
	dsn := fmt.Sprintf("file:audit_%d_%d?cache=shared&_fk=1&_busy_timeout=5000&mode=memory", time.Now().UnixNano(), atomic.AddInt64(&auditTestDBCounter, 1))
	drv, err := sql.Open(dialect.SQLite, dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { drv.Close() })
	srv := New(drv, nil)
	if srv == nil || srv.DB == nil {
		t.Fatal("server not initialised")
	}
	return srv
}

func auditLogin(t *testing.T, srv *Server, username, password string) *http.Cookie {
	t.Helper()
	form := "username=" + username + "&password=" + password
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.10:4321"
	req.Header.Set("User-Agent", "AuditTest/1.0")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("login %s failed: %d body=%s", username, w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "session" {
			return c
		}
	}
	t.Fatalf("login %s set no session cookie", username)
	return nil
}

func auditReq(t *testing.T, srv *Server, method, path, contentType, body string, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.RemoteAddr = "198.51.100.25:5555"
	req.Header.Set("User-Agent", "AuditTest/1.0")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w
}

func allAuditRows(t *testing.T, srv *Server) []*ent.AuditLog {
	t.Helper()
	rows, err := srv.DB.AuditLog.Query().Order(ent.Desc(auditlog.FieldID)).All(srv.Ctx)
	if err != nil {
		t.Fatalf("query audit rows: %v", err)
	}
	return rows
}

func auditRowsByAction(t *testing.T, srv *Server, action string) []*ent.AuditLog {
	t.Helper()
	rows, err := srv.DB.AuditLog.Query().Where(auditlog.ActionEQ(action)).Order(ent.Desc(auditlog.FieldID)).All(srv.Ctx)
	if err != nil {
		t.Fatalf("query audit rows by action: %v", err)
	}
	return rows
}

// ---------------------------------------------------------------------------
// Schema / migration
// ---------------------------------------------------------------------------

func TestAuditLogSchemaAndIndexes(t *testing.T) {
	srv := newAuditTestServer(t)

	// Table exists and accepts a row through the generated ent client.
	row, err := srv.DB.AuditLog.Create().
		SetActorType("admin").
		SetActorUsername("admin").
		SetAction("schema.test").
		SetEntityType("test").
		SetSummary("schema test").
		SetMetadata(`{"ok":true}`).
		Save(srv.Ctx)
	if err != nil {
		t.Fatalf("create audit row: %v", err)
	}
	if row.CreatedAt.IsZero() {
		t.Fatal("created_at was not defaulted")
	}

	// Verify the indexes declared on the schema were created by ent.
	rows, err := srv.RawDB.Query(`SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='audit_logs'`)
	if err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	defer rows.Close()
	names := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan index name: %v", err)
		}
		names[name] = true
	}
	if len(names) < 6 {
		t.Fatalf("expected indexes on created_at/actor/action/entity/ip, got %v", names)
	}
}

// ---------------------------------------------------------------------------
// Explicit business mutation + fallback middleware
// ---------------------------------------------------------------------------

func TestAuditUserCreateExplicitRecord(t *testing.T) {
	srv := newAuditTestServer(t)
	cookie := auditLogin(t, srv, "admin", "ledit")

	w := auditReq(t, srv, http.MethodPost, "/admin/api/users",
		"application/x-www-form-urlencoded",
		"username=audituser&password=SuperSecret123%21&role=viewer", cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create user status=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created user: %v body=%s", err, w.Body.String())
	}

	rows := auditRowsByAction(t, srv, "user.create")
	if len(rows) != 1 {
		t.Fatalf("expected 1 user.create audit row, got %d", len(rows))
	}
	r := rows[0]
	if r.ActorType != "admin" || r.ActorUsername != "admin" || r.ActorRole != "admin" || r.AuthMethod != "session" {
		t.Errorf("unexpected actor snapshot: type=%q username=%q role=%q auth=%q", r.ActorType, r.ActorUsername, r.ActorRole, r.AuthMethod)
	}
	if r.IP != "198.51.100.25" {
		t.Errorf("expected client IP 198.51.100.25, got %q", r.IP)
	}
	if r.UserAgent != "AuditTest/1.0" {
		t.Errorf("expected user agent AuditTest/1.0, got %q", r.UserAgent)
	}
	if r.EntityType != "user" || r.EntityID != fmt.Sprint(created.ID) {
		t.Errorf("expected entity user #%d, got %q #%q", created.ID, r.EntityType, r.EntityID)
	}
	if r.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("expected success outcome, got %q", r.Outcome)
	}
	if !strings.Contains(r.Summary, "audituser") {
		t.Errorf("summary should identify user: %q", r.Summary)
	}
	if !strings.Contains(r.Metadata, `"username":"audituser"`) || !strings.Contains(r.Metadata, `"role":"viewer"`) {
		t.Errorf("metadata missing safe fields: %s", r.Metadata)
	}
	// Redaction: the plaintext password must never appear anywhere in the row.
	for _, field := range []string{r.Summary, r.Metadata} {
		if strings.Contains(field, "SuperSecret123!") || strings.Contains(strings.ToLower(field), "password") {
			t.Errorf("audit row leaked password material: %q", field)
		}
	}
}

func TestAuditFallbackMiddlewareRecordsMutation(t *testing.T) {
	srv := newAuditTestServer(t)
	cookie := auditLogin(t, srv, "admin", "ledit")

	// No explicit audit call on APIGroupCreate → fallback must record it.
	w := auditReq(t, srv, http.MethodPost, "/admin/api/groups", "application/json", `{"name":"Audit Group"}`, cookie, "")
	if w.Code != http.StatusOK && w.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", w.Code, w.Body.String())
	}

	rows := auditRowsByAction(t, srv, "group.create")
	if len(rows) != 1 {
		t.Fatalf("expected fallback group.create row, got %d", len(rows))
	}
	r := rows[0]
	if r.ActorUsername != "admin" || r.IP != "198.51.100.25" {
		t.Errorf("fallback actor/ip wrong: actor=%q ip=%q", r.ActorUsername, r.IP)
	}
	if r.EntityType != "group" || r.HTTPMethod != http.MethodPost || r.Route != "/admin/api/groups" {
		t.Errorf("fallback route/entity wrong: entity=%q method=%q route=%q", r.EntityType, r.HTTPMethod, r.Route)
	}
	if !strings.Contains(r.Metadata, `"fallback":true`) {
		t.Errorf("fallback metadata missing marker: %s", r.Metadata)
	}
	if r.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("expected success, got %q", r.Outcome)
	}

	// Failed/denied mutation attempt is also recorded by the fallback.
	viewerHash, _ := bcrypt.GenerateFromPassword([]byte("viewerpass"), bcrypt.MinCost)
	if _, err := srv.DB.User.Create().SetUsername("viewer1").SetPasswordHash(string(viewerHash)).SetRole(user.RoleViewer).SetCreatedAt(time.Now()).Save(srv.Ctx); err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	viewerCookie := auditLogin(t, srv, "viewer1", "viewerpass")
	w = auditReq(t, srv, http.MethodPost, "/admin/api/groups", "application/json", `{"name":"Denied Group"}`, viewerCookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer mutation expected 403, got %d body=%s", w.Code, w.Body.String())
	}
	// AdminRoleMiddleware aborts before the handler, so route is still the
	// matched template and fallback maps entity/action from it.
	denied, err := srv.DB.AuditLog.Query().
		Where(auditlog.RouteEQ("/admin/api/groups"), auditlog.OutcomeEQ(auditlog.OutcomeDenied)).
		All(srv.Ctx)
	if err != nil {
		t.Fatalf("query denied audit: %v", err)
	}
	if len(denied) != 1 {
		t.Fatalf("expected 1 denied audit row, got %d", len(denied))
	}
	if denied[0].ActorUsername != "viewer1" || denied[0].HTTPStatus != http.StatusForbidden {
		t.Errorf("denied row actor/status wrong: %q %d", denied[0].ActorUsername, denied[0].HTTPStatus)
	}
	if denied[0].Action != "group.create" || denied[0].EntityType != "group" {
		t.Errorf("denied row action/entity wrong: %q %q", denied[0].Action, denied[0].EntityType)
	}
}

func TestDeriveAuditAction(t *testing.T) {
	cases := []struct {
		method, route, wantAction, wantEntity string
	}{
		{http.MethodPost, "/admin/devices/new", "device.create", "device"},
		{http.MethodPost, "/admin/devices/:id/edit", "device.update", "device"},
		{http.MethodPost, "/admin/devices/:id/delete", "device.delete", "device"},
		{http.MethodDelete, "/admin/api/groups/:id", "group.delete", "group"},
		{http.MethodPost, "/admin/api/users/:id/role", "user.role.update", "user"},
		{http.MethodPost, "/admin/api/users/:id/password", "user.password.reset", "user"},
		{http.MethodPost, "/admin/datasources/sonarr/:id/delete", "datasource.delete", "datasource"},
		{http.MethodPost, "/admin/api/transit", "transit.create", "transit"},
		{http.MethodPut, "/admin/api/transit/:id", "transit.update", "transit"},
		{http.MethodPost, "/admin/widgets/:id/frobnicate", "widget.frobnicate.update", "widget"},
	}
	for _, tc := range cases {
		action, entity := deriveAuditAction(tc.method, tc.route)
		if action != tc.wantAction || entity != tc.wantEntity {
			t.Errorf("%s %s => %q/%q, want %q/%q", tc.method, tc.route, action, entity, tc.wantAction, tc.wantEntity)
		}
	}
}

// ---------------------------------------------------------------------------
// Auth events + token lifecycle
// ---------------------------------------------------------------------------

func TestAuditAuthLoginSuccessAndFailure(t *testing.T) {
	srv := newAuditTestServer(t)

	// Failure (wrong password).
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=wrong-secret-pass"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "203.0.113.77:1234"
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("failed login status=%d", w.Code)
	}

	failRows := auditRowsByAction(t, srv, "auth.login.failure")
	if len(failRows) != 1 {
		t.Fatalf("expected 1 login failure row, got %d", len(failRows))
	}
	f := failRows[0]
	if f.ActorUsername != "admin" || f.Outcome != auditlog.OutcomeFailure || f.AuthMethod != "password" {
		t.Errorf("login failure row wrong: user=%q outcome=%q auth=%q", f.ActorUsername, f.Outcome, f.AuthMethod)
	}
	if f.IP != "203.0.113.77" {
		t.Errorf("login failure IP wrong: %q", f.IP)
	}
	if strings.Contains(f.Metadata, "wrong-secret-pass") || strings.Contains(f.Summary, "wrong-secret-pass") {
		t.Errorf("login failure leaked attempted password: meta=%q summary=%q", f.Metadata, f.Summary)
	}

	// Success.
	cookie := auditLogin(t, srv, "admin", "ledit")
	if cookie == nil {
		t.Fatal("no cookie")
	}
	okRows := auditRowsByAction(t, srv, "auth.login.success")
	if len(okRows) != 1 {
		t.Fatalf("expected 1 login success row, got %d", len(okRows))
	}
	ok := okRows[0]
	if ok.ActorUsername != "admin" || ok.ActorRole != "admin" || ok.ActorType != "admin" || ok.AuthMethod != "password" {
		t.Errorf("login success actor snapshot wrong: %+v", ok)
	}
	if ok.IP != "203.0.113.10" || ok.Outcome != auditlog.OutcomeSuccess {
		t.Errorf("login success ip/outcome wrong: %q %q", ok.IP, ok.Outcome)
	}

	// Logout is explicit and records the session actor before clearing it.
	w = auditReq(t, srv, http.MethodGet, "/logout", "", "", cookie, "")
	if w.Code != http.StatusFound {
		t.Fatalf("logout status=%d", w.Code)
	}
	outRows := auditRowsByAction(t, srv, "auth.logout")
	if len(outRows) != 1 || outRows[0].ActorUsername != "admin" || outRows[0].AuthMethod != "session" {
		t.Fatalf("logout audit wrong: %+v", outRows)
	}
}

func TestAuditAPITokenLifecycleAndBearerActor(t *testing.T) {
	srv := newAuditTestServer(t)
	cookie := auditLogin(t, srv, "admin", "ledit")

	// Create token.
	w := auditReq(t, srv, http.MethodPost, "/admin/api-tokens", "application/x-www-form-urlencoded", "name=ci&role=admin", cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("token create status=%d body=%s", w.Code, w.Body.String())
	}
	var tokResp struct {
		ID     int    `json:"id"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tokResp); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokResp.Secret == "" {
		t.Fatal("token create returned no secret")
	}

	createRows := auditRowsByAction(t, srv, "token.create")
	if len(createRows) != 1 {
		t.Fatalf("expected 1 token.create row, got %d", len(createRows))
	}
	cr := createRows[0]
	if cr.EntityType != "api_token" || cr.EntityID != fmt.Sprint(tokResp.ID) {
		t.Errorf("token audit entity wrong: %q %q", cr.EntityType, cr.EntityID)
	}
	if !strings.Contains(cr.Metadata, `"name":"ci"`) || !strings.Contains(cr.Metadata, `"role":"admin"`) {
		t.Errorf("token audit metadata missing safe fields: %s", cr.Metadata)
	}
	if strings.Contains(cr.Metadata, tokResp.Secret) || strings.Contains(cr.Summary, tokResp.Secret) {
		t.Errorf("audit leaked token secret: meta=%s summary=%s", cr.Metadata, cr.Summary)
	}

	// Bearer mutation resolves actor as api_token.
	w = auditReq(t, srv, http.MethodPost, "/api/feed/pause", "application/json", "", nil, tokResp.Secret)
	if w.Code != http.StatusOK {
		t.Fatalf("bearer feed pause status=%d body=%s", w.Code, w.Body.String())
	}
	pauseRows := auditRowsByAction(t, srv, "feed.pause")
	if len(pauseRows) != 1 {
		t.Fatalf("expected 1 feed.pause row, got %d", len(pauseRows))
	}
	pr := pauseRows[0]
	if pr.ActorType != "api_token" || pr.ActorID != fmt.Sprint(tokResp.ID) || pr.AuthMethod != "bearer" || pr.ActorRole != "admin" {
		t.Errorf("bearer actor wrong: type=%q id=%q auth=%q role=%q", pr.ActorType, pr.ActorID, pr.AuthMethod, pr.ActorRole)
	}
	// Token-prefix metadata is allowed, but the full secret is never stored.
	full, _ := srv.DB.AuditLog.Query().All(srv.Ctx)
	for _, r := range full {
		if strings.Contains(r.Metadata, tokResp.Secret) || strings.Contains(r.Summary, tokResp.Secret) {
			t.Errorf("full secret leaked in audit row #%d", r.ID)
		}
	}
	// Rotate + revoke record explicit events.
	w = auditReq(t, srv, http.MethodPost, fmt.Sprintf("/admin/api-tokens/%d/rotate", tokResp.ID), "application/x-www-form-urlencoded", "", cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("rotate status=%d body=%s", w.Code, w.Body.String())
	}
	if rows := auditRowsByAction(t, srv, "token.rotate"); len(rows) != 1 {
		t.Errorf("expected token.rotate audit row, got %d", len(rows))
	}
	w = auditReq(t, srv, http.MethodPost, fmt.Sprintf("/admin/api-tokens/%d/revoke", tokResp.ID), "application/x-www-form-urlencoded", "", cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("revoke status=%d body=%s", w.Code, w.Body.String())
	}
	if rows := auditRowsByAction(t, srv, "token.revoke"); len(rows) != 1 {
		t.Errorf("expected token.revoke audit row, got %d", len(rows))
	}
}

// ---------------------------------------------------------------------------
// Admin query API: auth, filters, pagination/newest-first
// ---------------------------------------------------------------------------

func TestAuditAdminAPIAuthAndFilters(t *testing.T) {
	srv := newAuditTestServer(t)
	adminCookie := auditLogin(t, srv, "admin", "ledit")
	// Second login failure to produce multiple rows of different actions.
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=bad"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	srv.ServeHTTP(httptest.NewRecorder(), req)

	// Viewer account.
	viewerHash, _ := bcrypt.GenerateFromPassword([]byte("viewerpass"), bcrypt.MinCost)
	if _, err := srv.DB.User.Create().SetUsername("auditviewer").SetPasswordHash(string(viewerHash)).SetRole(user.RoleViewer).SetCreatedAt(time.Now()).Save(srv.Ctx); err != nil {
		t.Fatalf("create viewer: %v", err)
	}
	viewerCookie := auditLogin(t, srv, "auditviewer", "viewerpass")

	// Unauthenticated is never served audit data.
	w := auditReq(t, srv, http.MethodGet, "/admin/api/audit", "", "", nil, "")
	if w.Code == http.StatusOK || strings.Contains(w.Body.String(), `"items"`) {
		t.Fatalf("unauthenticated audit API exposed data: status=%d body=%s", w.Code, w.Body.String())
	}

	// Viewer is rejected with 403.
	w = auditReq(t, srv, http.MethodGet, "/admin/api/audit", "", "", viewerCookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer expected 403, got %d body=%s", w.Code, w.Body.String())
	}

	// Admin gets newest-first entries.
	w = auditReq(t, srv, http.MethodGet, "/admin/api/audit", "", "", adminCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin audit API status=%d body=%s", w.Code, w.Body.String())
	}
	var resp auditListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode audit response: %v body=%s", err, w.Body.String())
	}
	if len(resp.Items) < 3 || resp.Total < 3 {
		t.Fatalf("expected audit rows, got %d/%d", len(resp.Items), resp.Total)
	}
	for i := 1; i < len(resp.Items); i++ {
		prev, cur := resp.Items[i-1], resp.Items[i]
		if cur.CreatedAt.After(prev.CreatedAt) || (cur.CreatedAt.Equal(prev.CreatedAt) && cur.ID > prev.ID) {
			t.Errorf("items not newest-first: %+v then %+v", prev, cur)
		}
	}

	// Filter by action + outcome + actor.
	w = auditReq(t, srv, http.MethodGet, "/admin/api/audit?action=auth.login.failure&outcome=failure&actor=admin", "", "", adminCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("filtered audit status=%d", w.Code)
	}
	resp = auditListResponse{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 {
		t.Fatalf("expected exactly 1 login failure, got total=%d items=%d", resp.Total, len(resp.Items))
	}
	if resp.Items[0].Action != "auth.login.failure" || resp.Items[0].Outcome != "failure" || resp.Items[0].ActorUsername != "admin" {
		t.Errorf("filter mismatch: %+v", resp.Items[0])
	}

	// Filter by entity_type/entity_id and ip too.
	if _, err := srv.DB.User.Create().SetUsername("targetuser").SetPasswordHash("x").SetRole(user.RoleViewer).SetCreatedAt(time.Now()).Save(srv.Ctx); err != nil {
		t.Fatalf("create target: %v", err)
	}
	w = auditReq(t, srv, http.MethodPost, "/admin/api/users", "application/x-www-form-urlencoded", "username=entityuser&password=Password123%21&role=viewer", adminCookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create entity user status=%d", w.Code)
	}
	var created struct {
		ID int `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	w = auditReq(t, srv, http.MethodGet, fmt.Sprintf("/admin/api/audit?entity_type=user&entity_id=%d", created.ID), "", "", adminCookie, "")
	resp = auditListResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Total != 1 || resp.Items[0].Action != "user.create" {
		t.Fatalf("entity filter mismatch: total=%d items=%+v", resp.Total, resp.Items)
	}
	if wg := auditReq(t, srv, http.MethodPost, "/admin/api/groups", "application/json", `{"name":"Second Group"}`, adminCookie, ""); wg.Code != http.StatusOK && wg.Code != http.StatusCreated {
		t.Fatalf("second group status=%d body=%s", wg.Code, wg.Body.String())
	}
	w = auditReq(t, srv, http.MethodGet, "/admin/api/audit?ip=198.51.100.25&limit=1&offset=0", "", "", adminCookie, "")
	resp = auditListResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if len(resp.Items) != 1 || resp.Limit != 1 || resp.Items[0].IP != "198.51.100.25" {
		t.Errorf("ip/limit filter wrong: %+v", resp)
	}
	if resp.Total < 2 || !resp.HasMore {
		t.Errorf("expected more matching IP rows, got total=%d has_more=%v", resp.Total, resp.HasMore)
	}
	// Date filters.
	today := time.Now().UTC().Format("2006-01-02")
	w = auditReq(t, srv, http.MethodGet, "/admin/api/audit?from="+today+"&to="+today, "", "", adminCookie, "")
	resp = auditListResponse{}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Total == 0 {
		t.Errorf("date filter returned nothing for today")
	}
	w = auditReq(t, srv, http.MethodGet, "/admin/api/audit?from=not-a-date", "", "", adminCookie, "")
	if w.Code != http.StatusBadRequest {
		t.Errorf("invalid date expected 400, got %d", w.Code)
	}

	// Viewer HTML page is protected too, admin page renders.
	w = auditReq(t, srv, http.MethodGet, "/admin/audit", "", "", viewerCookie, "")
	if w.Code == http.StatusOK {
		t.Errorf("viewer should not see audit page, got 200")
	}
	w = auditReq(t, srv, http.MethodGet, "/admin/audit", "", "", adminCookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Audit Trail") {
		t.Errorf("admin audit page missing: status=%d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// Redaction
// ---------------------------------------------------------------------------

func TestAuditRedactionDropsSecrets(t *testing.T) {
	srv := newAuditTestServer(t)

	// Add a test-only route that records an event carrying secrets in metadata.
	srv.Router.POST("/__audit_test_redact", func(c *gin.Context) {
		srv.recordAudit(c, auditEvent{
			ActorType: "admin", ActorID: "1", ActorUsername: "admin", ActorRole: "admin", AuthMethod: "session",
			Action: "test.redaction", EntityType: "test", EntityID: "42", Outcome: "success",
			Summary: "redaction check",
			Metadata: map[string]any{
				"password":             "hunter2-password",
				"new_password":         "hunter3-password",
				"token":                "tok_live_abc123",
				"api_key":              "sk-secret-key",
				"authorization_header": "Bearer topsecret",
				"cookie":               "session=deadbeef",
				"session_id":           "sess-123456",
				"safe_field":           "visible-value",
				"scopes":               []string{"pause", "next"},
				"nested": map[string]any{
					"secret": "nested-secret-value",
					"kept":   "nested-safe",
				},
				"list": []any{
					map[string]any{"refresh_token": "refresh-secret", "name": "keep-me"},
				},
			},
		})
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/__audit_test_redact", bytes.NewReader(nil))
	req.RemoteAddr = "192.0.2.44:1111"
	req.Header.Set("User-Agent", strings.Repeat("A", 400))
	w := httptest.NewRecorder()
	srv.Router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("test route status=%d", w.Code)
	}

	rows := auditRowsByAction(t, srv, "test.redaction")
	if len(rows) != 1 {
		t.Fatalf("expected 1 redaction row, got %d", len(rows))
	}
	r := rows[0]
	if len(r.UserAgent) > 256 {
		t.Errorf("user agent not truncated: %d chars", len(r.UserAgent))
	}
	for _, secret := range []string{
		"hunter2-password", "hunter3-password", "tok_live_abc123", "sk-secret-key",
		"topsecret", "deadbeef", "sess-123456", "nested-secret-value", "refresh-secret",
	} {
		if strings.Contains(r.Metadata, secret) || strings.Contains(r.Summary, secret) {
			t.Errorf("audit metadata leaked secret %q: %s", secret, r.Metadata)
		}
	}
	if !strings.Contains(r.Metadata, "[REDACTED]") {
		t.Errorf("expected redaction marker in metadata: %s", r.Metadata)
	}
	if !strings.Contains(r.Metadata, "visible-value") || !strings.Contains(r.Metadata, "nested-safe") || !strings.Contains(r.Metadata, "keep-me") {
		t.Errorf("safe metadata fields were dropped: %s", r.Metadata)
	}
}

// TestAuditSanitizeMetadataDirectly exercises the sanitizer including nested
// values and empty/sensitive inputs.
func TestAuditSanitizeMetadataDirectly(t *testing.T) {
	in := map[string]any{
		"password":      "p",
		"Password":      "P",
		"client_secret": "cs",
		"private_key":   "pk",
		"safe":          "ok",
		"nested":        map[string]string{"token": "t", "label": "l"},
	}
	out := sanitizeAuditMetadata(in)
	b, _ := json.Marshal(out)
	s := string(b)
	for _, leaked := range []string{`"p"`, `"P"`, `"cs"`, `"pk"`, `"t"`} {
		if strings.Contains(s, leaked) {
			t.Errorf("sanitizer leaked %s in %s", leaked, s)
		}
	}
	if !strings.Contains(s, `"safe":"ok"`) || !strings.Contains(s, `"label":"l"`) {
		t.Errorf("sanitizer dropped safe values: %s", s)
	}
}
