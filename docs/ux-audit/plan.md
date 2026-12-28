# LEDit UI/UX Full-Sweep Improvement Plan

Date: 2026-12-28 · Baseline: v1.66.4 (0abe41a)

## Evidence collected first

- **Web**: 110 desktop screenshots (1440×900, full page) and mobile screenshots (390×844) in `docs/ux-audit/screenshots/web/`, covering public pages, every admin section, all 36 datasource forms and key create/edit forms. Automated overflow/JS/accessibility scans in `docs/ux-audit/web-issues.json`; findings in `docs/ux-audit/web-audit.md`.
- **Android**: screenshots in `docs/ux-audit/screenshots/android/`, findings in `docs/ux-audit/android-audit.md`.
- **Raspberry Pi client**: rendered frames/terminal captures in `docs/ux-audit/screenshots/pi/`, findings in `docs/ux-audit/pi-audit.md`.

## Improvement plan

### Web server UI

| Priority | Issue | Fix | Status |
|---|---|---|---|
| P0 | `/admin/effects/new` & edit crash (`r.map is not a function`) because descriptor JSON is emitted as a quoted string | Emit `template.JS` from `effectEditorData()`, add Go regression test + Playwright check | Done (fix-1) |
| P1 | MQTT/Telegram pages overflow horizontally (scrollWidth 2069/2216 at 1440) from raw inline children inside flex `.alert` | Wrap alert bodies in a single `<span>`; harden `.alert` with wrapping, `min-width: 0`, code word-breaking | Done (fix-1) |
| P1 | Catalog hint alerts overflow narrow phones due long code strings | Wrap in `<span>` + alert CSS word-break | Done (fix-1) |
| P1 | Pixel-art import modal `min-width: 380px` overflows 360–390px phones; palette inputs unnamed | Responsive width cap and `aria-label`s | Done (fix-1) |
| P1 | Unlabeled device form controls (`content_mode`, `playlist_id`, `candidate-picker`, `brightness_override`, sensor config, etc.) | Associate labels/`aria-label`s without layout changes | Done (fix-1) |
| P2 | Dynamic row inputs in playlist/scene/event-rule/pixel-art editors lack unique accessible names | Add unique `aria-label`s/label associations to generated row controls and add Playwright label regression coverage | Done (fix-2) |
| P2 | Sparse datasource forms lack helper copy | Follow-up candidate, not required for this bounded pass | Backlog |

### Android app

| Priority | Issue | Fix | Status |
|---|---|---|---|
| P1 | Pairing card appended below the fold; Cancel and “Waiting for approval” clipped | Auto-scroll the `_PairingCard` into view with a `ScrollController`/`GlobalKey`; fix helper copy “below” → “prefilled above” | Done (fix-android) |
| P1 | Dashboard search keeps focus across navigation and reopens the keyboard on return | Add a `FocusNode` for `_search`; unfocus before opening device/settings and on clear; dispose it | Done (fix-android) |
| P1 | Raw API labels leak (`playlist:Evening Warm`, “Shows: scene”, raw `content_mode`) | Add `formatPreviewSource`/`formatDeviceBinding` helpers for friendly “Playlist · …”, “Scene · …” labels; use in dashboard and device screen | Done (fix-android) |
| P1 | Composer validation banner stays visible after input becomes valid | Clear `_error` on text change and image remove; widget test for stale-error clearing | Done (fix-android) |
| P2 | Device Content section stays stale after sending a message/image | Await composer sheet and refresh server state when a send occurred | Done (fix-android) |
| P2 | Pixelify numerals make brightness percentages ambiguous (50% vs 80%) | Render the brightness readout in body font with tabular figures, keeping colour/weight | Done (fix-android) |
| P2 | “Wall transport” scope unclear; offline/stale devices look fully actionable | Rename to “Wall feed — Controls all matrices”; add compact reconnect note on stale/offline device screens | Done (fix-android) |
| P2 | Duplicate error snackbar alongside dashboard error panel / session-expired notice | Suppress snackbar for list errors already in the panel and for auth failures that redirect to onboarding | Done (fix-android) |
| P2 | Notification availability cached for the whole process | Re-check on Settings open and app resume; dedupe in-flight refresh; config-change test | Done (fix-android) |
| P2 | Pairing and password sessions labelled “OIDC session cookie”; OIDC-specific delete copy | Add `AuthMode.sessionLabel` (“Pairing”, “Password”, “Browser session”), preserve `fromName`/serialized names, neutral delete copy | Done (fix-android) |
| P2 | `mobile/README.md` says onboarding has no default server URL | Align README with prefilled editable hosted URL and token/password/pairing options | Done (fix-android) |
| P2 | Auth dropdown overflows at phone width under test/large fonts (found by new pairing scroll test) | `isExpanded: true` + flexible ellipsizing item label | Done (fix-android) |
| P2 | Real OIDC browser round-trip not recaptured (mock `oidc_enabled=false`) | Requires real Authelia/OIDC server; keep as manual follow-up | Backlog |

