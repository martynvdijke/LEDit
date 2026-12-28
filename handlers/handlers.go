package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"ledit/ent"
	"ledit/ent/devicesettings"
	"ledit/ent/generalsettings"
	"ledit/ent/playlist"
	"ledit/render"
)

var pathToActive = map[string]string{
	"/":                      "home",
	"/admin/":                "dashboard",
	"/admin/settings":        "settings",
	"/admin/schedules":       "schedules",
	"/admin/devices":         "devices",
	"/admin/groups":          "groups",
	"/admin/theme":           "theme",
	"/admin/logs":            "logs",
	"/admin/audit":           "audit",
	"/admin/settings/logs":   "log-settings",
	"/admin/settings/email":  "email",
	"/admin/settings/ai":     "ai",
	"/admin/settings/alerts": "alerts",
	"/admin/analytics":       "analytics",
	"/admin/settings/umami":  "umami",
	"/admin/notifications":   "notifications",
	"/admin/delivery":        "delivery",
	"/admin/password":        "password",
	"/admin/matrixlayouts":   "matrixlayouts",
	"/admin/compositions":    "compositions",
	"/admin/layouts":         "layouts",
	"/admin/alarms":          "alarms",
	"/admin/scenes":          "scenes",
	"/admin/guest-remotes":   "guest-remotes",
	"/admin/inbound":         "inbound",
	"/admin/photo-frame":     "photo-frame",
	"/admin/discovery":       "discovery",
	"/admin/firmware":        "firmware",
	"/admin/webhook":         "webhook",
	"/admin/mqtt":            "mqtt",
	"/admin/telegram":        "telegram",
	"/admin/plugins":         "plugins",
	"/admin/plugins/catalog": "plugin_catalog",
}

func activePage(c *gin.Context) string {
	path := c.Request.URL.Path
	if a, ok := pathToActive[path]; ok {
		return a
	}
	if strings.HasPrefix(path, "/admin/plugins") {
		if strings.HasPrefix(path, "/admin/plugins/catalog") {
			return "plugin_catalog"
		}
		return "plugins"
	}
	// Match prefix for edit pages, or the endpoint itself
	if after, ok := strings.CutPrefix(path, "/admin/datasources/"); ok {
		parts := strings.Split(after, "/")
		if len(parts) > 0 {
			return parts[0]
		}
	}
	return ""
}

func (s *Server) renderPage(c *gin.Context, httpCode int, name string, obj gin.H) {
	if obj == nil {
		obj = gin.H{}
	}
	if _, exists := obj["active"]; !exists {
		if a := activePage(c); a != "" {
			obj["active"] = a
		}
	}
	// Inject flash messages from middleware into template context
	if ft, ok := c.Get("flash_type"); ok {
		obj["flash_type"] = ft
	}
	if fm, ok := c.Get("flash_message"); ok {
		obj["flash_message"] = fm
	}
	// Inject e-ink mode state from middleware
	if em, ok := c.Get("eink_mode"); ok {
		obj["eink_mode"] = em
	}
	if r, ok := c.Get("user_role"); ok {
		obj["user_role"] = r
	} else if r := s.getSessionRole(c); r != "" {
		obj["user_role"] = r
	}
	// isViewer flag for templates
	if obj["user_role"] == "viewer" {
		obj["isViewer"] = true
	}
	// Inject short purpose/help copy for datasource creation/edit forms.
	if _, exists := obj["help"]; !exists {
		endpoint, _ := obj["endpoint"].(string)
		if endpoint == "" {
			endpoint = datasourceFormTemplateEndpoints[name]
		}
		if endpoint != "" {
			if help := datasourceHelpFor(endpoint); help != "" {
				obj["help"] = help
			}
		}
	}
	c.HTML(httpCode, name, obj)
}

func appVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "1.20.0"
}

