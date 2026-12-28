package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
	"ledit/ent"
	"ledit/ent/user"
)

// OIDC config from env. Secrets via OIDC_CLIENT_SECRET_FILE (preferred) or
// OIDC_CLIENT_SECRET env. Never committed to git.
func oidcEnabled() bool {
	v := os.Getenv("OIDC_ENABLED")
	return v == "true" || v == "1"
}

func oidcSecret() string {
	if f := os.Getenv("OIDC_CLIENT_SECRET_FILE"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			if s := strings.TrimSpace(string(b)); s != "" {
				return s
			}
		}
	}
	return strings.TrimSpace(os.Getenv("OIDC_CLIENT_SECRET"))
}

func oidcScopes() []string {
	raw := os.Getenv("OIDC_SCOPES")
	if raw == "" {
		return []string{"openid", "email", "profile", "groups"}
	}
	return strings.Fields(strings.ReplaceAll(raw, ",", " "))
}

func oidcOAuthConfig() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     os.Getenv("OIDC_CLIENT_ID"),
		ClientSecret: oidcSecret(),
		RedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
		Scopes:       oidcScopes(),
		Endpoint: oauth2.Endpoint{
			// Discovered at login time; placeholder replaced in OIDCLogin.
			AuthURL:  strings.TrimSuffix(os.Getenv("OIDC_ISSUER_URL"), "/") + "/api/oidc/authorization",
			TokenURL: strings.TrimSuffix(os.Getenv("OIDC_ISSUER_URL"), "/") + "/api/oidc/token",
		},
	}
}

var (
	oidcMu       sync.Mutex
	oidcVerifier *oidc.IDTokenVerifier
	oidcIssuer   string
	oidcProvider *oidc.Provider
)

// oidcVerifierFor returns an ID token verifier discovered from the issuer.
func oidcVerifierFor(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	issuer := strings.TrimSuffix(os.Getenv("OIDC_ISSUER_URL"), "/")
	oidcMu.Lock()
	defer oidcMu.Unlock()
	if oidcVerifier != nil && oidcIssuer == issuer {
		return oidcVerifier, nil
	}
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	oidcProvider = p
	oidcIssuer = issuer
	oidcVerifier = p.Verifier(&oidc.Config{ClientID: os.Getenv("OIDC_CLIENT_ID")})
	return oidcVerifier, nil
}

func oidcRand(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func pkceChallenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func oidcCookieSecure() bool {
	return strings.HasPrefix(os.Getenv("OIDC_REDIRECT_URL"), "https://")
}

// OIDCLogin starts Authorization Code + PKCE S256 flow.
// APIAuthConfig reports which login methods a native client can offer. It is
// public and intentionally limited to booleans, matching what /login already
// reveals by rendering the SSO button.
func (s *Server) APIAuthConfig(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"oidc_enabled": oidcEnabled()})
}

func (s *Server) OIDCLogin(c *gin.Context) {
	if !oidcEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "oidc_disabled"})
		return
	}
	issuer := strings.TrimSuffix(os.Getenv("OIDC_ISSUER_URL"), "/")
	ctx := c.Request.Context()
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		c.HTML(http.StatusOK, "login.html", gin.H{"error": "OIDC discovery failed", "OIDCEnabled": true})
		return
	}
	oidcMu.Lock()
	oidcProvider = p
	oidcIssuer = issuer
	oidcVerifier = p.Verifier(&oidc.Config{ClientID: os.Getenv("OIDC_CLIENT_ID")})
	oidcMu.Unlock()

	state := oidcRand(24)
	nonce := oidcRand(24)
	verifier := oidcRand(32)
	secure := oidcCookieSecure()
	c.SetCookie("oidc_state", state, 600, "/", "", secure, true)
	c.SetCookie("oidc_nonce", nonce, 600, "/", "", secure, true)
	c.SetCookie("oidc_verifier", verifier, 600, "/", "", secure, true)
	if next := safeNext(c.Query("next")); next != "" {
		c.SetCookie("oidc_next", next, 600, "/", "", secure, true)
	}
	if c.Query("mobile") == "1" {
		// Marks a Custom Tab (native app) login: the callback answers with a
		// one-time code on ledit://auth instead of a session cookie + /admin/.
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie("oidc_mobile", "1", 600, "/", "", secure, true)
	}

	cfg := oidcOAuthConfig()
	cfg.Endpoint = p.Endpoint()
	cfg.Endpoint.AuthStyle = oauth2.AuthStyleInParams // client_secret_post per Authelia template
	authURL := cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	c.Redirect(http.StatusFound, authURL)
	s.recordAudit(c, auditEvent{
		ActorType: "anonymous", AuthMethod: "oidc", Action: "auth.oidc.login.start",
		EntityType: "user", Outcome: "success", Summary: "OIDC login started",
		Metadata: map[string]any{"mobile": c.Query("mobile") == "1"},
	})
}

