package handlers

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
)

// csrfTokenForSession derives the CSRF token shown in a signed-in browser
// form from the HttpOnly session cookie token. Because the derivation is
// server-side and keyed by a secret the browser only holds in an HttpOnly
// cookie, a cross-site attacker cannot forge a matching form token.
func csrfTokenForSession(sessionToken string) string {
	if sessionToken == "" {
		return ""
	}
	h := sha256.Sum256([]byte("ledit-csrf:" + sessionToken))
	return hex.EncodeToString(h[:])
}

// validCSRFToken compares a submitted form token with the expected value in
// constant time.
func validCSRFToken(expected, got string) bool {
	if expected == "" || got == "" || len(expected) != len(got) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(got)) == 1
}