func (s *Server) IndexHandler(c *gin.Context) {
	umamiSettings, _ := s.DB.UmamiSettings.Query().Only(s.Ctx)
	umamiEnabled := false
	umamiEndpoint := ""
	umamiWebsiteID := ""
	if umamiSettings != nil && umamiSettings.Enable {
		umamiEnabled = true
		umamiEndpoint = umamiSettings.Endpoint
		umamiWebsiteID = umamiSettings.WebsiteID
	}
	einkMode := getEInkMode(c)
	isAuth := s.IsAuthenticated(c)
	if !isAuth {
		c.Header("Cache-Control", "no-store")
		c.Header("Vary", "Cookie, Authorization")
		c.HTML(http.StatusOK, "index.html", gin.H{
			"isAuthenticated": false,
			"appVersion":      appVersion(),
			"umamiEnabled":    false,
			"eink_mode":       einkMode,
			"devices":         []any{},
		})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Vary", "Cookie, Authorization")
	// Device list for the feed-page selector (0 = shared preview).
	devices, _ := s.DB.DeviceSettings.Query().Order(ent.Asc(devicesettings.FieldID)).All(s.Ctx)
	c.HTML(http.StatusOK, "index.html", gin.H{
		"isAuthenticated": true,
		"appVersion":      appVersion(),
		"umamiEnabled":    umamiEnabled,
		"umamiEndpoint":   umamiEndpoint,
		"umamiWebsiteID":  umamiWebsiteID,
		"eink_mode":       einkMode,
		"devices":         devices,
	})
}

func (s *Server) AdminDashboard(c *gin.Context) {
	settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).WithSonarr().WithRadarr().WithF1().WithWeather().WithHomeAssistant().WithUntappd().WithImages().WithVideos().WithCrypto().WithRssFeeds().WithCalendars().WithStocks().WithTextSlides().WithEmailSettings().WithAiSettings().WithGoogleCalendars().WithNewsFeeds().WithGenericApis().WithMatrixLayouts().WithCountdowns().WithAiDigests().WithPixelArts().WithTransits().WithUptimes().WithPiholes().WithGithubs().WithSports().WithSunmoons().WithJellyfins().WithImmichs().WithQbittorrents().WithSabnzbd().WithOverseerrs().WithUptimeKumas().WithSpeedtests().WithAdguards().WithFrigates().WithZigbee2mqtts().WithTransmissions().WithProxmoxs().WithWastes().WithAirqualities().WithParcels().Only(s.Ctx)

	stats := gin.H{
		"has_settings": err == nil,
	}
	if err == nil {
		sonarrItems, _ := settings.Edges.SonarrOrErr()
		radarrItems, _ := settings.Edges.RadarrOrErr()
		f1Items, _ := settings.Edges.F1OrErr()
		weatherItems, _ := settings.Edges.WeatherOrErr()
		haItems, _ := settings.Edges.HomeAssistantOrErr()
		untappdItems, _ := settings.Edges.UntappdOrErr()
		imageItems, _ := settings.Edges.ImagesOrErr()
		videoItems, _ := settings.Edges.VideosOrErr()
		cryptoItems, _ := settings.Edges.CryptoOrErr()
		rssItems, _ := settings.Edges.RssFeedsOrErr()
		calendarItems, _ := settings.Edges.CalendarsOrErr()
		stockItems, _ := settings.Edges.StocksOrErr()
		textSlideItems, _ := settings.Edges.TextSlidesOrErr()
		googleCalendarItems, _ := settings.Edges.GoogleCalendarsOrErr()
		newsFeedItems, _ := settings.Edges.NewsFeedsOrErr()
		genericAPIItems, _ := settings.Edges.GenericApisOrErr()
		matrixLayoutItems, _ := settings.Edges.MatrixLayoutsOrErr()
		compositionItems, _ := settings.Edges.CompositionsOrErr()
		countdownItems, _ := settings.Edges.CountdownsOrErr()
		aiDigestItems, _ := settings.Edges.AiDigestsOrErr()
		pixelArtItems, _ := settings.Edges.PixelArtsOrErr()
		transitItems, _ := settings.Edges.TransitsOrErr()
		uptimeItems, _ := settings.Edges.UptimesOrErr()
		piholeItems, _ := settings.Edges.PiholesOrErr()
		githubItems, _ := settings.Edges.GithubsOrErr()
		sportsItems, _ := settings.Edges.SportsOrErr()
		sunMoonItems, _ := settings.Edges.SunmoonsOrErr()
		jellyfinItems, _ := settings.Edges.JellyfinsOrErr()
		immichItems, _ := settings.Edges.ImmichsOrErr()
		qbittorrentItems, _ := settings.Edges.QbittorrentsOrErr()
		sabnzbdItems, _ := settings.Edges.SabnzbdOrErr()
		overseerrItems, _ := settings.Edges.OverseerrsOrErr()
		uptimekumaItems, _ := settings.Edges.UptimeKumasOrErr()
		speedtestItems, _ := settings.Edges.SpeedtestsOrErr()

		type sourceEntry struct {
			ID       int
			Type     string
			Endpoint string
			Token    string
			URL      string
			Name     string
			Path     string
			Content  string
			Color    string
			Health   string
		}
		var sources []sourceEntry
		for _, s := range sonarrItems {
			sources = append(sources, sourceEntry{ID: s.ID, Type: "Sonarr", Endpoint: "sonarr", Token: s.Token, URL: s.URL})
		}
		for _, r := range radarrItems {
			sources = append(sources, sourceEntry{ID: r.ID, Type: "Radarr", Endpoint: "radarr", Token: r.Token, URL: r.URL})
		}
		for _, f := range f1Items {
			sources = append(sources, sourceEntry{ID: f.ID, Type: "F1", Endpoint: "f1", Token: f.Token, URL: f.URL})
		}
		for _, w := range weatherItems {
			sources = append(sources, sourceEntry{ID: w.ID, Type: "Weather", Endpoint: "weather", Token: w.Token, URL: w.URL})
		}
		for _, h := range haItems {
			sources = append(sources, sourceEntry{ID: h.ID, Type: "HomeAssistant", Endpoint: "homeassistant", Token: h.Token, URL: h.URL})
		}
		for _, u := range untappdItems {
			sources = append(sources, sourceEntry{ID: u.ID, Type: "Untappd", Endpoint: "untappd", Token: u.Token, URL: u.URL})
		}
		for _, img := range imageItems {
			sources = append(sources, sourceEntry{ID: img.ID, Type: "Image", Endpoint: "images", Path: img.Path})
		}
		for _, vid := range videoItems {
			sources = append(sources, sourceEntry{ID: vid.ID, Type: "Video", Endpoint: "videos", Path: vid.Path})
		}
		for _, cr := range cryptoItems {
			sources = append(sources, sourceEntry{ID: cr.ID, Type: "Crypto", Endpoint: "crypto", Token: cr.Token, URL: cr.URL})
		}
		for _, rs := range rssItems {
			sources = append(sources, sourceEntry{ID: rs.ID, Type: "RSS Feed", Endpoint: "rssfeed", URL: rs.URL, Name: rs.Name})
		}
		for _, cl := range calendarItems {
			sources = append(sources, sourceEntry{ID: cl.ID, Type: "Calendar", Endpoint: "calendar", URL: cl.URL, Name: cl.Name})
		}
		for _, st := range stockItems {
			sources = append(sources, sourceEntry{ID: st.ID, Type: "Stock", Endpoint: "stock", Token: st.Token, URL: st.URL})
		}
		for _, ts := range textSlideItems {
			sources = append(sources, sourceEntry{ID: ts.ID, Type: "Text Slide", Endpoint: "textslides", Content: ts.Content, Color: ts.Color})
		}
		for _, gc := range googleCalendarItems {
			sources = append(sources, sourceEntry{ID: gc.ID, Type: "Google Calendar", Endpoint: "googlecalendar", URL: gc.URL, Name: gc.Name})
		}
		for _, nf := range newsFeedItems {
			sources = append(sources, sourceEntry{ID: nf.ID, Type: "News", Endpoint: "newsfeed", URL: nf.URL, Name: nf.Name})
		}
		for _, ga := range genericAPIItems {
			sources = append(sources, sourceEntry{ID: ga.ID, Type: "Custom API", Endpoint: "genericapi", Token: ga.Token, URL: ga.URL, Name: genericAPILabel(ga.Config)})
		}
		for _, ml := range matrixLayoutItems {
			sources = append(sources, sourceEntry{ID: ml.ID, Type: "Matrix Layout", Endpoint: "matrixlayout", Name: ml.Name})
		}
		for _, comp := range compositionItems {
			sources = append(sources, sourceEntry{ID: comp.ID, Type: "Composition", Endpoint: "composition", Name: comp.Name})
		}
		for _, cd := range countdownItems {
			sources = append(sources, sourceEntry{ID: cd.ID, Type: "Countdown", Endpoint: "countdowns", Name: cd.Name})
		}
		for _, ad := range aiDigestItems {
			sources = append(sources, sourceEntry{ID: ad.ID, Type: "AI Digest", Endpoint: "aidigests", Name: ad.Name})
		}
		for _, pa := range pixelArtItems {
			if !pa.Enabled || pa.IsDraft {
				continue
			}
			sources = append(sources, sourceEntry{ID: pa.ID, Type: "Pixel Art", Endpoint: "pixelart", Name: pa.Name})
		}
		for _, t := range transitItems {
			sources = append(sources, sourceEntry{ID: t.ID, Type: "Transit", Endpoint: "transit", Token: t.Token, URL: t.URL})
		}
		for _, u := range uptimeItems {
			sources = append(sources, sourceEntry{ID: u.ID, Type: "Uptime", Endpoint: "uptime", URL: u.URL, Name: u.Config})
		}
		for _, p := range piholeItems {
			sources = append(sources, sourceEntry{ID: p.ID, Type: "Pi-hole", Endpoint: "pihole", Token: p.Token, URL: p.URL})
		}
		for _, g := range githubItems {
			sources = append(sources, sourceEntry{ID: g.ID, Type: "GitHub", Endpoint: "github", Token: g.Token, URL: g.URL})
		}
		for _, sp := range sportsItems {
			sources = append(sources, sourceEntry{ID: sp.ID, Type: "Sports", Endpoint: "sports", Token: sp.Token, URL: sp.URL})
		}
		for _, sm := range sunMoonItems {
			sources = append(sources, sourceEntry{ID: sm.ID, Type: "Sun/Moon", Endpoint: "sunmoon", Token: sm.Token, URL: sm.URL})
		}
		for _, jf := range jellyfinItems {
			sources = append(sources, sourceEntry{ID: jf.ID, Type: "Jellyfin", Endpoint: "jellyfin", Token: jf.Token, URL: jf.URL})
		}
		for _, x := range immichItems {
			sources = append(sources, sourceEntry{ID: x.ID, Type: "Immich", Endpoint: "immich", Token: x.Token, URL: x.URL, Name: fmt.Sprintf("Immich #%d", x.ID)})
		}
		for _, x := range qbittorrentItems {
			sources = append(sources, sourceEntry{ID: x.ID, Type: "QBittorrent", Endpoint: "qbittorrent", Token: x.Token, URL: x.URL, Name: fmt.Sprintf("QBittorrent #%d", x.ID)})
		}
		for _, x := range sabnzbdItems {
			sources = append(sources, sourceEntry{ID: x.ID, Type: "SABnzbd", Endpoint: "sabnzbd", Token: x.Token, URL: x.URL, Name: fmt.Sprintf("SABnzbd #%d", x.ID)})
		}
		for _, x := range overseerrItems {
			sources = append(sources, sourceEntry{ID: x.ID, Type: "Overseerr", Endpoint: "overseerr", Token: x.Token, URL: x.URL, Name: fmt.Sprintf("Overseerr #%d", x.ID)})
		}
		for _, x := range uptimekumaItems {
			sources = append(sources, sourceEntry{ID: x.ID, Type: "Uptime Kuma", Endpoint: "uptimekuma", Token: x.Token, URL: x.URL, Name: fmt.Sprintf("Uptime Kuma #%d", x.ID)})
		}
		for _, x := range speedtestItems {
			sources = append(sources, sourceEntry{ID: x.ID, Type: "Speedtest", Endpoint: "speedtest", Token: x.Token, URL: x.URL, Name: fmt.Sprintf("Speedtest #%d", x.ID)})
		}
		if items, err := settings.Edges.AdguardsOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "AdGuard", Endpoint: "adguard", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.FrigatesOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Frigate", Endpoint: "frigate", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.Zigbee2mqttsOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Zigbee2MQTT", Endpoint: "zigbee2mqtt", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.TransmissionsOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Transmission", Endpoint: "transmission", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.ProxmoxsOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Proxmox", Endpoint: "proxmox", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.WastesOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Waste", Endpoint: "waste", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.AirqualitiesOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Air Quality", Endpoint: "airquality", Token: x.Token, URL: x.URL})
			}
		}
		if items, err := settings.Edges.ParcelsOrErr(); err == nil {
			for _, x := range items {
				sources = append(sources, sourceEntry{ID: x.ID, Type: "Parcel", Endpoint: "parcel", Token: x.Token, URL: x.URL})
			}
		}

		// Attach live health status (from the in-memory registry) to each
		// source and compute fleet-wide summary stats.
		snap := Health.Snapshot()
		for i := range sources {
			if sh, ok := snap[endpointHealthKey(sources[i].Endpoint, sources[i].ID)]; ok {
				sources[i].Health = StatusOf(sh)
			} else {
				sources[i].Health = "none"
			}
		}
		healthGreen, healthYellow, healthRed := classifySummary(snap)
		var ewmaTotal float64
		var ewmaCount int
		for _, sh := range snap {
			if sh.Renders > 0 || sh.Failures > 0 {
				ewmaTotal += sh.EWMADurationMs
				ewmaCount++
			}
		}
		var avgEWMA float64
		if ewmaCount > 0 {
			avgEWMA = ewmaTotal / float64(ewmaCount)
		}
		cacheHits, cacheMisses := Health.CacheCounters()
		cacheRatio := 0
		if cacheHits+cacheMisses > 0 {
			cacheRatio = int(float64(cacheHits) / float64(cacheHits+cacheMisses) * 100)
		}
		pluginCount, _ := s.DB.DatasourcePlugin.Query().Count(s.Ctx)

		stats = gin.H{
			"has_settings":            true,
			"settings":                settings,
			"sources":                 sources,
			"sonarr_count":            len(sonarrItems),
			"radarr_count":            len(radarrItems),
			"f1_count":                len(f1Items),
			"weather_count":           len(weatherItems),
			"ha_count":                len(haItems),
			"untappd_count":           len(untappdItems),
			"image_count":             len(imageItems),
			"video_count":             len(videoItems),
			"crypto_count":            len(cryptoItems),
			"rssfeed_count":           len(rssItems),
			"calendar_count":          len(calendarItems),
			"stock_count":             len(stockItems),
			"textslide_count":         len(textSlideItems),
			"googlecalendar_count":    len(googleCalendarItems),
			"newsfeed_count":          len(newsFeedItems),
			"genericapi_count":        len(genericAPIItems),
			"matrixlayout_count":      len(matrixLayoutItems),
			"composition_count":       len(compositionItems),
			"countdown_count":         len(countdownItems),
			"aidigest_count":          len(aiDigestItems),
			"pixelart_count":          len(pixelArtItems),
			"transit_count":           len(transitItems),
			"uptime_count":            len(uptimeItems),
			"pihole_count":            len(piholeItems),
			"github_count":            len(githubItems),
			"sports_count":            len(sportsItems),
			"sunmoon_count":           len(sunMoonItems),
			"jellyfin_count":          len(jellyfinItems),
			"immich_count":            len(immichItems),
			"qbittorrent_count":       len(qbittorrentItems),
			"sabnzbd_count":           len(sabnzbdItems),
			"overseerr_count":         len(overseerrItems),
			"uptimekuma_count":        len(uptimekumaItems),
			"speedtest_count":         len(speedtestItems),
			"health_green":            healthGreen,
			"health_yellow":           healthYellow,
			"health_red":              healthRed,
			"avg_ewma_ms":             avgEWMA,
			"cache_hit_ratio_percent": cacheRatio,
			"plugin_count":            pluginCount,
			"total_sources":           len(sonarrItems) + len(radarrItems) + len(f1Items) + len(weatherItems) + len(haItems) + len(untappdItems) + len(imageItems) + len(videoItems) + len(cryptoItems) + len(rssItems) + len(calendarItems) + len(stockItems) + len(textSlideItems) + len(googleCalendarItems) + len(newsFeedItems) + len(genericAPIItems) + len(matrixLayoutItems) + len(compositionItems) + len(countdownItems) + len(aiDigestItems) + len(pixelArtItems) + len(transitItems) + len(uptimeItems) + len(piholeItems) + len(githubItems) + len(sportsItems) + len(sunMoonItems) + len(jellyfinItems) + len(immichItems) + len(qbittorrentItems) + len(sabnzbdItems) + len(overseerrItems) + len(uptimekumaItems) + len(speedtestItems) + pluginCount,
		}
	}
	stats["pinned_by"] = GlobalFeed.Status()["pinned_by"]
	if a, src, ok := ActiveAlarm(); ok {
		stats["alarm_active"] = true
		stats["alarm_name"] = a.Name
		if src != nil {
			stats["alarm_source"] = src.Name
		}
	}
	s.renderPage(c, http.StatusOK, "dashboard.html", stats)
}

