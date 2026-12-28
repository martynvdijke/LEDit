# LEDit Device Client

A small Python package for Raspberry Pi Zero (or any Pi) devices driving an RGB
LED matrix (HUB75 panels). It connects **out** to your LEDit server over
WebSocket, pulls frames, and renders them onto the panel.

Because the device pulls from the server, there is no inbound port, no static
IP, and no credentials beyond a per-device token. Updating the server requires
no changes to the device — new features appear automatically on the next frame.

## How it works

1. The server renders each source (F1, weather, calendar, news, stocks, …) to a
   PNG at the device's configured width × height.
2. Frames stream to the device at `ws://<server>/ws/device/<token>`.
3. The client decodes each frame and pushes it to the matrix.
4. The cycle interval (how long each source shows) is configured **per device**
   on the server (`refresh_interval`, default 60 seconds).

## Requirements

- Python 3.8+
- [rpi-rgb-led-matrix](https://github.com/hzeller/rpi-rgb-led-matrix) (C++
  library + Python bindings, installed separately)
- `Pillow`, `websocket-client`, and the OpenTelemetry packages (installed
  automatically by pip)

### Install on a Pi Zero

```bash
# System packages
sudo apt update && sudo apt install -y python3-pip python3-pil git

# rpi-rgb-led-matrix (build Python bindings)
git clone https://github.com/hzeller/rpi-rgb-led-matrix.git
cd rpi-rgb-led-matrix
make build-python PYTHON=$(which python3)
sudo make install-python PYTHON=$(which python3)

# This package (published to PyPI on every LEDit release)
pip3 install ledit
```

Or from a checkout of this repo:

```bash
pip3 install ./device
```

For development (editable install):

```bash
pip3 install -e .
```

## Configuration

All configuration is via environment variables:

| Variable                | Default               | Purpose                          |
| ----------------------- | --------------------- | -------------------------------- |
| `LEDIT_SERVER`          | `ws://localhost:8080` | WebSocket URL of the server      |
| `LEDIT_TOKEN`           | *(required)*          | Device token (admin → Devices); may be omitted after auto-provisioning (persisted to `~/.config/ledit/device_token`; legacy `~/.config/ledit/token` is still read as a fallback) |
| `LEDIT_UPDATE_INTERVAL` | `3600`                | Firmware OTA poll interval (seconds); `0` disables |
| `LEDIT_UPDATE_CHANNEL`  | *(empty)*             | OTA channel (empty = server default channel) |
| `LEDIT_COLS`            | `64`                  | Panel width                      |
| `LEDIT_ROWS`            | `64`                  | Panel height                     |
| `LEDIT_CHAIN`           | `1`                   | Chained panels                   |
| `LEDIT_PARALLEL`        | `1`                   | Parallel chains                  |
| `LEDIT_HARDWARE_MAPPING`| `regular`             | rpi-rgb-led-matrix mapping       |
| `LEDIT_BRIGHTNESS`      | `80`                  | Startup brightness, 0–100 (live hint overrides) |
| `LEDIT_GPIO_SLOWDOWN`   | `1`                   | Set >1 on Pi 4 / fast boards     |
| `LEDIT_PREVIEW_DIR`     | *(unset)*             | Save frames as PNGs (no hardware)|
| `LEDIT_FONT_PATH`       | *(unset)*             | Explicit TrueType/OpenType font for client-rendered text (falls back to bundled/system fonts, then Pillow bitmap font with Unicode punctuation normalization) |
| `LEDIT_PREVIEW_MAX_FRAMES` | `500`              | Max numbered preview frames to keep (`0` = unlimited); `latest.png` is always updated |
| `LEDIT_PROVISION_TIMEOUT` | `300`               | Seconds to wait for enrollment in Admin → Discovery |
| `LEDIT_SPECTRUM`        | `0`                   | Opt in to the audio spectrum tap (`1`/`true`) |
| `LEDIT_BUTTON_SHORT_MS` | `500`                 | Nominal short-press window (ms)  |
| `LEDIT_BUTTON_LONG_MS`  | `800`                 | Hold threshold; press ≥ this emits `hold` (ms) |
| `LEDIT_BUTTON_HOLD_REPEAT_MS` | `0`             | Repeat `hold` every N ms while held (`0` = once) |

