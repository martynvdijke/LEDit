# LEDit — LED Matrix Display Server

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat&logo=go" alt="Go">
  <img src="https://img.shields.io/badge/SQLite3-003B57?style=flat&logo=sqlite" alt="SQLite">
  <img src="https://img.shields.io/badge/Gin-1.12-00ADD8?style=flat&logo=go" alt="Gin">
  <img src="https://img.shields.io/badge/license-MIT-blue" alt="License">
  <img src="https://img.shields.io/badge/docker-ready-2496ED?style=flat&logo=docker" alt="Docker">
</p>

A self-hosted LED matrix display server that cycles through content from multiple datasources and streams them to LED matrix devices via WebSocket. Supports a wide variety of datasources including media servers, weather, crypto, calendars, RSS feeds, and more.

<p align="center">
  <img src="web/static/brand/ledit-lockup-light.svg" alt="LEDit" width="420">
</p>

The project identity lives in [`brandkit/README.md`](brandkit/README.md), with reusable SVG logo variants and shared brand tokens in [`web/static/brand`](web/static/brand/).

## Features

### Data Sources
- **Sonarr** — Display upcoming TV show downloads and wanted items
- **Radarr** — Display upcoming movie downloads and wanted items
- **F1** — Show Formula 1 race schedules and results
- **Weather** — Current weather conditions and forecasts
- **HomeAssistant** — Home automation sensor data and states
- **Untappd** — Recent beer check-ins and brewery stats
- **Crypto** — Cryptocurrency prices and portfolio values
- **Stocks** — Stock market data and portfolio tracking
- **RSS Feeds** — Custom RSS/Atom feed headlines and content
- **Calendars** — iCal calendar events and schedules
- **Images** — Uploaded custom images for display
- **Videos** — Uploaded custom videos for playback
- **Text Slides** — Custom text messages with color, background, and font size
- **System Stats** — Built-in system statistics (CPU, memory, uptime)