func (s *Server) AdminSettings(c *gin.Context) {
	settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx)
	if err != nil {
		settings = nil
	}
	// Build template vars for sun/holiday UI contract
	var latVal, lonVal string
	var latSet, lonSet bool
	var holidaysJSON, holidaysText, holidayICSURL, holidayStatus, holidayLastFetch, sunriseToday, sunsetToday string
	holidaysJSON = "[]"
	if settings != nil {
		if settings.Latitude != nil {
			latVal = fmt.Sprintf("%v", *settings.Latitude)
			latSet = true
		}
		if settings.Longitude != nil {
			lonVal = fmt.Sprintf("%v", *settings.Longitude)
			lonSet = true
		}
		if settings.Holidays != "" {
			holidaysJSON = settings.Holidays
			var arr []string
			if err := json.Unmarshal([]byte(settings.Holidays), &arr); err == nil {
				holidaysText = strings.Join(arr, "\n")
			}
		}
		holidayICSURL = settings.HolidayIcsURL
		holidayStatus = settings.HolidayIcsError
		if settings.HolidayIcsFetchedAt != nil {
			holidayLastFetch = settings.HolidayIcsFetchedAt.Format(time.RFC3339)
		}
		// sunrise/sunset today
		rise, set, _ := SunTimes(time.Now())
		sunriseToday = fmt.Sprintf("%02d:%02d", rise/60, rise%60)
		sunsetToday = fmt.Sprintf("%02d:%02d", set/60, set%60)
		if settings.Latitude == nil || settings.Longitude == nil {
			sunriseToday = "—"
			sunsetToday = "—"
		}
	} else {
		sunriseToday = "—"
		sunsetToday = "—"
	}
	s.renderPage(c, http.StatusOK, "settings.html", gin.H{
		"settings":           settings,
		"hasSettings":        settings != nil,
		"latitude":           latVal,
		"longitude":          lonVal,
		"latitude_set":       latSet,
		"longitude_set":      lonSet,
		"holidays_json":      holidaysJSON,
		"holidays_text":      holidaysText,
		"holiday_ics_url":    holidayICSURL,
		"holiday_status":     holidayStatus,
		"holiday_last_fetch": holidayLastFetch,
		"sunrise_today":      sunriseToday,
		"sunset_today":       sunsetToday,
		"zone_label":         serverZoneLabel(),
	})
}

func (s *Server) AdminSettingsSave(c *gin.Context) {
	timeout, _ := strconv.ParseFloat(c.PostForm("timeout"), 64)
	random := c.PostForm("random") == "on"
	width, _ := strconv.Atoi(c.PostForm("width"))
	height, _ := strconv.Atoi(c.PostForm("height"))
	einkMode := c.PostForm("eink_mode") == "on"
	transitionStyle := c.PostForm("transition_style")
	if transitionStyle == "" {
		transitionStyle = "none"
	}
	transitionMsStr := c.PostForm("transition_ms")
	transitionMs := 500
	if transitionMsStr != "" {
		if v, err := strconv.Atoi(transitionMsStr); err == nil {
			transitionMs = v
		}
	}
	orderingMode := c.PostForm("ordering_mode")
	if orderingMode == "" {
		orderingMode = "random"
	}
	halfLife, _ := strconv.Atoi(c.PostForm("adaptive_half_life_days"))
	if halfLife == 0 {
		halfLife = 7
	}
	windowDays, _ := strconv.Atoi(c.PostForm("adaptive_window_days"))
	if windowDays == 0 {
		windowDays = 14
	}
	floor, _ := strconv.ParseFloat(c.PostForm("adaptive_floor"), 64)
	if c.PostForm("adaptive_floor") == "" {
		floor = 0.05
	}
	epsilon, _ := strconv.ParseFloat(c.PostForm("adaptive_epsilon"), 64)
	if c.PostForm("adaptive_epsilon") == "" {
		epsilon = 0.15
	}

	v := NewValidator().RangeFloat("Timeout", timeout, 0.1, 3600).RangeInt("Width", width, 1, 512).RangeInt("Height", height, 1, 512).OneOf("Transition style", transitionStyle, "none", "fade", "wipe", "dissolve").RangeInt("Transition duration", transitionMs, 100, 2000).OneOf("Ordering mode", orderingMode, "sequential", "random", "adaptive").RangeInt("Half-life", halfLife, 1, 30).RangeInt("Window", windowDays, 1, 90).RangeFloat("Floor", floor, 0, 0.2).RangeFloat("Epsilon", epsilon, 0, 0.5)
	if !v.Valid() {
		SetFlash(c, "danger", v.Error())
		c.Redirect(http.StatusFound, "/admin/settings")
		return
	}

	// latitude / longitude
	latRaw := strings.TrimSpace(c.PostForm("latitude"))
	lonRaw := strings.TrimSpace(c.PostForm("longitude"))
	var latPtr, lonPtr *float64
	var clearLat, clearLon bool
	if latRaw == "" {
		clearLat = true
	} else {
		f, err := strconv.ParseFloat(latRaw, 64)
		if err != nil || f < -90 || f > 90 {
			SetFlash(c, "danger", "latitude must be -90..90")
			c.Redirect(http.StatusFound, "/admin/settings")
			return
		}
		latPtr = &f
	}
	if lonRaw == "" {
		clearLon = true
	} else {
		f, err := strconv.ParseFloat(lonRaw, 64)
		if err != nil || f < -180 || f > 180 {
			SetFlash(c, "danger", "longitude must be -180..180")
			c.Redirect(http.StatusFound, "/admin/settings")
			return
		}
		lonPtr = &f
	}
	// holidays textarea
	holidaysRaw := strings.TrimSpace(c.PostForm("holidays"))
	var holidaysList []string
	if holidaysRaw != "" {
		lines := strings.Split(holidaysRaw, "\n")
		for _, l := range lines {
			t := strings.TrimSpace(l)
			if t == "" {
				continue
			}
			if _, err := time.Parse("2006-01-02", t); err != nil {
				SetFlash(c, "danger", "holidays: invalid date "+t)
				c.Redirect(http.StatusFound, "/admin/settings")
				return
			}
			holidaysList = append(holidaysList, t)
		}
	}
	holidaysJSON, _ := json.Marshal(holidaysList)
	if len(holidaysList) == 0 {
		holidaysJSON = []byte("[]")
	}
	holidayICSURL := strings.TrimSpace(c.PostForm("holiday_ics_url"))
	if holidayICSURL != "" && !strings.HasPrefix(holidayICSURL, "http://") && !strings.HasPrefix(holidayICSURL, "https://") {
		SetFlash(c, "danger", "holiday_ics_url must be http:// or https://")
		c.Redirect(http.StatusFound, "/admin/settings")
		return
	}

	exists, _ := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Exist(s.Ctx)
	if !exists {
		b := s.DB.GeneralSettings.Create().
			SetTimeout(timeout).
			SetRandom(random).
			SetWidth(width).
			SetHeight(height).
			SetEinkMode(einkMode).
			SetTransitionStyle(transitionStyle).
			SetTransitionMs(transitionMs).
			SetOrderingMode(orderingMode).
			SetAdaptiveHalfLifeDays(halfLife).
			SetAdaptiveWindowDays(windowDays).
			SetAdaptiveFloor(floor).
			SetAdaptiveEpsilon(epsilon).
			SetHolidays(string(holidaysJSON)).
			SetHolidayIcsURL(holidayICSURL)
		if clearLat {
			b.SetNillableLatitude(nil)
		} else {
			b.SetLatitude(*latPtr)
		}
		if clearLon {
			b.SetNillableLongitude(nil)
		} else {
			b.SetLongitude(*lonPtr)
		}
		b.Save(s.Ctx)
	} else {
		b := s.DB.GeneralSettings.UpdateOneID(1).
			SetTimeout(timeout).
			SetRandom(random).
			SetWidth(width).
			SetHeight(height).
			SetEinkMode(einkMode).
			SetTransitionStyle(transitionStyle).
			SetTransitionMs(transitionMs).
			SetOrderingMode(orderingMode).
			SetAdaptiveHalfLifeDays(halfLife).
			SetAdaptiveWindowDays(windowDays).
			SetAdaptiveFloor(floor).
			SetAdaptiveEpsilon(epsilon).
			SetHolidays(string(holidaysJSON)).
			SetHolidayIcsURL(holidayICSURL)
		if clearLat {
			b.ClearLatitude()
		} else {
			b.SetLatitude(*latPtr)
		}
		if clearLon {
			b.ClearLongitude()
		} else {
			b.SetLongitude(*lonPtr)
		}
		b.Exec(s.Ctx)
	}
	// refresh in-memory context
	if gs, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		RefreshTimeContext(gs)
	}
	SetOrderingMode(orderingMode)
	globalWeightsCache.RecomputeFromAnalytics(AdaptiveConfig{WindowDays: windowDays, HalfLifeDays: halfLife, Floor: floor, Epsilon: epsilon, Beta: 1.0, MinDisplaysForSkipTrust: 10})
	SetFlash(c, "success", "Settings saved")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminHolidayFetch(c *gin.Context) {
	url := strings.TrimSpace(c.PostForm("holiday_ics_url"))
	if url == "" {
		if gs, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
			url = gs.HolidayIcsURL
		}
	}
	if url == "" {
		SetFlash(c, "danger", "holiday_ics_url not set")
		c.Redirect(http.StatusFound, "/admin/settings")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	dates, err := FetchHolidayICS(ctx, url)
	if err != nil {
		_ = s.DB.GeneralSettings.UpdateOneID(1).SetHolidayIcsError(err.Error()).Exec(s.Ctx)
		SetFlash(c, "danger", "ICS fetch failed: "+err.Error())
		c.Redirect(http.StatusFound, "/admin/settings")
		return
	}
	jb, _ := json.Marshal(dates)
	now := time.Now()
	_ = s.DB.GeneralSettings.UpdateOneID(1).SetHolidayIcsDates(string(jb)).SetHolidayIcsFetchedAt(now).SetHolidayIcsError("").Exec(s.Ctx)
	if gs, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		RefreshTimeContext(gs)
	}
	SetFlash(c, "success", fmt.Sprintf("ICS fetched: %d dates", len(dates)))
	c.Redirect(http.StatusFound, "/admin/settings")
}

// ---------------------------------------------------------------------------
// Generic helpers for token/url datasources
// ---------------------------------------------------------------------------

func (s *Server) renderForm(c *gin.Context, dsType, endpoint string, edit bool, obj any) {
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":     dsType,
		"endpoint": endpoint,
		"obj":      obj,
		"edit":     edit,
	})
}

// ---------------------------------------------------------------------------
// Sonarr
// ---------------------------------------------------------------------------

