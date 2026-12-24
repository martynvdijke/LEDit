package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

var deviceCSRFRe = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

func deviceJSONRequest(t *testing.T, srv *Server, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(http.MethodPost, path, reader)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w
}

func startDevicePairing(t *testing.T, srv *Server) (deviceCode, userCode string) {
	t.Helper()
	w := deviceJSONRequest(t, srv, "/auth/device/start", map[string]string{"device_name": "LEDit test device"})
	if w.Code != http.StatusOK {
		t.Fatalf("device start = %d %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	return body["device_code"].(string), body["user_code"].(string)
}

func loginDeviceTestUser(t *testing.T, srv *Server) (cookie *http.Cookie, username string) {
	t.Helper()
	username = "pairuser" + time.Now().Format("150405.000000")
	createUserDirect(t, srv, username, "pairpass123", "admin")
	form := url.Values{"username": {username}, "password": {"pairpass123"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("login = %d %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "session" {
			return c, username
		}
	}
	t.Fatal("login did not set a session cookie")
	return nil, ""
}

func deviceFormRequest(t *testing.T, srv *Server, path, form string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w
}

func devicePageRequest(t *testing.T, srv *Server, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	return w
}

func TestDeviceUserCodeAlphabetAndNormalization(t *testing.T) {
	if len(deviceUserCodeAlphabet) != 32 {
		t.Fatalf("alphabet has %d chars, want 32", len(deviceUserCodeAlphabet))
	}
	for _, banned := range []rune{'I', 'O', '0', '1'} {
		if strings.ContainsRune(deviceUserCodeAlphabet, banned) {
			t.Fatalf("alphabet must exclude %q", banned)
		}
	}
	if got := normalizeDeviceUserCode("k7m-4qx"); got != "K7M4QX" {
		t.Fatalf("normalize lower/dash = %q", got)
	}
	if got := normalizeDeviceUserCode(" K7M_4QX "); got != "K7M4QX" {
		t.Fatalf("normalize spaces/underscore = %q", got)
	}
	for _, bad := range []string{"", "ABCDE", "ABCDEFG", "ABCDEI", "ABC0EF", "ABC1EF", "ABCOEF", "ABC$EF"} {
		if got := normalizeDeviceUserCode(bad); got != "" {
			t.Fatalf("normalize(%q) = %q, want invalid", bad, got)
		}
	}
	code, err := generateDeviceUserCode()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if len(code) != 6 || normalizeDeviceUserCode(code) != code {
		t.Fatalf("generated code %q is not a valid canonical 6-char code", code)
	}
}

func TestDeviceStartIsPublicAndStoresOnlyHashes(t *testing.T) {
	srv := newTestServerForRoles(t)
	w := deviceJSONRequest(t, srv, "/auth/device/start", map[string]string{"device_name": "My Phone"})
	if w.Code != http.StatusOK {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	deviceCode, _ := body["device_code"].(string)
	userCode, _ := body["user_code"].(string)
	if len(userCode) != 6 || normalizeDeviceUserCode(userCode) != userCode {
		t.Fatalf("user_code = %q, want canonical 6-char code", userCode)
	}
	if len(deviceCode) < 40 {
		t.Fatalf("device_code = %q, want 43-char random value", deviceCode)
	}
	if body["expires_in"].(float64) != 600 || body["interval"].(float64) != 2 {
		t.Fatalf("expires_in=%v interval=%v", body["expires_in"], body["interval"])
	}
	verification := body["verification_uri"].(string)
	if !strings.HasSuffix(verification, "/auth/device") {
		t.Fatalf("verification_uri = %q", verification)
	}
	if !strings.Contains(body["verification_uri_complete"].(string), "?code="+userCode) {
		t.Fatalf("verification_uri_complete = %q", body["verification_uri_complete"])
	}

	// Only hashes are stored; raw secrets never hit the table.
	rows, err := srv.RawDB.Query(`SELECT device_code_hash, user_code_hash, device_name FROM device_authorizations`)
	if err != nil {
		t.Fatalf("query rows: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var dh, uh, name string
		if err := rows.Scan(&dh, &uh, &name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if dh == deviceCode || uh == userCode {
			t.Fatal("raw device or user code stored in database")
		}
		sum := sha256.Sum256([]byte(deviceCode))
		if dh != hex.EncodeToString(sum[:]) {
			t.Fatalf("device hash mismatch: %s", dh)
		}
		sum = sha256.Sum256([]byte(userCode))
		if uh != hex.EncodeToString(sum[:]) {
			t.Fatalf("user hash mismatch: %s", uh)
		}
		if name != "My Phone" {
			t.Fatalf("device_name = %q", name)
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 row, got %d", count)
	}

	// Empty body is accepted and gets a default name.
	empty := deviceJSONRequest(t, srv, "/auth/device/start", nil)
	if empty.Code != http.StatusOK {
		t.Fatalf("start without body = %d %s", empty.Code, empty.Body.String())
	}
}

func TestDeviceFlowPendingSlowDownApproveAndSingleUse(t *testing.T) {
	srv := newTestServerForRoles(t)
	deviceCode, userCode := startDevicePairing(t, srv)

	// Pending.
	w := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("pending poll = %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("poll Cache-Control = %q", w.Header().Get("Cache-Control"))
	}
	if w.Header().Get("Retry-After") != "2" {
		t.Fatalf("pending Retry-After = %q, want 2", w.Header().Get("Retry-After"))
	}
	if body := decodeJSONMap(t, w); body["error"] != "authorization_pending" {
		t.Fatalf("pending error = %v", body["error"])
	}

	// Polling again immediately triggers slow_down.
	w = deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("fast poll = %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Retry-After") != "5" {
		t.Fatalf("slow_down Retry-After = %q, want 5", w.Header().Get("Retry-After"))
	}
	if body := decodeJSONMap(t, w); body["error"] != "slow_down" {
		t.Fatalf("fast poll error = %v", body["error"])
	}

	cookie, username := loginDeviceTestUser(t, srv)

	// Page prefilled from query accepts lowercase/dashed code.
	page := devicePageRequest(t, srv, "/auth/device?code="+url.QueryEscape(strings.ToLower(userCode[:3]+"-"+userCode[3:])), cookie)
	if page.Code != http.StatusOK {
		t.Fatalf("approval page = %d %s", page.Code, page.Body.String())
	}
	html := page.Body.String()
	for _, want := range []string{`name="code"`, `maxlength="9"`, `autocomplete="off"`, `placeholder="ABC123"`, "LEDit test device", `action="/auth/device/approve"`, `action="/auth/device/deny"`} {
		if !strings.Contains(html, want) {
			t.Fatalf("approval page missing %q", want)
		}
	}
	match := deviceCSRFRe.FindStringSubmatch(html)
	if len(match) != 2 {
		t.Fatal("approval page missing csrf token")
	}
	csrf := match[1]

	// Wrong CSRF is rejected and leaves the request pending.
	bad := deviceFormRequest(t, srv, "/auth/device/approve", url.Values{"code": {userCode}, "csrf_token": {"wrong"}}.Encode(), cookie)
	if bad.Code != http.StatusForbidden {
		t.Fatalf("bad csrf approve = %d", bad.Code)
	}

	form := url.Values{"code": {strings.ToLower(userCode)}, "csrf_token": {csrf}}.Encode()
	approve := deviceFormRequest(t, srv, "/auth/device/approve", form, cookie)
	if approve.Code != http.StatusSeeOther {
		t.Fatalf("approve = %d %s", approve.Code, approve.Body.String())
	}
	if loc := approve.Header().Get("Location"); !strings.Contains(loc, "status=approved") {
		t.Fatalf("approve Location = %q", loc)
	}

	// Idempotent repeat approval by the same user.
	again := deviceFormRequest(t, srv, "/auth/device/approve", form, cookie)
	if again.Code != http.StatusSeeOther {
		t.Fatalf("repeat approve = %d %s", again.Code, again.Body.String())
	}

	// Approved status page renders success.
	status := devicePageRequest(t, srv, "/auth/device?code="+userCode+"&status=approved", cookie)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "Device approved") {
		t.Fatalf("approved page = %d", status.Code)
	}

	// Poll consumes the approval and issues a normal session.
	// Approval bypasses the pending slow_down interval.
	poll := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if poll.Code != http.StatusOK {
		t.Fatalf("approved poll = %d %s", poll.Code, poll.Body.String())
	}
	body := decodeJSONMap(t, poll)
	token, _ := body["token"].(string)
	if token == "" || body["token_type"] != "Cookie" || body["cookie_name"] != "session" {
		t.Fatalf("unexpected poll body: %v", body)
	}
	if int(body["expires_in"].(float64)) <= 0 {
		t.Fatalf("expires_in = %v", body["expires_in"])
	}
	user := body["user"].(map[string]any)
	if user["username"] != username || user["role"] != "admin" {
		t.Fatalf("poll user = %v", user)
	}
	if body["csrf"] != csrfTokenForSession(token) {
		t.Fatalf("poll csrf does not match session token")
	}

	// The session token authenticates like any browser session.
	meReq := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	meReq.AddCookie(&http.Cookie{Name: "session", Value: token})
	me := httptest.NewRecorder()
	srv.ServeHTTP(me, meReq)
	if me.Code != http.StatusOK {
		t.Fatalf("paired session rejected by API: %d %s", me.Code, me.Body.String())
	}

	// Single use: a second poll reports invalid_grant.
	second := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if second.Code != http.StatusBadRequest || decodeJSONMap(t, second)["error"] != "invalid_grant" {
		t.Fatalf("reused poll = %d %s", second.Code, second.Body.String())
	}
}

func TestDeviceDenyFlow(t *testing.T) {
	srv := newTestServerForRoles(t)
	deviceCode, userCode := startDevicePairing(t, srv)
	cookie, _ := loginDeviceTestUser(t, srv)

	page := devicePageRequest(t, srv, "/auth/device?code="+userCode, cookie)
	match := deviceCSRFRe.FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatal("missing csrf token")
	}
	w := deviceFormRequest(t, srv, "/auth/device/deny",
		url.Values{"code": {userCode}, "csrf_token": {match[1]}}.Encode(), cookie)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("deny = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Location"), "status=denied") {
		t.Fatalf("deny Location = %q", w.Header().Get("Location"))
	}
	poll := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if poll.Code != http.StatusBadRequest || decodeJSONMap(t, poll)["error"] != "access_denied" {
		t.Fatalf("denied poll = %d %s", poll.Code, poll.Body.String())
	}
	// Page shows denied.
	status := devicePageRequest(t, srv, "/auth/device?code="+userCode+"&status=denied", cookie)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), "Sign-in denied") {
		t.Fatalf("denied page = %d %s", status.Code, status.Body.String())
	}
}

func TestDeviceExpiryAndBadCodes(t *testing.T) {
	srv := newTestServerForRoles(t)
	deviceCode, userCode := startDevicePairing(t, srv)
	if _, err := srv.RawDB.Exec(`UPDATE device_authorizations SET expires_at = ? WHERE user_code_hash = ?`,
		time.Now().Add(-time.Minute).Unix(), hashDeviceSecret(userCode)); err != nil {
		t.Fatalf("expire row: %v", err)
	}
	poll := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if poll.Code != http.StatusBadRequest || decodeJSONMap(t, poll)["error"] != "expired_token" {
		t.Fatalf("expired poll = %d %s", poll.Code, poll.Body.String())
	}

	// Unknown device code.
	unknown := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": "does-not-exist"})
	if unknown.Code != http.StatusBadRequest || decodeJSONMap(t, unknown)["error"] != "invalid_grant" {
		t.Fatalf("unknown poll = %d %s", unknown.Code, unknown.Body.String())
	}
	// Missing device code.
	missing := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{})
	if missing.Code != http.StatusBadRequest || decodeJSONMap(t, missing)["error"] != "invalid_request" {
		t.Fatalf("missing poll = %d %s", missing.Code, missing.Body.String())
	}

	// Page with malformed code is rejected.
	cookie, _ := loginDeviceTestUser(t, srv)
	bad := devicePageRequest(t, srv, "/auth/device?code=ABC", cookie)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "Code not recognised") {
		t.Fatalf("bad code page = %d %s", bad.Code, bad.Body.String())
	}
	// Approving a well-formed but unknown code is rejected.
	csrf := csrfTokenForSession(cookie.Value)
	w := deviceFormRequest(t, srv, "/auth/device/approve",
		url.Values{"code": {"ABCDEF"}, "csrf_token": {csrf}}.Encode(), cookie)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("approve unknown = %d %s", w.Code, w.Body.String())
	}
}

