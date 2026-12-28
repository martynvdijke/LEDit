package handlers

// datasourceFormTemplateEndpoints maps specialized datasource form templates
// (which do not put an "endpoint" value in their template data) to the help
// map key used by datasourceHelp.
var datasourceFormTemplateEndpoints = map[string]string{
	"aidigest_form.html":    "aidigests",
	"countdown_form.html":   "countdowns",
	"now_playing_form.html": "nowplaying",
	"sports_form.html":      "sports",
	"textslide_form.html":   "textslides",
	"transit_form.html":     "transit",
}

// datasourceHelp holds a short one-line purpose/token hint for each datasource
// creation page linked from the admin sidebar. Keys match the endpoint segment
// used by the route (and the sidebar link's final path segment).
var datasourceHelp = map[string]string{
	// Media & Photos
	"frigate":    "Shows Frigate camera events and detections. URL is your Frigate address; token is the Frigate API key.",
	"immich":     "Shows photos from Immich. URL is your Immich server address; token is an API key from Account Settings → API Keys; optional config selects albums.",
	"jellyfin":   "Shows now-playing or recently added media from Jellyfin. URL is your Jellyfin server; token is an API key from Dashboard → API Keys.",
	"nowplaying": "Shows what is playing on Spotify, Plex or Jellyfin. Spotify needs no URL; Plex and Jellyfin need the server URL and an access token.",
	"overseerr":  "Shows recent and pending media requests from Overseerr or Jellyseerr. URL is your server address; token is an API key from Settings → General.",
	"radarr":     "Shows Radarr movie queue and upcoming releases. URL is your Radarr address; token is the API key from Settings → General.",
	"sonarr":     "Shows Sonarr series calendar and download queue. URL is your Sonarr address; token is the API key from Settings → General.",
	"untappd":    "Shows recent Untappd beer check-ins. URL is the Untappd API endpoint; token is your Untappd API client key.",

	// Home & Automation
	"airquality":    "Shows air quality readings for a location. URL is the AirNow or Open-Meteo endpoint; token only if your provider requires one.",
	"homeassistant": "Shows Home Assistant entity states. URL is your Home Assistant address; token is a long-lived access token from Profile → Security → Long-lived access tokens.",
	"zigbee2mqtt":   "Shows Zigbee2MQTT sensor and device states. URL is your Zigbee2MQTT frontend/API address; token is the API token from Settings → Frontend/API.",

	// News & Info
	"aidigests":      "Summarizes selected RSS or News feeds with AI into one rotating digest. Pick the feeds on the form and set how often to refresh.",
	"calendar":       "Shows upcoming events from an iCalendar feed. Paste the private or public .ics feed URL and give it a display name.",
	"crypto":         "Shows cryptocurrency prices. URL is a CoinGecko-compatible price endpoint; token only if your provider requires a key.",
	"f1":             "Shows Formula 1 race weekends and results. No token needed; URL is optional for an Ergast/Jolpica-compatible endpoint.",
	"github":         "Shows repository activity and contributions. URL is the API endpoint (defaults to api.github.com); token is a GitHub personal access token with read scope.",
	"googlecalendar": "Shows events from a public Google Calendar. Paste the calendar’s public or secret iCal URL; no token is required.",
	"newsfeed":       "Aggregates headlines from several RSS or News sources into one feed. Name it here and add its feeds on the dashboard.",
	"rssfeed":        "Shows the latest items from an RSS/Atom feed. Give it a display name and paste the feed URL.",
	"sports":         "Shows live and upcoming sports scores for selected leagues or teams. ESPN needs no key; choose leagues or teams in the config JSON.",
	"stock":          "Shows stock quotes. URL is the quote API endpoint; token only if your provider requires a key.",
	"sunmoon":        "Shows sunrise, sunset and moon phase for your configured location. No token needed; URL is optional.",
	"transit":        "Shows upcoming public-transport departures for a stop. Enter the stop ID and choose a provider; an API key is only needed for some providers.",
	"weather":        "Shows current weather and forecast. URL is the weather API endpoint; token is your provider API key where required.",

	// Utilities
	"adguard":      "Shows AdGuard Home DNS query and blocking statistics. URL is your AdGuard Home address; token is an API key from Settings → Integration → API key.",
	"parcel":       "Tracks parcel deliveries. URL is the tracking API endpoint; token is your carrier or tracking provider API key.",
	"pihole":       "Shows Pi-hole query and blocking statistics. URL is your Pi-hole admin address; token is the Pi-hole API token or app password.",
	"proxmox":      "Shows Proxmox node and VM status. URL is the Proxmox web/API address; token is a Proxmox API token in user@realm!tokenid format with its secret.",
	"qbittorrent":  "Shows qBittorrent transfer and torrent status. URL is your qBittorrent Web UI address; token is the Web UI password or API key.",
	"sabnzbd":      "Shows SABnzbd download queue and speed. URL is your SABnzbd address; token is the API key from Config → General.",
	"speedtest":    "Shows recent Speedtest results. URL is your Speedtest Tracker address; token is the API key from Settings → API Keys.",
	"transmission": "Shows Transmission torrent progress and speed. URL is the Transmission RPC address; token is the RPC username and password if enabled.",
	"uptime":       "Shows uptime monitor status from a JSON API. URL is the monitor endpoint; config maps fields with dot-paths.",
	"uptimekuma":   "Shows Uptime Kuma monitor status. URL is your Uptime Kuma address; token is an API key from Settings → API Keys or a status page slug.",
	"waste":        "Shows upcoming waste-collection dates. URL is your municipality or API endpoint; token is the API token or key where required.",

	// Custom & Content
	"countdowns": "Counts down to (or up from) a date and time, with optional label, timezone and completion behaviour.",
	"genericapi": "Fetches any JSON API and renders rows you map with dot-paths. Paste the endpoint URL and optional headers/rows config.",
	"images":     "Uploads a PNG, JPG or GIF image to show on the display.",
	"textslides": "Shows a text slide with custom content, colours and font size. The content is rendered directly on the matrix.",
	"videos":     "Uploads an MP4, WebM or AVI video to show on the display.",
}

func datasourceHelpFor(endpoint string) string {
	return datasourceHelp[endpoint]
}