### Raspberry Pi client / display output

| Priority | Issue | Fix | Status |
|---|---|---|---|
| P0 | `Client.render_text` clips/truncates notification text at 64×64 and 128×32 | Word-wrap to display width minus margin, auto-shrink font 16→8 px, vertically center, split long words, ellipsis/clamp overflow; regression tests for both sizes | Done (fix-pi) |
| P0 | `render.RenderText` / `wordWrap` crops default 32 px text slides to fragments on small panels | Small clamped margin instead of `width-40`, wrap to width minus margin, auto-shrink font to fit height, ellipsis/clamp overflow, vertical centering; Go tests for 64×64 and 128×32 | Done (fix-pi) |
| P1 | `--help` / `--version` unsupported and hang; no config inspection or CLI overrides | argparse surface with immediate `--help`/`--version`, `--check-config` (masked token, matrix, preview dir/mode) and `--server`/`--token`/`--preview-dir`/`--cols`/`--rows`/`--provision-timeout` overrides | Done (fix-pi) |
| P1 | Missing token causes a silent 300 s provisioning wait | Log fingerprint/server start line with “waiting for enrollment in Admin → Discovery (Ctrl-C to cancel)”, periodic ~15 s status line, `LEDIT_PROVISION_TIMEOUT`/`--provision-timeout`, actionable timeout message | Done (fix-pi) |
| P1 | `on_reconnect` signature mismatch logs an error every reconnect | Accept `*args`/ws, increment reconnect counter/telemetry, log concise deduplicated reconnecting state and success | Done (fix-pi) |
| P1 | Startup log exposes raw device token; 401/403 errors dump raw handshake headers | Redact token in URLs/log output; one clear actionable 401/403 message naming Admin → Devices / Admin → Discovery, raw detail at debug only | Done (fix-pi) |
| P1 | Silent resolution mismatch between server frame and client matrix | One-time warning naming received and display sizes plus `LEDIT_COLS`/`LEDIT_ROWS` fix; fallback preview warning names `/tmp/ledit_frames` and `LEDIT_PREVIEW_DIR` | Done (fix-pi) |
| P2 | Preview logs one line per frame and writes unbounded PNGs | Throttle logs (first few frames then periodic/count summary), `LEDIT_PREVIEW_MAX_FRAMES` cap (default 500, 0 unlimited), always-updated `latest.png` | Done (fix-pi) |
| P2 | README token path/test command stale vs code | Document `~/.config/ledit/device_token` (+ legacy `token` fallback), CLI flags/env vars, preview cap/latest behavior, pytest command and package layout | Done (fix-pi) |

## Verification

- Web (done): `task build`; `go test ./... -count=1`; focused `tests/ui-ux-regressions.spec.ts` 15/15; full serial Chromium suite `--workers=1` 219/220 (the one failure, `tests/screensaver.spec.ts` frame-timing check, passes standalone and is unrelated). After-fix screenshots for 12 fixed routes are in `docs/ux-audit/screenshots/web/after/`.
- Android: `flutter analyze` — exit 1 with 23 pre-existing info-level lints (0 errors/warnings); `flutter test` — 130 passed; `flutter build apk --debug` — succeeded; headless AVD smoke-run passed and 9 AFTER screenshots saved under `docs/ux-audit/screenshots/android/after/` (pairing auto-scroll, dashboard return without keyboard, humanized labels, composer error cleared, brightness readout, stale-device note, notification unavailable on reopen, pairing label).
- Pi: `cd device && python3 -m pytest tests --ignore=tests/integration -q` — 157 passed, 1 skipped; `go test ./render/... ./... -count=1` — passed; CLI smoke `--help`/`--version`/`--check-config` — passed with token redacted. Automated 64×64/128×32 text-fit and render tests added; AFTER frames and terminal captures are in `docs/ux-audit/screenshots/pi/after/` (all text within panel bounds, long messages wrap/ellipsize).
- Before/after screenshots for every fixed visual defect saved under `docs/ux-audit/screenshots/`.