func TestDeviceApprovalRequiresSessionAndCSRF(t *testing.T) {
	srv := newTestServerForRoles(t)
	_, userCode := startDevicePairing(t, srv)

	// Signed-out page redirects to normal login preserving next.
	page := devicePageRequest(t, srv, "/auth/device?code="+userCode, nil)
	if page.Code != http.StatusSeeOther {
		t.Fatalf("signed-out page = %d", page.Code)
	}
	loc := page.Header().Get("Location")
	if !strings.HasPrefix(loc, "/login?next=") || !strings.Contains(loc, "%2Fauth%2Fdevice") {
		t.Fatalf("page redirect = %q", loc)
	}
	// Approve/deny without session redirect too.
	for _, path := range []string{"/auth/device/approve", "/auth/device/deny"} {
		w := deviceFormRequest(t, srv, path, "code="+userCode, nil)
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login?next=") {
			t.Fatalf("%s unauthenticated = %d %q", path, w.Code, w.Header().Get("Location"))
		}
	}

	// Login honours next so the user returns to the approval page.
	cookie, _ := loginDeviceTestUser(t, srv)
	next := "/auth/device?code=" + userCode
	username := "nextuser" + time.Now().Format("150405.000000")
	createUserDirect(t, srv, username, "nextpass123", "admin")
	loginBody := url.Values{"username": {username}, "password": {"nextpass123"}, "next": {next}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusFound || w.Header().Get("Location") != next {
		t.Fatalf("login with next = %d %q", w.Code, w.Header().Get("Location"))
	}
	// Reject an unsafe next.
	unsafe := url.Values{"username": {username}, "password": {"nextpass123"}, "next": {"https://evil.example/"}}.Encode()
	req = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(unsafe))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/admin/" {
		t.Fatalf("login with unsafe next = %d %q", w.Code, w.Header().Get("Location"))
	}

	// Approve with a valid session but missing CSRF is rejected.
	page = devicePageRequest(t, srv, "/auth/device?code="+userCode, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `name="csrf_token"`) {
		t.Fatalf("signed-in page = %d", page.Code)
	}
	noCSRF := deviceFormRequest(t, srv, "/auth/device/approve",
		url.Values{"code": {userCode}}.Encode(), cookie)
	if noCSRF.Code != http.StatusForbidden {
		t.Fatalf("approve without csrf = %d", noCSRF.Code)
	}
	denyNoCSRF := deviceFormRequest(t, srv, "/auth/device/deny",
		url.Values{"code": {userCode}}.Encode(), cookie)
	if denyNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("deny without csrf = %d", denyNoCSRF.Code)
	}
}

