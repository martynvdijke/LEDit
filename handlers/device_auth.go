package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// deviceCodeTTL is how long the device has to complete browser approval.
	deviceCodeTTL = 600 * time.Second
	// devicePollInterval is the minimum recommended polling interval, in seconds.
	devicePollInterval = 2
	// deviceUserCodeLen is the length of the human-entered pairing code.
	deviceUserCodeLen = 6
	// devicePollMinGap guards against clients polling faster than the protocol.
	devicePollMinGap = 2 * time.Second

	// deviceStartPerHour limits starts per client IP.
	deviceStartPerHour = 10
	// deviceStartBurstPerMinute limits bursty starts per client IP.
	deviceStartBurstPerMinute = 5
	// devicePollPerMinute limits polls per client IP.
	devicePollPerMinute = 60
	// deviceApproveFailLimit limits failed approvals per user+IP.
	deviceApproveFailLimit  = 10
	deviceApproveFailWindow = 15 * time.Minute

	deviceTerminalRetention = 24 * time.Hour
)

// deviceUserCodeAlphabet excludes ambiguous characters I, O, 0 and 1.
const deviceUserCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

var (
	errDevicePending   = errors.New("device authorization pending")
	errDeviceSlowDown  = errors.New("device authorization slow down")
	errDeviceDenied    = errors.New("device authorization denied")
	errDeviceExpired   = errors.New("device authorization expired")
	errDeviceInvalid   = errors.New("device authorization invalid")
	errDeviceNotFound  = errors.New("device authorization not found")
	errDeviceRateLimit = errors.New("device authorization rate limited")
)

// ensureDeviceAuthTable creates the device pairing table when missing. The
// table is kept outside the ent schema because rows are short-lived and are
// consumed atomically with conditional SQL statements.
func ensureDeviceAuthTable(db *sql.DB) error {
	if db == nil {
		return errors.New("nil database handle")
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS device_authorizations (
			device_code_hash TEXT PRIMARY KEY,
			user_code_hash TEXT NOT NULL UNIQUE,
			device_name TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			user_id INTEGER NULL,
			approved_at INTEGER NULL,
			denied_at INTEGER NULL,
			consumed_at INTEGER NULL
		)`); err != nil {
		return err
	}
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_device_authorizations_expires_at ON device_authorizations(expires_at)`)
	return err
}

func hashDeviceSecret(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}

// normalizeDeviceUserCode canonicalises a user-entered pairing code:
// uppercase, stripping spaces, dashes and underscores. It returns the raw
// 6-character wire form, or "" when the input is not a valid code.
func normalizeDeviceUserCode(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(raw) {
		if r == ' ' || r == '-' || r == '_' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		b.WriteRune(r)
	}
	code := b.String()
	if len(code) != deviceUserCodeLen {
		return ""
	}
	for _, r := range code {
		if !strings.ContainsRune(deviceUserCodeAlphabet, r) {
			return ""
		}
	}
	return code
}

func generateDeviceUserCode() (string, error) {
	max := big.NewInt(int64(len(deviceUserCodeAlphabet)))
	var b strings.Builder
	for i := 0; i < deviceUserCodeLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(deviceUserCodeAlphabet[n.Int64()])
	}
	return b.String(), nil
}

func generateDeviceCode() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func truncateDeviceName(raw string, max int) string {
	raw = strings.TrimSpace(raw)
	if len([]rune(raw)) <= max {
		return raw
	}
	return string([]rune(raw)[:max])
}

type deviceAuthorization struct {
	DeviceCodeHash string
	UserCodeHash   string
	DeviceName     string
	IP             string
	CreatedAt      int64
	ExpiresAt      int64
	UserID         sql.NullInt64
	ApprovedAt     sql.NullInt64
	DeniedAt       sql.NullInt64
	ConsumedAt     sql.NullInt64
}

