package handlers

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"golang.org/x/crypto/bcrypt"
	"ledit/ent"
	"ledit/logging"
)

type Server struct {
	Router       *gin.Engine
	DB           *ent.Client
	RawDB        *stdsql.DB
	WSHub        *WSHub
	Ctx          context.Context
	LogStore     *logging.LogStore
	OTelExporter *logging.OTelExporter
	LogCleanup   *logging.LogCleanup
	Telemetry    *logging.Telemetry
	deviceRL     *deviceLimiter
}

func New(driver *sql.Driver, telemetry *logging.Telemetry) *Server {
	client := ent.NewClient(ent.Driver(driver))
	ctx := context.Background()

	if err := client.Schema.Create(ctx); err != nil {
		slog.Error("Failed to create schema resources", "error", err)
		panic(err)
	}

	rawDB := driver.DB()
	if err := ensureMobileAuthCodesTable(rawDB); err != nil {
		slog.Error("Failed to create mobile auth code table", "error", err)
		panic(err)
	}
	if err := ensureDeviceAuthTable(rawDB); err != nil {
		slog.Error("Failed to create device auth table", "error", err)
		panic(err)
	}

	// Restore browser sessions from the database.
	initSessionStore()

	// Bootstrap admin credentials on first run.
	initAdminSettings(client, ctx)

	// Seed user table from legacy admin if needed.
	seedUsers(client, ctx)

	// Backfill tokens for any legacy device rows that lack one.
	backfillDeviceTokens(client, ctx)

	// Seed built-in themes and import the legacy GeneralSettings.theme blob.
	seedThemes(client, ctx)
	InitThemeResolver(client, ctx)

	// Seed built-in effect presets.
	seedEffectPresets(client, ctx)

	// Initialize central logging system (DB-backed, OTEL-ready).
	// This sets slog.SetDefault, so all subsequent slog calls use it.
	logStore, otelExp, logCleanup := logging.InitLogging(client, "warn")

	router := gin.Default()
	// Trust only configured proxies for X-Forwarded-For (default loopback).
	_ = router.SetTrustedProxies(trustedProxiesFromEnv())

	// OpenTelemetry request tracing — creates spans for every HTTP request,
	// propagates trace context from incoming traceparent headers.
	if telemetry != nil && telemetry.IsEnabled() {
		router.Use(otelgin.Middleware("ledit"))
		router.Use(metricsMiddleware())
	}

	srv := &Server{
		Router:       router,
		DB:           client,
		RawDB:        rawDB,
		WSHub:        NewWSHub(client),
		Ctx:          ctx,
		LogStore:     logStore,
		OTelExporter: otelExp,
		LogCleanup:   logCleanup,
		Telemetry:    telemetry,
		deviceRL:     newDeviceLimiter(),
	}

	// The hub registers per-device input sinks through the server so the
	// device read loop never needs a *Server.
	srv.WSHub.Srv = srv

	globalServerDB = func() *ent.Client { return client }
	srv.setupRoutes()
	// Init sun/holiday context from DB
	if gs, err := client.GeneralSettings.Query().First(ctx); err == nil {
		RefreshTimeContext(gs)
		if gs.HolidayIcsURL != "" {
			// ponytail: 24h ticker goroutine, single global ticker; retain last-known on failure
			go func(url string) {
				ticker := time.NewTicker(24 * time.Hour)
				defer ticker.Stop()
				for range ticker.C {
					fctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					dates, err := FetchHolidayICS(fctx, url)
					cancel()
					if err != nil {
						_ = client.GeneralSettings.UpdateOneID(1).SetHolidayIcsError(err.Error()).Exec(context.Background())
						continue
					}
					jb, _ := json.Marshal(dates)
					_ = client.GeneralSettings.UpdateOneID(1).SetHolidayIcsDates(string(jb)).SetHolidayIcsFetchedAt(time.Now()).SetHolidayIcsError("").Exec(context.Background())
					if gs2, err := client.GeneralSettings.Query().First(context.Background()); err == nil {
						RefreshTimeContext(gs2)
					}
				}
			}(gs.HolidayIcsURL)
		}
	}
	StartEventRuleEngine(srv)
	StartIncidentManager(client)
	StartPluginManager(client)
	StartEffectPresetCache(client)
	StartGreetingWatcher(ctx, client, defaultHAFetcher(srv), srv)
	InitOutbound(srv)

	mqttCtrl = StartMQTT(srv)
	SetGlobalMqttCtrl(mqttCtrl)
	tgBot = StartTelegram(srv)
	StartInboundAdapters(srv)
	StartTransportDevices(srv)
	StartDiscovery(srv)
	InitChartRecording(client)
	_ = PurgeOldSamples(ctx, client)
	StartChartPurgeLoop(ctx, client)
	StartTimelapseWriter(client)

	return srv
}

// metricsMiddleware records HTTP request count and duration via OTel metrics.
func metricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		duration := time.Since(start)
		logging.RecordHTTPRequest(
			c.Request.Context(),
			c.Request.Method,
			c.FullPath(),
			c.Writer.Status(),
			duration,
		)
	}
}

func initAdminSettings(client *ent.Client, ctx context.Context) {
	disableAuth := os.Getenv("LEDIT_AUTH_DISABLE")
	if disableAuth == "true" || disableAuth == "1" {
		slog.Warn("Authentication is DISABLED by LEDIT_AUTH_DISABLE env var")
		authEnabled = false
		return
	}

	count, err := client.AdminSettings.Query().Count(ctx)
	if err != nil || count > 0 {
		authEnabled = true
		return
	}

	password := os.Getenv("LEDIT_ADMIN_PASSWORD")
	if password == "" {
		password = "ledit"
		slog.Warn("Using default admin password — set LEDIT_ADMIN_PASSWORD env var for security")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		slog.Error("Failed to hash admin password", "error", err)
		panic(err)
	}

	if _, err := client.AdminSettings.Create().SetUsername("admin").SetPasswordHash(string(hash)).Save(ctx); err != nil {
		slog.Error("Failed to create initial admin settings", "error", err)
		panic(err)
	}
	slog.Info("Initial admin credentials created")
	authEnabled = true
}

// backfillDeviceTokens assigns a token to any device row that lacks one
// (legacy rows created before per-device tokens were introduced).
func backfillDeviceTokens(client *ent.Client, ctx context.Context) {
	devices, err := client.DeviceSettings.Query().All(ctx)
	if err != nil {
		slog.Warn("Failed to query devices for token backfill", "error", err)
		return
	}
	for _, d := range devices {
		if d.Token == "" {
			if err := client.DeviceSettings.UpdateOne(d).SetToken(generateDeviceToken()).Exec(ctx); err != nil {
				slog.Warn("Failed to backfill device token", "id", d.ID, "error", err)
			}
		}
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Router.ServeHTTP(w, r)
}

// templatesDir locates the web/templates directory regardless of the current
// working directory (tests run from the package dir, the binary from the repo
// root). It walks upward from cwd until web/templates is found.
func templatesDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return "web/templates"
	}
	for {
		candidate := filepath.Join(dir, "web", "templates")
		if fi, err := os.Stat(candidate); err == nil && fi.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "web/templates"
		}
		dir = parent
	}
}

