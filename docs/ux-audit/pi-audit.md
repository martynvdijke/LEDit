# LEDit Pi Device Client — UX / Visual Audit

- **Date:** 2026-12-28
- **Repo:** `/root/projects/LEDit` @ `v1.66.4` (`0abe41a`)
- **Scope:** Python device client (`device/ledit_device`) and what an installer sees on a Pi: CLI/startup/onboarding/error output and rendered frames at `64x64` and `128x32`.
- **Method:** Local LEDit binary on `:18082` with isolated DB (`/tmp/opencode/ledit-pi-db`), `LEDIT_AUTH_DISABLE=true`; no production/docker touched. Created devices through `/admin/devices/new`, seeded text slides, a countdown and a weather source, created a deterministic playlist, and ran `python3 -m ledit_device` with `LEDIT_PREVIEW_DIR`. Priority messages were sent through `POST /api/devices/:id/message`. Reconnect was exercised by stopping and restarting the local server. No application source files were modified in this phase.
- **Evidence root:** `docs/ux-audit/screenshots/pi/`

## Tests run

- `cd device && python3 -m pytest tests -q` → **152 passed, 1 skipped in 26.47s** (log: [`pytest_device_tests.log`](screenshots/pi/pytest_device_tests.log)). No code fixes applied.
- Integration tests were not run against the ephemeral harness; the local server on `:18082` was used for manual captures.

## Evidence list

### Rendered frames (PNGs; `*_6x.png` are nearest-neighbour enlargements for readability)

| Evidence | What it shows |
|---|---|
| [`64x64_default_clock.png`](screenshots/pi/64x64_default_clock.png) / [`64x64_default_animation_frame.png`](screenshots/pi/64x64_default_animation_frame.png) | Default global feed: clock and an animation frame render cleanly on 64×64. |
| [`64x64_textslide_small_12px.png`](screenshots/pi/64x64_textslide_small_12px.png) | 12 px text slide (`SMALL TEXT 12PX`, red on white): fits and is legible. |
| [`64x64_countdown.png`](screenshots/pi/64x64_countdown.png) | Countdown (`Release in` / `3d 11:59`): fits, high contrast, legible. |
| [`64x64_textslide_hello_clipped.png`](screenshots/pi/64x64_textslide_hello_clipped.png) | Default 32 px text slide `Hello from LEDit` on 64×64: only clipped fragments (`Hello` / `Fro`) visible. |
| [`64x64_textslide_long_clipped.png`](screenshots/pi/64x64_textslide_long_clipped.png) | Long text slide at 32 px on 64×64: only fragments (`the` / `blue`), most words invisible. |
| [`64x64_priority_message_clipped.png`](screenshots/pi/64x64_priority_message_clipped.png) | Priority message `Dinner is ready — come to the kitchen now` on 64×64: truncated to `Dinner is read`, single line at top-left. |
| [`128x32_textslide_hello_clipped.png`](screenshots/pi/128x32_textslide_hello_clipped.png) | 32 px text slide on 128×32: only `From` is visible. |
| [`128x32_textslide_long_clipped.png`](screenshots/pi/128x32_textslide_long_clipped.png) | Long text slide on 128×32: only `the` is visible. |
| [`128x32_textslide_small_12px.png`](screenshots/pi/128x32_textslide_small_12px.png) | 12 px text slide on 128×32: fits and is legible (two lines). |
| [`128x32_countdown.png`](screenshots/pi/128x32_countdown.png) | Countdown on 128×32: fits (`Release in` / `3d 11:51:33`), legible. |
| [`128x32_priority_message_clipped.png`](screenshots/pi/128x32_priority_message_clipped.png) | Priority message on 128×32: cut at right edge (`Dinner is ready` + box-like dash glyph + `come to th`). |
| [`128x32_device_squashed_into_64x64.png`](screenshots/pi/128x32_device_squashed_into_64x64.png), [`128x32_device_squashed_into_64x64_text.png`](screenshots/pi/128x32_device_squashed_into_64x64_text.png) | 128×32 device fed to client with default env (`LEDIT_COLS/ROWS` unset): startup says `matrix 64x64`, frames are squashed into 64×64 and text becomes unreadable. |
| [`client_render_text_64x64_clipped.png`](screenshots/pi/client_render_text_64x64_clipped.png), [`client_render_text_64x64_multiline_clipped.png`](screenshots/pi/client_render_text_64x64_multiline_clipped.png) | Direct `Client.render_text` output at 64×64: no wrapping/ellipsis; long line clips to `Dinner is read`, multi-line/Title overflows bottom. |
| [`client_render_text_128x32_clipped.png`](screenshots/pi/client_render_text_128x32_clipped.png), [`client_render_text_128x32_multiline_clipped.png`](screenshots/pi/client_render_text_128x32_multiline_clipped.png) | Direct `Client.render_text` output at 128×32: 8 px font, right-edge clipping, third line bottom-clipped. |