### Display & Feed
- **WebSocket Feed** — Real-time streaming of rendered content to LED matrices
- **Feed Control** — Pause, resume, skip via API or WebSocket commands
- **Slide Transitions** — Optional animated hand-off between sources: `fade`, `wipe` (left→right), or `dissolve`; duration configurable 100–2000 ms (default 500 ms) under Admin → Settings. Disabled (`none`) by default. Tuned for LED refresh rates (~12 steps at the default); e-ink/TRMNL devices are unaffected as they poll static images.
- **Priority Messages** — Urgent notifications that interrupt the current feed
- **Embed Surfaces** — Chrome-free live views for OBS Browser Sources, iframes and kiosks at `/embed` (shared) and `/embed/device/:id` (token link), plus one-shot snapshots at `/api/frame`. Frames are server-pushed (no polling), the background is transparent by default, sizes clamp to 8–1024 px, and device links exchange the URL-fragment secret for a short-lived HttpOnly cookie. See [docs/embedding.md](docs/embedding.md).
- **Notification History** — View past priority notifications
- **Random/Sequential Ordering** — Cycle sources randomly or in order
- **Configurable Display Timeout** — Per-source display duration
- **Multiple Device Support** — Manage multiple LED matrix devices with individual settings (IP, port, resolution)
- **Device Playlists** — Bind a device to a named, ordered playlist of datasources instead of the global rotation (Admin → Playlists, then pick it on the device form's Content section). Playlists play in saved order; Random/shuffle applies to global mode only. Missing or empty playlists fall back to the global list so a wall never goes blank.
- **Event-Driven Switching** — Rules that hold the wall on a target source while a live trigger holds (Admin → Event Rules). A rule watches one or more dot-paths on a state-capable source (Generic API, Home Assistant, System Stats) with operators (`eq`, `ne`, `gt`, `lt`, `ge`, `le`, `contains`, `exists`). Conditions compose with `and`/`or` groups up to 4 levels deep and 32 leaves (`{"op":"and","conditions":[...]}`); a bare `{"path","operator","value"}` object is a single leaf, so existing rules are unchanged. Rules fire on the first matching check by default, or only after the condition has held for `for_seconds` (0, or `max(5, check_interval_seconds)`..86400; a false or failed check resets the hold). A sequence trigger swaps the single condition for 2–4 ordered steps (`{"window_seconds":900,"steps":[{"condition":{...},"for_seconds":600},...]}`): the run arms when the first step holds, fires once when the final step completes inside the window, resets without firing on window expiry, restarts only a blipped step's hold, and keeps the pin while the final condition still matches. Validation rejects mode mixing (no rule-level `for_seconds` in sequence mode, no sequence in condition mode), out-of-range holds, windows too small to fit the step holds plus one check interval, excess depth/leaves, and degenerate (single-child or mixed-field) groups. Checking is every ≥5 s (±10% jitter, 30 s config reload). Precedence: notifications > pinned rule > rotation; manual skip releases a pin until the trigger re-fires. Cooldown (default 0) suppresses flapping on both edges — no re-fire after release and a minimum hold after firing. Rule targets without live-state support are skipped safely. `POST /admin/eventrules/:id/simulate` evaluates a rule against live state and returns per-leaf (condition) or per-step (sequence) match results without pinning anything or running its then-action. On fire, a rule can also run a then-action beyond the original `scene`/`notification`/`webhook` kinds: set brightness (one device or all enabled), pin a source, switch a playlist, publish to MQTT, or call a signed HTTP endpoint (payload with `X-LEDit-Signature: sha256=<hmac>` when a secret is set).
- **Push-to-Display** — Drive the wall from anywhere: `GET /api/display?text=...&ttl=...` or `POST /api/webhook/notify` push a priority message that holds the screen for its TTL (1–3600 s, default from Admin → Webhook; optional `X-API-Key`/`?token=` protection, open when unset for backward compatibility). MQTT control plane subscribes to control (`next`/`skip`, `pause`, `resume`) and display topics, plus per-device actuation topics (`ledit/device/<id>/brightness/set`, `select/set` with `source:<type>:<id>` / `playlist:<id>` / `scene:<id>`, and `message/set`), with exponential-backoff reconnect (Admin → MQTT); a long-polling Telegram bot offers `/display`, `/next`, `/pause`, `/resume`, `/status`, `/sources` with an optional chat allowlist (Admin → Telegram). Optional GPIO buttons on the device client (`LEDIT_BTN_NEXT_PIN`/`LEDIT_BTN_PAUSE_PIN`) trigger next/pause via the existing WebSocket commands. All paths converge on the same feed controller, so behavior is identical regardless of trigger. Local device inputs — NFC tags, a rotary encoder, presence (PIR/mmWave) and ambient lux — are reported over the protocol v2 `inputs` capability as `{"type":"input",...}` events and mapped in **Admin → Input Bindings** to scenes, playlists, feed verbs, brightness, rules, greetings or notifications (built-in next/pause and encoder defaults apply when no binding matches). Accepted events are republished to `ledit/device/<id>/input/<event>` for automations (a no-op while MQTT is disabled).
- **Home Assistant Control Entities** — With HA discovery enabled (`ha_discovery_enabled` via `PUT /admin/api/outbound/settings`), every device exposes a `light` (brightness 0–100, off/on), a `select` (rotation sources + enabled playlists and scenes), a `text` entity (up to 255 chars pushed as a targeted priority message), the original pause switch, next button, and online/firmware/transport sensors. State is retained and republished on brightness/pause/source/select/message changes, on playlist/scene edits, and on every MQTT reconnect. Commands share the same feed-controller paths as the UI and MQTT; broker ACLs remain the only authority. A per-device `event` entity (state topic `ledit/device/<id>/input/event`, event types `press`/`rotate`/`tap`/`presence`/`lux`) is exposed for automations and cleared with the device.

### Rendering
- **Custom Font Rendering** — Pixel font (PixelifySans) for crisp LED display text
- **Theme System** — Cyber (dracula-inspired), Default, F1, and Untappd themes
- **Custom Theme Editor** — Configure background color, accent color, text color, title, font size
- **Effects Library** — Procedural, theme-driven effects (`plasma`, `fire`, `sparkle`, `scan`, `noise`, `gradient`) plus byte-identical adapters for the legacy screensaver animations (`legacy-matrix-rain`, `legacy-plasma`, `legacy-starfield`, `legacy-dvd`). Effects are pure functions of the effect name, parameters, seed and a 66 ms tick, so feed, preview and snapshot render the same frame. Configure named presets under Admin → Effects (speed/intensity/density/direction/seed, live debounced preview, built-in presets are read-only and duplicable), then reference them anywhere a source is accepted — rotation, playlists, matrix cells, composition regions, scene actions — as `effect:<preset id>`. Presets store behaviour only; colours always come from the effective theme (per-source override → global default → built-in). A device or group overlay strip can optionally draw a preset behind its text (`overlay_effect_preset_id`, default off and byte-identical when unset). Rendering is allocation-free in steady state and budgeted at ≤0.5 ms (64x32), ≤2 ms (128x64) and ≤6 ms (256x128) for the draw pass on the reference host.

### Administration
- **Admin Authentication** — Session-based login for admin panel
- **Dashboard** — Overview of all configured datasources and their status
- **Datasource Management** — CRUD for all datasource types
- **Schedule Management** — Cron-based scheduling for automated content cycling
- **Log Viewer** — DB-backed log entries with level/source filtering and search
- **Log Settings** — Configurable verbosity, retention days, OTel export
- **Email Settings** — SMTP configuration for email notifications
- **AI Settings** — LLM provider configuration for AI features
- **Analytics** — Display tracking (displays by source, uptime stats)
- **Artifact Sharing** — Export a single theme, layout, playlist, scene, text slide or pixel art as a portable bundle and import one from a file, URL or remote catalog (see [docs/artifact-sharing.md](docs/artifact-sharing.md))
- **Umami Analytics** — Optional web analytics integration
- **Legal pages** — Public privacy policy, terms and account-deletion pages at `/privacy`, `/terms` and `/account/delete`; account export/delete API at `/api/v1/me` (see [docs/legal.md](docs/legal.md))

### Datasource Plugins
- **Plugin seam** — Community datasources without forking: register an `exec` binary or `localhost` HTTP endpoint (Admin → Plugins). LEDit sends `{v:1, config, width, height, timestamp, device_id}` and the plugin returns either `{v:1, rows:[{label,value,text}]}` (server-rendered) or `{v:1, png_b64}` (validated PNG at requested resolution). Explicit enablement, `PLUGINS_ALLOW_PREFIX` env to restrict exec paths, localhost-only HTTP, per-plugin timeout (default 3000ms), stderr tail (4KB) and health at `GET /api/plugins/:id/health`. **No sandboxing — run only trusted plugins.** Contract is versioned (`v:1`); wrong version or unknown fields are rejected; rows capped at 20, field lengths capped; PNG dimensions must match request or is rejected. Optional seed from `config/plugins.yaml` (disabled by default).

### Observability
- **Database-Backed Logging** — All logs stored in SQLite with filtering
- **OpenTelemetry Export** — Forward logs to OTLP-compatible backends
- **Structured Logging** — slog-based logging with source attribution

## Quick Start

### Docker (Recommended)

```bash
docker compose up -d
```

Open **[http://localhost:8080](http://localhost:8080)** in your browser. Navigate to `/admin` and log in with the default credentials (`admin` / `ledit`) to configure datasources.

### Manual Setup

```bash
# Install dependencies
go mod download

# Build
CGO_ENABLED=1 go build -o ledit .

# Run
./ledit
```

## Configuration

LEDit is configured through the admin panel at `/admin/settings`. Key environment variables:

| Variable | Description |
|----------|-------------|
| `DOCKER` | Set to `true` when running in Docker (auto-configured in Dockerfile) |
| `ARTIFACT_CATALOG_URL` | Optional JSON index URL for one-click artifact installs (unset = catalog disabled) |
| `ARTIFACT_CATALOG_HOSTS` | Optional comma-separated host allowlist for remote artifact bundles (default: public addresses only) |
| `BASE_URL` | Public origin of the instance, used by legal pages and store metadata |
| `LEGAL_CONTROLLER_NAME` | Controller named in the privacy policy (default: "the operator of this LEDit instance") |
| `LEGAL_CONTACT_EMAIL` | Privacy contact and email fallback for account deletion |
| `LEGAL_CONTACT_ADDRESS` | Optional postal address shown on the privacy policy |
| `LEGAL_HOSTING_REGION` | Hosting region named in the privacy policy (default: "the European Union") |
| `MCP_TOKEN` | Bearer secret for the MCP server at `POST /api/mcp` (unset disables it) |
| `MCP_WRITES` | Opt-in gate for mutating MCP tools; truthy values `1`, `true`, `yes`, `enabled` (unset/false keeps the server read-only) |

See [docs/legal.md](docs/legal.md) for the legal page and deletion behaviour, and
[docs/play-store.md](docs/play-store.md) for the Play Console data-safety answers.

All other settings (datasources, schedules, devices, themes) are managed through the web UI.

## Frontend Assets

The Go templates use project-owned Vite assets. Install the frontend dependencies with
`npm install`, then run `npm run build` to compile CSS/TypeScript and regenerate the
PWA icons. During frontend development, `npm run dev` starts Vite in watch mode.
`task build` runs the asset build before compiling the Go server; the Dockerfile does
the same in its Node assets stage.

## Project Structure

```
LEDit/
├── main.go                    # Application entry point
├── handlers/
│   ├── server.go              # Route setup & server initialization
│   ├── handlers.go            # CRUD handlers for all datasources
│   ├── feed_control.go        # Feed controller (pause/resume/skip/priority)
│   ├── websocket.go           # WebSocket hub & display loop
│   ├── analytics.go           # Display tracking analytics
│   ├── log_admin.go           # Log viewer & settings admin
│   └── auth.go                # Admin authentication
├── datasource/
│   ├── datasource.go          # Datasource interface & default theme
│   ├── sonarr.go              # Sonarr datasource
│   ├── radarr.go              # Radarr datasource
│   ├── f1.go                  # F1 datasource
│   ├── weather.go             # Weather datasource
│   ├── homeassistant.go       # HomeAssistant datasource
│   ├── untappd.go             # Untappd datasource
│   ├── crypto.go              # Crypto datasource
│   ├── stock.go               # Stock datasource
│   ├── rssfeed.go             # RSS Feed datasource
│   ├── calendar.go            # Calendar (iCal) datasource
│   ├── image.go               # Image datasource
│   ├── video.go               # Video datasource
│   ├── textslide.go           # Text Slide datasource
│   ├── systemstats.go         # System Stats datasource
│   └── api.go                 # External API helpers
├── render/
│   ├── render.go              # Image rendering engine
│   ├── theme.go               # Theme types
│   ├── simplefont.go          # Pixel font renderer
│   └── themes/                # Theme implementations
├── db/
│   └── db.go                  # Database DSN
├── logging/
│   └── ...                    # Structured logging with OTel
├── web/                       # Frontend assets
│   ├── templates/             # Go HTML templates
│   ├── static/                # Static assets (CSS, JS)
│   └── media/                 # Uploaded media files
├── fonts/                     # Pixel font files
├── Dockerfile                 # Multi-stage Docker build
├── docker-compose.yml         # Docker Compose configuration
└── go.mod / go.sum            # Go module dependencies
```

## API Endpoints

### Authentication

Public reads (`/api/trmnl/stats`, `/api/health`) require no credentials.
**Feed status and notification reads require authentication** (valid session cookie or bearer token). **All mutation endpoints require a bearer API token** issued by an authenticated admin. Details require login — unauthenticated visitors to `/` see only basic public info (version, health, login CTA).

1. Log in to the admin UI and open **API tokens** (`/admin/api-tokens`).
2. Create a token — the secret is shown **exactly once** and is stored only as
   a hash. Copy it immediately.
3. Send it on every write request:

```
Authorization: Bearer <secret>
```

Tokens can be revoked or rotated from the same page. Revoked or expired tokens
are rejected with `401 Unauthorized`.

### Feed Control

| Method | Endpoint | Description | Auth |
|--------|----------|-------------|------|
| `GET` | `/api/feed/current` | Current feed status (current source, next source, paused state) | session or bearer token |
| `POST` | `/api/feed/next` | Skip to next source | bearer token |
| `POST` | `/api/feed/pause` | Pause feed cycling | bearer token |
| `POST` | `/api/feed/resume` | Resume feed cycling | bearer token |
| `POST` | `/api/feed/priority` | Send a priority message | bearer token |
| `POST` | `/api/webhook/notify` | Webhook endpoint for external notifications | bearer token |
| `GET` | `/api/notifications` | Notification history | session or bearer token |

### WebSocket

| Endpoint | Description |
|----------|-------------|
| `GET` `/ws/feed` | WebSocket endpoint for receiving rendered display content and sending commands (pause, resume, next) |

### Embed and snapshot

Chrome-free live views for OBS Browser Sources, iframes and kiosks — no admin
navigation, no login redirect, server-pushed frames only (see
[docs/embedding.md](docs/embedding.md)).

| Method | Endpoint | Purpose | Auth |
|--------|----------|---------|------|
| `GET` | `/embed` | Shared wall embed page (OBS/iframe) | public |
| `GET` | `/embed/device/:id` | Single-device embed page (secret in the URL fragment) | embed-scoped guest token |
| `POST` | `/embed/session` | Exchange a guest secret for the short-lived `ledit_embed` cookie | guest secret in body |
| `GET` | `/ws/embed` | Shared wall frame stream for embeds | public |
| `GET` | `/ws/embed/device/:id` | Device frame stream for embeds | embed-scoped guest token or admin session |
| `GET` | `/api/frame` | One-shot PNG/WebP snapshot of the current frame | public (shared) / embed token (device) |

All embed and snapshot responses are `Cache-Control: no-store` and rate limited
per client (429 + `Retry-After`); device views require a read-only **embed**
guest token created under Admin → Guest Remotes.

### Artifact sharing

Portable single-artifact bundles for themes, layouts, playlists, scenes, text
slides and pixel art — export, import and one-click catalog installs (see
[docs/artifact-sharing.md](docs/artifact-sharing.md)).

| Method | Endpoint | Purpose | Auth |
|--------|----------|---------|------|
| `GET` | `/admin/api/artifacts/export/:kind/:id` | Download an artifact bundle | admin |
| `POST` | `/admin/api/artifacts/import` | Import a bundle (file, raw body or `url`) | admin |
| `GET` | `/admin/artifacts` | Share page (export list + import form) | admin |
| `GET` | `/admin/artifacts/catalog` | Remote catalog | admin |
| `POST` | `/admin/artifacts/catalog/install` | Install a catalog bundle | admin |

### Admin Endpoints

All admin endpoints are under `/admin/` and require authentication. Full CRUD for every datasource type (Sonarr, Radarr, F1, Weather, HomeAssistant, Untappd, Crypto, Stock, RSS Feeds, Calendars, Images, Videos, Text Slides), plus schedules, devices, playlists, event rules, themes, effect presets (`/admin/effects`, with a live preview at `POST /admin/preview/effect`), settings, logs, analytics, and API token management.

## MCP Server

LEDit exposes a personal [Model Context Protocol](https://modelcontextprotocol.io/)
server over Streamable HTTP at `POST /api/mcp`. Set `MCP_TOKEN` to a long random
secret (for example `openssl rand -hex 32`); an unset or empty value disables the
endpoint. Requests authenticate with `Authorization: Bearer <MCP_TOKEN>` and must
use `POST` (other methods return `405` with `Allow: POST`). Existing API tokens are
also accepted as bearer credentials with their stored role (`admin`/`viewer`),
but cookies, sessions and CSRF are never accepted. The server returns global,
secret-free data; passwords, device tokens, datasource tokens, API tokens,
sessions and user credentials are never exposed.

Read-only tools are always available:

| Tool | Description |
|---|---|
| `list_device_groups` | Device groups with content mode, playlist bindings and device counts |
| `list_devices` | Non-secret device settings (name, size, group, content mode, liveness) |
| `list_playlists` | Playlists with enabled state, items and schedule windows |
| `list_scenes` | Ambient scenes with enabled state, priority and TTL |
| `list_media` | Uploaded images and videos, with optional `type` filter |
| `list_schedules` | Schedules with time range and enabled state |
| `list_feeds` | Configured datasources/feeds (Sonarr, calendars, RSS, plugins, …) |
| `list_incidents` | Raised incidents with severity, source and timestamps |

All list tools accept `limit` (default 100, max 500).

### Optional write tools

Mutating tools are opt-in via `MCP_WRITES` (`1`, `true`, `yes` or `enabled`,
case-insensitive). When the gate is unset or false, write tools are omitted from
`tools/list` and `tools/call` reports an unknown-tool error. When enabled, write
calls require an `admin` identity: an API token with the `viewer` role is denied
with a tool error, while `MCP_TOKEN` maps to operator/admin context. Every write
reuses the same database/store logic as the admin/REST surfaces, validates input
strictly (unknown fields rejected) and returns tool errors without stack traces
or secrets.

Operational tools: `feed_next`, `feed_pause`, `feed_resume`, `set_feed_priority`,
`dismiss_feed_alarm`, `resolve_incident`, `resolve_all_incidents`, `preview_scene`,
`set_device_brightness`, `select_device_content`, `send_device_message`,
`simulate_eventrule`, `execute_control`, `approve_guest_photo`, `reject_guest_photo`.

Content CRUD tools (list/get/create/update/delete where applicable):
`playlists`, `scenes`, `alarms`, `schedules`, `event_rules`, `devices`,
`device_groups` (plus membership and `control_device_group_feed`), `text_slides`,
`countdowns`, `ai_digests`, `qrcodes`, `now_playing_sources`, `greetings`,
`input_bindings`, `themes` (plus `set_default_theme`), `effects`, `compositions`,
`layouts` and `matrix_layouts`.

Excluded by design: user management and passwords, API token lifecycle, backups,
plugins, outbound webhooks and inbound integrations, datasource/plugin
credentials and settings, firmware, guest remote/embed token minting, device
provisioning, and test endpoints. Device CRUD is limited to non-secret display and
content settings; device credentials, IP/transport hosts and tokens stay
admin-panel only. Wi-Fi passwords on QR codes and now-playing API tokens are
write-only through MCP and never returned.

Example OpenCode remote MCP configuration:

```json
{
  "mcp": {
    "servers": {
      "ledit": {
        "type": "remote",
        "url": "https://ledit.example.com/api/mcp",
        "headers": {
          "Authorization": "Bearer {file:/root/.config/opencode/secrets/ledit_mcp_token}"
        },
        "oauth": false,
        "disabled": false,
        "codemode": false
      }
    }
  }
}
```

Store the token in the referenced secret file and keep it readable only by its
owner (`chmod 600`).

## License

MIT