func TestDeviceDeletedApproverIsRejected(t *testing.T) {
	srv := newTestServerForRoles(t)
	deviceCode, userCode := startDevicePairing(t, srv)
	cookie, _ := loginDeviceTestUser(t, srv)
	csrf := csrfTokenForSession(cookie.Value)
	approve := deviceFormRequest(t, srv, "/auth/device/approve",
		url.Values{"code": {userCode}, "csrf_token": {csrf}}.Encode(), cookie)
	if approve.Code != http.StatusSeeOther {
		t.Fatalf("approve = %d %s", approve.Code, approve.Body.String())
	}
	// Delete the approving account before the device polls.
	var userID int
	if err := srv.RawDB.QueryRow(`SELECT user_id FROM device_authorizations WHERE user_code_hash = ?`,
		hashDeviceSecret(userCode)).Scan(&userID); err != nil {
		t.Fatalf("read approved user: %v", err)
	}
	if err := srv.DB.User.DeleteOneID(userID).Exec(srv.Ctx); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	poll := deviceJSONRequest(t, srv, "/auth/device/poll", map[string]string{"device_code": deviceCode})
	if poll.Code != http.StatusBadRequest || decodeJSONMap(t, poll)["error"] != "invalid_grant" {
		t.Fatalf("deleted approver poll = %d %s", poll.Code, poll.Body.String())
	}
}

