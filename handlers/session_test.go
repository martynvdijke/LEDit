package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ledit/ent/websession"
)

func TestSessionTokensAreRandomAndHashedAtRest(t *testing.T) {
	srv := newResetTestServer(t)
	sd := sessionData{UserID: 0, Username: "admin", Role: "admin", Expiry: time.Now().Add(time.Hour)}
	tok1, err := putSession(srv.DB, sd)
	if err != nil {
		t.Fatalf("putSession: %v", err)
	}
	tok2, err := putSession(srv.DB, sd)
	if err != nil {
		t.Fatalf("putSession: %v", err)
	}
	if tok1 == tok2 {
		t.Fatal("session tokens must be unique")
	}
	if len(tok1) < 40 {
		t.Fatalf("expected a long random token, got %q", tok1)
	}
	rows, err := srv.DB.WebSession.Query().All(srv.Ctx)
	if err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 persisted sessions, got %d", len(rows))
	}
	for _, row := range rows {
		if row.TokenHash == tok1 || row.TokenHash == tok2 {
			t.Fatal("raw session token must not be stored")
		}
	}
}

func TestSessionSurvivesCacheLoss(t *testing.T) {
	srv := newResetTestServer(t)
	sd := sessionData{UserID: 0, Username: "admin", Role: "admin", Expiry: time.Now().Add(time.Hour)}
	token, err := putSession(srv.DB, sd)
	if err != nil {
		t.Fatalf("putSession: %v", err)
	}

	// Simulate a restart: drop the in-memory cache but keep the database.
	authMu.Lock()
	sessions = map[string]sessionData{}
	authMu.Unlock()

	got, ok := lookupSession(srv.DB, token)
	if !ok {
		t.Fatal("session should reload from the database after cache loss")
	}
	if got.Username != "admin" || got.Role != "admin" {
		t.Fatalf("unexpected restored session: %+v", got)
	}

	deleteSession(srv.DB, token)
	if _, ok := lookupSession(srv.DB, token); ok {
		t.Fatal("deleted session must not authenticate")
	}
	if n, _ := srv.DB.WebSession.Query().Where(websession.TokenHashEQ(hashSessionToken(token))).Count(srv.Ctx); n != 0 {
		t.Fatalf("expected session row to be deleted, got %d", n)
	}
}

func TestLoginSetsSecureSessionCookie(t *testing.T) {
	srv := newResetTestServer(t)
	req := httptest.NewRequest("POST", "/login", strings.NewReader("username=admin&password=ledit"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("expected login redirect, got %d: %s", w.Code, w.Body.String())
	}
	cookie := w.Header().Get("Set-Cookie")
	if !strings.Contains(cookie, "session=") || !strings.Contains(cookie, "HttpOnly") {
		t.Fatalf("expected HttpOnly session cookie, got %q", cookie)
	}
	if !strings.Contains(cookie, "SameSite=Lax") {
		t.Fatalf("expected SameSite=Lax, got %q", cookie)
	}
	if strings.Contains(cookie, "Secure") {
		t.Fatalf("plain HTTP test request should not set Secure, got %q", cookie)
	}
}

func TestSessionTTLConfigAndFallback(t *testing.T) {
	t.Setenv("SESSION_TTL", "")
	if got := sessionTTL(); got != defaultSessionTTL {
		t.Fatalf("unset SESSION_TTL: got %v want %v (2160h)", got, defaultSessionTTL)
	}
	if defaultSessionTTL != 2160*time.Hour {
		t.Fatalf("default session TTL = %v, want 2160h", defaultSessionTTL)
	}
	t.Setenv("SESSION_TTL", "12h")
	if got := sessionTTL(); got != 12*time.Hour {
		t.Fatalf("valid SESSION_TTL: got %v want 12h", got)
	}
	for _, invalid := range []string{"not-a-duration", "0s", "-5m"} {
		t.Setenv("SESSION_TTL", invalid)
		if got := sessionTTL(); got != defaultSessionTTL {
			t.Fatalf("invalid SESSION_TTL %q: got %v want %v", invalid, got, defaultSessionTTL)
		}
	}
}

func TestLoginUsesConfiguredTTLForSessionAndCookie(t *testing.T) {
	t.Setenv("SESSION_TTL", "48h")
	srv := newResetTestServer(t)
	req := httptest.NewRequest("POST", "/login", strings.NewReader("username=admin&password=ledit"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("expected login redirect, got %d: %s", w.Code, w.Body.String())
	}
	header := w.Header().Get("Set-Cookie")
	if !strings.Contains(header, "Max-Age=172800") {
		t.Fatalf("expected 48h Max-Age, got %q", header)
	}
	if !strings.Contains(header, "Expires=") {
		t.Fatalf("expected explicit Expires on session cookie, got %q", header)
	}
	cookie := loginAsAdminCookieFrom(t, w)
	row, err := srv.DB.WebSession.Query().Where(websession.TokenHashEQ(hashSessionToken(cookie.Value))).Only(srv.Ctx)
	if err != nil {
		t.Fatalf("session row missing: %v", err)
	}
	remaining := time.Until(row.Expiry)
	if remaining < 47*time.Hour || remaining > 49*time.Hour {
		t.Fatalf("session expiry should be ~48h from now, remaining=%v", remaining)
	}
}

func loginAsAdminCookieFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "session" && c.Value != "" {
			return c
		}
	}
	t.Fatal("login did not set a session cookie")
	return nil
}

