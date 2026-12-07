package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"ledit/ent"
	"ledit/ent/pushdevice"
)

// Push (FCM) alert channel.
//
// PushSender plugs into the existing AlertSender fan-out next to Gotify and
// email, so the alert engine needs no knowledge of FCM. Devices register an FCM
// token through the authenticated API; the token list is read on every dispatch
// so register/unregister takes effect immediately.

const (
	// fcmBatchSize is the largest number of tokens handed to one Send call.
	fcmBatchSize = 500
	// maxPushDeviceBody bounds the JSON body accepted by the device endpoints.
	maxPushDeviceBody = 8 << 10
)

// PushSender delivers alerts to every active Android device via FCM.
type PushSender struct {
	DB  *ent.Client
	Cfg FCMConfig
}

func (p *PushSender) Name() string { return "push" }

func (p *PushSender) Enabled() bool {
	return p != nil &&
		p.DB != nil &&
		p.Cfg.ProjectID != "" &&
		p.Cfg.ClientEmail != "" &&
		p.Cfg.PrivateKey != ""
}

// Send delivers the alert to every registered device. Tokens FCM reports as
// gone are disabled so they are not retried forever. Delivery failures are
// returned aggregated, never fatal to the other channels.
func (p *PushSender) Send(ctx context.Context, a Alert) error {
	sender := cachedFCMSender(p.Cfg)
	if sender == nil {
		return nil
	}

	devices, err := p.DB.PushDevice.Query().
		Where(pushdevice.DisabledEQ(false)).
		All(ctx)
	if err != nil {
		return fmt.Errorf("push: list devices: %w", err)
	}
	tokens := make([]string, 0, len(devices))
	for _, d := range devices {
		if token := strings.TrimSpace(d.Token); token != "" {
			tokens = append(tokens, token)
		}
	}
	if len(tokens) == 0 {
		return nil
	}

	notification := FCMNotification{
		Title: a.Title,
		Body:  a.Message,
		Data:  map[string]string{"priority": fmt.Sprintf("%d", a.Priority)},
	}

	var firstErr error
	for start := 0; start < len(tokens); start += fcmBatchSize {
		end := start + fcmBatchSize
		if end > len(tokens) {
			end = len(tokens)
		}
		permanent := make([]string, 0)
		for _, result := range sender.Send(ctx, tokens[start:end], notification) {
			if result.OK() {
				continue
			}
			if firstErr == nil {
				firstErr = result.Err
			}
			if result.Permanent {
				permanent = append(permanent, result.Target)
			} else {
				slog.Debug("push delivery failed", "source", "alerting", "error", result.Err)
			}
		}
		if len(permanent) > 0 {
			if _, err := p.DB.PushDevice.Update().
				Where(pushdevice.TokenIn(permanent...)).
				SetDisabled(true).
				SetUpdatedAt(time.Now()).
				Save(ctx); err != nil {
				slog.Error("failed to disable push devices", "source", "alerting", "error", err)
			}
		}
	}
	return firstErr
}

// ---------------------------------------------------------------------------
// Sender cache
// ---------------------------------------------------------------------------

var (
	fcmMu     sync.Mutex
	fcmCache  *FCMSender
	fcmCacheK string
)

// cachedFCMSender returns a sender rebuilt only when the credentials change. A
// construction failure is remembered for that configuration so it is not
// retried on every alert.
func cachedFCMSender(cfg FCMConfig) *FCMSender {
	key := cfg.ProjectID + "|" + cfg.ClientEmail + "|" + fcmSecretHash(cfg.PrivateKey)

	fcmMu.Lock()
	defer fcmMu.Unlock()
	if fcmCacheK == key {
		return fcmCache
	}
	fcmCacheK = key
	fcmCache = nil
	sender, err := NewFCMSender(cfg, nil)
	if err != nil {
		slog.Error("failed to build FCM sender", "source", "alerting", "error", err)
		return nil
	}
	fcmCache = sender
	return sender
}

func fcmSecretHash(secret string) string {
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(secret))
	return fmt.Sprintf("%x", sum)
}

// ---------------------------------------------------------------------------
// API
// ---------------------------------------------------------------------------