## Command line

The console script (`ledit-device`) and `python3 -m ledit_device` accept:

```bash
ledit-device --help                 # print options and exit (no telemetry/network)
ledit-device --version              # print the device client version and exit
ledit-device --check-config         # print resolved config and exit
ledit-device --server ws://ledit.local:8080 --token <token> \
  --cols 64 --rows 64 --preview-dir /tmp/ledit_frames --provision-timeout 300
```

All options override the matching environment variable (`--server`/`LEDIT_SERVER`,
`--token`/`LEDIT_TOKEN`, `--preview-dir`/`LEDIT_PREVIEW_DIR`, `--cols`/`LEDIT_COLS`,
`--rows`/`LEDIT_ROWS`, `--provision-timeout`/`LEDIT_PROVISION_TIMEOUT`); environment
variables remain the defaults. `--check-config` prints the resolved server, masked
token status, matrix size and preview directory/mode without connecting or initializing
telemetry.

## Protocol v2 (brightness, spectrum, buttons)

The client connects with `?protocol=2`. Servers that understand it reply with a
`{"type":"welcome","protocol":2,"capabilities":["brightness","spectrum","hold"]}`
message; if no welcome arrives the client stays in v1 mode with no brightness
hints and no spectrum. All v2 fields are optional and additive — old servers
and old `wscat` clients keep working unchanged.

- **Brightness**: frames may carry a `brightness` integer (0–100). When present
  and in range the client applies it to the running `rpi-rgb-led-matrix`
  instance live, without recreating the matrix. Until the first hint the
  `LEDIT_BRIGHTNESS` startup value is used. Absent or out-of-range values leave
  brightness unchanged.
- **Spectrum (opt-in, default off)**: with `LEDIT_SPECTRUM=1`, when the server
  advertises `spectrum` and the current frame source is the audio visualizer
  (`audio:visualizer`, or the built-in display name `Audio Visualizer`), the
  client captures microphone audio best-effort and sends
  `{"type":"spectrum","bins":[...]}` (16 bins, 0–255) at ~20 Hz. No microphone
  or optional audio library simply means no spectrum is sent — never a crash.
  Requires `numpy`; `sounddevice` is used opportunistically when installed.
- **Buttons**: a short press (released before `LEDIT_BUTTON_LONG_MS`) sends the
  existing `{"action":"next"}` / `{"action":"pause"}` on release. A press held
  to or beyond `LEDIT_BUTTON_LONG_MS` sends `{"action":"hold"}`, optionally
  repeating every `LEDIT_BUTTON_HOLD_REPEAT_MS` while held. Debounce is
  preserved.
- **v1 compatibility**: a v1 server (no welcome) or a v1 device (no `protocol`
  param) degrades to v1 behaviour. Frames never change key names or the PNG
  format.


## Physical inputs (NFC, encoder, presence, lux)

The client reports local hardware inputs to the server over the protocol v2 `inputs`
capability. V1 servers keep the legacy `{"action": "next"|"pause"|"hold"}` behavior.