type oidcClaims struct {
	Sub           string   `json:"sub"`
	Email         string   `json:"email"`
	EmailVerified bool     `json:"email_verified"`
	Groups        []string `json:"groups"`
	PreferredName string   `json:"preferred_username"`
	Name          string   `json:"name"`
	Nonce         string   `json:"nonce"`
}

// clearOIDCCallbackCookies removes the short-lived OIDC flow cookies. It is
// called for both browser and mobile callbacks, on success and on every error.
func clearOIDCCallbackCookies(c *gin.Context, secure bool) {
	c.SetSameSite(http.SameSiteLaxMode)
	for _, k := range []string{"oidc_state", "oidc_nonce", "oidc_verifier", "oidc_mobile", "oidc_next"} {
		c.SetCookie(k, "", -1, "/", "", secure, true)
	}
}

// OIDCCallback verifies state/nonce/PKCE + ID token, links/provisions user.
func (s *Server) OIDCCallback(c *gin.Context) {
	if !oidcEnabled() {
		c.JSON(http.StatusNotFound, gin.H{"error": "oidc_disabled"})
		return
	}
	stateC, stateErr := c.Cookie("oidc_state")
	nonceC, nonceErr := c.Cookie("oidc_nonce")
	verifierC, verifierErr := c.Cookie("oidc_verifier")
	mobileCookie, mobileErr := c.Cookie("oidc_mobile")
	mobile := mobileErr == nil && mobileCookie != ""
	nextCookie, nextErr := c.Cookie("oidc_next")
	next := ""
	if nextErr == nil {
		next = safeNext(nextCookie)
	}
	secure := oidcCookieSecure()
	clearOIDCCallbackCookies(c, secure)

	fail := func(message string) {
		s.recordAudit(c, auditEvent{
			ActorType: "anonymous", AuthMethod: "oidc", Action: "auth.oidc.login.failure",
			EntityType: "user", Outcome: "failure",
			Summary:  "OIDC login failed: " + message,
			Metadata: map[string]any{"reason": message, "mobile": mobile},
		})
		if mobile {
			c.Redirect(http.StatusFound, mobileAuthCallbackScheme+"://"+mobileAuthCallbackHost+"?error="+url.QueryEscape(message))
			return
		}
		c.HTML(http.StatusOK, "login.html", gin.H{"error": message, "OIDCEnabled": true})
	}

	stateQ := c.Query("state")
	if stateErr != nil || stateQ == "" || stateQ != stateC {
		fail("Invalid OIDC state")
		return
	}
	if nonceErr != nil {
		fail("Missing OIDC nonce")
		return
	}
	if verifierErr != nil {
		fail("Missing PKCE verifier")
		return
	}

	ctx := c.Request.Context()
	verifier, err := oidcVerifierFor(ctx)
	if err != nil || oidcProvider == nil {
		fail("OIDC discovery failed")
		return
	}
	cfg := oidcOAuthConfig()
	cfg.Endpoint = oidcProvider.Endpoint()
	cfg.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	tok, err := cfg.Exchange(ctx, c.Query("code"), oauth2.VerifierOption(verifierC))
	if err != nil {
		fail("OIDC code exchange failed")
		return
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok || rawID == "" {
		fail("Missing ID token")
		return
	}
	idTok, err := verifier.Verify(ctx, rawID)
	if err != nil {
		fail("Invalid ID token")
		return
	}
	var cl oidcClaims
	if err := idTok.Claims(&cl); err != nil {
		fail("Invalid ID token claims")
		return
	}
	if cl.Nonce != nonceC {
		fail("Invalid OIDC nonce")
		return
	}
	if !cl.EmailVerified || cl.Email == "" {
		fail("Verified email required")
		return
	}
	email := strings.ToLower(strings.TrimSpace(cl.Email))
	role := "viewer"
	for _, g := range cl.Groups {
		if g == "admins" {
			role = "admin"
			break
		}
	}

	// Determine whether this callback links an existing account or provisions
	// a new one, for the audit metadata (recorded after success).
	existingAccount := false
	if _, qerr := s.DB.User.Query().Where(user.OidcSubEQ(cl.Sub)).Only(s.Ctx); qerr == nil {
		existingAccount = true
	} else if _, qerr := s.DB.User.Query().Where(user.EmailEQ(email)).Only(s.Ctx); qerr == nil {
		existingAccount = true
	}

	u, err := s.linkOIDCUser(cl.Sub, email, role, cl.PreferredName, cl.Name)
	if err != nil || u == nil {
		fail("Failed to provision user")
		return
	}

	if mobile {
		code, err := s.storeMobileAuthCode(u.ID)
		if err != nil {
			slog.Error("failed to create mobile auth code", "error", err)
			fail("Unable to start session")
			return
		}
		s.recordAudit(c, auditEvent{
			ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
			ActorRole: string(u.Role), AuthMethod: "oidc", Action: "auth.oidc.login", EntityType: "user",
			EntityID: strconv.Itoa(u.ID), Outcome: "success",
			Summary: u.Username + " authenticated via OIDC (mobile)",
			Metadata: map[string]any{
				"linked_existing": existingAccount, "provisioned": !existingAccount, "mobile": true,
				"email": email,
			},
		})
		c.Redirect(http.StatusFound, mobileAuthCallbackScheme+"://"+mobileAuthCallbackHost+"?code="+url.QueryEscape(code))
		return
	}

	if err := s.startSession(c, u.ID, u.Username, string(u.Role)); err != nil {
		slog.Error("failed to persist OIDC session", "error", err)
		fail("Unable to start session")
		return
	}
	s.recordAudit(c, auditEvent{
		ActorType: actorTypeForRole(string(u.Role)), ActorID: strconv.Itoa(u.ID), ActorUsername: u.Username,
		ActorRole: string(u.Role), AuthMethod: "oidc", Action: "auth.oidc.login", EntityType: "user",
		EntityID: strconv.Itoa(u.ID), Outcome: "success",
		Summary: u.Username + " authenticated via OIDC",
		Metadata: map[string]any{
			"linked_existing": existingAccount, "provisioned": !existingAccount, "mobile": false,
			"email": email,
		},
	})
	if next == "" {
		next = "/admin/"
	}
	c.Redirect(http.StatusFound, next)
}

// linkOIDCUser resolves a verified OIDC identity to a local user, syncing the
// role from the `groups` claim on every login. Linking order: the stored
// oidc_sub, then a user with the same verified email, otherwise a newly
// provisioned account. Password login for linked users keeps working because
// only oidc_sub/auth_method/role are touched.
func (s *Server) linkOIDCUser(sub, email, role, preferred, name string) (*ent.User, error) {
	// Returning OIDC user: refresh email, role and auth method.
	if u, err := s.DB.User.Query().Where(user.OidcSubEQ(sub)).Only(s.Ctx); err == nil {
		return s.DB.User.UpdateOne(u).
			SetAuthMethod(user.AuthMethodOidc).
			SetEmail(email).
			SetRole(user.Role(role)).
			SetLastLoginAt(time.Now()).
			Save(s.Ctx)
	}
	// Existing (password) user with the same verified email: link the subject.
	if u, err := s.DB.User.Query().Where(user.EmailEQ(email)).Only(s.Ctx); err == nil {
		return s.DB.User.UpdateOne(u).
			SetOidcSub(sub).
			SetAuthMethod(user.AuthMethodOidc).
			SetRole(user.Role(role)).
			SetLastLoginAt(time.Now()).
			Save(s.Ctx)
	}
	// First OIDC login for this email: auto-provision.
	username := s.uniqueOIDCUsername(email, preferred, name)
	// Unusable random password so OIDC users cannot password-login.
	hash, _ := bcrypt.GenerateFromPassword([]byte(oidcRand(32)), bcrypt.DefaultCost)
	return s.DB.User.Create().
		SetUsername(username).
		SetPasswordHash(string(hash)).
		SetRole(user.Role(role)).
		SetEmail(email).
		SetOidcSub(sub).
		SetAuthMethod(user.AuthMethodOidc).
		SetCreatedAt(time.Now()).
		SetLastLoginAt(time.Now()).
		Save(s.Ctx)
}

// oidcUsername derives a valid unique username from email/name claims.
func oidcUsername(email, preferred, name string) string {
	candidates := []string{preferred, name, strings.Split(email, "@")[0]}
	var base string
	for _, cand := range candidates {
		sanitized := strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-', r == ' ':
				return r
			default:
				return '-'
			}
		}, strings.TrimSpace(cand))
		sanitized = strings.ReplaceAll(strings.Trim(sanitized, "-. "), " ", "-")
		if len(sanitized) >= 3 {
			base = sanitized[:min(64, len(sanitized))]
			break
		}
	}
	if base == "" {
		base = "oidc-user"
	}
	return base
}