// pushConfigResponse is the runtime Firebase client configuration. It contains
// no secrets: these values are already public in a Firebase app registration.
type pushConfigResponse struct {
	Enabled  bool                `json:"enabled"`
	Android  bool                `json:"android"`
	Firebase pushFirebaseOptions `json:"firebase"`
}

type pushFirebaseOptions struct {
	APIKey            string `json:"api_key"`
	AppID             string `json:"app_id"`
	MessagingSenderID string `json:"messaging_sender_id"`
	ProjectID         string `json:"project_id"`
}

// APIPushConfig answers the client capability endpoint. It is deliberately
// read-only and never returns the service-account credentials.
func (s *Server) APIPushConfig(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	as, err := s.DB.AlertSettings.Query().Only(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, pushConfigResponse{})
		return
	}
	firebase := pushFirebaseOptions{
		APIKey:            as.FirebaseAPIKey,
		AppID:             as.FirebaseAppID,
		MessagingSenderID: as.FirebaseSenderID,
		ProjectID:         as.FirebaseProjectID,
	}
	// A device may only register when the server can also send: client options
	// alone would register tokens nothing ever delivers to.
	ready := firebaseComplete(firebase) &&
		as.FcmClientEmail != "" && as.FcmPrivateKey != ""
	c.JSON(http.StatusOK, pushConfigResponse{
		Enabled:  as.PushEnabled,
		Android:  as.PushEnabled && ready,
		Firebase: firebase,
	})
}

// firebaseComplete reports whether the client options are all present; a
// half-filled configuration is reported as unavailable.
func firebaseComplete(f pushFirebaseOptions) bool {
	return f.APIKey != "" && f.AppID != "" && f.MessagingSenderID != "" && f.ProjectID != ""
}

type pushDeviceRequest struct {
	Token      string `json:"token"`
	Platform   string `json:"platform"`
	DeviceName string `json:"device_name"`
	AppVersion string `json:"app_version"`
}

// APIUpsertPushDevice registers or refreshes this device's FCM token. The row
// is owned by the authenticated account.
func (s *Server) APIUpsertPushDevice(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPushDeviceBody)
	var input pushDeviceRequest
	if err := json.NewDecoder(c.Request.Body).Decode(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body must be JSON"})
		return
	}
	token := strings.TrimSpace(input.Token)
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token is required"})
		return
	}
	platform := strings.TrimSpace(input.Platform)
	if platform == "" {
		platform = "android"
	}
	if platform != "android" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "platform must be android"})
		return
	}

	owner := 0
	if u := accountFromContext(c); u != nil {
		owner = u.ID
	}

	ctx := c.Request.Context()
	now := time.Now()
	// Refresh an existing token in place; a token identifies a device install,
	// so re-registering must not create a second row.
	updated, err := s.DB.PushDevice.Update().
		Where(pushdevice.TokenEQ(token)).
		SetPlatform(platform).
		SetDeviceName(strings.TrimSpace(input.DeviceName)).
		SetAppVersion(strings.TrimSpace(input.AppVersion)).
		SetOwnerID(owner).
		SetDisabled(false).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		slog.Error("failed to refresh push device", "source", "push", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not register the device"})
		return
	}
	if updated == 0 {
		err = s.DB.PushDevice.Create().
			SetToken(token).
			SetPlatform(platform).
			SetDeviceName(strings.TrimSpace(input.DeviceName)).
			SetAppVersion(strings.TrimSpace(input.AppVersion)).
			SetOwnerID(owner).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Exec(ctx)
		if err != nil {
			slog.Error("failed to register push device", "source", "push", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not register the device"})
			return
		}
	}
	c.JSON(http.StatusCreated, gin.H{"registered": true})
}

// APIDeletePushDevice forgets a token. It is idempotent.
func (s *Server) APIDeletePushDevice(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPushDeviceBody)
	var input struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(c.Request.Body).Decode(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request body must be JSON"})
		return
	}
	token := strings.TrimSpace(input.Token)
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token is required"})
		return
	}

	q := s.DB.PushDevice.Delete().Where(pushdevice.TokenEQ(token))
	if u := accountFromContext(c); u != nil {
		q = q.Where(pushdevice.OwnerIDEQ(u.ID))
	}
	if _, err := q.Exec(c.Request.Context()); err != nil {
		slog.Error("failed to remove push device", "source", "push", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not remove the device"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"removed": true})
}