| Variable | Default | Purpose |
|---|---|---|
| `LEDIT_INPUTS` | `1` | Master switch for input reporting |
| `LEDIT_BTN_NEXT_PIN` / `LEDIT_BTN_PAUSE_PIN` | `0` (disabled) | GPIO buttons (BCM), legacy gestures still apply |
| `LEDIT_ENCODER_CLK_PIN` / `LEDIT_ENCODER_DT_PIN` / `LEDIT_ENCODER_SW_PIN` | `0` (disabled) | Rotary encoder rotation and push switch |
| `LEDIT_ENCODER_DEBOUNCE_MS` | `30` | Encoder debounce window |
| `LEDIT_NFC` | unset | Enable the NFC reader |
| `LEDIT_NFC_DEDUPE_MS` | `30000` | Suppress repeat reads of the same tag UID |
| `LEDIT_PRESENCE_PIN` | `0` (disabled) | PIR / mmWave presence input pin |
| `LEDIT_PRESENCE_KIND` | `pir` | `pir` or `mmwave` (selects the event source) |
| `LEDIT_LUX_INTERVAL_MS` | `30000` | Lux sampling interval |
| `LEDIT_LUX_CHANGE_THRESHOLD` | `25` | Minimum lux delta before reporting |

Reported events:

| Source | Event | Value |
|---|---|---|
| `button:next`, `button:pause` | `press` (also `hold` for legacy fallback) | — |
| `encoder` | `rotate` | `+1` / `-1` |
| `encoder` | `press` | — |
| `nfc` | `tap` | lowercase hex tag UID |
| `pir`, `mmwave` | `presence` | `present` / `absent` |
| `lux` | `lux` | lux (float) |

Map inputs to actions in **Admin → Input Bindings**. Examples:

- NFC tag → scene: `{"kind": "scene", "scene_id": 1}` with match `04a1b2c3`
- NFC tag → playlist: `{"kind": "playlist", "playlist_id": 2}` with match `04a1b2c3`
- presence → greeting: `{"kind": "greeting", "greeting_id": 3}` (respects quiet hours and cooldown)
- encoder rotate → previous: `{"kind": "feed", "verb": "previous"}`

With no matching binding, built-ins apply: button next → next, button pause → pause,
encoder rotate ±1 → next/previous, encoder press → brightness cycle (25/50/75/100).

### Hardware wiring

- **NFC (PN532-class)**: I2C or UART; `pip install "ledit[nfc]"` (nfcpy). UIDs are
  normalized to lowercase hex and deduplicated for `LEDIT_NFC_DEDUPE_MS`.
- **Rotary encoder**: CLK/DT/SW to free GPIOs (e.g. BCM 5/6/13) with pull-ups on
  CLK/DT; requires gpiod, same as the buttons.
- **Presence**: PIR or mmWave digital output to a GPIO pin; set `LEDIT_PRESENCE_KIND`
  to `mmwave` for mmWave modules (default `pir`).
- **Lux**: BH1750-class sensor on I2C 0x23; `pip install "ledit[sensors]"` (smbus2).

Missing pins or libraries log once and stay inert, and one broken source never
affects the others.

## OpenTelemetry

The device exports **traces, metrics, and logs** to an OTLP-compatible backend
(the same way the LEDit server does). Everything is off by default — if
`OTEL_EXPORTER_OTLP_ENDPOINT` is not set the client runs exactly as before,
with no telemetry overhead.

| Variable                       | Default          | Purpose                                        |
| ------------------------------ | ---------------- | ---------------------------------------------- |
| `OTEL_EXPORTER_OTLP_ENDPOINT`  | *(unset)*        | OTLP collector endpoint; unset disables telemetry |
| `OTEL_EXPORTER_OTLP_PROTOCOL`  | `grpc`           | `grpc` or `http/protobuf`                      |
| `OTEL_SERVICE_NAME`            | `ledit-device`   | Service name attached to exported telemetry   |
| `OTEL_RESOURCE_ATTRIBUTES`     | *(unset)*        | Extra resource attributes (e.g. `rack=42,zone=west`) |
| `OTEL_TRACES_SAMPLER`          | *(default)*      | `always_on`, `always_off`, `traceidratio`, `parentbased_*` |

Spans cover the WebSocket lifecycle (message received, image/text render,
connection errors) and metrics include `device.frames_rendered_total`,
`device.connection_errors_total`, and `device.reconnects_total`. Device logs
are forwarded to the OTLP backend with trace-context correlation.

Example with a local collector:

```bash
LEDIT_TOKEN=<token> OTEL_EXPORTER_OTLP_ENDPOINT=localhost:4317 ledit-device
```