func TestSessionSlidingExpiration(t *testing.T) {
	t.Setenv("SESSION_TTL", "2h")
	srv := newResetTestServer(t)
	now := time.Now()
	nearExpiry := now.Add(30 * time.Minute)
	token, err := putSession(srv.DB, sessionData{
		UserID: 0, Username: "admin", Role: "admin", Expiry: nearExpiry,
	})
	if err != nil {
		t.Fatalf("putSession: %v", err)
	}

	// Simulate cache loss so the database row drives both validation and sliding.
	authMu.Lock()
	sessions = map[string]sessionData{}
	authMu.Unlock()

	got, ok := lookupSession(srv.DB, token)
	if !ok {
		t.Fatal("valid session should be accepted")
	}
	if got.Expiry.Before(time.Now().Add(2*time.Hour - time.Minute)) {
		t.Fatalf("session should slide to ~now+2h, got %v", got.Expiry)
	}
	row, err := srv.DB.WebSession.Query().Where(websession.TokenHashEQ(hashSessionToken(token))).Only(srv.Ctx)
	if err != nil {
		t.Fatalf("query session: %v", err)
	}
	if row.Expiry.Before(time.Now().Add(2*time.Hour - time.Minute)) {
		t.Fatalf("database expiry should slide too, got %v", row.Expiry)
	}
	authMu.Lock()
	cached := sessions[hashSessionToken(token)].Expiry
	authMu.Unlock()
	if cached.Before(time.Now().Add(2*time.Hour - time.Minute)) {
		t.Fatalf("cache expiry should slide too, got %v", cached)
	}

	// A session with more than half its TTL left must not be extended.
	farExpiry := time.Now().Add(90 * time.Minute)
	token2, err := putSession(srv.DB, sessionData{
		UserID: 0, Username: "admin", Role: "admin", Expiry: farExpiry,
	})
	if err != nil {
		t.Fatalf("putSession: %v", err)
	}
	got2, ok := lookupSession(srv.DB, token2)
	if !ok {
		t.Fatal("valid session with >half TTL should be accepted")
	}
	if diff := got2.Expiry.Sub(farExpiry); diff > time.Second || diff < -time.Second {
		t.Fatalf("session with >half TTL should not slide: diff=%v", diff)
	}

	// Expired sessions stay invalid and are deleted from the database.
	expired, err := putSession(srv.DB, sessionData{
		UserID: 0, Username: "admin", Role: "admin", Expiry: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("putSession: %v", err)
	}
	if _, ok := lookupSession(srv.DB, expired); ok {
		t.Fatal("expired session must not be accepted")
	}
	if n, _ := srv.DB.WebSession.Query().Where(websession.TokenHashEQ(hashSessionToken(expired))).Count(srv.Ctx); n != 0 {
		t.Fatalf("expired session row should be deleted, got %d", n)
	}
}
