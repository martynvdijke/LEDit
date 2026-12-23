package handlers

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// FCM HTTP v1 delivery.
//
// The package performs no retries: the alert engine decides when a failure is
// worth another attempt. Result.Permanent distinguishes "this registration is
// gone and must be disabled" from an ordinary, usually transient, error.

// fcmScope is the only OAuth2 scope FCM HTTP v1 needs.
const fcmScope = "https://www.googleapis.com/auth/firebase.messaging"

const (
	fcmEndpointFormat = "https://fcm.googleapis.com/v1/projects/%s/messages:send"
	fcmTokenURI       = "https://oauth2.googleapis.com/token"
)

// FCMConfig holds the service-account fields needed to mint OAuth2 tokens.
type FCMConfig struct {
	ProjectID   string
	ClientEmail string
	PrivateKey  string // PEM service-account private key
}

// FCMNotification is a single push message rendered for FCM.
type FCMNotification struct {
	Title string
	Body  string
	URL   string // click-through URL, also sent as data
	Tag   string // collapses/replaces on web; also sent as data on Android
	Data  map[string]string
}

// FCMResult reports the outcome of a delivery attempt to one token.
type FCMResult struct {
	Target    string // FCM token
	Err       error
	Permanent bool // true => caller must disable the registration
}

// OK reports whether the delivery succeeded.
func (r FCMResult) OK() bool { return r.Err == nil }

// FCMSender sends notifications through Firebase Cloud Messaging HTTP v1.
type FCMSender struct {
	projectID string
	tokens    oauth2.TokenSource
	client    *http.Client
	endpoint  string
}

// NewFCMSender builds a sender that mints OAuth2 access tokens from the
// service-account fields. It returns an error if the credentials cannot be
// parsed. httpClient may be nil (http.DefaultClient).
func NewFCMSender(cfg FCMConfig, httpClient *http.Client) (*FCMSender, error) {
	if cfg.ProjectID == "" {
		return nil, errors.New("fcm: project ID is required")
	}
	if cfg.ClientEmail == "" || cfg.PrivateKey == "" {
		return nil, errors.New("fcm: client email and private key are required")
	}

	payload, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   cfg.ProjectID,
		"private_key":  cfg.PrivateKey,
		"client_email": cfg.ClientEmail,
		"token_uri":    fcmTokenURI,
	})
	if err != nil {
		return nil, fmt.Errorf("fcm: marshal credentials: %w", err)
	}

	// google.CredentialsFromJSON is lazy about the key material, so validate
	// the PEM here: a malformed key must fail at construction, not at the
	// first send.
	if err := validateServiceAccountKey(cfg.PrivateKey); err != nil {
		return nil, err
	}

	creds, err := google.CredentialsFromJSONWithTypeAndParams(
		context.Background(), payload, google.ServiceAccount,
		google.CredentialsParams{Scopes: []string{fcmScope}},
	)
	if err != nil {
		return nil, fmt.Errorf("fcm: parse credentials: %w", err)
	}

	return NewFCMSenderWithTokenSource(cfg.ProjectID, creds.TokenSource, httpClient, ""), nil
}

// NewFCMSenderWithTokenSource is the test seam: same behaviour but with an
// injected token source, so tests never call Google. An empty endpoint selects
// the real FCM API for projectID.
func NewFCMSenderWithTokenSource(projectID string, ts oauth2.TokenSource, httpClient *http.Client, endpoint string) *FCMSender {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if endpoint == "" {
		endpoint = fmt.Sprintf(fcmEndpointFormat, projectID)
	}
	return &FCMSender{
		projectID: projectID,
		// ReuseTokenSource caches the token and refreshes it on expiry; it is
		// safe for concurrent use, which lets Send be called from many
		// goroutines.
		tokens:   oauth2.ReuseTokenSource(nil, ts),
		client:   httpClient,
		endpoint: endpoint,
	}
}