### Terminal logs / transcripts

| Evidence | What it shows |
|---|---|
| [`terminal_cli_smoke.txt`](screenshots/pi/terminal_cli_smoke.txt) | `--help` (module and `ledit-device` script) produces no output and hangs; missing-token startup likewise silent; invalid-token startup logs raw 401 handshake dump and keeps running. |
| [`terminal_help_hang.log`](screenshots/pi/terminal_help_hang.log) | 0-byte output from `timeout 6 python3 -m ledit_device --help` (hung until killed). |
| [`terminal_missing_token_hang.log`](screenshots/pi/terminal_missing_token_hang.log) | 0-byte output from missing-token run with clean `LEDIT_CONFIG_DIR` (entered 300 s provisioning poll silently). |
| [`terminal_invalid_token_401.log`](screenshots/pi/terminal_invalid_token_401.log) | Invalid token: `Handshake status 401 Unauthorized -+-+- {...} -+-+- b'{"error":"invalid token"}'`, no actionable guidance; process stayed alive. |
| [`terminal_reconnect_on_reconnect_error.log`](screenshots/pi/terminal_reconnect_on_reconnect_error.log) | Server stop + restart: frames resume, but every reconnect logs `Client.on_reconnect() takes 1 positional argument but 2 were given`. |
| [`terminal_startup_64x64_playlist.log`](screenshots/pi/terminal_startup_64x64_playlist.log) | Normal startup log with token visible in URL; one INFO line per saved frame. |
| [`terminal_startup_128x32_correct.log`](screenshots/pi/terminal_startup_128x32_correct.log) | Correctly configured 128×32 run (`LEDIT_COLS=128 LEDIT_ROWS=32`). |
| [`terminal_startup_128x32_default_env_mismatch.log`](screenshots/pi/terminal_startup_128x32_default_env_mismatch.log) | 128×32 device with default client env: log says `(matrix 64x64)` with no mismatch warning. |
| [`terminal_frame_flood_30s.log`](screenshots/pi/terminal_frame_flood_30s.log) | Animated source on global feed: **149 PNGs / 152 log lines in 30s** (~16 fps frames, one log line per frame). |

### What works well

- Contrast is generally strong: white-on-black, red-on-white and green/cyan-on-dark countdown all read clearly.
- Fitting content (12 px small slide, countdown) renders cleanly at both sizes.
- v2 protocol negotiation works (`capabilities=['brightness', 'hold', 'inputs', 'spectrum']`).
- Reconnect eventually recovers automatically and resumes frames.

## Pain points (ranked)

### P0 — Ship-blocking for the core display experience

1. **Priority messages / client text frames are clipped and unreadable.**
   `Client.render_text` (`device/ledit_device/client.py:144–163`) uses a fixed `size = max(8, min(width, height) // 8)`, draws raw lines at `x=2` with no word-wrap, no ellipsis, no marquee and no horizontal fit check. Device notifications use this text path (the notification broadcast sends title/message text). On 64×64, `Dinner is ready — come to the kitchen now` becomes `Dinner is read`; on 128×32 it becomes `Dinner is ready▯come to th` at 8 px and is cut at the right edge. Title + multi-line messages also overflow the bottom. Evidence: `64x64_priority_message_clipped.png`, `128x32_priority_message_clipped.png`, `client_render_text_*`.

2. **Text slides at the default 32 px size are cropped into fragments on standard panels.**
   Server-side `render/render.go::RenderText` (`131–176`) wraps with `wordWrap(text, face, width-40)` (leaving only 24 px on a 64-wide panel) and computes a single `startY` for the full multi-line block without clamping lines or auto-scaling font size. On 64×64, `Hello from LEDit` yields `Hello` / `Fro`; on 128×32 it yields only `From`. Long slides show only isolated words (`the`, `blue`). The Pi displays exactly what the server renders, so users see broken slides at the default form value `font_size=32`. Evidence: `64x64_textslide_hello_clipped.png`, `64x64_textslide_long_clipped.png`, `128x32_textslide_*_clipped.png`.