// uniqueOIDCUsername returns a username derived from the OIDC claims that is
// still free in the user table. The schema enforces a unique username, so a
// first OIDC login whose derived name collides with an existing account (for
// example the seeded `admin` user) would otherwise fail provisioning entirely.
func (s *Server) uniqueOIDCUsername(email, preferred, name string) string {
	base := oidcUsername(email, preferred, name)
	if len(base) > 56 {
		base = base[:56]
	}
	candidate := base
	for i := 2; i <= 50; i++ {
		if _, err := s.DB.User.Query().Where(user.UsernameEQ(candidate)).Only(s.Ctx); err != nil {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%s", base, oidcRand(4))
}

// OIDCLogout clears local session then redirects to Authelia logout.
func (s *Server) OIDCLogout(c *gin.Context) {
	var sd sessionData
	hasSession := false
	if token, err := c.Cookie("session"); err == nil {
		sd, hasSession = lookupSession(s.DB, token)
		deleteSession(s.DB, token)
	}
	if hasSession {
		s.recordAudit(c, auditEvent{
			ActorType: actorTypeForRole(sd.Role), ActorID: strconv.Itoa(sd.UserID), ActorUsername: sd.Username,
			ActorRole: sd.Role, AuthMethod: "oidc", Action: "auth.logout", EntityType: "user",
			EntityID: strconv.Itoa(sd.UserID), Outcome: "success", Summary: sd.Username + " signed out (OIDC)",
		})
	} else {
		s.recordAudit(c, auditEvent{
			ActorType: "anonymous", AuthMethod: "oidc", Action: "auth.logout", EntityType: "user",
			Outcome: "success", Summary: "OIDC logout of unauthenticated request",
		})
	}
	clearSessionCookie(c)
	if issuer := strings.TrimSuffix(os.Getenv("OIDC_ISSUER_URL"), "/"); issuer != "" {
		base := strings.TrimSuffix(os.Getenv("OIDC_REDIRECT_URL"), "/api/auth/oidc/callback")
		if base == "" {
			base = "/"
		}
		c.Redirect(http.StatusFound, issuer+"/logout?post_logout_redirect_uri="+base)
		return
	}
	c.Redirect(http.StatusFound, "/login")
}
