package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	// mobileAuthCodeTTL is the lifetime of a one-time code handed to the
	// Custom Tab callback and exchanged by the native app.
	mobileAuthCodeTTL = 2 * time.Minute
	// mobileAuthCallbackScheme is the app's private URL scheme; the callback
	// is ledit://auth?code=... (or ?error=...).
	mobileAuthCallbackScheme = "ledit"
	mobileAuthCallbackHost   = "auth"
)

// ensureMobileAuthCodesTable creates the one-time code table if needed. It is
// deliberately kept outside the ent schema because codes live for only two
// minutes and are consumed atomically with a single SQL UPDATE.
func ensureMobileAuthCodesTable(db *sql.DB) error {
	if db == nil {
		return errors.New("nil database handle")
	}
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS mobile_auth_codes (
			code_hash TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL,
			used_at INTEGER NULL
		)`)
	return err
}

func newMobileAuthCode() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashMobileAuthCode(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

// storeMobileAuthCode creates a one-time code for the user and stores only its
// SHA-256 hash. The raw code is returned once for the redirect.
func (s *Server) storeMobileAuthCode(userID int) (string, error) {
	if s.RawDB == nil {
		return "", errors.New("mobile auth code store unavailable")
	}
	code, err := newMobileAuthCode()
	if err != nil {
		return "", err
	}
	now := time.Now()
	_, err = s.RawDB.ExecContext(context.Background(), `
		INSERT INTO mobile_auth_codes (code_hash, user_id, created_at, expires_at, used_at)
		VALUES (?, ?, ?, ?, NULL)`,
		hashMobileAuthCode(code),
		strconv.Itoa(userID),
		now.UnixNano(),
		now.Add(mobileAuthCodeTTL).UnixNano(),
	)
	if err != nil {
		return "", err
	}
	return code, nil
}

// consumeMobileAuthCode atomically marks an unused, unexpired code as used.
// The conditional UPDATE is the single-use gate: concurrent requests race on
// the same row and exactly one observes a changed row.
func (s *Server) consumeMobileAuthCode(ctx context.Context, code string) (int, bool, error) {
	if s.RawDB == nil {
		return 0, false, errors.New("mobile auth code store unavailable")
	}
	hash := hashMobileAuthCode(code)
	now := time.Now().UnixNano()
	res, err := s.RawDB.ExecContext(ctx, `
		UPDATE mobile_auth_codes
		SET used_at = ?
		WHERE code_hash = ? AND used_at IS NULL AND expires_at > ?`,
		now, hash, now)
	if err != nil {
		return 0, false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	if affected != 1 {
		return 0, false, nil
	}
	var userIDText string
	if err := s.RawDB.QueryRowContext(ctx,
		`SELECT user_id FROM mobile_auth_codes WHERE code_hash = ?`, hash).
		Scan(&userIDText); err != nil {
		return 0, false, err
	}
	userID, err := strconv.Atoi(userIDText)
	if err != nil {
		return 0, false, err
	}
	return userID, true, nil
}

type mobileExchangeRequest struct {
	Code string `json:"code"`
}

// MobileAuthExchange swaps a one-time OIDC callback code for a normal web
// session. It is the native-client counterpart of the browser callback's
// session cookie: the response sets the same `session` cookie and also returns
// its raw value in JSON for the app's own HTTP client.
func (s *Server) MobileAuthExchange(c *gin.Context) {
	if !oidcEnabled() {
		s.recordAudit(c, auditEvent{
			ActorType: "anonymous", AuthMethod: "oidc", Action: "auth.mobile.exchange",
			EntityType: "user", Outcome: "failure", Summary: "mobile auth exchange failed: OIDC disabled",
			Metadata: map[string]any{"reason": "oidc_disabled"},
		})
		c.JSON(http.StatusNotFound, gin.H{"error": "oidc_disabled"})
		return
	}
	var req mobileExchangeRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		s.recordAudit(c, auditEvent{
			ActorType: "anonymous", AuthMethod: "oidc", Action: "auth.mobile.exchange",
			EntityType: "user", Outcome: "failure", Summary: "mobile auth exchange failed: invalid request",
			Metadata: map[string]any{"reason": "invalid_request"},
		})
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	userID, ok, err := s.consumeMobileAuthCode(c.Request.Context(), req.Code)
	if err != nil {
		slog.Error("mobile auth code exchange failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "exchange_failed"})
		return
	}
	if !ok {
		s.recordAudit(c, auditEvent{
			ActorType: "anonymous", AuthMethod: "oidc", Action: "auth.mobile.exchange",
			EntityType: "user", Outcome: "failure", Summary: "mobile auth exchange failed: invalid code",
			Metadata: map[string]any{"reason": "invalid_code"},
		})
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_code"})
		return
	}
	u, err := s.DB.User.Get(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_user"})
		return
	}
	token, maxAge, err := s.createSession(u.ID, u.Username, string(u.Role))
	if err != nil {
		slog.Error("failed to persist mobile session", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "session_failed"})
		return
	}
	setSessionCookie(c, token, maxAge)
	s.recordAudit(c, auditEvent{
		ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
		ActorRole: string(u.Role), AuthMethod: "oidc", Action: "auth.mobile.exchange", EntityType: "user",
		EntityID: strconv.Itoa(u.ID), Outcome: "success", Summary: u.Username + " exchanged mobile auth code for a session",
		Metadata: map[string]any{"method": "mobile_code"},
	})
	c.JSON(http.StatusOK, gin.H{"session": token})
}
