package handlers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"ledit/ent/user"
	"ledit/ent/websession"
)

type mobileLoginCookies struct {
	state    string
	nonce    string
	verifier string
}

// mobileLoginRedirect starts the Custom Tab login leg and returns the
// authorize redirect plus the flow cookies the server stored.
func mobileLoginRedirect(t *testing.T, srv *Server) (*url.URL, mobileLoginCookies) {
	t.Helper()
	w := doRequest(t, srv, http.MethodGet, "/api/auth/oidc/login?mobile=1", "")
	if w.Code != http.StatusFound {
		t.Fatalf("mobile oidc login: expected 302, got %d (%s)", w.Code, w.Body.String())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("bad authorize redirect: %v", err)
	}
	cookies := map[string]*http.Cookie{}
	for _, c := range w.Result().Cookies() {
		cookies[c.Name] = c
	}
	mobile, ok := cookies["oidc_mobile"]
	if !ok {
		t.Fatal("mobile login must set oidc_mobile cookie")
	}
	if mobile.Value != "1" || mobile.MaxAge != 600 || mobile.Path != "/" || !mobile.HttpOnly || mobile.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected oidc_mobile cookie: %+v", mobile)
	}
	flow := mobileLoginCookies{}
	for name, dst := range map[string]*string{
		"oidc_state":    &flow.state,
		"oidc_nonce":    &flow.nonce,
		"oidc_verifier": &flow.verifier,
	} {
		c, ok := cookies[name]
		if !ok || c.Value == "" {
			t.Fatalf("mobile login missing %s cookie", name)
		}
		*dst = c.Value
	}
	return loc, flow
}

func mobileCallback(t *testing.T, srv *Server, flow mobileLoginCookies) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet,
		"/api/auth/oidc/callback?state="+url.QueryEscape(flow.state)+"&code=stub-code", nil)
	req.AddCookie(&http.Cookie{Name: "oidc_state", Value: flow.state})
	req.AddCookie(&http.Cookie{Name: "oidc_nonce", Value: flow.nonce})
	req.AddCookie(&http.Cookie{Name: "oidc_verifier", Value: flow.verifier})
	req.AddCookie(&http.Cookie{Name: "oidc_mobile", Value: "1"})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func assertMobileCallbackCookiesCleared(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	seen := map[string]bool{}
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case "oidc_state", "oidc_nonce", "oidc_verifier", "oidc_mobile":
			seen[c.Name] = true
			if c.Value != "" || c.MaxAge >= 0 {
				t.Errorf("callback cookie %s not cleared: %+v", c.Name, c)
			}
		case "session":
			if c.Value != "" {
				t.Errorf("mobile callback must not issue a session cookie, got %q", c.Value)
			}
		}
	}
	for _, name := range []string{"oidc_state", "oidc_nonce", "oidc_verifier", "oidc_mobile"} {
		if !seen[name] {
			t.Errorf("callback did not clear %s cookie", name)
		}
	}
}