func TestDeviceRateLimits(t *testing.T) {
	srv := newTestServerForRoles(t)

	// Six rapid starts from one IP: fifth succeeds, sixth is throttled.
	for i := 0; i < 5; i++ {
		w := deviceJSONRequest(t, srv, "/auth/device/start", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("start %d = %d", i+1, w.Code)
		}
	}
	sixth := deviceJSONRequest(t, srv, "/auth/device/start", nil)
	if sixth.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth start = %d %s", sixth.Code, sixth.Body.String())
	}

	// Failed approvals are capped per user+IP.
	cookie, _ := loginDeviceTestUser(t, srv)
	csrf := csrfTokenForSession(cookie.Value)
	for i := 0; i < deviceApproveFailLimit; i++ {
		w := deviceFormRequest(t, srv, "/auth/device/approve",
			url.Values{"code": {"ABCDEF"}, "csrf_token": {csrf}}.Encode(), cookie)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("failed approve %d = %d", i+1, w.Code)
		}
	}
	blocked := deviceFormRequest(t, srv, "/auth/device/approve",
		url.Values{"code": {"ABCDEF"}, "csrf_token": {csrf}}.Encode(), cookie)
	if blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("approve after failure limit = %d %s", blocked.Code, blocked.Body.String())
	}
}

func decodeJSONMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode JSON %q: %v", w.Body.String(), err)
	}
	return body
}