### P1 — Installer / onboarding and operational UX

3. **`--help` / `--version` are unsupported and hang.**
   `device/ledit_device/__main__.py::main()` never parses `sys.argv`. `python3 -m ledit_device --help` and the installed `ledit-device --help` ignore the flag, enter the connection/provisioning path, print nothing, and hang (killed by timeout). Evidence: `terminal_cli_smoke.txt`, `terminal_help_hang.log`.

4. **Missing token causes a silent 300-second provisioning wait.**
   With no `LEDIT_TOKEN` and no persisted file, `main()` enters `discovery.provision(..., timeout=300)` (`device/ledit_device/discovery.py:180`). Nothing is printed to tell the installer it is advertising/polling or that enrollment is expected in Admin → Discovery. In our clean-config run there was 0 bytes of output for the whole timeout window (zeroconf was installed). Evidence: `terminal_cli_smoke.txt`, `terminal_missing_token_hang.log`.

5. **Reconnect callback signature mismatch logs an error on every reconnect.**
   `Client.on_reconnect(self)` (`device/ledit_device/client.py:396`) is registered as `on_reconnect=client.on_reconnect` (`__main__.py:53`), but websocket-client passes the `ws` argument. Every reconnect logs `Client.on_reconnect() takes 1 positional argument but 2 were given`, and the reconnect counter/telemetry is not incremented. Reconnection still succeeds after the error. Evidence: `terminal_reconnect_on_reconnect_error.log`.

6. **Startup log prints the full device token and errors are raw protocol dumps.**
   `__main__.py:45` logs the full `ws://…/ws/device/<token>?protocol=2` URL, exposing the device secret in terminal output, journald, screenshots and bug reports. Invalid tokens produce `Handshake status 401 Unauthorized -+-+- {...headers...} -+-+- b'{"error":"invalid token"}'` (`terminal_invalid_token_401.log`) with no actionable instruction and no bounded retry/exit behavior.

7. **Server device size and Pi matrix size are configured in two places and mismatch is silent.**
   The server device was created as 128×32, while the client defaults are `LEDIT_COLS=64`, `LEDIT_ROWS=64`. The client logs `(matrix 64x64)` and `render_image` resizes the incoming 128×32 frame to 64×64 (`client.py:137–142`), squashing it (see `128x32_device_squashed_into_64x64*.png`). There is no warning that the frame size differs from the display size; `FileDisplay` preview also uses the env dimensions, not the received frame's resolution.

### P2 — Polish and preview workflow

8. **Preview mode floods logs and writes unbounded PNGs during animations.**
   `FileDisplay.show` (`display.py:120–124`) logs every frame at INFO and writes every frame to `frame_%06d.png`. Animated sources run at ~16–20 fps: 149 files / 152 log lines in 30s (`terminal_frame_flood_30s.log`, ~596 KB); an earlier 36s run produced 238 files. This makes preview runs noisy and can grow `/tmp` indefinitely. The no-hardware fallback also silently writes to `/tmp/ledit_frames` (`make_display`, `display.py:127–135`) with only a warning.

9. **Token persistence docs disagree with the code.**
   `device/README.md` says the token is persisted to `~/.config/ledit/token` (lines 63 and 208), but `device/ledit_device/config.py::_token_file` (line 60–61) uses `device_token`. An installer following the docs to pre-place a token will not be authenticated. README's test/layout details are also stale (`unittest discover` while the suite is pytest; package layout omits newer modules).