func (s *Server) AdminSonarrNew(c *gin.Context) {
	s.renderForm(c, "Sonarr", "sonarr", false, nil)
}
func (s *Server) AdminSonarrCreate(c *gin.Context) { s.createTokenURLDS(c, "sonarr") }
func (s *Server) AdminSonarrEdit(c *gin.Context)   { s.editTokenURLDS(c, "sonarr") }
func (s *Server) AdminSonarrUpdate(c *gin.Context) { s.updateTokenURLDS(c, "sonarr") }
func (s *Server) AdminSonarrDelete(c *gin.Context) { s.deleteTokenURLDS(c, "sonarr") }

// ---------------------------------------------------------------------------
// Radarr
// ---------------------------------------------------------------------------

func (s *Server) AdminRadarrNew(c *gin.Context) {
	s.renderForm(c, "Radarr", "radarr", false, nil)
}
func (s *Server) AdminRadarrCreate(c *gin.Context) { s.createTokenURLDS(c, "radarr") }
func (s *Server) AdminRadarrEdit(c *gin.Context)   { s.editTokenURLDS(c, "radarr") }
func (s *Server) AdminRadarrUpdate(c *gin.Context) { s.updateTokenURLDS(c, "radarr") }
func (s *Server) AdminRadarrDelete(c *gin.Context) { s.deleteTokenURLDS(c, "radarr") }

// ---------------------------------------------------------------------------
// F1
// ---------------------------------------------------------------------------

func (s *Server) AdminF1New(c *gin.Context)    { s.renderForm(c, "F1", "f1", false, nil) }
func (s *Server) AdminF1Create(c *gin.Context) { s.createTokenURLDS(c, "f1") }
func (s *Server) AdminF1Edit(c *gin.Context)   { s.editTokenURLDS(c, "f1") }
func (s *Server) AdminF1Update(c *gin.Context) { s.updateTokenURLDS(c, "f1") }
func (s *Server) AdminF1Delete(c *gin.Context) { s.deleteTokenURLDS(c, "f1") }

// ---------------------------------------------------------------------------
// Weather
// ---------------------------------------------------------------------------

func (s *Server) AdminWeatherNew(c *gin.Context)    { s.renderForm(c, "Weather", "weather", false, nil) }
func (s *Server) AdminWeatherCreate(c *gin.Context) { s.createTokenURLDS(c, "weather") }
func (s *Server) AdminWeatherEdit(c *gin.Context)   { s.editTokenURLDS(c, "weather") }
func (s *Server) AdminWeatherUpdate(c *gin.Context) { s.updateTokenURLDS(c, "weather") }
func (s *Server) AdminWeatherDelete(c *gin.Context) { s.deleteTokenURLDS(c, "weather") }

// ---------------------------------------------------------------------------
// HomeAssistant
// ---------------------------------------------------------------------------

func (s *Server) AdminHomeAssistantNew(c *gin.Context) {
	s.renderForm(c, "HomeAssistant", "homeassistant", false, nil)
}
func (s *Server) AdminHomeAssistantCreate(c *gin.Context) { s.createTokenURLDS(c, "homeassistant") }
func (s *Server) AdminHomeAssistantEdit(c *gin.Context)   { s.editTokenURLDS(c, "homeassistant") }
func (s *Server) AdminHomeAssistantUpdate(c *gin.Context) { s.updateTokenURLDS(c, "homeassistant") }
func (s *Server) AdminHomeAssistantDelete(c *gin.Context) { s.deleteTokenURLDS(c, "homeassistant") }

// ---------------------------------------------------------------------------
// Untappd
// ---------------------------------------------------------------------------

func (s *Server) AdminUntappdNew(c *gin.Context)    { s.renderForm(c, "Untappd", "untappd", false, nil) }
func (s *Server) AdminUntappdCreate(c *gin.Context) { s.createTokenURLDS(c, "untappd") }
func (s *Server) AdminUntappdEdit(c *gin.Context)   { s.editTokenURLDS(c, "untappd") }
func (s *Server) AdminUntappdUpdate(c *gin.Context) { s.updateTokenURLDS(c, "untappd") }
func (s *Server) AdminUntappdDelete(c *gin.Context) { s.deleteTokenURLDS(c, "untappd") }

// ---------------------------------------------------------------------------
// Crypto
// ---------------------------------------------------------------------------

func (s *Server) AdminCryptoNew(c *gin.Context)    { s.renderForm(c, "Crypto", "crypto", false, nil) }
func (s *Server) AdminCryptoCreate(c *gin.Context) { s.createTokenURLDS(c, "crypto") }
func (s *Server) AdminCryptoEdit(c *gin.Context)   { s.editTokenURLDS(c, "crypto") }
func (s *Server) AdminCryptoUpdate(c *gin.Context) { s.updateTokenURLDS(c, "crypto") }
func (s *Server) AdminCryptoDelete(c *gin.Context) { s.deleteTokenURLDS(c, "crypto") }

// ---------------------------------------------------------------------------
// Stock
// ---------------------------------------------------------------------------

func (s *Server) AdminStockNew(c *gin.Context)    { s.renderForm(c, "Stock", "stock", false, nil) }
func (s *Server) AdminStockCreate(c *gin.Context) { s.createTokenURLDS(c, "stock") }
func (s *Server) AdminStockEdit(c *gin.Context)   { s.editTokenURLDS(c, "stock") }
func (s *Server) AdminStockUpdate(c *gin.Context) { s.updateTokenURLDS(c, "stock") }
func (s *Server) AdminStockDelete(c *gin.Context) { s.deleteTokenURLDS(c, "stock") }

// ---------------------------------------------------------------------------
// DeviceSettings (Phase 7)
// ---------------------------------------------------------------------------

func (s *Server) AdminDeviceSettingsList(c *gin.Context) {
	// Eager load groups for grouping.
	devices, _ := s.DB.DeviceSettings.Query().WithGroup().Order(ent.Asc(devicesettings.FieldID)).All(s.Ctx)
	// optional filter ?group=:id
	groupFilter := c.Query("group")
	if groupFilter != "" {
		if gid, err := strconv.Atoi(groupFilter); err == nil {
			var filtered []*ent.DeviceSettings
			for _, d := range devices {
				if d.GroupID != nil && *d.GroupID == gid {
					filtered = append(filtered, d)
				}
			}
			devices = filtered
		} else if groupFilter == "ungrouped" {
			var filtered []*ent.DeviceSettings
			for _, d := range devices {
				if d.GroupID == nil {
					filtered = append(filtered, d)
				}
			}
			devices = filtered
		}
	}
	liveness := map[int]string{}
	lastErrors := map[int]string{}
	snap := Health.Snapshot()
	for _, d := range devices {
		liveness[d.ID] = deviceLiveness(d.LastSeenAt, d.RefreshInterval)
		if sh, ok := snap[fmt.Sprintf("device:%d", d.ID)]; ok && sh.LastError != "" {
			lastErrors[d.ID] = sh.LastError
		}
	}
	playlists, _ := s.DB.Playlist.Query().All(s.Ctx)
	playlistNames := map[int]string{}
	for _, pl := range playlists {
		playlistNames[pl.ID] = pl.Name
	}
	type deviceRow struct {
		*ent.DeviceSettings
		PlaylistName string
		ScheduledIDs []int
		FallbackName string
		GroupName    string
	}
	// Build grouped slices for template
	groups, _ := s.DB.DeviceGroup.Query().WithDevices().All(s.Ctx)
	groupNames := map[int]string{}
	for _, g := range groups {
		groupNames[g.ID] = g.Name
	}
	// aggregate liveness per group
	groupAgg := map[int]string{}
	// count per group
	groupCounts := map[int]int{}
	groupAlive := map[int]int{}
	for _, d := range devices {
		if d.GroupID != nil {
			groupCounts[*d.GroupID]++
			if liveness[d.ID] == "alive" {
				groupAlive[*d.GroupID]++
			}
		}
	}
	for gid, total := range groupCounts {
		alive := groupAlive[gid]
		groupAgg[gid] = fmt.Sprintf("%d/%d online", alive, total)
	}
	// also ensure empty groups show 0/0
	for _, g := range groups {
		if _, ok := groupAgg[g.ID]; !ok {
			groupAgg[g.ID] = "0/0 online"
		}
	}
	rows := make([]deviceRow, len(devices))
	for i, d := range devices {
		pn := ""
		if d.ContentMode == "playlist" && d.PlaylistID != nil {
			pn = playlistNames[*d.PlaylistID]
		}
		var sids []int
		if d.ScheduledPlaylistIds != "" {
			_ = json.Unmarshal([]byte(d.ScheduledPlaylistIds), &sids)
		}
		fn := ""
		if d.FallbackPlaylistID != nil {
			fn = playlistNames[*d.FallbackPlaylistID]
		}
		gn := ""
		if d.GroupID != nil {
			gn = groupNames[*d.GroupID]
		}
		rows[i] = deviceRow{DeviceSettings: d, PlaylistName: pn, ScheduledIDs: sids, FallbackName: fn, GroupName: gn}
	}
	// partition
	var ungrouped []deviceRow
	grouped := map[int][]deviceRow{}
	for _, r := range rows {
		if r.DeviceSettings.GroupID == nil {
			ungrouped = append(ungrouped, r)
		} else {
			grouped[*r.DeviceSettings.GroupID] = append(grouped[*r.DeviceSettings.GroupID], r)
		}
	}
	devicesVars := gin.H{
		"devices":       rows,
		"ungrouped":     ungrouped,
		"grouped":       grouped,
		"groups":        groups,
		"groupAgg":      groupAgg,
		"host":          c.Request.Host,
		"liveness":      liveness,
		"lastErrors":    lastErrors,
		"playlistNames": playlistNames,
		"alarm_active":  false,
		"alarm_name":    "",
		"alarm_source":  "",
	}
	if a, src, ok := ActiveAlarm(); ok {
		devicesVars["alarm_active"] = true
		devicesVars["alarm_name"] = a.Name
		if src != nil {
			devicesVars["alarm_source"] = src.Name
		}
	}
	s.renderPage(c, http.StatusOK, "devices.html", devicesVars)
}

// AdminDevicePreview renders the device-accurate live preview page. The page
// connects to /ws/device/:id/preview; it never touches device liveness.
func (s *Server) AdminDevicePreview(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		SetFlash(c, "danger", "Invalid device id")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	device, err := s.DB.DeviceSettings.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Device not found")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	s.renderPage(c, http.StatusOK, "device_preview.html", gin.H{
		"device": device,
		"host":   c.Request.Host,
	})
}

func (s *Server) AdminDeviceSettingsNew(c *gin.Context) {
	playlists, _ := s.DB.Playlist.Query().Where(playlist.EnabledEQ(true)).Order(playlist.ByName()).All(s.Ctx)
	s.renderPage(c, http.StatusOK, "device_form.html", gin.H{"playlists": playlists, "selectedPlaylistID": 0, "selectedScheduledIDs": []int{}, "selectedFallbackID": 0, "overlayEffectID": (*int)(nil)})
}