// validateServiceAccountKey checks that the PEM block holds an RSA private key,
// which is the only key type Google service accounts use.
func validateServiceAccountKey(pemKey string) error {
	block, _ := pem.Decode([]byte(pemKey))
	if block == nil {
		return errors.New("fcm: private key is not valid PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return fmt.Errorf("fcm: parse private key: %w", err)
	}
	if _, ok := key.(*rsa.PrivateKey); !ok {
		return errors.New("fcm: private key is not an RSA key")
	}
	return nil
}

// fcmNotificationPayload is the cross-platform part of the message.
type fcmNotificationPayload struct {
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
}

// fcmAndroidChannelID is the notification channel MainActivity creates on
// Android O+; FCM uses it for notification messages so alerts are high
// importance and grouped under the app's alert channel.
const fcmAndroidChannelID = "ledit_alerts"

type fcmAndroidNotification struct {
	Icon      string `json:"icon,omitempty"`
	Tag       string `json:"tag,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
}

type fcmAndroid struct {
	Priority     string                  `json:"priority,omitempty"`
	Notification *fcmAndroidNotification `json:"notification,omitempty"`
}

type fcmMessageBody struct {
	Token        string                  `json:"token"`
	Notification *fcmNotificationPayload `json:"notification,omitempty"`
	Data         map[string]string       `json:"data,omitempty"`
	Android      *fcmAndroid             `json:"android,omitempty"`
}

type fcmRequest struct {
	Message fcmMessageBody `json:"message"`
}

// Send delivers n to each token, sequentially, and returns one result per token
// in input order. It never retries.
func (f *FCMSender) Send(ctx context.Context, tokens []string, n FCMNotification) []FCMResult {
	results := make([]FCMResult, 0, len(tokens))
	for _, token := range tokens {
		results = append(results, f.sendOne(ctx, token, n))
	}
	return results
}

func (f *FCMSender) sendOne(ctx context.Context, token string, n FCMNotification) FCMResult {
	res := FCMResult{Target: token}
	if token == "" {
		res.Err = errors.New("fcm: empty token")
		return res
	}

	body, err := json.Marshal(fcmRequest{Message: buildFCMMessage(token, n)})
	if err != nil {
		res.Err = errors.New("fcm: marshal request: " + err.Error())
		return res
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.endpoint, bytes.NewReader(body))
	if err != nil {
		res.Err = errors.New("fcm: build request: " + err.Error())
		return res
	}
	req.Header.Set("Content-Type", "application/json")

	tok, err := f.tokens.Token()
	if err != nil {
		res.Err = errors.New("fcm: access token unavailable")
		return res
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)

	resp, err := f.client.Do(req)
	if err != nil {
		res.Err = sanitizeFCMError(fmt.Errorf("fcm: request failed: %w", err), token)
		return res
	}
	defer func() { _ = resp.Body.Close() }()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	permanent, msg := classifyFCM(resp.StatusCode, raw)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return res
	}
	msg = strings.ReplaceAll(msg, token, "[token]")
	res.Err = fmt.Errorf("fcm: returned %d: %s", resp.StatusCode, msg)
	res.Permanent = permanent
	return res
}

func buildFCMMessage(token string, n FCMNotification) fcmMessageBody {
	data := make(map[string]string, len(n.Data)+2)
	for k, v := range n.Data {
		data[k] = v
	}
	// url is always present so the Flutter client can route a tap even when
	// the notification carries no explicit data payload.
	data["url"] = n.URL
	if n.Tag != "" {
		data["tag"] = n.Tag
	}

	msg := fcmMessageBody{
		Token: token,
		Notification: &fcmNotificationPayload{
			Title: n.Title,
			Body:  n.Body,
		},
		Data: data,
		Android: &fcmAndroid{
			Priority: "high",
			Notification: &fcmAndroidNotification{
				ChannelID: fcmAndroidChannelID,
			},
		},
	}

	if n.Tag != "" {
		msg.Android.Notification.Tag = n.Tag
	}

	return msg
}

type fcmErrorEnvelope struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// classifyFCM maps an FCM response to (permanent, readable message).
func classifyFCM(status int, body []byte) (permanent bool, message string) {
	message = http.StatusText(status)
	if message == "" {
		message = "unexpected response"
	}

	var env fcmErrorEnvelope
	if err := json.Unmarshal(body, &env); err == nil && env.Error.Message != "" {
		message = env.Error.Message
	}

	if status < 200 || status >= 300 {
		switch {
		case status == http.StatusNotFound:
			return true, message
		case env.Error.Status == "NOT_FOUND" || env.Error.Status == "UNREGISTERED":
			return true, message
		case env.Error.Status == "INVALID_ARGUMENT" &&
			strings.Contains(strings.ToLower(message), "registration token"):
			return true, message
		}
	}
	return false, message
}

func sanitizeFCMError(err error, token string) error {
	if token == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "[token]"))
}