func (s *Server) setupRoutes() {
	tmpl := template.New("").Funcs(template.FuncMap{
		"isSelected": func(selected []string, name string) bool {
			for _, s := range selected {
				if s == name {
					return true
				}
			}
			return false
		},
		"effectPresets": func() []cachedEffectPreset {
			return cachedEffectPresets()
		},
		"eqIntPtr": func(p *int, v int) bool {
			return p != nil && *p == v
		},
		"index": func(item any, key any) any {
			if item == nil || key == nil {
				return ""
			}
			rv := reflect.ValueOf(item)
			if rv.Kind() == reflect.Ptr {
				if rv.IsNil() {
					return ""
				}
				rv = rv.Elem()
			}
			switch rv.Kind() {
			case reflect.Map:
				kv := reflect.ValueOf(key)
				// try direct map lookup; if key type mismatch, try string conversion
				mv := rv.MapIndex(kv)
				if mv.IsValid() {
					return mv.Interface()
				}
				// fallback: if key is int but map expects int, already handled; try string-key lookup for map[string]*
				if kv.Kind() == reflect.String {
					// already tried
				}
				return ""
			case reflect.Array, reflect.Slice, reflect.String:
				if idx, ok := key.(int); ok {
					if idx >= 0 && idx < rv.Len() {
						return rv.Index(idx).Interface()
					}
					return ""
				}
				if idx64, ok := key.(int64); ok {
					i := int(idx64)
					if i >= 0 && i < rv.Len() {
						return rv.Index(i).Interface()
					}
					return ""
				}
				return ""
			case reflect.Struct:
				// safe fallback: don't panic, return empty for index on struct (playlist_form error handling)
				return ""
			default:
				return ""
			}
		},
	})
	filepath.Walk(templatesDir(), func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".html") {
			return nil
		}
		_, err = tmpl.ParseFiles(path)
		return err
	})
	s.Router.SetHTMLTemplate(tmpl)

	s.Router.Use(s.AuditMiddleware())
	s.Router.Use(s.EInkMiddleware())
	s.Router.Use(s.SetupMiddleware())

	s.Router.Static("/static", "./web/static")
	s.Router.GET("/media/*filepath", func(c *gin.Context) {
		rel := c.Param("filepath")
		// Timelapse path is admin-only.
		if strings.HasPrefix(rel, "/timelapse") {
			if authEnabled {
				token := ""
				if t, err := c.Cookie("session"); err == nil {
					token = t
				}
				if _, valid := lookupSession(s.DB, token); !valid {
					// Also accept bearer token via IsAuthenticated when Server available
					if !strings.HasPrefix(c.GetHeader("Authorization"), "Bearer ") {
						c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
						return
					}
				}
			}
		}
		c.File(filepath.Join("./web/media", filepath.FromSlash(rel)))
	})

	s.Router.GET("/metrics", s.MetricsHandler)
	s.Router.GET("/", s.IndexHandler)
	// Guest remote shell (public, no server-rendered feed data).
	s.Router.GET("/remote", s.RemotePage)
	// Guest photo frame shell (public, secret arrives via URL fragment and is
	// exchanged for a short-lived HttpOnly cookie by /frame/session).
	s.Router.GET("/frame", s.FramePage)
	s.Router.POST("/frame/session", s.FrameSession)
	// Embeddable live widget shells (public, chrome-free; the device embed
	// reads its secret from the URL fragment and exchanges it at
	// /embed/session, so it never appears in a request line).
	s.Router.GET("/embed", s.EmbedPage)
	s.Router.GET("/embed/device/:id", s.EmbedDevicePage)
	s.Router.POST("/embed/session", s.EmbedSession)
	s.Router.GET("/ws/feed", s.WSHub.HandleWS)
	s.Router.GET("/ws/embed", s.WSHub.HandleEmbedWS)
	s.Router.GET("/ws/embed/device/:id", s.EmbedAuthMiddleware(), s.WSHub.HandleEmbedDeviceWS)
	s.Router.GET("/ws/device/:token", s.WSHub.HandleDeviceWS)
	// Device-accurate preview: admin session (not the device token), never
	// touches last_seen_at. AuthMiddleware redirects to /login on failure.
	// NOTE: the param must stay named ":token" — gin rejects a different
	// wildcard name at the same tree position as /ws/device/:token.
	s.Router.GET("/ws/device/:token/preview", s.AuthMiddleware(), s.WSHub.HandleDevicePreviewWS)
	s.Router.GET("/eink/toggle", s.AdminEInkToggleFeed)

	api := s.Router.Group("/api")
	{
		// Public only: health and TRMNL polling stay unauthenticated.
		api.GET("/trmnl/stats", s.APITrmnlStats)
		api.GET("/trmnl/messages", s.APITrmnlMessages)
		api.POST("/trmnl/messages/refresh", s.APITrmnlMessagesRefresh)
		api.GET("/health", s.APIHealth)
		// Personal read-only MCP server (Streamable HTTP). Authenticates with its
		// own MCP_TOKEN bearer secret inside the handler so it works regardless
		// of session state; POST only (other methods get 405 + Allow: POST).
		api.Any("/mcp", NewMCPHandlerWithServer(s).Handle)
		// Login capabilities for native clients (no secrets, mirrors /login).
		api.GET("/auth/config", s.APIAuthConfig)
		// OTel trace target for native clients (endpoint is public config, no
		// secrets); the mobile app fetches this on startup.
		api.GET("/otel-settings", s.PublicOTelSettings)
		// Frame snapshot: the shared feed is public; a device target is
		// authorized inside the handler (admin session or embed token).
		api.GET("/frame", s.APIFrame)

		// Guest remote: scoped X-Guest-Token auth, deliberately outside the
		// authenticated reads/mutations groups and never cookie-authenticated.
		api.GET("/guest/status", s.GuestAuthMiddleware(""), s.APIGuestStatus)
		api.POST("/guest/pause", s.GuestAuthMiddleware("pause"), s.APIGuestPause)
		api.POST("/guest/resume", s.GuestAuthMiddleware("pause"), s.APIGuestResume)
		api.POST("/guest/next", s.GuestAuthMiddleware("next"), s.APIGuestNext)
		api.POST("/guest/message", s.GuestAuthMiddleware("message"), s.APIGuestMessage)
		api.POST("/guest/photo", s.GuestAuthMiddleware("photo"), s.APIGuestPhotoUpload)

		// Authenticated reads: feed and notifications require session or bearer token.
		authReads := api.Group("")
		authReads.Use(s.RequireViewer())
		{
			authReads.GET("/feed/current", s.APIFeedStatus)
			authReads.GET("/analytics/weights", s.APIAnalyticsWeights)
			authReads.GET("/notifications", s.APINotificationHistory)
			authReads.GET("/incidents", s.APIIncidentList)
			authReads.GET("/delivery-log", s.APIDeliveryLog)
			authReads.GET("/playlists/resolve", s.HandlePlaylistResolve)
			// Remote-control REST surface (Flutter app / API clients).
			authReads.GET("/devices", s.APIDeviceList)
			authReads.GET("/playlists", s.APIPlaylistList)
			authReads.GET("/scenes", s.APISceneList)
			authReads.GET("/images", s.APIImageList)
			authReads.GET("/timelapse/frames", s.APITimelapseFrames)
			authReads.POST("/timelapse/export", s.APITimelapseExport)
			authReads.GET("/device/discovery", s.AdminDeviceDiscovery)
		}

		// Mutations: every write requires admin role.
		apiMut := api.Group("")
		apiMut.Use(s.RequireAdmin())
		{
			apiMut.POST("/feed/next", s.APIFeedNext)
			apiMut.POST("/feed/pause", s.APIFeedPause)
			apiMut.POST("/feed/resume", s.APIFeedResume)
			apiMut.POST("/feed/alarm/dismiss", s.APIFeedAlarmDismiss)
			apiMut.POST("/incidents/:id/resolve", s.APIIncidentResolve)
			apiMut.POST("/scenes/:id/preview", s.APIScenePreview)
			// Remote-control REST surface (Flutter app / API clients).
			apiMut.POST("/devices/:id/brightness", s.APIDeviceBrightness)
			apiMut.POST("/devices/:id/select", s.APIDeviceSelect)
			apiMut.POST("/devices/:id/message", s.APIDeviceMessage)
			apiMut.POST("/eventrules/:id/simulate", s.APIEventRuleSimulate)
			apiMut.GET("/control/actions", s.APIControlActions)
			apiMut.POST("/control/execute", s.APIControlExecute)
			apiMut.POST("/guest/photo/:id/approve", s.APIGuestPhotoApprove)
			apiMut.POST("/guest/photo/:id/reject", s.APIGuestPhotoReject)
			apiMut.POST("/device/discovery/:fingerprint/enroll", s.AdminDeviceEnroll)
			apiMut.POST("/device/discovery/:fingerprint/cancel", s.AdminDeviceEnrollmentCancel)
		}
		// Webhook routes: machine integrations authenticate via webhook key
		// (X-API-Key header or ?token=), not admin sessions.
		api.POST("/feed/priority", s.WebhookAuthMiddleware(), s.APIFeedPriority)
		api.POST("/webhook/notify", s.WebhookAuthMiddleware(), s.APIWebhookNotify)
		// Incident ingress: monitoring systems (Alertmanager/Grafana/Uptime
		// Kuma/Sentry) raise and resolve display takeovers via the webhook key.
		api.POST("/incident", s.WebhookAuthMiddleware(), s.APIIncidentIngest)
		// Inbound messaging: each adapter authenticates with its own signature
		// scheme (Discord Ed25519, Slack HMAC) or per-adapter secret (push
		// bridges), so these sit outside the session/webhook-key groups.
		api.POST("/inbound/discord", s.InboundDiscord)
		api.POST("/inbound/slack", s.InboundSlack)
		api.POST("/inbound/ntfy", s.InboundPush("ntfy"))
		api.POST("/inbound/gotify", s.InboundPush("gotify"))
		api.POST("/inbound/pushover", s.InboundPush("pushover"))
		// Device fleet endpoints: authenticate with the per-device token
		// (X-Device-Token header or ?token=), not sessions or the webhook key.
		api.GET("/device/provision", s.DeviceProvision)
		api.POST("/device/provision", s.DeviceProvision)
		api.GET("/device/firmware", s.DeviceFirmwareManifest)
		api.GET("/device/firmware/:version/artifact", s.DeviceFirmwareArtifact)
		api.POST("/device/firmware/report", s.DeviceFirmwareReport)
		// Test-only helpers (enabled when LEDIT_AUTH_DISABLE=true for Playwright).
		if os.Getenv("LEDIT_AUTH_DISABLE") == "true" || os.Getenv("LEDIT_AUTH_DISABLE") == "1" {
			api.POST("/test/seed-timelapse", s.TestSeedTimelapse)
			api.POST("/test/seed-discovery", s.TestSeedDiscovery)
			api.POST("/test/enable-auth", s.TestEnableAuth)
			api.POST("/test/disable-auth", s.TestDisableAuth)
		}
		api.GET("/display", s.WebhookAuthMiddleware(), s.APIDisplay)
		// Pixel art import (admin only)
		apiPixel := api.Group("/pixelart")
		apiPixel.Use(s.RequireAdmin())
		{
			apiPixel.POST("/import", s.PixelArtImport)
			apiPixel.POST("/import/preview", s.PixelArtImportPreview)
			apiPixel.POST("/generate", s.PixelArtGenerate)
			apiPixel.POST("/:id/refine", s.PixelArtRefine)
			apiPixel.POST("/:id/publish", s.PixelArtPublish)
		}
	}

	s.Router.GET("/setup", s.SetupPage)
	s.Router.POST("/setup", s.SetupAction)

	s.Router.GET("/login", s.LoginPage)
	s.Router.POST("/login", s.LoginAction)
	s.Router.GET("/logout", s.LogoutAction)

	// 6-character device pairing (public JSON API + signed-in approval page).
	s.Router.POST("/auth/device/start", s.DeviceAuthStart)
	s.Router.POST("/auth/device/poll", s.DeviceAuthPoll)
	s.Router.GET("/auth/device", s.DeviceApprovalPage)
	s.Router.POST("/auth/device/approve", s.DeviceApprovalApprove)
	s.Router.POST("/auth/device/deny", s.DeviceApprovalDeny)

	// Public legal pages. Both app stores and data-protection law require the
	// policy and deletion instructions to be readable before sign-in.
	s.Router.GET("/privacy", s.privacyPage)
	s.Router.GET("/terms", s.termsPage)
	s.Router.GET("/account/delete", s.accountDeletePage)
	s.Router.POST("/settings/account/delete", s.requireSessionAccount(), s.SettingsAccountDelete)

	// Account self-service API (session or bearer token).
	me := s.Router.Group("/api/v1")
	me.Use(s.RequireAccount())
	{
		me.GET("/me/export", s.APIMeExport)
		me.DELETE("/me", s.APIMeDelete)

		// Android push (FCM). The config carries only public Firebase client
		// options; registering a device binds the token to the account.
		me.GET("/push/config", s.APIPushConfig)
		me.POST("/push/devices", s.APIUpsertPushDevice)
		me.DELETE("/push/devices", s.APIDeletePushDevice)
	}

	// OIDC SSO via Authelia (no-op 404 when OIDC_ENABLED=false).
	s.Router.GET("/api/auth/oidc/login", s.OIDCLogin)
	s.Router.GET("/api/auth/oidc/callback", s.OIDCCallback)
	s.Router.GET("/api/auth/oidc/logout", s.OIDCLogout)
	// Native mobile clients exchange the one-time code from the Custom Tab
	// callback for a normal web session.
	s.Router.POST("/api/auth/mobile/exchange", s.MobileAuthExchange)

	// Password recovery (public: no auth required)
	s.Router.GET("/forgot-password", s.ForgotPasswordPage)
	s.Router.POST("/forgot-password", s.ForgotPasswordAction)
	s.Router.GET("/reset-password", s.ResetPasswordPage)
	s.Router.POST("/reset-password", s.ResetPasswordAction)

	admin := s.Router.Group("/admin")
	admin.Use(s.AuthMiddleware(), FlashMiddleware(), s.AdminRoleMiddleware())
	{
		admin.GET("/", s.AdminDashboard)
		admin.GET("/settings", s.AdminSettings)
		admin.POST("/settings", s.AdminSettingsSave)
		admin.POST("/settings/holidays/fetch", s.AdminHolidayFetch)
		admin.GET("/notifications", s.AdminNotifications)

		// Sonarr
		admin.GET("/datasources/sonarr/new", s.AdminSonarrNew)
		admin.POST("/datasources/sonarr/new", s.AdminSonarrCreate)
		admin.GET("/datasources/sonarr/:id/edit", s.AdminSonarrEdit)
		admin.POST("/datasources/sonarr/:id/edit", s.AdminSonarrUpdate)
		admin.POST("/datasources/sonarr/:id/delete", s.AdminSonarrDelete)

		// Radarr
		admin.GET("/datasources/radarr/new", s.AdminRadarrNew)
		admin.POST("/datasources/radarr/new", s.AdminRadarrCreate)
		admin.GET("/datasources/radarr/:id/edit", s.AdminRadarrEdit)
		admin.POST("/datasources/radarr/:id/edit", s.AdminRadarrUpdate)
		admin.POST("/datasources/radarr/:id/delete", s.AdminRadarrDelete)

		// F1
		admin.GET("/datasources/f1/new", s.AdminF1New)
		admin.POST("/datasources/f1/new", s.AdminF1Create)
		admin.GET("/datasources/f1/:id/edit", s.AdminF1Edit)
		admin.POST("/datasources/f1/:id/edit", s.AdminF1Update)
		admin.POST("/datasources/f1/:id/delete", s.AdminF1Delete)

		// Weather
		admin.GET("/datasources/weather/new", s.AdminWeatherNew)
		admin.POST("/datasources/weather/new", s.AdminWeatherCreate)
		admin.GET("/datasources/weather/:id/edit", s.AdminWeatherEdit)
		admin.POST("/datasources/weather/:id/edit", s.AdminWeatherUpdate)
		admin.POST("/datasources/weather/:id/delete", s.AdminWeatherDelete)

		// HomeAssistant
		admin.GET("/datasources/homeassistant/new", s.AdminHomeAssistantNew)
		admin.POST("/datasources/homeassistant/new", s.AdminHomeAssistantCreate)
		admin.GET("/datasources/homeassistant/:id/edit", s.AdminHomeAssistantEdit)
		admin.POST("/datasources/homeassistant/:id/edit", s.AdminHomeAssistantUpdate)
		admin.POST("/datasources/homeassistant/:id/delete", s.AdminHomeAssistantDelete)

		// Untappd
		admin.GET("/datasources/untappd/new", s.AdminUntappdNew)
		admin.POST("/datasources/untappd/new", s.AdminUntappdCreate)
		admin.GET("/datasources/untappd/:id/edit", s.AdminUntappdEdit)
		admin.POST("/datasources/untappd/:id/edit", s.AdminUntappdUpdate)
		admin.POST("/datasources/untappd/:id/delete", s.AdminUntappdDelete)

		// Images
		admin.GET("/datasources/images/new", s.AdminImageNew)
		admin.POST("/datasources/images/new", s.AdminImageCreate)
		admin.GET("/datasources/images/:id/edit", s.AdminImageEdit)
		admin.POST("/datasources/images/:id/edit", s.AdminImageUpdate)
		admin.POST("/datasources/images/:id/delete", s.AdminImageDelete)

		// Videos
		admin.GET("/datasources/videos/new", s.AdminVideoNew)
		admin.POST("/datasources/videos/new", s.AdminVideoCreate)
		admin.GET("/datasources/videos/:id/edit", s.AdminVideoEdit)
		admin.POST("/datasources/videos/:id/edit", s.AdminVideoUpdate)
		admin.POST("/datasources/videos/:id/delete", s.AdminVideoDelete)

		// Crypto
		admin.GET("/datasources/crypto/new", s.AdminCryptoNew)
		admin.POST("/datasources/crypto/new", s.AdminCryptoCreate)
		admin.GET("/datasources/crypto/:id/edit", s.AdminCryptoEdit)
		admin.POST("/datasources/crypto/:id/edit", s.AdminCryptoUpdate)
		admin.POST("/datasources/crypto/:id/delete", s.AdminCryptoDelete)

		// Schedules
		admin.GET("/schedules", s.AdminScheduleList)
		admin.GET("/schedules/new", s.AdminScheduleNew)
		admin.POST("/schedules/new", s.AdminScheduleCreate)
		admin.GET("/schedules/:id/edit", s.AdminScheduleEdit)
		admin.POST("/schedules/:id/edit", s.AdminScheduleUpdate)
		admin.POST("/schedules/:id/delete", s.AdminScheduleDelete)

		// Devices (Phase 7)
		admin.GET("/devices", s.AdminDeviceSettingsList)
		admin.GET("/devices/new", s.AdminDeviceSettingsNew)
		admin.POST("/devices/new", s.AdminDeviceSettingsCreate)
		admin.GET("/devices/:id/edit", s.AdminDeviceSettingsEdit)
		admin.POST("/devices/:id/edit", s.AdminDeviceSettingsUpdate)
		admin.GET("/devices/:id/preview", s.AdminDevicePreview)
		admin.POST("/devices/:id/delete", s.AdminDeviceSettingsDelete)

		// Groups
		admin.GET("/groups", s.AdminGroupList)
		admin.GET("/groups/new", s.AdminGroupNew)
		admin.POST("/groups/new", s.AdminGroupCreate)
		admin.GET("/groups/:id", s.AdminGroupDetail)
		admin.POST("/groups/:id", s.AdminGroupUpdate)
		admin.GET("/api/groups", s.APIGroupList)
		admin.POST("/api/groups", s.APIGroupCreate)
		admin.DELETE("/api/groups/:id", s.APIGroupDelete)
		admin.POST("/api/groups/:id/members", s.APIGroupAddMember)
		admin.DELETE("/api/groups/:id/members/:deviceId", s.APIGroupRemoveMember)
		admin.POST("/api/groups/:id/feed/pause", s.APIGroupFeedPause)
		admin.POST("/api/groups/:id/feed/resume", s.APIGroupFeedResume)
		admin.POST("/api/groups/:id/feed/next", s.APIGroupFeedNext)
		admin.POST("/api/groups/:id/feed/priority", s.APIGroupFeedPriority)

		// Themes (Phase 8)
		admin.GET("/themes", s.AdminThemeList)
		admin.GET("/themes/:id/edit", s.AdminThemeEditor)
		admin.POST("/themes/:id/edit", s.AdminThemeSave)
		admin.POST("/themes/:id/duplicate", s.AdminThemeDuplicate)
		admin.POST("/themes/:id/delete", s.AdminThemeDelete)
		admin.POST("/themes/:id/default", s.AdminThemeSetDefault)
		admin.POST("/theme/assign", s.AdminThemeAssign)

		// Effect presets (procedural, theme-driven sources).
		admin.GET("/effects", s.AdminEffectList)
		admin.GET("/effects/new", s.AdminEffectNew)
		admin.GET("/effects/:id/edit", s.AdminEffectEditor)
		admin.POST("/effects/:id/edit", s.AdminEffectSave)
		admin.POST("/effects/:id/duplicate", s.AdminEffectDuplicate)
		admin.POST("/effects/:id/delete", s.AdminEffectDelete)
		admin.POST("/preview/effect", s.AdminPreviewEffect)
		// Legacy URL kept working.
		admin.GET("/theme", s.AdminThemeLegacyRedirect)
		admin.POST("/theme", s.AdminThemeLegacyRedirect)

		// Stock
		admin.GET("/datasources/stock/new", s.AdminStockNew)
		admin.POST("/datasources/stock/new", s.AdminStockCreate)
		admin.GET("/datasources/stock/:id/edit", s.AdminStockEdit)
		admin.POST("/datasources/stock/:id/edit", s.AdminStockUpdate)
		admin.POST("/datasources/stock/:id/delete", s.AdminStockDelete)

		// RSS Feed
		admin.GET("/datasources/rssfeed/new", s.AdminRssFeedNew)
		admin.POST("/datasources/rssfeed/new", s.AdminRssFeedCreate)
		admin.GET("/datasources/rssfeed/:id/edit", s.AdminRssFeedEdit)
		admin.POST("/datasources/rssfeed/:id/edit", s.AdminRssFeedUpdate)
		admin.POST("/datasources/rssfeed/:id/delete", s.AdminRssFeedDelete)

		// Calendar
		admin.GET("/datasources/calendar/new", s.AdminCalendarNew)
		admin.POST("/datasources/calendar/new", s.AdminCalendarCreate)
		admin.GET("/datasources/calendar/:id/edit", s.AdminCalendarEdit)
		admin.POST("/datasources/calendar/:id/edit", s.AdminCalendarUpdate)
		admin.POST("/datasources/calendar/:id/delete", s.AdminCalendarDelete)

		// Google Calendar
		admin.GET("/datasources/googlecalendar/new", s.AdminGoogleCalendarNew)
		admin.POST("/datasources/googlecalendar/new", s.AdminGoogleCalendarCreate)
		admin.GET("/datasources/googlecalendar/:id/edit", s.AdminGoogleCalendarEdit)
		admin.POST("/datasources/googlecalendar/:id/edit", s.AdminGoogleCalendarUpdate)
		admin.POST("/datasources/googlecalendar/:id/delete", s.AdminGoogleCalendarDelete)

		// News
		admin.GET("/datasources/newsfeed/new", s.AdminNewsFeedNew)
		admin.POST("/datasources/newsfeed/new", s.AdminNewsFeedCreate)
		admin.GET("/datasources/newsfeed/:id/edit", s.AdminNewsFeedEdit)
		admin.POST("/datasources/newsfeed/:id/edit", s.AdminNewsFeedUpdate)
		admin.POST("/datasources/newsfeed/:id/delete", s.AdminNewsFeedDelete)

		// Custom API
		admin.GET("/datasources/genericapi/new", s.AdminGenericAPINew)
		admin.POST("/datasources/genericapi/new", s.AdminGenericAPICreate)
		admin.GET("/datasources/genericapi/:id/edit", s.AdminGenericAPIEdit)
		admin.POST("/datasources/genericapi/:id/edit", s.AdminGenericAPIUpdate)
		admin.POST("/datasources/genericapi/:id/delete", s.AdminGenericAPIDelete)

		// Transit
		admin.GET("/datasources/transit/new", s.AdminTransitNew)
		admin.POST("/datasources/transit/new", s.AdminTransitCreate)
		admin.GET("/datasources/transit/:id/edit", s.AdminTransitEdit)
		admin.POST("/datasources/transit/:id/edit", s.AdminTransitUpdate)
		admin.POST("/datasources/transit/:id/delete", s.AdminTransitDelete)

		admin.GET("/api/transit", s.APITransitList)
		admin.GET("/api/transit/:id", s.APITransitGet)
		admin.POST("/api/transit", s.APITransitCreate)
		admin.PUT("/api/transit/:id", s.APITransitUpdate)
		admin.DELETE("/api/transit/:id", s.APITransitDelete)

		// Uptime
		admin.GET("/datasources/uptime/new", func(c *gin.Context) {
			s.renderPage(c, 200, "datasource_form.html", gin.H{"type": "Uptime", "endpoint": "uptime", "has_config": true})
		})
		admin.POST("/datasources/uptime/new", func(c *gin.Context) { s.createFieldDS(c, "uptime") })
		admin.GET("/datasources/uptime/:id/edit", func(c *gin.Context) { s.editFieldDS(c, "uptime", nil) })
		admin.POST("/datasources/uptime/:id/edit", func(c *gin.Context) { s.updateFieldDS(c, "uptime") })
		admin.POST("/datasources/uptime/:id/delete", func(c *gin.Context) { s.deleteFieldDS(c, "uptime") })

		// Pi-hole
		admin.GET("/datasources/pihole/new", func(c *gin.Context) { s.renderForm(c, "Pi-hole", "pihole", false, nil) })
		admin.POST("/datasources/pihole/new", func(c *gin.Context) { s.createTokenURLDS(c, "pihole") })
		admin.GET("/datasources/pihole/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "pihole") })
		admin.POST("/datasources/pihole/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "pihole") })
		admin.POST("/datasources/pihole/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "pihole") })

		// GitHub
		admin.GET("/datasources/github/new", func(c *gin.Context) { s.renderForm(c, "GitHub", "github", false, nil) })
		admin.POST("/datasources/github/new", func(c *gin.Context) { s.createTokenURLDS(c, "github") })
		admin.GET("/datasources/github/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "github") })
		admin.POST("/datasources/github/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "github") })
		admin.POST("/datasources/github/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "github") })

		// Sports
		admin.GET("/datasources/sports/new", s.AdminSportsNew)
		admin.POST("/datasources/sports/new", s.AdminSportsCreate)
		admin.GET("/datasources/sports/:id/edit", s.AdminSportsEdit)
		admin.POST("/datasources/sports/:id/edit", s.AdminSportsUpdate)
		admin.POST("/datasources/sports/:id/delete", s.AdminSportsDelete)
		admin.GET("/sports", s.AdminSportsList)
		admin.GET("/api/sports", s.APISportsList)
		admin.GET("/api/sports/:id", s.APISportsGet)
		admin.POST("/api/sports", s.APISportsCreate)
		admin.PUT("/api/sports/:id", s.APISportsUpdate)
		admin.DELETE("/api/sports/:id", s.APISportsDelete)

		// Sun/Moon
		admin.GET("/datasources/sunmoon/new", func(c *gin.Context) { s.renderForm(c, "Sun/Moon", "sunmoon", false, nil) })
		admin.POST("/datasources/sunmoon/new", func(c *gin.Context) { s.createTokenURLDS(c, "sunmoon") })
		admin.GET("/datasources/sunmoon/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "sunmoon") })
		admin.POST("/datasources/sunmoon/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "sunmoon") })
		admin.POST("/datasources/sunmoon/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "sunmoon") })

		// Jellyfin
		admin.GET("/datasources/jellyfin/new", func(c *gin.Context) { s.renderForm(c, "Jellyfin", "jellyfin", false, nil) })
		admin.POST("/datasources/jellyfin/new", func(c *gin.Context) { s.createTokenURLDS(c, "jellyfin") })
		admin.GET("/datasources/jellyfin/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "jellyfin") })
		admin.POST("/datasources/jellyfin/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "jellyfin") })
		admin.POST("/datasources/jellyfin/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "jellyfin") })
		// Immich
		admin.GET("/datasources/immich/new", func(c *gin.Context) {
			s.renderPage(c, 200, "datasource_form.html", gin.H{"type": "Immich", "endpoint": "immich", "has_config": true})
		})
		admin.POST("/datasources/immich/new", func(c *gin.Context) { s.createFieldDS(c, "immich") })
		admin.GET("/datasources/immich/:id/edit", func(c *gin.Context) { s.editFieldDS(c, "immich", nil) })
		admin.POST("/datasources/immich/:id/edit", func(c *gin.Context) { s.updateFieldDS(c, "immich") })
		admin.POST("/datasources/immich/:id/delete", func(c *gin.Context) { s.deleteFieldDS(c, "immich") })

		// QBittorrent
		admin.GET("/datasources/qbittorrent/new", func(c *gin.Context) { s.renderForm(c, "QBittorrent", "qbittorrent", false, nil) })
		admin.POST("/datasources/qbittorrent/new", func(c *gin.Context) { s.createTokenURLDS(c, "qbittorrent") })
		admin.GET("/datasources/qbittorrent/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "qbittorrent") })
		admin.POST("/datasources/qbittorrent/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "qbittorrent") })
		admin.POST("/datasources/qbittorrent/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "qbittorrent") })

		// SABnzbd
		admin.GET("/datasources/sabnzbd/new", func(c *gin.Context) { s.renderForm(c, "SABnzbd", "sabnzbd", false, nil) })
		admin.POST("/datasources/sabnzbd/new", func(c *gin.Context) { s.createTokenURLDS(c, "sabnzbd") })
		admin.GET("/datasources/sabnzbd/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "sabnzbd") })
		admin.POST("/datasources/sabnzbd/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "sabnzbd") })
		admin.POST("/datasources/sabnzbd/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "sabnzbd") })

		// Overseerr
		admin.GET("/datasources/overseerr/new", func(c *gin.Context) { s.renderForm(c, "Overseerr", "overseerr", false, nil) })
		admin.POST("/datasources/overseerr/new", func(c *gin.Context) { s.createTokenURLDS(c, "overseerr") })
		admin.GET("/datasources/overseerr/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "overseerr") })
		admin.POST("/datasources/overseerr/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "overseerr") })
		admin.POST("/datasources/overseerr/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "overseerr") })

		// Uptime Kuma
		admin.GET("/datasources/uptimekuma/new", func(c *gin.Context) { s.renderForm(c, "Uptime Kuma", "uptimekuma", false, nil) })
		admin.POST("/datasources/uptimekuma/new", func(c *gin.Context) { s.createTokenURLDS(c, "uptimekuma") })
		admin.GET("/datasources/uptimekuma/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "uptimekuma") })
		admin.POST("/datasources/uptimekuma/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "uptimekuma") })
		admin.POST("/datasources/uptimekuma/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "uptimekuma") })

		// Speedtest
		admin.GET("/datasources/speedtest/new", func(c *gin.Context) { s.renderForm(c, "Speedtest", "speedtest", false, nil) })
		admin.POST("/datasources/speedtest/new", func(c *gin.Context) { s.createTokenURLDS(c, "speedtest") })
		admin.GET("/datasources/speedtest/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, "speedtest") })
		admin.POST("/datasources/speedtest/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, "speedtest") })
		admin.POST("/datasources/speedtest/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, "speedtest") })

		admin.POST("/datasources/genericapi/test", s.AdminGenericAPITest)

		// Phase 2 homelab/content datasources (token/url)
		for _, ds := range []struct{ endpoint, typeName string }{
			{"adguard", "AdGuard Home"},
			{"frigate", "Frigate"},
			{"zigbee2mqtt", "Zigbee2MQTT"},
			{"transmission", "Transmission"},
			{"proxmox", "Proxmox"},
			{"waste", "Waste Collection"},
			{"airquality", "Air Quality"},
			{"parcel", "Parcel Tracking"},
		} {
			endpoint, typeName := ds.endpoint, ds.typeName
			admin.GET("/datasources/"+endpoint+"/new", func(c *gin.Context) { s.renderForm(c, typeName, endpoint, false, nil) })
			admin.POST("/datasources/"+endpoint+"/new", func(c *gin.Context) { s.createTokenURLDS(c, endpoint) })
			admin.GET("/datasources/"+endpoint+"/:id/edit", func(c *gin.Context) { s.editTokenURLDS(c, endpoint) })
			admin.POST("/datasources/"+endpoint+"/:id/edit", func(c *gin.Context) { s.updateTokenURLDS(c, endpoint) })
			admin.POST("/datasources/"+endpoint+"/:id/delete", func(c *gin.Context) { s.deleteTokenURLDS(c, endpoint) })
		}

		// QR Code
		admin.GET("/qrcodes", s.AdminQrcodeList)
		admin.GET("/qrcodes/new", s.AdminQrcodeNew)
		admin.POST("/qrcodes/new", s.AdminQrcodeCreate)
		admin.GET("/qrcodes/:id/edit", s.AdminQrcodeEdit)
		admin.POST("/qrcodes/:id/edit", s.AdminQrcodeUpdate)
		admin.POST("/qrcodes/:id/delete", s.AdminQrcodeDelete)
		// JSON API (session auth)
		admin.GET("/api/qrcodes", s.APIQrcodeList)
		admin.GET("/api/qrcodes/:id", s.APIQrcodeGet)
		admin.POST("/api/qrcodes", s.APIQrcodeCreate)
		admin.PUT("/api/qrcodes/:id", s.APIQrcodeUpdate)
		admin.DELETE("/api/qrcodes/:id", s.APIQrcodeDelete)

		// Now Playing
		admin.GET("/nowplaying", s.AdminNowPlayingList)
		admin.GET("/nowplaying/new", s.AdminNowPlayingNew)
		admin.POST("/nowplaying/new", s.AdminNowPlayingCreate)
		admin.GET("/nowplaying/:id/edit", s.AdminNowPlayingEdit)
		admin.POST("/nowplaying/:id/edit", s.AdminNowPlayingUpdate)
		admin.POST("/nowplaying/:id/delete", s.AdminNowPlayingDelete)
		// JSON API (session auth)
		admin.GET("/api/nowplaying", s.APINowPlayingList)
		admin.GET("/api/nowplaying/:id", s.APINowPlayingGet)
		admin.POST("/api/nowplaying", s.APINowPlayingCreate)
		admin.PUT("/api/nowplaying/:id", s.APINowPlayingUpdate)
		admin.DELETE("/api/nowplaying/:id", s.APINowPlayingDelete)

		// Pixel Art
		admin.GET("/pixelarts", s.PixelArtList)
		admin.GET("/pixelarts/new", s.PixelArtNew)
		admin.POST("/pixelarts/new", s.PixelArtCreate)
		admin.GET("/pixelarts/:id/edit", s.PixelArtEdit)
		admin.POST("/pixelarts/:id/edit", s.PixelArtUpdate)
		admin.POST("/pixelarts/:id/delete", s.PixelArtDelete)
		admin.POST("/pixelarts/preview", s.PixelArtPreview)
		admin.POST("/pixelarts/import", s.PixelArtImport)
		admin.POST("/pixelarts/import/preview", s.PixelArtImportPreview)

		// Playlists
		admin.GET("/playlists", s.AdminPlaylistList)
		admin.GET("/playlists/new", s.AdminPlaylistNew)
		admin.POST("/playlists/new", s.AdminPlaylistCreate)
		admin.GET("/playlists/:id/edit", s.AdminPlaylistEdit)
		admin.POST("/playlists/:id/edit", s.AdminPlaylistUpdate)
		admin.POST("/playlists/:id/delete", s.AdminPlaylistDelete)

		// Event rules
		admin.GET("/eventrules", s.AdminEventRuleList)
		admin.GET("/eventrules/new", s.AdminEventRuleNew)
		admin.POST("/eventrules/new", s.AdminEventRuleCreate)
		admin.GET("/eventrules/:id/edit", s.AdminEventRuleEdit)
		admin.POST("/eventrules/:id/edit", s.AdminEventRuleUpdate)
		admin.POST("/eventrules/:id/delete", s.AdminEventRuleDelete)

		// Wake alarms
		admin.GET("/alarms", s.AdminAlarmList)
		admin.GET("/alarms/new", s.AdminAlarmNew)
		admin.POST("/alarms/new", s.AdminAlarmCreate)
		admin.GET("/alarms/:id/edit", s.AdminAlarmEdit)
		admin.POST("/alarms/:id/edit", s.AdminAlarmUpdate)
		admin.POST("/alarms/:id/delete", s.AdminAlarmDelete)

		// Ambient scenes
		admin.GET("/scenes", s.AdminSceneList)
		admin.GET("/scenes/new", s.AdminSceneNew)
		admin.POST("/scenes/new", s.AdminSceneCreate)
		admin.GET("/scenes/:id/edit", s.AdminSceneEdit)
		admin.POST("/scenes/:id/edit", s.AdminSceneUpdate)
		admin.POST("/scenes/:id/delete", s.AdminSceneDelete)

		// Greetings
		admin.GET("/greetings", s.AdminGreetings)
		admin.GET("/api/greetings", s.APIGreetingList)
		admin.POST("/api/greetings", s.APIGreetingCreate)
		admin.PUT("/api/greetings/:id", s.APIGreetingUpdate)
		admin.DELETE("/api/greetings/:id", s.APIGreetingDelete)
		admin.POST("/api/greetings/:id/test", s.APIGreetingTest)

		admin.GET("/input-bindings", s.AdminInputBindings)
		admin.GET("/api/input-bindings", s.APIInputBindingList)
		admin.POST("/api/input-bindings", s.APIInputBindingCreate)
		admin.PUT("/api/input-bindings/:id", s.APIInputBindingUpdate)
		admin.DELETE("/api/input-bindings/:id", s.APIInputBindingDelete)
		admin.POST("/api/input-bindings/:id/toggle", s.APIInputBindingToggle)

		// Matrix layouts
		admin.GET("/matrixlayouts", s.AdminMatrixLayoutList)
		admin.GET("/matrixlayouts/new", s.AdminMatrixLayoutNew)
		admin.POST("/matrixlayouts/new", s.AdminMatrixLayoutCreate)
		admin.GET("/matrixlayouts/:id/edit", s.AdminMatrixLayoutEdit)
		admin.POST("/matrixlayouts/:id/edit", s.AdminMatrixLayoutUpdate)
		admin.POST("/matrixlayouts/:id/delete", s.AdminMatrixLayoutDelete)

		// Compositions
		admin.GET("/compositions", s.AdminCompositionList)
		admin.GET("/compositions/new", s.AdminCompositionNew)
		admin.POST("/compositions/new", s.AdminCompositionCreate)
		admin.GET("/compositions/:id/edit", s.AdminCompositionEdit)
		admin.POST("/compositions/:id/edit", s.AdminCompositionUpdate)
		admin.POST("/compositions/:id/delete", s.AdminCompositionDelete)

		// Visual layout editor (composites stored as compositions)
		admin.GET("/layouts", s.AdminLayoutList)
		admin.GET("/layouts/new", s.AdminLayoutNew)
		admin.POST("/layouts/new", s.AdminLayoutCreate)
		admin.GET("/layouts/:id/edit", s.AdminLayoutEdit)
		admin.POST("/layouts/:id/edit", s.AdminLayoutUpdate)
		admin.POST("/layouts/:id/delete", s.AdminLayoutDelete)

		// Inbound messaging adapters + guest photo moderation
		admin.GET("/inbound", s.AdminInbound)
		admin.POST("/inbound/:kind", s.AdminInboundSave)
		admin.POST("/inbound/:kind/test", s.AdminInboundTest)
		admin.GET("/photo-frame", s.AdminGuestPhotos)

		// Device discovery + fleet firmware
		admin.GET("/discovery", s.AdminDiscoveredDevices)
		admin.GET("/firmware", s.AdminFirmware)
		admin.POST("/firmware/settings", s.AdminFirmwareSettings)
		admin.POST("/firmware/releases", s.AdminFirmwareReleaseCreate)
		admin.POST("/firmware/releases/:id/delete", s.AdminFirmwareReleaseDelete)

		// On-demand previews (live previews + PNG template export)
		admin.GET("/preview", s.AdminPreview)
		admin.POST("/preview/datasource", s.AdminPreviewDatasource)
		admin.POST("/preview/matrix", s.AdminPreviewMatrix)
		admin.POST("/preview/composition", s.AdminCompositionPreview)
		admin.POST("/preview/layout", s.AdminLayoutPreview)

		// Text Slides (Phase 4)
		admin.GET("/textslides/new", s.AdminTextSlideNew)
		admin.POST("/textslides/new", s.AdminTextSlideCreate)
		admin.GET("/textslides/:id/edit", s.AdminTextSlideEdit)
		admin.POST("/textslides/:id/edit", s.AdminTextSlideUpdate)
		admin.POST("/textslides/:id/delete", s.AdminTextSlideDelete)

		// Countdowns (ambience modes)
		admin.GET("/countdowns/new", s.AdminCountdownNew)
		admin.POST("/countdowns/new", s.AdminCountdownCreate)
		admin.GET("/countdowns/:id/edit", s.AdminCountdownEdit)
		admin.POST("/countdowns/:id/edit", s.AdminCountdownUpdate)
		admin.POST("/countdowns/:id/delete", s.AdminCountdownDelete)

		// AI Digests (ai-features)
		admin.GET("/aidigests/new", s.AdminAIDigestNew)
		admin.POST("/aidigests/new", s.AdminAIDigestCreate)
		admin.GET("/aidigests/:id/edit", s.AdminAIDigestEdit)
		admin.POST("/aidigests/:id/edit", s.AdminAIDigestUpdate)
		admin.POST("/aidigests/:id/delete", s.AdminAIDigestDelete)
		admin.POST("/aidigests/:id/refresh", s.AdminAIDigestRefresh)

		// AI slide generation (human-in-the-loop, nothing saved)
		admin.POST("/textslides/generate", s.AdminTextSlideGenerate)

		// Log Viewer (Phase 11)
		admin.GET("/logs", s.AdminLogs)
		admin.GET("/api/logs", s.AdminLogsAPI)

		// Audit trail viewer + JSON API (admin-only).
		admin.GET("/audit", s.AdminAuditPage)
		admin.GET("/api/audit", s.AdminAuditAPI)

		// Log Settings
		admin.GET("/settings/logs", s.AdminLogSettings)
		admin.POST("/settings/logs", s.AdminLogSettingsSave)

		// Email Settings
		admin.GET("/settings/email", s.AdminEmailSettings)
		admin.POST("/settings/email", s.AdminEmailSettingsSave)

		// AI Settings
		admin.GET("/settings/ai", s.AdminAISettings)
		admin.POST("/settings/ai", s.AdminAISettingsSave)
		admin.POST("/settings/ai/test", s.AdminAISettingsTestConnection)

		// Umami Analytics Settings
		admin.GET("/settings/umami", s.AdminUmamiSettings)
		admin.POST("/settings/umami", s.AdminUmamiSettingsSave)

		// Alert Settings
		admin.GET("/settings/alerts", s.AdminAlertSettings)
		admin.POST("/settings/alerts", s.AdminAlertSettingsSave)
		admin.POST("/settings/alerts/test", s.AdminAlertSettingsTest)

		// Incident console: active monitoring alerts, manual resolve/test.
		admin.GET("/incidents", s.AdminIncidentList)
		admin.POST("/incidents/resolve", s.AdminIncidentResolve)
		admin.POST("/incidents/resolve-all", s.AdminIncidentResolveAll)
		admin.POST("/incidents/test", s.AdminIncidentTest)

		// Unified message delivery log + per-device ack state.
		admin.GET("/delivery", s.AdminDeliveryLog)

		// Webhook/MQTT/Telegram Settings
		admin.GET("/webhook", s.AdminWebhookSettingsGET)
		admin.POST("/webhook", s.AdminWebhookSettingsPOST)
		admin.GET("/mqtt", s.AdminMQTTSettingsGET)
		admin.POST("/mqtt", s.AdminMQTTSettingsPOST)
		admin.GET("/telegram", s.AdminTelegramSettingsGET)
		admin.POST("/telegram", s.AdminTelegramSettingsPOST)
		admin.POST("/telegram/test", s.AdminTelegramTestPOST)

		// Password Change
		admin.GET("/password", s.AdminPasswordChange)
		admin.POST("/password", s.AdminPasswordChangeSave)

		// E-Ink Mode
		admin.GET("/eink/toggle", s.AdminEInkToggle)
		admin.POST("/eink/refresh", s.AdminEInkRefresh)

		// Analytics (Phase 10)
		admin.GET("/analytics", s.AdminAnalytics)

		// Timelapse gallery + API
		admin.GET("/timelapse", s.TimelapseGallery)
		admin.GET("/api/timelapse/frames", s.APITimelapseFrames)
		admin.POST("/api/timelapse/export", s.APITimelapseExport)

		// API tokens (secure-api-mutations): owner-only lifecycle management.
		admin.GET("/api-tokens", s.AdminAPITokens)
		admin.POST("/api-tokens", s.AdminAPITokenCreate)
		admin.POST("/api-tokens/:id/revoke", s.AdminAPITokenRevoke)
		admin.POST("/api-tokens/:id/rotate", s.AdminAPITokenRotate)

		// Guest remotes (admin-only): scoped tokens for the phone remote.
		admin.GET("/guest-remotes", s.AdminGuestRemotes)
		admin.GET("/api/guest-remotes", s.APIGuestRemotesList)
		admin.POST("/api/guest-remotes", s.APIGuestRemotesCreate)
		admin.POST("/api/guest-remotes/:id/revoke", s.APIGuestRemotesRevoke)
		admin.DELETE("/api/guest-remotes/:id", s.APIGuestRemotesDelete)

		// Datasource Plugins
		admin.GET("/plugins", s.AdminPlugins)
		admin.GET("/plugins/new", s.AdminPluginNew)
		admin.POST("/plugins/new", s.AdminPluginCreate)
		admin.GET("/plugins/:id/edit", s.AdminPluginEdit)
		admin.POST("/plugins/:id/edit", s.AdminPluginUpdate)
		admin.POST("/plugins/:id/delete", s.AdminPluginDelete)
		admin.POST("/plugins/install", s.AdminPluginInstall)
		admin.GET("/plugins/catalog", s.AdminPluginCatalog)
		admin.GET("/api/plugins", s.APIPluginList)
		admin.GET("/api/plugins/:id", s.APIPluginGet)
		admin.POST("/api/plugins", s.APIPluginCreate)
		admin.PUT("/api/plugins/:id", s.APIPluginUpdate)
		admin.DELETE("/api/plugins/:id", s.APIPluginDelete)
		admin.GET("/api/plugins/:id/health", s.APIPluginHealth)

		// Outbound events
		admin.GET("/events", s.AdminEventsPage)
		admin.GET("/api/outbound/webhooks", s.OutboundWebhooksList)
		admin.POST("/api/outbound/webhooks", s.OutboundWebhooksCreate)
		admin.DELETE("/api/outbound/webhooks/:id", s.OutboundWebhooksDelete)
		admin.POST("/api/outbound/webhooks/:id/test", s.OutboundWebhooksTest)
		admin.GET("/api/outbound/settings", s.OutboundSettingsGet)
		admin.PUT("/api/outbound/settings", s.OutboundSettingsPut)

		// Backup & Restore
		admin.GET("/backup", s.AdminBackupPage)
		admin.GET("/api/backup/export", s.BackupExportHandler)
		admin.POST("/api/backup/import", s.BackupImportHandler)

		// Artifact sharing
		admin.GET("/artifacts", s.AdminArtifactsPage)
		admin.GET("/artifacts/catalog", s.AdminArtifactCatalog)
		admin.POST("/artifacts/import", s.AdminArtifactImportForm)
		admin.POST("/artifacts/catalog/install", s.AdminArtifactCatalogInstall)

		// Users management (admin-only)
		admin.GET("/users", s.AdminUsersPage)
		admin.GET("/api/users", s.APIUsersList)
		admin.POST("/api/users", s.APIUsersCreate)
		admin.DELETE("/api/users/:id", s.APIUsersDelete)
		admin.POST("/api/users/:id/role", s.APIUsersChangeRole)
		admin.POST("/api/users/:id/password", s.APIUsersResetPassword)
	}

	// Artifact sharing JSON API (admin session or admin bearer token; the
	// endpoints answer 401/403 JSON rather than redirecting to the login page).
	artifactAPI := s.Router.Group("/admin/api/artifacts")
	artifactAPI.Use(s.RequireAdmin())
	artifactAPI.GET("/export/:kind/:id", s.AdminArtifactExport)
	artifactAPI.POST("/import", s.AdminArtifactImport)
}