// parseOverlayForm reads and validates overlay_* form fields for a device of
// the given height. Empty values fall back to the schema defaults.
func parseOverlayForm(c *gin.Context, deviceHeight int) (render.OverlaySpec, error) {
	h, _ := strconv.Atoi(c.PostForm("overlay_height"))
	if h == 0 {
		h = render.DefaultOverlaySpec().Height
	}
	speed, _ := strconv.Atoi(c.PostForm("overlay_speed_px"))
	spec := render.OverlaySpec{
		Enabled:    c.PostForm("overlay_enabled") == "on",
		Position:   c.PostForm("overlay_position"),
		Height:     h,
		Text:       strings.TrimSpace(c.PostForm("overlay_text")),
		SpeedPx:    speed,
		Background: strings.TrimSpace(c.PostForm("overlay_bg")),
		Foreground: strings.TrimSpace(c.PostForm("overlay_fg")),
	}
	if spec.Position == "" {
		spec.Position = "bottom"
	}
	if spec.Background == "" {
		spec.Background = "#000000"
	}
	if spec.Foreground == "" {
		spec.Foreground = "#ffffff"
	}
	if err := render.ValidateOverlaySpec(spec, deviceHeight); err != nil {
		return spec, err
	}
	return spec, nil
}

// parseOverlayEffectPresetID reads the optional effect preset that backs the
// overlay strip. Empty, "0" or an unknown/removed preset yields nil, which keeps
// the solid background fill so a deleted preset degrades gracefully.
func parseOverlayEffectPresetID(c *gin.Context) *int {
	raw := strings.TrimSpace(c.PostForm("overlay_effect_preset_id"))
	if raw == "" || raw == "0" {
		return nil
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return nil
	}
	if _, ok := cachedEffectPresetByID(id); !ok {
		return nil
	}
	return &id
}