10. **Log lines have no severity or connection-state feedback.**
    All device logs use `[HH:MM:SS] message` with no level (`INFO`/`WARN`/`ERROR`) or component. During normal reconnect there is a 5–10s silent gap before the next frame, with no “reconnecting in Ns / attempt N” status. (Related to #5/#6; smaller polish item.)

## Bounded improvement recommendations

1. **Make `Client.render_text` fit content (P0, client).**
   In `device/ledit_device/client.py::Client.render_text`:
   - word-wrap each message line to `display.width - 4` px using `draw.textbbox`/`textlength`;
   - auto-shrink font from `min(h//4, 16)` down to 8 px until the block fits, and cap lines to available height;
   - add ellipsis for overflow, or a simple optional marquee for single-line notifications;
   - vertically center the block and add a small top/left margin instead of raw `y=2`, `x=2`;
   - unit-test expected wrap/ellipsis at 64×64 and 128×32 in `device/tests/test_client.py` / `test_client_extended.py`.

2. **Add a real CLI surface (P0/P1, installer).**
   In `device/ledit_device/__main__.py::main`, use `argparse` before doing any network/telemetry work:
   - `--help`, `--version` (prints `ledit_device.__version__`), `--check-config` (prints resolved server, masked token status, matrix size and exits);
   - optional overrides `--server`, `--token`, `--preview-dir`, `--cols`, `--rows` while keeping env vars as defaults. Ensure help exits with code 0 and never starts provisioning.

3. **Make provisioning observable and cancellable (P1, onboarding).**
   In `__main__.py` and `discovery.py::provision`:
   - print a clear startup line when no token is found: fingerprint, server URL, and “waiting for enrollment in Admin → Discovery (Ctrl-C to cancel)”;
   - emit a status line periodically (e.g. every 15s) or on each poll transition rather than complete silence;
   - support `LEDIT_PROVISION_TIMEOUT` / `--provision-timeout` (or default shorter) and finish with an actionable message when it expires.

4. **Fix reconnect handling and surface reconnect state (P1, client reliability).**
   - Change `device/ledit_device/client.py::Client.on_reconnect` to accept the extra argument (`def on_reconnect(self, *args)`), increment the reconnect counter, and log `reconnected` at info; add a unit test that calls it the way websocket-client does.
   - Add a lightweight “connection lost — retrying in 5s” log in `on_error`/`on_close` (deduplicated) so installers know the device is reconnecting rather than dead.

5. **Redact secrets and translate auth failures (P1, security + error UX).**
   - Add a helper in `client.py` or `__main__.py` that masks the token segment in the startup URL (e.g. `…/ws/device/<redacted>?protocol=2`).
   - In `Client.on_error`, detect 401/403 handshake responses and print one concise actionable message (e.g. “Device token rejected — create a new token in Admin → Devices, or enroll this device in Admin → Discovery”), keep raw headers at debug level only, and optionally stop/exit after a few consecutive auth failures instead of hanging.

6. **Warn or adapt on resolution mismatch (P1, preview/installer).**
   In `device/ledit_device/display.py::make_display` and `device/ledit_device/client.py::render_image`:
   - when a received PNG’s size differs from `(display.width, display.height)`, log a one-time warning naming both sizes and the `LEDIT_COLS`/`LEDIT_ROWS` fix;
   - for `FileDisplay` preview specifically, consider using the received frame’s native size (or preserving aspect ratio) when the user did not explicitly set `LEDIT_COLS`/`LEDIT_ROWS`, so previews are not silently squashed.

7. **Throttle preview output and bound disk usage (P2, preview workflow).**
   In `device/ledit_device/display.py::FileDisplay.show`:
   - log only the first few frames and then a periodic summary (e.g. every 5s or every N frames) instead of one line per frame;
   - optionally overwrite a `latest.png` and add `LEDIT_PREVIEW_MAX_FRAMES` (or retention) so long animation previews don’t fill `/tmp`;
   - when `make_display` falls back to `/tmp/ledit_frames`, make the warning explicitly say where frames are written and how to set `LEDIT_PREVIEW_DIR`.

8. **Align token file docs and code (P2, onboarding).**
   Update `device/README.md` to `~/.config/ledit/device_token`, or make `device/ledit_device/config.py::_token_file` accept both (`device_token` preferred; legacy `token` fallback) while updating the docs. Also refresh README’s test command (`pytest`) and package layout so installer instructions match the shipped package.

9. **Server-side companion: make `RenderText` fit small panels (P0 visual, not touched in this phase).**
   In `render/render.go::RenderText` / `wordWrap`:
   - use a small explicit margin instead of `width-40` (clamp for 64-wide panels);
   - scale font size down or cap line count so total height fits `height`;
   - center vertically within bounds and add tests for 64×64 and 128×32 default 32 px slides. This is outside `device/` and was intentionally not modified during this audit; until fixed, the Pi client cannot make server-rendered text slides readable.

## Artifacts

All frames, 6× enlargements, transcripts and pytest output are in [`docs/ux-audit/screenshots/pi/`](screenshots/pi/).