## Getting the token

1. Open the LEDit admin UI → **Devices**.
2. Create a device (name + matrix size + refresh interval).
3. Copy the generated **token** (and full connection URL) from the table.

## Discovery and auto-provisioning

Unprovisioned devices can advertise themselves via mDNS and be enrolled from the server without manually copying a token.

- **Advertisement**: DNS-SD service `_ledit._tcp.local` with TXT records `id` (stable fingerprint), `model`, `version`, `proto`, `nonce`. The token is never advertised.
- **Fingerprint**: `fingerprint()` reads `/etc/machine-id` when available, otherwise a random ID persisted at `~/.config/ledit/device_id`. Stable across reboots.
- **Nonce**: `new_nonce()` generates a fresh value per boot and is included in the TXT records.
- **Optional dependency**: `zeroconf` is required only for discovery. Install with `pip install 'ledit[discovery]'`. If missing, advertising/provisioning is skipped with a warning and manual `LEDIT_TOKEN` mode is unaffected.
- **API**: `discovery.start_advertising()` / `discovery.stop_advertising()` and `discovery.provision(server_url, fingerprint, nonce, interval, timeout)` which polls `GET /api/device/provision?fingerprint=…&nonce=…`. While waiting it logs a status line about every 15 s instead of running silently.

**Enabling flow**:

1. Start the device without `LEDIT_TOKEN` (with the discovery extra installed). It begins advertising and logs the fingerprint, server URL and: `waiting for enrollment in Admin → Discovery (Ctrl-C to cancel)`.
2. In the server admin UI go to **Admin → Discovery** — the device appears as pending.
3. Enroll it. The server binds the fingerprint+nonce to a token.
4. The device polls `GET /api/device/provision` until the token is returned (once), persists it to `~/.config/ledit/device_token` (configurable via `LEDIT_CONFIG_DIR`; a legacy `~/.config/ledit/token` file is read as a fallback when `device_token` is absent), and then connects to `/ws/device/<token>`. Subsequent boots use the persisted token and `LEDIT_TOKEN` may be omitted. If enrollment does not happen within `LEDIT_PROVISION_TIMEOUT` / `--provision-timeout` seconds (default 300), the client logs an actionable timeout message and exits.

## Firmware OTA

`firmware.check_and_update(server_url, token, current_version, channel)` polls the server manifest, downloads the artifact, verifies `sha256`, and stages the update atomically.

- Polls `GET /api/device/firmware?version=<current>&channel=<channel>` (channel from `LEDIT_UPDATE_CHANNEL`).
- Downloads from the manifest `url` (or `/api/device/firmware/<version>/artifact`), verifies `sha256` (and `size` when provided).
- Stages to `~/.config/ledit/staging/` (or `LEDIT_STAGING_DIR`) as `firmware-<version>.bin` with an `activate` marker; the running process is never overwritten. A failed or interrupted update leaves the previous version bootable.
- Non-fatal on network/parse errors — logs a warning and returns.
- Polling interval is `LEDIT_UPDATE_INTERVAL` (default 3600 s); set `0` to disable.

## Inbound webhook signing

When a signing secret is configured in **Admin → Webhook settings**, inbound webhook requests must be signed. This is separate from LEDit's *outbound* webhooks (which sign the body only).

- Headers:
  - `X-LEDit-Timestamp: <unix seconds>`
  - `X-LEDit-Signature: sha256=<hex>` where hex is `HMAC-SHA256(secret, "<timestamp>.<raw-body>")` — the timestamp string, a literal `.`, and the raw request body.
- Verification: missing, stale (>300 s, configurable via `signing_window_seconds`), or mismatched signatures get a generic `401`.
- When no signing secret is set, the legacy `X-API-Key` / `?token=` auth is unchanged. If both a signing secret and an API key/token are configured, both are required.

## Run

Installed as a package, run the console script:

```bash
LEDIT_SERVER=ws://ledit.local:8080 LEDIT_TOKEN=<token> ledit-device
```

Or without installing (from the `device/` directory):

```bash
LEDIT_SERVER=ws://ledit.local:8080 LEDIT_TOKEN=<token> python3 -m ledit_device
```

The client reconnects automatically on network drops and logs a concise reconnect
status (and a clear message on 401/403 token rejection). Console log lines include
severity and component prefixes, e.g. `[12:34:56] INFO  [client] connected` or
`[12:34:56] WARN  [display] ...`. Startup logs redact the device token in the
WebSocket URL. If the server-rendered frame size differs from the configured matrix
size, the client logs a one-time warning naming both sizes and the `LEDIT_COLS` /
`LEDIT_ROWS` override to fix it.

### Test without hardware

```bash
LEDIT_SERVER=ws://localhost:8080 LEDIT_TOKEN=<token> \
  LEDIT_PREVIEW_DIR=/tmp/ledit_frames python3 -m ledit_device
```

This writes numbered frames `frame_000001.png`, … into `LEDIT_PREVIEW_DIR` and
always updates `latest.png` with the newest frame. Preview logging is throttled
(the first few frames, then periodic summaries) and numbered frame files are capped
at `LEDIT_PREVIEW_MAX_FRAMES` (default `500`; set `0` for unlimited). If
`LEDIT_PREVIEW_DIR` is unset and hardware bindings are unavailable, frames are
written to `/tmp/ledit_frames` with a warning that names that directory and
`LEDIT_PREVIEW_DIR`.

When neither `LEDIT_COLS` nor `LEDIT_ROWS` (and no `--cols`/`--rows`) is set,
preview output follows the received frame's native pixel size instead of squashing
it into the 64×64 default logical size — a 128×32 server device produces 128×32
`frame_*.png` / `latest.png` files. Client-rendered text frames use the 64×64
logical default until the first image frame arrives. Set `LEDIT_COLS`/`LEDIT_ROWS`
explicitly to force resizing to a fixed size.

### Fonts and Unicode fallback

Client-rendered text (priority messages, notifications) resolves fonts in this order:

1. `LEDIT_FONT_PATH` if set and loadable;
2. a bundled `ledit_device/fonts/PixelifySans.ttf` if present;
3. common system fonts (`DejaVuSans`, `LiberationSans`, `NotoSans`);
4. Pillow's bitmap fallback font, with safe transliteration of Unicode punctuation
   and accented Latin characters (em/en dashes become `-`, curly quotes become
   straight quotes, `…` becomes `...`, bullets become `-`, `é` becomes `e`, etc.)
   so minimal Pi images without system TTFs do not show tofu boxes.

## Package layout

```
  device/
    pyproject.toml          # package metadata + console script
    ledit_device/
      __init__.py           # version + public exports
      __main__.py           # entry point (python -m ledit_device)
      config.py             # env-var config + logging
      display.py            # MatrixDisplay / FileDisplay abstractions
      client.py             # WebSocket frame handling + text/image rendering
      discovery.py          # mDNS advertisement + provisioning poll
      display.py            # MatrixDisplay / FileDisplay + preview cap
      buttons.py / inputs.py / nfc.py / rotary.py / sensors.py
      firmware.py           # OTA polling/staging
      telemetry.py          # OpenTelemetry init/shutdown (traces, metrics, logs)
    tests/
      test_client.py        # unit tests (no hardware required)
      test_client_extended.py / test_pi_fixes.py  # rendering, reconnect, CLI, preview tests
      test_display.py / test_discovery.py / test_main.py / test_telemetry.py
```

## Running tests

The unit tests use a `FileDisplay` (writes PNGs to a temp dir), so they run
without a panel or the `rgbmatrix` bindings installed:

```bash
cd device
python3 -m pytest tests --ignore=tests/integration -q
```

Integration tests (which start an ephemeral LEDit server) are under
`tests/integration` and are run separately with `task test:integration`.