func (s *Server) AdminDeviceSettingsCreate(c *gin.Context) {
	name := c.PostForm("name")
	ip := c.PostForm("ip")
	port, _ := strconv.Atoi(c.PostForm("port"))
	if port == 0 {
		port = 6270
	}
	username := c.PostForm("username")
	password := c.PostForm("password")
	width, _ := strconv.Atoi(c.PostForm("width"))
	if width == 0 {
		width = 64
	}
	height, _ := strconv.Atoi(c.PostForm("height"))
	if height == 0 {
		height = 64
	}
	panelCols, _ := strconv.Atoi(c.PostForm("panel_cols"))
	if panelCols == 0 {
		panelCols = 1
	}
	panelGap, _ := strconv.Atoi(c.PostForm("panel_gap"))
	enabled := c.PostForm("enabled") == "on"
	refreshInterval, _ := strconv.Atoi(c.PostForm("refresh_interval"))
	if refreshInterval <= 0 {
		refreshInterval = 60
	}
	contentMode := c.PostForm("content_mode")
	if contentMode == "" {
		contentMode = "global"
	}
	playlistIDRaw := c.PostForm("playlist_id")
	var playlistID *int
	if playlistIDRaw != "" {
		pid, err := strconv.Atoi(playlistIDRaw)
		if err != nil {
			SetFlash(c, "danger", "Playlist id: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		playlistID = &pid
	}
	// Scheduled mode fields
	scheduledRaw := strings.TrimSpace(c.PostForm("scheduled_playlist_ids"))
	if scheduledRaw == "" {
		scheduledRaw = "[]"
	}
	var scheduledIDs []int
	if err := json.Unmarshal([]byte(scheduledRaw), &scheduledIDs); err != nil {
		SetFlash(c, "danger", "scheduled_playlist_ids: invalid JSON")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if err := ValidateScheduledCandidates(scheduledIDs); err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	fallbackRaw := strings.TrimSpace(c.PostForm("fallback_playlist_id"))
	var fallbackID *int
	if fallbackRaw != "" {
		fid, err := strconv.Atoi(fallbackRaw)
		if err != nil {
			SetFlash(c, "danger", "fallback_playlist_id: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		fallbackID = &fid
		if _, err := s.DB.Playlist.Get(s.Ctx, fid); err != nil {
			slog.Warn("dangling fallback playlist id", "fallback_id", fid)
		}
	}
	// Brightness fields
	brightnessEnabled := c.PostForm("brightness_enabled") == "on"
	brightnessSchedulesRaw := strings.TrimSpace(c.PostForm("brightness_schedules"))
	if brightnessSchedulesRaw == "" {
		brightnessSchedulesRaw = "[]"
	}
	bWindows, err := ParseBrightnessWindows(brightnessSchedulesRaw)
	if err != nil {
		SetFlash(c, "danger", "brightness_schedules: "+err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if err := ValidateBrightnessWindows(bWindows); err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	brightnessOverrideRaw := strings.TrimSpace(c.PostForm("brightness_override"))
	var brightnessOverride *int
	if brightnessOverrideRaw != "" && brightnessOverrideRaw != "auto" {
		vv, err := strconv.Atoi(brightnessOverrideRaw)
		if err != nil || vv < 0 || vv > 100 {
			SetFlash(c, "danger", "brightness_override: must be 0-100 or auto")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		brightnessOverride = &vv
	}
	brightnessSensorRaw := strings.TrimSpace(c.PostForm("brightness_sensor_config"))
	var brightnessSensorCfg *string
	if brightnessSensorRaw != "" && brightnessSensorRaw != "{}" && brightnessSensorRaw != "null" {
		var cfg SensorConfig
		if err := json.Unmarshal([]byte(brightnessSensorRaw), &cfg); err != nil {
			SetFlash(c, "danger", "brightness_sensor_config: invalid JSON")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if err := ValidateSensorConfig(&cfg); err != nil {
			SetFlash(c, "danger", err.Error())
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		brightnessSensorCfg = &brightnessSensorRaw
	}

	idleRaw := strings.TrimSpace(c.PostForm("idle_screensaver"))
	if idleRaw != "" {
		if _, ok := map[string]bool{"starfield": true, "dvd": true, "matrix": true, "plasma": true}[idleRaw]; !ok {
			SetFlash(c, "danger", "idle_screensaver: invalid variant")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
	}

	v := NewValidator().Required("Name", name).Port("Port", port).RangeInt("Width", width, 1, 512).RangeInt("Height", height, 1, 512).OneOf("Content mode", contentMode, "global", "playlist", "scheduled")
	if !v.Valid() {
		SetFlash(c, "danger", v.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}

	if err := render.ValidatePanelSpec(panelCols, panelGap, width, height); err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}

	overlay, err := parseOverlayForm(c, height)
	if err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}

	transport := c.DefaultPostForm("transport", "websocket")
	switch transport {
	case "websocket", "wled", "artnet":
	default:
		SetFlash(c, "danger", "transport must be one of websocket, wled, artnet")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	wledRealtimeMode := c.DefaultPostForm("wled_realtime_mode", "ddp")
	switch wledRealtimeMode {
	case "ddp", "e131", "http":
	default:
		SetFlash(c, "danger", "wled_realtime_mode must be one of ddp, e131, http")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	outputColorOrder := c.DefaultPostForm("output_color_order", "RGB")
	switch outputColorOrder {
	case "RGB", "GRB", "BGR":
	default:
		SetFlash(c, "danger", "output_color_order must be one of RGB, GRB, BGR")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	outputMatrixLayout := c.DefaultPostForm("output_matrix_layout", "row-major")
	switch outputMatrixLayout {
	case "row-major", "serpentine":
	default:
		SetFlash(c, "danger", "output_matrix_layout must be one of row-major, serpentine")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	outputFpsRaw := strings.TrimSpace(c.PostForm("output_fps"))
	outputFps := 20
	if outputFpsRaw != "" {
		v, err := strconv.Atoi(outputFpsRaw)
		if err != nil {
			SetFlash(c, "danger", "output_fps: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 1 {
			SetFlash(c, "danger", "output_fps: must be >= 1")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v > 60 {
			v = 60 // max 60 fps
		}
		outputFps = v
	}
	outputGammaRaw := strings.TrimSpace(c.PostForm("output_gamma"))
	outputGamma := 1.0
	if outputGammaRaw != "" {
		v, err := strconv.ParseFloat(outputGammaRaw, 64)
		if err != nil {
			SetFlash(c, "danger", "output_gamma: must be a number")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v <= 0 || v > 4.0 {
			SetFlash(c, "danger", "output_gamma: must be > 0 and <= 4.0")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		outputGamma = v
	}
	outputBilinear := c.PostForm("output_bilinear") == "on"
	panelGammasRaw := strings.TrimSpace(c.PostForm("output_panel_gammas"))
	if panelGammasRaw == "" {
		panelGammasRaw = "[]"
	}
	var panelGammas []float64
	if err := json.Unmarshal([]byte(panelGammasRaw), &panelGammas); err != nil {
		SetFlash(c, "danger", "output_panel_gammas: invalid JSON")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if len(panelGammas) > panelCols {
		SetFlash(c, "danger", "output_panel_gammas: too many entries")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	for _, g := range panelGammas {
		if g != 0 && (g < 0.1 || g > 4) {
			SetFlash(c, "danger", "output_panel_gammas: gamma must be 0.1..4")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
	}
	panelCORaw := strings.TrimSpace(c.PostForm("output_panel_color_orders"))
	if panelCORaw == "" {
		panelCORaw = "[]"
	}
	var panelCOs []string
	if err := json.Unmarshal([]byte(panelCORaw), &panelCOs); err != nil {
		SetFlash(c, "danger", "output_panel_color_orders: invalid JSON")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if len(panelCOs) > panelCols {
		SetFlash(c, "danger", "output_panel_color_orders: too many entries")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	for _, co := range panelCOs {
		if co != "" && co != "RGB" && co != "GRB" && co != "BGR" {
			SetFlash(c, "danger", "output_panel_color_orders: must be RGB/GRB/BGR")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
	}
	wledHost := strings.TrimSpace(c.PostForm("wled_host"))
	artnetHost := strings.TrimSpace(c.PostForm("artnet_host"))
	wledPortRaw := strings.TrimSpace(c.PostForm("wled_port"))
	wledPort := 4048
	if wledPortRaw != "" {
		v, err := strconv.Atoi(wledPortRaw)
		if err != nil {
			SetFlash(c, "danger", "wled_port: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 1 || v > 65535 {
			SetFlash(c, "danger", "wled_port: must be 1..65535")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		wledPort = v
	}
	artnetPortRaw := strings.TrimSpace(c.PostForm("artnet_port"))
	artnetPort := 6454
	if artnetPortRaw != "" {
		v, err := strconv.Atoi(artnetPortRaw)
		if err != nil {
			SetFlash(c, "danger", "artnet_port: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 1 || v > 65535 {
			SetFlash(c, "danger", "artnet_port: must be 1..65535")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		artnetPort = v
	}
	wledChannelRaw := strings.TrimSpace(c.PostForm("wled_channel"))
	wledChannel := 0
	if wledChannelRaw != "" {
		v, err := strconv.Atoi(wledChannelRaw)
		if err != nil {
			SetFlash(c, "danger", "wled_channel: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 0 {
			SetFlash(c, "danger", "wled_channel: must be >= 0")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		wledChannel = v
	}
	artnetUniverseRaw := strings.TrimSpace(c.PostForm("artnet_universe"))
	artnetUniverse := 0
	if artnetUniverseRaw != "" {
		v, err := strconv.Atoi(artnetUniverseRaw)
		if err != nil {
			SetFlash(c, "danger", "artnet_universe: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 0 {
			SetFlash(c, "danger", "artnet_universe: must be >= 0")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		artnetUniverse = v
	}

	builder := s.DB.DeviceSettings.Create().
		SetName(name).SetIP(ip).SetPort(port).
		SetUsername(username).SetPassword(password).
		SetWidth(width).SetHeight(height).SetEnabled(enabled).
		SetPanelCols(panelCols).SetPanelGap(panelGap).
		SetToken(generateDeviceToken()).SetRefreshInterval(refreshInterval).
		SetContentMode(contentMode).
		SetBrightnessEnabled(brightnessEnabled).
		SetBrightnessSchedules(brightnessSchedulesRaw).
		SetOverlayEnabled(overlay.Enabled).
		SetOverlayPosition(overlay.Position).
		SetOverlayHeight(overlay.Height).
		SetOverlayText(overlay.Text).
		SetOverlaySpeedPx(overlay.SpeedPx).
		SetOverlayBg(overlay.Background).
		SetOverlayFg(overlay.Foreground).
		SetNillableOverlayEffectPresetID(parseOverlayEffectPresetID(c)).
		SetTransport(transport).
		SetWledHost(wledHost).SetWledPort(wledPort).SetWledRealtimeMode(wledRealtimeMode).SetWledChannel(wledChannel).
		SetArtnetHost(artnetHost).SetArtnetPort(artnetPort).SetArtnetUniverse(artnetUniverse).
		SetOutputFps(outputFps).SetOutputColorOrder(outputColorOrder).SetOutputGamma(outputGamma).SetOutputMatrixLayout(outputMatrixLayout).SetOutputBilinear(outputBilinear).SetOutputPanelGammas(panelGammasRaw).SetOutputPanelColorOrders(panelCORaw)
	if idleRaw != "" {
		builder.SetIdleScreensaver(idleRaw)
	}
	if brightnessOverride != nil {
		builder.SetBrightnessOverride(*brightnessOverride)
	}
	if brightnessSensorCfg != nil {
		builder.SetBrightnessSensorConfig(*brightnessSensorCfg)
	}
	if contentMode == "scheduled" {
		builder.SetScheduledPlaylistIds(scheduledRaw)
		if fallbackID != nil {
			builder.SetFallbackPlaylistID(*fallbackID)
		} else {
			// fallback optional; leave nil (Clear not needed on create)
		}
		// Do not set single playlist_id when scheduled
	} else {
		builder.SetScheduledPlaylistIds("[]")
		// Clear fallback is implicit (not set) on create
		if playlistID != nil {
			builder.SetPlaylistID(*playlistID)
		}
	}
	obj := builder.SaveX(s.Ctx)
	if brightnessOverride != nil {
		// D6: a manual brightness override reclaims the wall from ambient automation.
		SuppressActiveScene()
	}
	if settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddDeviceSettings(obj).Exec(s.Ctx)
	}
	RestartTransportDevice(s, obj.ID)
	if haDiscoveryEnabled(s) {
		publishHADiscoveryForDevice(s, obj)
	}
	SetFlash(c, "success", "Device created")
	c.Redirect(http.StatusFound, "/admin/devices")
}

func (s *Server) AdminDeviceSettingsEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.DeviceSettings.Get(s.Ctx, id)
	if err != nil {
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	playlists, _ := s.DB.Playlist.Query().Where(playlist.EnabledEQ(true)).Order(playlist.ByName()).All(s.Ctx)
	selectedID := 0
	if obj.PlaylistID != nil {
		selectedID = *obj.PlaylistID
	}
	var selectedScheduledIDs []int
	if obj.ScheduledPlaylistIds != "" {
		_ = json.Unmarshal([]byte(obj.ScheduledPlaylistIds), &selectedScheduledIDs)
	}
	selectedFallbackID := 0
	if obj.FallbackPlaylistID != nil {
		selectedFallbackID = *obj.FallbackPlaylistID
	}
	inputSources, inputLastEvent, inputLastSeen, hasInputStatus := DeviceInputStatus(id)
	s.renderPage(c, http.StatusOK, "device_form.html", gin.H{"obj": obj, "edit": true, "playlists": playlists, "selectedPlaylistID": selectedID, "selectedScheduledIDs": selectedScheduledIDs, "selectedFallbackID": selectedFallbackID, "inputSources": inputSources, "inputLastEvent": inputLastEvent, "inputLastSeen": inputLastSeen, "hasInputStatus": hasInputStatus, "overlayEffectID": obj.OverlayEffectPresetID})
}

func (s *Server) AdminDeviceSettingsUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	name := c.PostForm("name")
	ip := c.PostForm("ip")
	port, _ := strconv.Atoi(c.PostForm("port"))
	username := c.PostForm("username")
	password := c.PostForm("password")
	width, _ := strconv.Atoi(c.PostForm("width"))
	height, _ := strconv.Atoi(c.PostForm("height"))
	panelCols, _ := strconv.Atoi(c.PostForm("panel_cols"))
	if panelCols == 0 {
		panelCols = 1
	}
	panelGap, _ := strconv.Atoi(c.PostForm("panel_gap"))
	enabled := c.PostForm("enabled") == "on"
	refreshInterval, _ := strconv.Atoi(c.PostForm("refresh_interval"))
	if refreshInterval <= 0 {
		refreshInterval = 60
	}
	contentMode := c.PostForm("content_mode")
	if contentMode == "" {
		contentMode = "global"
	}
	playlistIDRaw := c.PostForm("playlist_id")
	var playlistID *int
	if playlistIDRaw != "" {
		pid, err := strconv.Atoi(playlistIDRaw)
		if err != nil {
			SetFlash(c, "danger", "Playlist id: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		playlistID = &pid
	}
	scheduledRaw := strings.TrimSpace(c.PostForm("scheduled_playlist_ids"))
	if scheduledRaw == "" {
		scheduledRaw = "[]"
	}
	var scheduledIDs []int
	if err := json.Unmarshal([]byte(scheduledRaw), &scheduledIDs); err != nil {
		SetFlash(c, "danger", "scheduled_playlist_ids: invalid JSON")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if err := ValidateScheduledCandidates(scheduledIDs); err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	fallbackRaw := strings.TrimSpace(c.PostForm("fallback_playlist_id"))
	var fallbackID *int
	if fallbackRaw != "" {
		fid, err := strconv.Atoi(fallbackRaw)
		if err != nil {
			SetFlash(c, "danger", "fallback_playlist_id: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		fallbackID = &fid
		if _, err := s.DB.Playlist.Get(s.Ctx, fid); err != nil {
			slog.Warn("dangling fallback playlist id", "fallback_id", fid)
		}
	}
	// Brightness fields (update)
	brightnessEnabled := c.PostForm("brightness_enabled") == "on"
	brightnessSchedulesRaw := strings.TrimSpace(c.PostForm("brightness_schedules"))
	if brightnessSchedulesRaw == "" {
		brightnessSchedulesRaw = "[]"
	}
	bWindows2, err2 := ParseBrightnessWindows(brightnessSchedulesRaw)
	if err2 != nil {
		SetFlash(c, "danger", "brightness_schedules: "+err2.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if err := ValidateBrightnessWindows(bWindows2); err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	brightnessOverrideRaw := strings.TrimSpace(c.PostForm("brightness_override"))
	var brightnessOverride *int
	hasOverride := false
	if brightnessOverrideRaw != "" && brightnessOverrideRaw != "auto" {
		vv, err := strconv.Atoi(brightnessOverrideRaw)
		if err != nil || vv < 0 || vv > 100 {
			SetFlash(c, "danger", "brightness_override: must be 0-100 or auto")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		brightnessOverride = &vv
		hasOverride = true
	} else if brightnessOverrideRaw == "auto" || brightnessOverrideRaw == "" {
		hasOverride = false
	}
	brightnessSensorRaw := strings.TrimSpace(c.PostForm("brightness_sensor_config"))
	var brightnessSensorCfg *string
	hasSensor := false
	if brightnessSensorRaw != "" && brightnessSensorRaw != "{}" && brightnessSensorRaw != "null" {
		var cfg SensorConfig
		if err := json.Unmarshal([]byte(brightnessSensorRaw), &cfg); err != nil {
			SetFlash(c, "danger", "brightness_sensor_config: invalid JSON")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if err := ValidateSensorConfig(&cfg); err != nil {
			SetFlash(c, "danger", err.Error())
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		brightnessSensorCfg = &brightnessSensorRaw
		hasSensor = true
	}

	idleRaw2 := strings.TrimSpace(c.PostForm("idle_screensaver"))
	if idleRaw2 != "" {
		if _, ok := map[string]bool{"starfield": true, "dvd": true, "matrix": true, "plasma": true}[idleRaw2]; !ok {
			SetFlash(c, "danger", "idle_screensaver: invalid variant")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
	}

	v := NewValidator().Required("Name", name).Port("Port", port).RangeInt("Width", width, 1, 512).RangeInt("Height", height, 1, 512).OneOf("Content mode", contentMode, "global", "playlist", "scheduled")
	if !v.Valid() {
		SetFlash(c, "danger", v.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}

	if err := render.ValidatePanelSpec(panelCols, panelGap, width, height); err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}

	overlay, err := parseOverlayForm(c, height)
	if err != nil {
		SetFlash(c, "danger", err.Error())
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}

	transport := c.DefaultPostForm("transport", "websocket")
	switch transport {
	case "websocket", "wled", "artnet":
	default:
		SetFlash(c, "danger", "transport must be one of websocket, wled, artnet")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	wledRealtimeMode := c.DefaultPostForm("wled_realtime_mode", "ddp")
	switch wledRealtimeMode {
	case "ddp", "e131", "http":
	default:
		SetFlash(c, "danger", "wled_realtime_mode must be one of ddp, e131, http")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	outputColorOrder := c.DefaultPostForm("output_color_order", "RGB")
	switch outputColorOrder {
	case "RGB", "GRB", "BGR":
	default:
		SetFlash(c, "danger", "output_color_order must be one of RGB, GRB, BGR")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	outputMatrixLayout := c.DefaultPostForm("output_matrix_layout", "row-major")
	switch outputMatrixLayout {
	case "row-major", "serpentine":
	default:
		SetFlash(c, "danger", "output_matrix_layout must be one of row-major, serpentine")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	outputFpsRaw := strings.TrimSpace(c.PostForm("output_fps"))
	outputFps := 20
	if outputFpsRaw != "" {
		v, err := strconv.Atoi(outputFpsRaw)
		if err != nil {
			SetFlash(c, "danger", "output_fps: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 1 {
			SetFlash(c, "danger", "output_fps: must be >= 1")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v > 60 {
			v = 60 // max 60 fps
		}
		outputFps = v
	}
	outputGammaRaw := strings.TrimSpace(c.PostForm("output_gamma"))
	outputGamma := 1.0
	if outputGammaRaw != "" {
		v, err := strconv.ParseFloat(outputGammaRaw, 64)
		if err != nil {
			SetFlash(c, "danger", "output_gamma: must be a number")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v <= 0 || v > 4.0 {
			SetFlash(c, "danger", "output_gamma: must be > 0 and <= 4.0")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		outputGamma = v
	}
	outputBilinear2 := c.PostForm("output_bilinear") == "on"
	panelGammasRaw2 := strings.TrimSpace(c.PostForm("output_panel_gammas"))
	if panelGammasRaw2 == "" {
		panelGammasRaw2 = "[]"
	}
	var panelGammas2 []float64
	if err := json.Unmarshal([]byte(panelGammasRaw2), &panelGammas2); err != nil {
		SetFlash(c, "danger", "output_panel_gammas: invalid JSON")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if len(panelGammas2) > panelCols {
		SetFlash(c, "danger", "output_panel_gammas: too many entries")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	for _, g := range panelGammas2 {
		if g != 0 && (g < 0.1 || g > 4) {
			SetFlash(c, "danger", "output_panel_gammas: gamma must be 0.1..4")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
	}
	panelCORaw2 := strings.TrimSpace(c.PostForm("output_panel_color_orders"))
	if panelCORaw2 == "" {
		panelCORaw2 = "[]"
	}
	var panelCOs2 []string
	if err := json.Unmarshal([]byte(panelCORaw2), &panelCOs2); err != nil {
		SetFlash(c, "danger", "output_panel_color_orders: invalid JSON")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	if len(panelCOs2) > panelCols {
		SetFlash(c, "danger", "output_panel_color_orders: too many entries")
		c.Redirect(http.StatusFound, "/admin/devices")
		return
	}
	for _, co := range panelCOs2 {
		if co != "" && co != "RGB" && co != "GRB" && co != "BGR" {
			SetFlash(c, "danger", "output_panel_color_orders: must be RGB/GRB/BGR")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
	}
	wledHost := strings.TrimSpace(c.PostForm("wled_host"))
	artnetHost := strings.TrimSpace(c.PostForm("artnet_host"))
	wledPortRaw := strings.TrimSpace(c.PostForm("wled_port"))
	wledPort := 4048
	if wledPortRaw != "" {
		v, err := strconv.Atoi(wledPortRaw)
		if err != nil {
			SetFlash(c, "danger", "wled_port: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 1 || v > 65535 {
			SetFlash(c, "danger", "wled_port: must be 1..65535")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		wledPort = v
	}
	artnetPortRaw := strings.TrimSpace(c.PostForm("artnet_port"))
	artnetPort := 6454
	if artnetPortRaw != "" {
		v, err := strconv.Atoi(artnetPortRaw)
		if err != nil {
			SetFlash(c, "danger", "artnet_port: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 1 || v > 65535 {
			SetFlash(c, "danger", "artnet_port: must be 1..65535")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		artnetPort = v
	}
	wledChannelRaw := strings.TrimSpace(c.PostForm("wled_channel"))
	wledChannel := 0
	if wledChannelRaw != "" {
		v, err := strconv.Atoi(wledChannelRaw)
		if err != nil {
			SetFlash(c, "danger", "wled_channel: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 0 {
			SetFlash(c, "danger", "wled_channel: must be >= 0")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		wledChannel = v
	}
	artnetUniverseRaw := strings.TrimSpace(c.PostForm("artnet_universe"))
	artnetUniverse := 0
	if artnetUniverseRaw != "" {
		v, err := strconv.Atoi(artnetUniverseRaw)
		if err != nil {
			SetFlash(c, "danger", "artnet_universe: must be an integer")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		if v < 0 {
			SetFlash(c, "danger", "artnet_universe: must be >= 0")
			c.Redirect(http.StatusFound, "/admin/devices")
			return
		}
		artnetUniverse = v
	}

	upd := s.DB.DeviceSettings.UpdateOneID(id).
		SetName(name).SetIP(ip).SetPort(port).
		SetUsername(username).SetPassword(password).
		SetWidth(width).SetHeight(height).SetEnabled(enabled).
		SetPanelCols(panelCols).SetPanelGap(panelGap).
		SetRefreshInterval(refreshInterval).
		SetContentMode(contentMode).
		SetBrightnessEnabled(brightnessEnabled).
		SetBrightnessSchedules(brightnessSchedulesRaw).
		SetOverlayEnabled(overlay.Enabled).
		SetOverlayPosition(overlay.Position).
		SetOverlayHeight(overlay.Height).
		SetOverlayText(overlay.Text).
		SetOverlaySpeedPx(overlay.SpeedPx).
		SetOverlayBg(overlay.Background).
		SetOverlayFg(overlay.Foreground).
		SetTransport(transport).
		SetWledHost(wledHost).SetWledPort(wledPort).SetWledRealtimeMode(wledRealtimeMode).SetWledChannel(wledChannel).
		SetArtnetHost(artnetHost).SetArtnetPort(artnetPort).SetArtnetUniverse(artnetUniverse).
		SetOutputFps(outputFps).SetOutputColorOrder(outputColorOrder).SetOutputGamma(outputGamma).SetOutputMatrixLayout(outputMatrixLayout).SetOutputBilinear(outputBilinear2).SetOutputPanelGammas(panelGammasRaw2).SetOutputPanelColorOrders(panelCORaw2)
	if effectID := parseOverlayEffectPresetID(c); effectID != nil {
		upd.SetOverlayEffectPresetID(*effectID)
	} else {
		upd.ClearOverlayEffectPresetID()
	}
	if idleRaw2 != "" {
		upd.SetIdleScreensaver(idleRaw2)
	} else {
		upd.ClearIdleScreensaver()
	}
	if hasOverride {
		upd.SetBrightnessOverride(*brightnessOverride)
	} else {
		upd.ClearBrightnessOverride()
	}
	if hasSensor {
		upd.SetBrightnessSensorConfig(*brightnessSensorCfg)
	} else {
		upd.ClearBrightnessSensorConfig()
	}
	if contentMode == "scheduled" {
		upd.SetScheduledPlaylistIds(scheduledRaw)
		if fallbackID != nil {
			upd.SetFallbackPlaylistID(*fallbackID)
		} else {
			upd.ClearFallbackPlaylistID()
		}
		upd.ClearPlaylistID()
	} else {
		upd.SetScheduledPlaylistIds("[]")
		upd.ClearFallbackPlaylistID()
		if playlistID != nil {
			upd.SetPlaylistID(*playlistID)
		} else {
			upd.ClearPlaylistID()
		}
	}
	upd.Exec(s.Ctx)
	if hasOverride {
		// D6: a manual brightness override reclaims the wall from ambient automation.
		SuppressActiveScene()
	}
	RestartTransportDevice(s, id)
	if haDiscoveryEnabled(s) {
		if d, err := s.DB.DeviceSettings.Get(s.Ctx, id); err == nil {
			publishHADiscoveryForDevice(s, d)
		}
	}
	SetFlash(c, "success", "Device updated")
	c.Redirect(http.StatusFound, "/admin/devices")
}

func (s *Server) AdminDeviceSettingsDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.DeviceSettings.DeleteOneID(id).Exec(s.Ctx)
	ClearDeviceMqtt(id)
	clearHADiscoveryForDevice(id)
	StopTransportDevice(id)
	SetFlash(c, "success", "Device deleted")
	c.Redirect(http.StatusFound, "/admin/devices")
}

// ---------------------------------------------------------------------------
// Analytics (Phase 10)
// ---------------------------------------------------------------------------

func (s *Server) AdminAnalytics(c *gin.Context) {
	stats := GetAnalytics()
	s.renderPage(c, http.StatusOK, "analytics.html", gin.H{
		"stats":  stats,
		"health": sortedHealthRows(Health.Snapshot()),
	})
}

// ---------------------------------------------------------------------------
// Umami Analytics Settings
// ---------------------------------------------------------------------------

func (s *Server) AdminUmamiSettings(c *gin.Context) {
	settings, err := s.DB.UmamiSettings.Query().Only(s.Ctx)
	if err != nil {
		settings = nil
	}
	s.renderPage(c, http.StatusOK, "umami_settings.html", gin.H{
		"settings":    settings,
		"hasSettings": settings != nil,
	})
}

func (s *Server) AdminUmamiSettingsSave(c *gin.Context) {
	endpoint := c.PostForm("endpoint")
	websiteID := c.PostForm("website_id")
	enable := c.PostForm("enable") == "on"

	exists, _ := s.DB.UmamiSettings.Query().Exist(s.Ctx)
	if !exists {
		_, err := s.DB.UmamiSettings.Create().
			SetEndpoint(endpoint).
			SetWebsiteID(websiteID).
			SetEnable(enable).
			Save(s.Ctx)
		if err != nil {
			slog.Error("failed to create umami settings", "error", err)
		}
	} else {
		_, err := s.DB.UmamiSettings.Update().
			SetEndpoint(endpoint).
			SetWebsiteID(websiteID).
			SetEnable(enable).
			Save(s.Ctx)
		if err != nil {
			slog.Error("failed to update umami settings", "error", err)
		}
	}

	c.Redirect(http.StatusFound, "/admin/settings/umami")
}

// ---------------------------------------------------------------------------
// Schedules
// ---------------------------------------------------------------------------

func (s *Server) AdminScheduleList(c *gin.Context) {
	settings, err := s.DB.GeneralSettings.Query().WithSchedules().Only(s.Ctx)
	if err != nil {
		s.renderPage(c, http.StatusOK, "schedules.html", gin.H{"schedules": []any{}})
		return
	}
	schedules, _ := settings.Edges.SchedulesOrErr()
	s.renderPage(c, http.StatusOK, "schedules.html", gin.H{"schedules": schedules})
}

func (s *Server) AdminScheduleNew(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "schedule_form.html", gin.H{})
}

func (s *Server) AdminScheduleCreate(c *gin.Context) {
	name := c.PostForm("name")
	timeRange := c.PostForm("time_range")
	enabled := c.PostForm("enabled") == "on"
	v := NewValidator().Required("Name", name)
	if !v.Valid() {
		SetFlash(c, "danger", v.Error())
		c.Redirect(http.StatusFound, "/admin/schedules")
		return
	}
	obj := s.DB.Schedule.Create().SetName(name).SetTimeRange(timeRange).SetEnabled(enabled).SaveX(s.Ctx)
	if settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddSchedules(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "Schedule created")
	c.Redirect(http.StatusFound, "/admin/schedules")
}

func (s *Server) AdminScheduleEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.Schedule.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Schedule not found")
		c.Redirect(http.StatusFound, "/admin/schedules")
		return
	}
	s.renderPage(c, http.StatusOK, "schedule_form.html", gin.H{"obj": obj, "edit": true})
}

func (s *Server) AdminScheduleUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	name := c.PostForm("name")
	timeRange := c.PostForm("time_range")
	enabled := c.PostForm("enabled") == "on"
	v := NewValidator().Required("Name", name)
	if !v.Valid() {
		SetFlash(c, "danger", v.Error())
		c.Redirect(http.StatusFound, "/admin/schedules")
		return
	}
	s.DB.Schedule.UpdateOneID(id).SetName(name).SetTimeRange(timeRange).SetEnabled(enabled).Exec(s.Ctx)
	SetFlash(c, "success", "Schedule updated")
	c.Redirect(http.StatusFound, "/admin/schedules")
}

func (s *Server) AdminScheduleDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.Schedule.DeleteOneID(id).Exec(s.Ctx)
	SetFlash(c, "success", "Schedule deleted")
	c.Redirect(http.StatusFound, "/admin/schedules")
}

// ---------------------------------------------------------------------------
// Image (file upload)
// ---------------------------------------------------------------------------

func (s *Server) AdminImageNew(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":       "Image",
		"endpoint":   "images",
		"is_media":   true,
		"extensions": ".png,.jpg,.jpeg,.gif",
	})
}

func (s *Server) AdminImageCreate(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		SetFlash(c, "danger", "File upload required")
		c.Redirect(http.StatusFound, "/admin/datasources/images/new")
		return
	}
	ext := filepath.Ext(file.Filename)
	path := filepath.Join("web", "media", "custom_images", uuid.New().String()+ext)
	if err := c.SaveUploadedFile(file, path); err != nil {
		SetFlash(c, "danger", "Failed to save file: "+err.Error())
		c.Redirect(http.StatusFound, "/admin/datasources/images/new")
		return
	}
	obj := s.DB.Image.Create().SetPath(path).SaveX(s.Ctx)
	settings, _ := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx)
	if settings != nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddImages(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "Image created")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminImageEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.Image.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Image not found")
		c.Redirect(http.StatusFound, "/admin/")
		return
	}
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":       "Image",
		"endpoint":   "images",
		"obj":        obj,
		"edit":       true,
		"is_media":   true,
		"extensions": ".png,.jpg,.jpeg,.gif",
	})
}

func (s *Server) AdminImageUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	file, err := c.FormFile("file")
	if err == nil {
		ext := filepath.Ext(file.Filename)
		path := filepath.Join("web", "media", "custom_images", uuid.New().String()+ext)
		if err := c.SaveUploadedFile(file, path); err == nil {
			s.DB.Image.UpdateOneID(id).SetPath(path).Exec(s.Ctx)
		}
	}
	SetFlash(c, "success", "Image updated")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminImageDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.Image.DeleteOneID(id).Exec(s.Ctx)
	SetFlash(c, "success", "Image deleted")
	c.Redirect(http.StatusFound, "/admin/")
}

// ---------------------------------------------------------------------------
// Video (file upload)
// ---------------------------------------------------------------------------

func (s *Server) AdminVideoNew(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":       "Video",
		"endpoint":   "videos",
		"is_media":   true,
		"extensions": ".mp4,.webm,.avi",
	})
}

func (s *Server) AdminVideoCreate(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		SetFlash(c, "danger", "File upload required")
		c.Redirect(http.StatusFound, "/admin/datasources/videos/new")
		return
	}
	ext := filepath.Ext(file.Filename)
	path := filepath.Join("web", "media", "custom_videos", uuid.New().String()+ext)
	if err := c.SaveUploadedFile(file, path); err != nil {
		SetFlash(c, "danger", "Failed to save file: "+err.Error())
		c.Redirect(http.StatusFound, "/admin/datasources/videos/new")
		return
	}
	obj := s.DB.Video.Create().SetPath(path).SaveX(s.Ctx)
	settings, _ := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx)
	if settings != nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddVideos(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "Video created")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminVideoEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.Video.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Video not found")
		c.Redirect(http.StatusFound, "/admin/")
		return
	}
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":       "Video",
		"endpoint":   "videos",
		"obj":        obj,
		"edit":       true,
		"is_media":   true,
		"extensions": ".mp4,.webm,.avi",
	})
}

func (s *Server) AdminVideoUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	file, err := c.FormFile("file")
	if err == nil {
		ext := filepath.Ext(file.Filename)
		path := filepath.Join("web", "media", "custom_videos", uuid.New().String()+ext)
		if err := c.SaveUploadedFile(file, path); err == nil {
			s.DB.Video.UpdateOneID(id).SetPath(path).Exec(s.Ctx)
		}
	}
	SetFlash(c, "success", "Video updated")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminVideoDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.Video.DeleteOneID(id).Exec(s.Ctx)
	SetFlash(c, "success", "Video deleted")
	c.Redirect(http.StatusFound, "/admin/")
}

// ---------------------------------------------------------------------------
// RSS Feed
// ---------------------------------------------------------------------------

func (s *Server) AdminRssFeedNew(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":     "RSS Feed",
		"endpoint": "rssfeed",
		"has_name": true,
	})
}

func (s *Server) AdminRssFeedCreate(c *gin.Context) {
	url := c.PostForm("url")
	name := c.PostForm("name")
	obj := s.DB.RssFeed.Create().SetURL(url).SetName(name).SaveX(s.Ctx)
	if settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddRssFeeds(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "RSS Feed created")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminRssFeedEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.RssFeed.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "RSS Feed not found")
		c.Redirect(http.StatusFound, "/admin/")
		return
	}
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":     "RSS Feed",
		"endpoint": "rssfeed",
		"obj":      obj,
		"edit":     true,
		"has_name": true,
	})
}

func (s *Server) AdminRssFeedUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	url := c.PostForm("url")
	name := c.PostForm("name")
	s.DB.RssFeed.UpdateOneID(id).SetURL(url).SetName(name).Exec(s.Ctx)
	SetFlash(c, "success", "RSS Feed updated")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminRssFeedDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.RssFeed.DeleteOneID(id).Exec(s.Ctx)
	SetFlash(c, "success", "RSS Feed deleted")
	c.Redirect(http.StatusFound, "/admin/")
}

// ---------------------------------------------------------------------------
// Calendar
// ---------------------------------------------------------------------------

func (s *Server) AdminCalendarNew(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":     "Calendar",
		"endpoint": "calendar",
		"has_name": true,
	})
}

func (s *Server) AdminCalendarCreate(c *gin.Context) {
	url := c.PostForm("url")
	name := c.PostForm("name")
	obj := s.DB.Calendar.Create().SetURL(url).SetName(name).SaveX(s.Ctx)
	if settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddCalendars(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "Calendar created")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminCalendarEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.Calendar.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Calendar not found")
		c.Redirect(http.StatusFound, "/admin/")
		return
	}
	s.renderPage(c, http.StatusOK, "datasource_form.html", gin.H{
		"type":     "Calendar",
		"endpoint": "calendar",
		"obj":      obj,
		"edit":     true,
		"has_name": true,
	})
}

func (s *Server) AdminCalendarUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	url := c.PostForm("url")
	name := c.PostForm("name")
	s.DB.Calendar.UpdateOneID(id).SetURL(url).SetName(name).Exec(s.Ctx)
	SetFlash(c, "success", "Calendar updated")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminCalendarDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.Calendar.DeleteOneID(id).Exec(s.Ctx)
	SetFlash(c, "success", "Calendar deleted")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminTextSlideNew(c *gin.Context) {
	s.renderPage(c, http.StatusOK, "textslide_form.html", gin.H{})
}

func (s *Server) AdminTextSlideCreate(c *gin.Context) {
	content := c.PostForm("content")
	color := c.PostForm("color")
	bgColor := c.PostForm("bg_color")
	fontSize, _ := strconv.Atoi(c.DefaultPostForm("font_size", "32"))
	v := NewValidator().Required("Content", content)
	if !v.Valid() {
		SetFlash(c, "danger", v.Error())
		c.Redirect(http.StatusFound, "/admin/")
		return
	}
	obj := s.DB.TextSlide.Create().SetContent(content).SetColor(color).SetBgColor(bgColor).SetFontSize(fontSize).SaveX(s.Ctx)
	if settings, err := s.DB.GeneralSettings.Query().Where(generalsettings.ID(1)).Only(s.Ctx); err == nil {
		s.DB.GeneralSettings.UpdateOne(settings).AddTextSlides(obj).Exec(s.Ctx)
	}
	SetFlash(c, "success", "Text slide created")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminTextSlideEdit(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	obj, err := s.DB.TextSlide.Get(s.Ctx, id)
	if err != nil {
		SetFlash(c, "danger", "Text slide not found")
		c.Redirect(http.StatusFound, "/admin/")
		return
	}
	s.renderPage(c, http.StatusOK, "textslide_form.html", gin.H{
		"obj":  obj,
		"edit": true,
	})
}

func (s *Server) AdminTextSlideUpdate(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	content := c.PostForm("content")
	color := c.PostForm("color")
	bgColor := c.PostForm("bg_color")
	fontSize, _ := strconv.Atoi(c.DefaultPostForm("font_size", "32"))
	s.DB.TextSlide.UpdateOneID(id).SetContent(content).SetColor(color).SetBgColor(bgColor).SetFontSize(fontSize).Exec(s.Ctx)
	SetFlash(c, "success", "Text slide updated")
	c.Redirect(http.StatusFound, "/admin/")
}

func (s *Server) AdminTextSlideDelete(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	s.DB.TextSlide.DeleteOneID(id).Exec(s.Ctx)
	SetFlash(c, "success", "Text slide deleted")
	c.Redirect(http.StatusFound, "/admin/")
}