// deviceLimiter holds per-server in-memory rate limits and last-poll times.
type deviceLimiter struct {
	mu       sync.Mutex
	windows  map[string][]time.Time
	lastPoll map[string]time.Time
}

func newDeviceLimiter() *deviceLimiter {
	return &deviceLimiter{
		windows:  map[string][]time.Time{},
		lastPoll: map[string]time.Time{},
	}
}

func pruneWindow(events []time.Time, cutoff time.Time) []time.Time {
	out := events[:0]
	for _, t := range events {
		if t.After(cutoff) {
			out = append(out, t)
		}
	}
	return out
}

// allow reports whether another event fits within limit per window. An
// allowed event is recorded.
func (l *deviceLimiter) allow(key string, limit int, window time.Duration) bool {
	if l == nil {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	events := pruneWindow(l.windows[key], now.Add(-window))
	if len(events) >= limit {
		l.windows[key] = events
		return false
	}
	l.windows[key] = append(events, now)
	return true
}

// recordFailure records a failed approval/deny attempt and reports whether the
// caller is still within the allowed failure budget.
func (l *deviceLimiter) recordFailure(key string, limit int, window time.Duration) bool {
	if l == nil {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	events := pruneWindow(l.windows[key], now.Add(-window))
	if len(events) >= limit {
		l.windows[key] = events
		return false
	}
	l.windows[key] = append(events, now)
	return true
}

func (l *deviceLimiter) failureBlocked(key string, limit int, window time.Duration) bool {
	if l == nil {
		return false
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	events := pruneWindow(l.windows[key], now.Add(-window))
	l.windows[key] = events
	return len(events) >= limit
}

func (l *deviceLimiter) clearFailures(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.windows, key)
	l.mu.Unlock()
}

func (l *deviceLimiter) lastPollAt(hash string) (time.Time, bool) {
	if l == nil {
		return time.Time{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.lastPoll[hash]
	return t, ok
}

func (l *deviceLimiter) setLastPoll(hash string, at time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.lastPoll[hash] = at
	l.mu.Unlock()
}

func (l *deviceLimiter) clearLastPoll(hash string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.lastPoll, hash)
	l.mu.Unlock()
}

// pruneDeviceAuthorizations removes expired rows (when deleteExpired is true)
// and terminal rows older than 24 hours.
func (s *Server) pruneDeviceAuthorizations(ctx context.Context, now time.Time, deleteExpired bool) {
	if s.RawDB == nil {
		return
	}
	nowSec := now.Unix()
	if deleteExpired {
		_, _ = s.RawDB.ExecContext(ctx,
			`DELETE FROM device_authorizations WHERE expires_at <= ?`, nowSec)
	} else {
		// Keep recently expired rows so a polling client still gets
		// expired_token rather than invalid_grant.
		_, _ = s.RawDB.ExecContext(ctx,
			`DELETE FROM device_authorizations WHERE expires_at < ?`,
			now.Add(-deviceTerminalRetention).Unix())
	}
	terminalCutoff := now.Add(-deviceTerminalRetention).Unix()
	_, _ = s.RawDB.ExecContext(ctx, `
		DELETE FROM device_authorizations
		WHERE (consumed_at IS NOT NULL AND consumed_at < ?)
		   OR (denied_at IS NOT NULL AND denied_at < ?)
		   OR (approved_at IS NOT NULL AND approved_at < ? AND consumed_at IS NULL)`,
		terminalCutoff, terminalCutoff, terminalCutoff)
}

func scanDeviceAuthorization(row interface {
	Scan(dest ...any) error
}) (*deviceAuthorization, error) {
	var da deviceAuthorization
	err := row.Scan(
		&da.DeviceCodeHash, &da.UserCodeHash, &da.DeviceName, &da.IP,
		&da.CreatedAt, &da.ExpiresAt, &da.UserID, &da.ApprovedAt,
		&da.DeniedAt, &da.ConsumedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errDeviceNotFound
	}
	if err != nil {
		return nil, err
	}
	return &da, nil
}

func (s *Server) deviceAuthorizationByDeviceHash(ctx context.Context, hash string) (*deviceAuthorization, error) {
	if s.RawDB == nil {
		return nil, errors.New("device auth store unavailable")
	}
	return scanDeviceAuthorization(s.RawDB.QueryRowContext(ctx, `
		SELECT device_code_hash, user_code_hash, device_name, ip, created_at, expires_at,
		       user_id, approved_at, denied_at, consumed_at
		FROM device_authorizations WHERE device_code_hash = ?`, hash))
}

func (s *Server) deviceAuthorizationByUserHash(ctx context.Context, hash string) (*deviceAuthorization, error) {
	if s.RawDB == nil {
		return nil, errors.New("device auth store unavailable")
	}
	return scanDeviceAuthorization(s.RawDB.QueryRowContext(ctx, `
		SELECT device_code_hash, user_code_hash, device_name, ip, created_at, expires_at,
		       user_id, approved_at, denied_at, consumed_at
		FROM device_authorizations WHERE user_code_hash = ?`, hash))
}

// deviceVerificationBase derives the public origin from the request. It
// prefers the reverse proxy's X-Forwarded-Proto and Host headers so links
// point at the public URL the app is served from.
func deviceVerificationBase(c *gin.Context) string {
	scheme := "http"
	if proto := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0]); proto != "" {
		scheme = strings.ToLower(proto)
	} else if c.Request.TLS != nil {
		scheme = "https"
	}
	host := c.Request.Host
	if fh := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Host"), ",")[0]); fh != "" {
		host = fh
	}
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func deviceJSONError(c *gin.Context, status int, code, description string) {
	body := gin.H{"error": code}
	if description != "" {
		body["error_description"] = description
	}
	c.JSON(status, body)
}

// DeviceAuthStart begins a device pairing request. It is public: the client
// has no credential yet.
func (s *Server) DeviceAuthStart(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ip := c.ClientIP()
	if !s.deviceRL.allow(ip+"|device-start|minute", deviceStartBurstPerMinute, time.Minute) ||
		!s.deviceRL.allow(ip+"|device-start|hour", deviceStartPerHour, time.Hour) {
		deviceJSONError(c, http.StatusTooManyRequests, "rate_limited", "Too many pairing requests. Try again later.")
		return
	}

	var body struct {
		DeviceName string `json:"device_name"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := json.NewDecoder(c.Request.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		deviceJSONError(c, http.StatusBadRequest, "invalid_request", "The request body must be a JSON object.")
		return
	}
	deviceName := truncateDeviceName(body.DeviceName, 200)
	if deviceName == "" {
		deviceName = truncateDeviceName(c.Request.UserAgent(), 200)
	}
	if deviceName == "" {
		deviceName = truncateDeviceName(c.Request.Host, 200)
	}

	now := time.Now()
	ctx := c.Request.Context()
	s.pruneDeviceAuthorizations(ctx, now, true)

	deviceCode, err := generateDeviceCode()
	if err != nil {
		slog.Error("generate device code", "error", err)
		deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to start pairing.")
		return
	}

	var userCode string
	var inserted bool
	for attempt := 0; attempt < 3; attempt++ {
		userCode, err = generateDeviceUserCode()
		if err != nil {
			slog.Error("generate user code", "error", err)
			deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to start pairing.")
			return
		}
		userHash := hashDeviceSecret(userCode)
		var exists int
		err := s.RawDB.QueryRowContext(ctx,
			`SELECT COUNT(1) FROM device_authorizations WHERE user_code_hash = ?`, userHash).Scan(&exists)
		if err != nil {
			slog.Error("check user code collision", "error", err)
			deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to start pairing.")
			return
		}
		if exists > 0 {
			continue
		}
		_, err = s.RawDB.ExecContext(ctx, `
			INSERT INTO device_authorizations
				(device_code_hash, user_code_hash, device_name, ip, created_at, expires_at,
				 user_id, approved_at, denied_at, consumed_at)
			VALUES (?, ?, ?, ?, ?, ?, NULL, NULL, NULL, NULL)`,
			hashDeviceSecret(deviceCode), userHash, deviceName, truncateDeviceName(ip, 100),
			now.Unix(), now.Add(deviceCodeTTL).Unix(),
		)
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				continue
			}
			slog.Error("insert device authorization", "error", err)
			deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to start pairing.")
			return
		}
		inserted = true
		break
	}
	if !inserted {
		deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to generate a unique code.")
		return
	}

	verificationURI := deviceVerificationBase(c) + "/auth/device"
	s.recordAudit(c, auditEvent{
		ActorType: "device", ActorUsername: deviceName, AuthMethod: "device",
		Action: "auth.device.start", EntityType: "device", Outcome: "success",
		Summary:  "started device pairing for '" + deviceName + "'",
		Metadata: map[string]any{"device_name": deviceName},
	})
	c.JSON(http.StatusOK, gin.H{
		"device_code":               deviceCode,
		"user_code":                 userCode,
		"verification_uri":          verificationURI,
		"verification_uri_complete": verificationURI + "?code=" + url.QueryEscape(userCode),
		"expires_in":                int(deviceCodeTTL.Seconds()),
		"interval":                  devicePollInterval,
	})
}

// DeviceAuthPoll checks whether a paired request has been approved and, once
// approved, consumes it atomically and returns a normal web session token.
func (s *Server) DeviceAuthPoll(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ip := c.ClientIP()
	if !s.deviceRL.allow(ip+"|device-poll|minute", devicePollPerMinute, time.Minute) {
		deviceJSONError(c, http.StatusTooManyRequests, "rate_limited", "Too many polls. Slow down.")
		return
	}

	var body struct {
		DeviceCode string `json:"device_code"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := json.NewDecoder(c.Request.Body).Decode(&body); err != nil || strings.TrimSpace(body.DeviceCode) == "" {
		deviceJSONError(c, http.StatusBadRequest, "invalid_request", "device_code is required.")
		return
	}

	ctx := c.Request.Context()
	now := time.Now()
	s.pruneDeviceAuthorizations(ctx, now, false)
	hash := hashDeviceSecret(body.DeviceCode)
	da, err := s.deviceAuthorizationByDeviceHash(ctx, hash)
	if errors.Is(err, errDeviceNotFound) {
		deviceJSONError(c, http.StatusBadRequest, "invalid_grant", "This pairing request is invalid or was already used.")
		return
	}
	if err != nil {
		slog.Error("lookup device authorization", "error", err)
		deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to check pairing status.")
		return
	}
	if da.ConsumedAt.Valid {
		deviceJSONError(c, http.StatusBadRequest, "invalid_grant", "This pairing request is invalid or was already used.")
		return
	}
	if da.DeniedAt.Valid {
		deviceJSONError(c, http.StatusBadRequest, "access_denied", "The sign-in request was denied.")
		return
	}
	if da.ExpiresAt <= now.Unix() {
		deviceJSONError(c, http.StatusBadRequest, "expired_token", "This pairing request has expired. Start again.")
		return
	}

	if !da.ApprovedAt.Valid || !da.UserID.Valid {
		if last, ok := s.deviceRL.lastPollAt(hash); ok && now.Sub(last) < devicePollMinGap {
			c.Header("Retry-After", "5")
			deviceJSONError(c, http.StatusBadRequest, "slow_down", "Polling too quickly. Wait before trying again.")
			return
		}
		s.deviceRL.setLastPoll(hash, now)
		c.Header("Retry-After", "2")
		deviceJSONError(c, http.StatusBadRequest, "authorization_pending", "Waiting for approval in the browser.")
		return
	}

	// Consume atomically before issuing a credential so concurrent polls can
	// never mint two sessions.
	nowSec := now.Unix()
	res, err := s.RawDB.ExecContext(ctx, `
		UPDATE device_authorizations
		SET consumed_at = ?
		WHERE device_code_hash = ?
		  AND user_id IS NOT NULL
		  AND approved_at IS NOT NULL
		  AND denied_at IS NULL
		  AND consumed_at IS NULL
		  AND expires_at > ?`,
		nowSec, hash, nowSec)
	if err != nil {
		slog.Error("consume device authorization", "error", err)
		deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to complete pairing.")
		return
	}
	affected, _ := res.RowsAffected()
	if affected != 1 {
		// Another request consumed it, or state changed; classify the row.
		cur, qerr := s.deviceAuthorizationByDeviceHash(ctx, hash)
		if errors.Is(qerr, errDeviceNotFound) {
			deviceJSONError(c, http.StatusBadRequest, "invalid_grant", "This pairing request is invalid or was already used.")
			return
		}
		if qerr != nil {
			slog.Error("re-read device authorization", "error", qerr)
			deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to complete pairing.")
			return
		}
		switch {
		case cur.ConsumedAt.Valid:
			deviceJSONError(c, http.StatusBadRequest, "invalid_grant", "This pairing request is invalid or was already used.")
		case cur.DeniedAt.Valid:
			deviceJSONError(c, http.StatusBadRequest, "access_denied", "The sign-in request was denied.")
		case cur.ExpiresAt <= now.Unix():
			deviceJSONError(c, http.StatusBadRequest, "expired_token", "This pairing request has expired. Start again.")
		case !cur.ApprovedAt.Valid || !cur.UserID.Valid:
			c.Header("Retry-After", "2")
			deviceJSONError(c, http.StatusBadRequest, "authorization_pending", "Waiting for approval in the browser.")
		default:
			deviceJSONError(c, http.StatusBadRequest, "invalid_grant", "This pairing request is invalid or was already used.")
		}
		return
	}

	s.deviceRL.clearLastPoll(hash)
	userID := int(da.UserID.Int64)
	u, err := s.DB.User.Get(ctx, userID)
	if err != nil {
		// The approving account was deleted between approval and polling.
		deviceJSONError(c, http.StatusBadRequest, "invalid_grant", "The approving account is no longer available.")
		return
	}
	token, maxAge, err := s.createSession(u.ID, u.Username, string(u.Role))
	if err != nil {
		slog.Error("failed to create paired session", "error", err)
		deviceJSONError(c, http.StatusInternalServerError, "server_error", "Unable to create a session.")
		return
	}
	setSessionCookie(c, token, maxAge)
	email := ""
	if u.Email != nil {
		email = *u.Email
	}
	c.JSON(http.StatusOK, gin.H{
		"token":       token,
		"token_type":  "Cookie",
		"cookie_name": "session",
		"csrf":        csrfTokenForSession(token),
		"expires_in":  maxAge,
		"user": gin.H{
			"id":       u.ID,
			"name":     u.Username,
			"username": u.Username,
			"email":    email,
			"role":     string(u.Role),
		},
	})
}

// deviceSessionUser resolves the signed-in browser session to a user row. It
// returns false when there is no valid session cookie.
func (s *Server) deviceSessionUser(c *gin.Context) (string, *sessionData, bool) {
	token, err := c.Cookie("session")
	if err != nil || token == "" {
		return "", nil, false
	}
	sd, ok := lookupSession(s.DB, token)
	if !ok {
		return "", nil, false
	}
	return token, &sd, true
}

type devicePageData struct {
	State      string // start, pending, approved, denied, expired, invalid
	Code       string
	DeviceName string
	IP         string
	Created    string
	Expires    string
	Message    string
	CSRF       string
	Username   string
}

func (s *Server) renderDevicePage(c *gin.Context, status int, sessionToken string, data devicePageData) {
	token, _, _ := s.deviceSessionUser(c)
	csrf := csrfTokenForSession(token)
	if csrf == "" {
		csrf = csrfTokenForSession(sessionToken)
	}
	data.CSRF = csrf
	c.Header("Cache-Control", "no-store")
	c.HTML(status, "device.html", data)
}

func (s *Server) redirectDeviceLogin(c *gin.Context) {
	next := c.Request.URL.RequestURI()
	c.Redirect(http.StatusSeeOther, "/login?next="+url.QueryEscape(next))
}

// DeviceApprovalPage renders the browser half of the pairing flow. The user
// must already be signed in; otherwise they are sent through the normal login
// with the device URL preserved as the return target.
func (s *Server) DeviceApprovalPage(c *gin.Context) {
	sessionToken, sd, ok := s.deviceSessionUser(c)
	if !ok {
		s.redirectDeviceLogin(c)
		return
	}
	u, err := s.DB.User.Get(c.Request.Context(), sd.UserID)
	if err != nil {
		s.redirectDeviceLogin(c)
		return
	}

	data := devicePageData{Username: u.Username}
	rawCode := strings.TrimSpace(c.Query("code"))
	status := strings.TrimSpace(c.Query("status"))
	if rawCode == "" {
		if status == "denied" {
			data.State = "denied"
			s.renderDevicePage(c, http.StatusOK, sessionToken, data)
			return
		}
		data.State = "start"
		s.renderDevicePage(c, http.StatusOK, sessionToken, data)
		return
	}
	code := normalizeDeviceUserCode(rawCode)
	if code == "" {
		data.State = "invalid"
		data.Code = rawCode
		data.Message = "That pairing code is not valid. Codes are 6 characters from A-Z and 2-9 (no I, O, 0 or 1)."
		s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
		return
	}
	data.Code = code
	da, err := s.deviceAuthorizationByUserHash(c.Request.Context(), hashDeviceSecret(code))
	if errors.Is(err, errDeviceNotFound) {
		data.State = "invalid"
		data.Message = "That pairing code is not valid or has already been removed. Check the code on your device and try again."
		s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
		return
	}
	if err != nil {
		slog.Error("lookup device authorization by user code", "error", err)
		data.State = "invalid"
		data.Message = "The pairing request could not be checked. Try again."
		s.renderDevicePage(c, http.StatusInternalServerError, sessionToken, data)
		return
	}
	now := time.Now()
	data.DeviceName = da.DeviceName
	if data.DeviceName == "" {
		data.DeviceName = "Unknown device"
	}
	data.IP = da.IP
	if data.IP == "" {
		data.IP = "unknown"
	}
	data.Created = time.Unix(da.CreatedAt, 0).Format("2006-01-02 15:04:05 MST")
	data.Expires = time.Unix(da.ExpiresAt, 0).Format("15:04:05 MST")
	switch {
	case da.DeniedAt.Valid || status == "denied":
		data.State = "denied"
		s.renderDevicePage(c, http.StatusOK, sessionToken, data)
	case da.ApprovedAt.Valid || status == "approved":
		data.State = "approved"
		s.renderDevicePage(c, http.StatusOK, sessionToken, data)
	case da.ExpiresAt <= now.Unix():
		data.State = "expired"
		data.Message = "This pairing request has expired. Start again from your device to get a new code."
		s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
	default:
		data.State = "pending"
		s.renderDevicePage(c, http.StatusOK, sessionToken, data)
	}
}

// DeviceApprovalApprove binds a pending pairing request to the signed-in user.
func (s *Server) DeviceApprovalApprove(c *gin.Context) {
	sessionToken, sd, ok := s.deviceSessionUser(c)
	if !ok {
		s.redirectDeviceLogin(c)
		return
	}
	u, err := s.DB.User.Get(c.Request.Context(), sd.UserID)
	if err != nil {
		s.redirectDeviceLogin(c)
		return
	}
	if !validCSRFToken(csrfTokenForSession(sessionToken), c.PostForm("csrf_token")) {
		c.String(http.StatusForbidden, "invalid csrf token")
		return
	}
	code := normalizeDeviceUserCode(c.PostForm("code"))
	ip := c.ClientIP()
	failKey := "device-approve|" + ip + "|" + strconv.Itoa(u.ID)
	if s.deviceRL.failureBlocked(failKey, deviceApproveFailLimit, deviceApproveFailWindow) {
		data := devicePageData{Username: u.Username, State: "invalid", Code: code,
			Message: "Too many failed attempts. Wait a few minutes and try again."}
		s.renderDevicePage(c, http.StatusTooManyRequests, sessionToken, data)
		return
	}
	if code == "" {
		s.deviceRL.recordFailure(failKey, deviceApproveFailLimit, deviceApproveFailWindow)
		data := devicePageData{Username: u.Username, State: "invalid",
			Message: "Enter the 6-character code shown on your device."}
		s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
		return
	}
	now := time.Now()
	ctx := c.Request.Context()
	hash := hashDeviceSecret(code)
	res, err := s.RawDB.ExecContext(ctx, `
		UPDATE device_authorizations
		SET user_id = ?, approved_at = ?
		WHERE user_code_hash = ?
		  AND user_id IS NULL
		  AND approved_at IS NULL
		  AND denied_at IS NULL
		  AND consumed_at IS NULL
		  AND expires_at > ?`,
		u.ID, now.Unix(), hash, now.Unix())
	if err != nil {
		slog.Error("approve device authorization", "error", err)
		data := devicePageData{Username: u.Username, State: "invalid", Code: code,
			Message: "The pairing request could not be approved. Try again."}
		s.renderDevicePage(c, http.StatusInternalServerError, sessionToken, data)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		s.deviceRL.clearFailures(failKey)
		s.recordAudit(c, auditEvent{
			ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
			ActorRole: string(u.Role), AuthMethod: "session", Action: "auth.device.approve",
			EntityType: "device", EntityID: strconv.Itoa(u.ID), Outcome: "success",
			Summary:  u.Username + " approved device pairing",
			Metadata: map[string]any{"approved": true},
		})
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=approved")
		return
	}
	// No row changed: either this user already approved it (idempotent), or
	// the request is unknown, expired, denied, consumed or approved by another
	// account.
	da, qerr := s.deviceAuthorizationByUserHash(ctx, hash)
	if qerr == nil && da.ApprovedAt.Valid && da.UserID.Valid && int(da.UserID.Int64) == u.ID && !da.DeniedAt.Valid && da.ExpiresAt > now.Unix() {
		s.deviceRL.clearFailures(failKey)
		s.recordAudit(c, auditEvent{
			ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
			ActorRole: string(u.Role), AuthMethod: "session", Action: "auth.device.approve",
			EntityType: "device", EntityID: strconv.Itoa(u.ID), Outcome: "success",
			Summary:  u.Username + " re-confirmed approved device pairing",
			Metadata: map[string]any{"approved": true, "idempotent": true},
		})
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=approved")
		return
	}
	s.deviceRL.recordFailure(failKey, deviceApproveFailLimit, deviceApproveFailWindow)
	state := "invalid"
	msg := "This pairing request is no longer valid. It may have expired, been denied, or already been approved by another account."
	if qerr == nil {
		switch {
		case da.DeniedAt.Valid:
			state = "denied"
			msg = "This pairing request was denied."
		case da.ExpiresAt <= now.Unix():
			state = "expired"
			msg = "This pairing request has expired. Start again from your device."
		case da.ConsumedAt.Valid:
			msg = "This pairing request was already used."
		}
	}
	s.recordAudit(c, auditEvent{
		ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
		ActorRole: string(u.Role), AuthMethod: "session", Action: "auth.device.approve",
		EntityType: "device", EntityID: strconv.Itoa(u.ID), Outcome: "failure",
		Summary:  u.Username + " failed to approve device pairing: " + state,
		Metadata: map[string]any{"reason": state},
	})
	data := devicePageData{Username: u.Username, State: state, Code: code, Message: msg}
	s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
}

// DeviceApprovalDeny marks a pending pairing request as denied.
func (s *Server) DeviceApprovalDeny(c *gin.Context) {
	sessionToken, sd, ok := s.deviceSessionUser(c)
	if !ok {
		s.redirectDeviceLogin(c)
		return
	}
	u, err := s.DB.User.Get(c.Request.Context(), sd.UserID)
	if err != nil {
		s.redirectDeviceLogin(c)
		return
	}
	if !validCSRFToken(csrfTokenForSession(sessionToken), c.PostForm("csrf_token")) {
		c.String(http.StatusForbidden, "invalid csrf token")
		return
	}
	code := normalizeDeviceUserCode(c.PostForm("code"))
	now := time.Now()
	ctx := c.Request.Context()
	if code == "" {
		data := devicePageData{Username: u.Username, State: "invalid",
			Message: "Enter the 6-character code shown on your device."}
		s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
		return
	}
	res, err := s.RawDB.ExecContext(ctx, `
		UPDATE device_authorizations
		SET denied_at = ?
		WHERE user_code_hash = ?
		  AND approved_at IS NULL
		  AND consumed_at IS NULL
		  AND denied_at IS NULL
		  AND expires_at > ?`,
		now.Unix(), hashDeviceSecret(code), now.Unix())
	if err != nil {
		slog.Error("deny device authorization", "error", err)
		data := devicePageData{Username: u.Username, State: "invalid", Code: code,
			Message: "The pairing request could not be denied. Try again."}
		s.renderDevicePage(c, http.StatusInternalServerError, sessionToken, data)
		return
	}
	if n, _ := res.RowsAffected(); n == 1 {
		s.recordAudit(c, auditEvent{
			ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
			ActorRole: string(u.Role), AuthMethod: "session", Action: "auth.device.deny",
			EntityType: "device", EntityID: strconv.Itoa(u.ID), Outcome: "success",
			Summary:  u.Username + " denied device pairing",
			Metadata: map[string]any{"denied": true},
		})
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=denied")
		return
	}
	da, qerr := s.deviceAuthorizationByUserHash(ctx, hashDeviceSecret(code))
	if qerr == nil && da.DeniedAt.Valid && !da.ApprovedAt.Valid && !da.ConsumedAt.Valid && da.ExpiresAt > now.Unix() {
		s.recordAudit(c, auditEvent{
			ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
			ActorRole: string(u.Role), AuthMethod: "session", Action: "auth.device.deny",
			EntityType: "device", EntityID: strconv.Itoa(u.ID), Outcome: "success",
			Summary:  u.Username + " re-confirmed denied device pairing",
			Metadata: map[string]any{"denied": true, "idempotent": true},
		})
		c.Redirect(http.StatusSeeOther, "/auth/device?code="+url.QueryEscape(code)+"&status=denied")
		return
	}
	state := "invalid"
	msg := "This pairing request cannot be denied. It may have expired or already been approved."
	if qerr == nil {
		switch {
		case da.ApprovedAt.Valid:
			msg = "This pairing request was already approved."
		case da.ConsumedAt.Valid:
			msg = "This pairing request was already used."
		case da.ExpiresAt <= now.Unix():
			state = "expired"
			msg = "This pairing request has expired."
		}
	}
	data := devicePageData{Username: u.Username, State: state, Code: code, Message: msg}
	s.renderDevicePage(c, http.StatusBadRequest, sessionToken, data)
}