func exchangeMobileCode(t *testing.T, srv *Server, code string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/mobile/exchange",
		strings.NewReader(`{"code":`+mustJSONString(code)+`}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestOIDCMobileLoginOnlySetsMobileCookieWhenRequested(t *testing.T) {
	idp := newStubIdP(t)
	srv := oidcSDKServer(t, idp)

	// Desktop/normal login must stay byte-for-byte compatible: no mobile marker.
	w := doRequest(t, srv, http.MethodGet, "/api/auth/oidc/login", "")
	if w.Code != http.StatusFound {
		t.Fatalf("normal login: expected 302, got %d", w.Code)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "oidc_mobile" {
			t.Fatalf("normal login must not set oidc_mobile, got %+v", c)
		}
	}

	mobileLoginRedirect(t, srv)
}

func TestOIDCMobileCallbackCodeExchangeSingleUse(t *testing.T) {
	t.Setenv("SESSION_TTL", "")
	idp := newStubIdP(t)
	srv := oidcSDKServer(t, idp)

	_, flow := mobileLoginRedirect(t, srv)
	idp.claims = map[string]any{
		"sub":                "authelia-sub-mobile",
		"email":              "mobile@example.test",
		"email_verified":     true,
		"preferred_username": "mobile",
		"groups":             []string{"admins"},
		"nonce":              flow.nonce,
	}

	rec := mobileCallback(t, srv, flow)
	if rec.Code != http.StatusFound {
		t.Fatalf("mobile callback: expected 302, got %d (%s)", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse callback redirect: %v", err)
	}
	if loc.Scheme != "ledit" || loc.Host != "auth" {
		t.Fatalf("callback must redirect to ledit://auth, got %q", loc.String())
	}
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("callback redirect missing code: %q", loc.String())
	}
	if loc.Query().Get("error") != "" {
		t.Fatalf("unexpected error in callback redirect: %q", loc.String())
	}
	assertMobileCallbackCookiesCleared(t, rec)

	provisioned, err := srv.DB.User.Query().Where(user.OidcSubEQ("authelia-sub-mobile")).Only(srv.Ctx)
	if err != nil {
		t.Fatalf("mobile OIDC user not provisioned: %v", err)
	}
	if provisioned.Role != user.RoleAdmin {
		t.Fatalf("admins group should grant admin, got %q", provisioned.Role)
	}

	// Only the hash is stored, unused at this point.
	var userIDText string
	var usedAt sql.NullInt64
	if err := srv.RawDB.QueryRow(
		`SELECT user_id, used_at FROM mobile_auth_codes WHERE code_hash = ?`,
		hashMobileAuthCode(code)).Scan(&userIDText, &usedAt); err != nil {
		t.Fatalf("mobile code row missing: %v", err)
	}
	if userIDText != strconv.Itoa(provisioned.ID) {
		t.Fatalf("unexpected stored user_id %q, want %d", userIDText, provisioned.ID)
	}
	if userIDText == code || hashMobileAuthCode(code) == code {
		t.Fatal("raw mobile code must never be stored")
	}
	if usedAt.Valid {
		t.Fatalf("code should be unused before exchange, used_at=%v", usedAt.Int64)
	}

	// Exchange succeeds, returns the raw session value and sets the cookie.
	ex := exchangeMobileCode(t, srv, code)
	if ex.Code != http.StatusOK {
		t.Fatalf("exchange: expected 200, got %d (%s)", ex.Code, ex.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(ex.Body.Bytes(), &payload); err != nil {
		t.Fatalf("exchange JSON: %v", err)
	}
	session, _ := payload["session"].(string)
	if session == "" {
		t.Fatalf("exchange response missing session: %s", ex.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range ex.Result().Cookies() {
		if c.Name == "session" {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("exchange did not set a session cookie")
	}
	if sessionCookie.Value != session {
		t.Fatalf("cookie session %q does not match JSON session %q", sessionCookie.Value, session)
	}
	if sessionCookie.MaxAge != 90*24*60*60 {
		t.Fatalf("session cookie Max-Age = %d, want 90d (%d)", sessionCookie.MaxAge, 90*24*60*60)
	}
	if !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode || sessionCookie.Path != "/" {
		t.Fatalf("unexpected session cookie flags: %+v", sessionCookie)
	}
	if sessionCookie.Expires.IsZero() {
		t.Fatal("session cookie should carry explicit Expires for 90d")
	}

	// The persisted web session uses the same TTL and authenticates API reads.
	row, err := srv.DB.WebSession.Query().
		Where(websession.TokenHashEQ(hashSessionToken(session))).
		Only(srv.Ctx)
	if err != nil {
		t.Fatalf("mobile web session not persisted: %v", err)
	}
	if remaining := time.Until(row.Expiry); remaining < defaultSessionTTL-time.Minute || remaining > defaultSessionTTL+time.Minute {
		t.Fatalf("mobile session expiry should be ~90d, remaining=%v", remaining)
	}
	apiReq := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	apiReq.AddCookie(&http.Cookie{Name: "session", Value: session})
	apiRec := httptest.NewRecorder()
	srv.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusOK {
		t.Fatalf("mobile session rejected on authenticated read: %d %s", apiRec.Code, apiRec.Body.String())
	}

	// The same one-time code must fail on second use.
	second := exchangeMobileCode(t, srv, code)
	if second.Code != http.StatusBadRequest {
		t.Fatalf("second exchange: expected 400, got %d (%s)", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Body.String(), "invalid_code") {
		t.Fatalf("second exchange should report invalid_code, got %s", second.Body.String())
	}
	for _, c := range second.Result().Cookies() {
		if c.Name == "session" && c.Value != "" {
			t.Fatal("reused code must not issue a session cookie")
		}
	}
}

func TestOIDCMobileExchangeUsesConfiguredSessionTTL(t *testing.T) {
	t.Setenv("SESSION_TTL", "1h")
	idp := newStubIdP(t)
	srv := oidcSDKServer(t, idp)

	u, err := srv.linkOIDCUser("sub-mobile-ttl", "ttl@example.test", "admin", "ttl", "TTL")
	if err != nil {
		t.Fatalf("linkOIDCUser: %v", err)
	}
	code, err := srv.storeMobileAuthCode(u.ID)
	if err != nil {
		t.Fatalf("storeMobileAuthCode: %v", err)
	}
	ex := exchangeMobileCode(t, srv, code)
	if ex.Code != http.StatusOK {
		t.Fatalf("exchange: expected 200, got %d (%s)", ex.Code, ex.Body.String())
	}
	for _, c := range ex.Result().Cookies() {
		if c.Name == "session" && c.MaxAge != 3600 {
			t.Fatalf("cookie Max-Age = %d, want 3600 for SESSION_TTL=1h", c.MaxAge)
		}
	}
}

func TestOIDCMobileCallbackErrorRedirectsAndClearsCookies(t *testing.T) {
	idp := newStubIdP(t)
	srv := oidcSDKServer(t, idp)

	_, flow := mobileLoginRedirect(t, srv)
	idp.claims = map[string]any{
		"sub":            "sub-mobile-error",
		"email":          "unverified@example.test",
		"email_verified": false,
		"nonce":          flow.nonce,
	}
	rec := mobileCallback(t, srv, flow)
	if rec.Code != http.StatusFound {
		t.Fatalf("error callback: expected 302, got %d (%s)", rec.Code, rec.Body.String())
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse error redirect: %v", err)
	}
	if loc.Scheme != "ledit" || loc.Host != "auth" {
		t.Fatalf("error callback must use ledit://auth, got %q", loc.String())
	}
	if got := loc.Query().Get("error"); got != "Verified email required" {
		t.Fatalf("error query = %q, want %q", got, "Verified email required")
	}
	if loc.Query().Get("code") != "" {
		t.Fatalf("error callback must not include a code: %q", loc.String())
	}
	assertMobileCallbackCookiesCleared(t, rec)

	var count int
	if err := srv.RawDB.QueryRow(`SELECT COUNT(*) FROM mobile_auth_codes`).Scan(&count); err != nil {
		t.Fatalf("count codes: %v", err)
	}
	if count != 0 {
		t.Fatalf("failed callback must not store a code, found %d", count)
	}

	// Bad state is also redirected to the app with the OIDC cookies cleared.
	req := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback?state=bad&code=x", nil)
	req.AddCookie(&http.Cookie{Name: "oidc_state", Value: "good"})
	req.AddCookie(&http.Cookie{Name: "oidc_nonce", Value: "n"})
	req.AddCookie(&http.Cookie{Name: "oidc_verifier", Value: "v"})
	req.AddCookie(&http.Cookie{Name: "oidc_mobile", Value: "1"})
	bad := httptest.NewRecorder()
	srv.ServeHTTP(bad, req)
	if bad.Code != http.StatusFound {
		t.Fatalf("bad-state mobile callback: expected 302, got %d", bad.Code)
	}
	badLoc, _ := url.Parse(bad.Header().Get("Location"))
	if badLoc.Query().Get("error") != "Invalid OIDC state" {
		t.Fatalf("bad-state error = %q", badLoc.RawQuery)
	}
	assertMobileCallbackCookiesCleared(t, bad)
}

func TestOIDCMobileCodeExpiryAndInvalidExchangeRequests(t *testing.T) {
	idp := newStubIdP(t)
	srv := oidcSDKServer(t, idp)

	u, err := srv.linkOIDCUser("sub-mobile-expired", "expired@example.test", "admin", "expired", "Expired")
	if err != nil {
		t.Fatalf("linkOIDCUser: %v", err)
	}
	code, err := srv.storeMobileAuthCode(u.ID)
	if err != nil {
		t.Fatalf("storeMobileAuthCode: %v", err)
	}
	now := time.Now()
	if _, err := srv.RawDB.Exec(
		`UPDATE mobile_auth_codes SET created_at = ?, expires_at = ? WHERE code_hash = ?`,
		now.Add(-3*time.Minute).UnixNano(), now.Add(-time.Second).UnixNano(), hashMobileAuthCode(code)); err != nil {
		t.Fatalf("age mobile code: %v", err)
	}
	ex := exchangeMobileCode(t, srv, code)
	if ex.Code != http.StatusBadRequest || !strings.Contains(ex.Body.String(), "invalid_code") {
		t.Fatalf("expired code: expected 400 invalid_code, got %d %s", ex.Code, ex.Body.String())
	}
	// Unknown code.
	unknown := exchangeMobileCode(t, srv, "not-a-real-code")
	if unknown.Code != http.StatusBadRequest || !strings.Contains(unknown.Body.String(), "invalid_code") {
		t.Fatalf("unknown code: expected 400 invalid_code, got %d %s", unknown.Code, unknown.Body.String())
	}
	// Malformed / missing JSON.
	req := httptest.NewRequest(http.MethodPost, "/api/auth/mobile/exchange", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("missing code: expected 400 invalid_request, got %d %s", rec.Code, rec.Body.String())
	}
	// Deleted user: code is valid but the account no longer exists.
	code2, err := srv.storeMobileAuthCode(u.ID)
	if err != nil {
		t.Fatalf("storeMobileAuthCode: %v", err)
	}
	if err := srv.DB.User.DeleteOneID(u.ID).Exec(srv.Ctx); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	deleted := exchangeMobileCode(t, srv, code2)
	if deleted.Code != http.StatusUnauthorized || !strings.Contains(deleted.Body.String(), "invalid_user") {
		t.Fatalf("deleted user: expected 401 invalid_user, got %d %s", deleted.Code, deleted.Body.String())
	}
}

func TestMobileExchangeDisabledWithOIDC(t *testing.T) {
	srv := oidcTestServer(t, false)
	rec := exchangeMobileCode(t, srv, "whatever")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "oidc_disabled") {
		t.Fatalf("exchange with OIDC disabled: expected 404 oidc_disabled, got %d %s", rec.Code, rec.Body.String())
	}
}
