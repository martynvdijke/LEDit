# Android UX Audit — LEDit 1.66.4 (41)

Date: 2026-12-28
Device: `ledit_dbg` emulator, Android API 36, 1080×2400 @ 420 dpi (411×914 dp), headless
Build: debug APK built from `main` at `0abe41a` (`flutter build apk --debug`, version `1.66.4+41`)
Server: local mock implementing the v1.66 pairing + REST/WebSocket API at `http://10.0.2.2:8099`
Screenshots: `docs/ux-audit/screenshots/android/` (46 PNGs, phone size 1080×2400)
App source: **not modified** in this phase.

## Validation

| Command (in `mobile/`) | Result |
|---|---|
| `flutter analyze` | **Exit 1** — 23 issues, all `info`; 0 errors, 0 warnings. 20× `deprecated_member_use` for `package:flutter/material.dart` (SDK 3.47 suggests `package:material_ui/material_ui.dart`), 1× `unnecessary_import` (`test/device_pairing_test.dart:3`), 2× `no_leading_underscores_for_local_identifiers` (`test/device_pairing_test.dart:242,265`). |
| `flutter test` | **Exit 0** — 118 tests, all passed (`00:10 +118: All tests passed!`). |
| `flutter build apk --debug` | Succeeded (36.9 s, JDK 17); installed and launched on the emulator. |

## What was walked and verified against the mock

All flows below were exercised on the running app; server state was checked after each mutation.

- Onboarding: server URL entry/normalisation, API-token error (`invalid API token`), pairing
  (`POST /auth/device/start` + poll → pending → deny → error; second start → approve → dashboard),
  API token sign-in, username/password sign-in (`POST /login` → `Set-Cookie`), session expiry (401 →
  onboarding with notice), sign-out, cold start with saved session.
- Dashboard: 5-device fleet with Online/Stale/Offline states, live WebSocket previews, search empty
  state, wall feed Pause/Resume/Next (verified feed state changed), pull-to-refresh error state,
  empty fleet state.
- Device detail: live preview, source pill, brightness preset 80 → 50 (`POST .../brightness`
  persisted), playlist picker → Morning Bright (`POST .../select` persisted), scene picker → Movie
  Night, playlist picker empty state, stale and offline device variants.
- Composer: empty validation, text + 5-minute TTL (`messages` recorded `text: "Dinner is ready!"`,
  `ttl: 300`), image attach via system photo picker (`POST /admin/datasources/images/new` and
  `POST /api/devices/1/select` logged), send snackbars.
- Settings: dark/light themes, account card, notifications on, notifications unavailable
  (`push.enabled=false`), delete-account dialog, sign-out dialog; font scale 1.0 and 1.3.

Not walked: real OIDC browser/Custom Tab round-trip (the mock reports `oidc_enabled: false`; the
browser sign-in button was left uncaptured). The mock's pairing/refresh behaviours are test doubles,
not the real server.

## Screenshots

| File | Screen / state |
|---|---|
| `01-onboarding-default.png` | Onboarding, dark, default server prefilled, OIDC selected |
| `02-onboarding-auth-choices.png` | Onboarding auth dropdown open (4 choices) |
| `03-onboarding-password-form.png` | Username & password form |
| `04-onboarding-session-cookie-form.png` | OIDC session cookie form |
| `05-onboarding-api-token-form.png` | API token form |
| `07-onboarding-auth-error.png` | API token rejected — inline error banner |
| `08-onboarding-pairing-pending.png` | Pairing started; card clipped at bottom of screen |
| `09-onboarding-pairing-card.png` | Same pairing card after scrolling; code, buttons, status |
| `10-onboarding-pairing-denied.png` | Pairing denied — error banner |
| `11-dashboard-top.png` | Dashboard top (dark): wall feed, search, Living Room/Kitchen cards |
| `12-dashboard-liveness-states.png` | Dashboard scrolled: Stale, Offline, Online cards |
| `13-dashboard-search-empty.png` | Dashboard search “zzz” — no-match state |
| `14-device-detail-living-room.png` | Device detail (dark, online): preview, brightness, content, wall transport |
| `15-device-brightness-50.png` | Brightness preset 50% selected and applied |
| `16-playlist-picker.png` | Activate playlist bottom sheet (selected + enabled playlists) |
| `17-device-playlist-selected.png` | Playlist activated — snackbar and updated “Shows:” |
| `18-scene-picker.png` | Activate scene bottom sheet |
| `19-device-scene-selected.png` | Scene activated — “Shows: scene” raw label visible |
| `20-composer-empty.png` | Priority message composer, empty |
| `21-composer-empty-validation.png` | Composer validation error after Send on empty field |
| `22-composer-filled.png` | Composer with text + 5m selected; stale validation banner still shown |
| `23-device-message-sent.png` | Message sent snackbar on device screen |
| `24-dashboard-keyboard-reopened-on-return.png` | Dashboard after returning from device: search still focused, keyboard open |
| `25-dashboard-feed-paused.png` | Wall feed paused (`Paused` badge, Resume button) |
| `26-settings-top.png` | Settings (dark): theme, account, notifications, legal |
| `27-settings-light-theme.png` | Settings after switching to Light |
| `28-settings-delete-account-dialog.png` | Delete account confirmation dialog + keyboard |
| `29-signout-dialog.png` | Sign out confirmation dialog |
| `30-dashboard-light-keyboard-reopened-on-return.png` | Light dashboard, keyboard opened again after Settings → back |
| `31-dashboard-error.png` | Dashboard unreachable-server error panel + duplicate snackbar |
| `32-dashboard-empty.png` | Dashboard empty fleet state (“No matrices yet”) |
| `33-device-detail-stale.png` | Device detail for stale 64×64 matrix (light) |
| `34-device-detail-offline.png` | Device detail for offline matrix (light) |
| `35-cold-start-splash.png` | Cold-start splash (brand mark on ink) |
| `36-settings-notifications-unavailable.png` | Settings with server push disabled |
| `37-dashboard-light-clean.png` | Dashboard light theme, clean top |
| `38-playlist-picker-empty.png` | Playlist picker empty state |
| `39-onboarding-session-expired.png` | 401 → onboarding with “session expired” banner + snackbar |
| `40-dashboard-after-token-login.png` | Dashboard after API-token sign-in |
| `41-dashboard-more-menu.png` | Dashboard overflow menu (Sign out) |
| `42-dashboard-after-password-login.png` | Dashboard after username/password sign-in |
| `43-image-picker.png` | System photo picker with privacy note |
| `44-composer-image-attached.png` | Composer with attached image chip |
| `45-device-image-sent.png` | Image sent snackbar; Content card not refreshed yet |
| `46-dashboard-font-scale-1.3.png` | Dashboard at 130% font scale (no overflow) |
| `47-settings-font-scale-1.3.png` | Settings at 130% font scale (no overflow) |

## Findings

Severity: **P0** blocker / unusable flow, **P1** high-impact usability or clarity, **P2** polish or
lower-frequency friction. No P0 issues were found: onboarding, pairing, token/password sign-in,
dashboard, device control, composer and settings all completed successfully.

### P1

1. **Pairing card opens below the fold and is clipped (`08` vs `09`).**
   After tapping *Sign in with code*, `_PairingCard` is appended to the bottom of the onboarding
   `ListView` (`mobile/lib/src/screens/onboarding_screen.dart:739-748`). On a 411×914 dp phone the
   card starts around y≈1660 dp: only the top/graphic, code, and two buttons show; *Cancel* and
   “Waiting for approval…” are hidden under the navigation bar until the user manually scrolls.
   The list does not auto-scroll, so the status is easy to miss.
2. **Search field regains focus and opens the keyboard on return (`24`, `30`).**
   After using Dashboard search, opening a device (or Settings) and pressing Back re-focuses the
   empty search field and pops the soft keyboard over half the dashboard. `_search` has no
   `FocusNode`, and `_DeviceCard.open()` / Settings navigation push a route without unfocusing
   (`mobile/lib/src/screens/dashboard_screen.dart:31, 140, 770-772`). Clearing the search with the
   inline *Clear search* button also leaves the field focused (`13`).
3. **Raw API grammar/enums leak into user-facing labels (`17`, `19`, `23`, `25`, `45`).**
   The preview source pill shows `playlist:Evening Warm` verbatim (`device_screen.dart:226-229`);
   after activating a scene the Content line reads **“Shows: scene”** instead of the scene name
   (`device_screen.dart:521-528`), and dashboard cards show `scene` / raw `content_mode`
   (`dashboard_screen.dart:885-896`). Choosing a primary feature (a scene) leaves an unfinished,
   technical label on screen. The same raw value is announced by TalkBack because it is the card’s
   semantic label.
4. **Composer validation banner is not cleared after the user fixes the input (`21` → `22`).**
   After Send on an empty composer shows “Enter a message or attach an image first.”, typing valid
   text (or picking an image) leaves the error banner displayed beneath the valid message.
   `_onTextChanged` only calls `setState`; `_error` is only reset in `_pickImage` and `_send`
   (`mobile/lib/src/widgets/composer_sheet.dart:76-78, 107-113`). This is a misleading error state.

### P2

5. **Paired and password sessions are labelled “OIDC session cookie” (`26`, `27`, `36`).**
   `_finishPairing` saves `AuthMode.oidcCookie` (`onboarding_screen.dart:348-353`) and password
   sign-in does the same (`onboarding_screen.dart:170-175`), so the Settings account card reads
   `10.0.2.2 · OIDC session cookie` even for *Sign in with code* and username/password. The account
   deletion copy also always mentions “Your OIDC link” (`28`).
6. **Image send leaves device Content stale (`45`).**
   `ComposerSheet._send` uploads and selects the image but only pops and shows a snackbar; the
   device screen never calls `refreshServerState` after the sheet closes (`composer_sheet.dart:137-144`,
   `device_screen.dart:198-208`). Screenshot `45` shows “Shows: Evening Warm” while the mock device
   was switched to `image`; a pull-to-refresh is required.
7. **Duplicate error messaging (`31`, `39`).**
   Dashboard refresh catches the error and shows a snackbar while the provider error panel already
   shows the same sentence (`dashboard_screen.dart:40-50, 168-178`). On 401 the onboarding warning
   banner and a leftover snackbar both say “Your session has expired. Please sign in again.”
8. **Notification availability is fetched once per session (`36`).**
   After disabling push on the server, reopening Settings still showed the old switch state; a
   cold app restart was required to see “This server has not configured push notifications.”
   `NotificationController` only calls `refresh()` from its one-time `build`
   (`notification_controller.dart:61-68`), and `SettingsScreen` does not trigger a re-check.
9. **Onboarding helper text points to the wrong place (`01`).**
   The Server URL helper says “Use the default instance **below**” (`onboarding_screen.dart:517-519`),
   but the default instance is the prefilled value above. (`mobile/README.md` still says there is
   no default.)
10. **Offline/stale devices look fully actionable, and “Wall transport” scope is ambiguous (`14`, `33`, `34`).**
    Brightness, Content and transport controls remain fully enabled with no note that changes wait
    for reconnection on stale/offline matrices. On the device screen the global feed controls are
    titled “Wall transport” (`device_screen.dart:454-457`), while the same controls on the dashboard
    are “Wall feed”; nothing on the device screen says they affect every matrix.
11. **Pixel-style numerals reduce legibility of percentages (`15`, `17`).**
    The brightness readout uses `PixelifySans` (`device_screen.dart:337-343`, `theme.dart:9, 216-233`);
    at this size “50%” in the header visually resembles “80%” (compare the selected 50% chip in `15`).
    Tabular body-font digits would be unambiguous for numeric status.

### Accessibility notes

- Good: device cards, liveness chips, matrix previews, picker rows and brightness presets carry
  semantic labels/selected/button flags (`dashboard_screen.dart:774-780`, `picker_sheet.dart:144-149`,
  `matrix_preview.dart:45-49`, `device_screen.dart:390-402`); touch targets are ≥44 dp; light and
  dark themes both maintain readable contrast, and 130% font scale did not overflow Dashboard or
  Settings (`46`, `47`).
- Affected by findings above: the clipped pairing card hides the only visible Cancel control from
  the initial viewport; raw `playlist:` / `scene` strings are read verbatim; the persistent
  composer error is announced after the state is valid.

## Recommendations (bounded, tied to files)

1. **Reveal the pairing card automatically.** In `mobile/lib/src/screens/onboarding_screen.dart`,
   add a `ScrollController` to the onboarding `ListView` and a `GlobalKey` on `_PairingCard`; after
   `setState(() => _pairing = session)` schedule
   `Scrollable.ensureVisible(cardKey.currentContext!, alignment: 0.05)` (or move the card above
   the sign-in buttons). Add a widget test at 411×914 dp asserting Cancel is on-screen after
   *Sign in with code*.
2. **Unfocus Dashboard search before navigating.** In `mobile/lib/src/screens/dashboard_screen.dart`,
   add a `FocusNode` for `_search`, call `unfocus()` before pushing `DeviceScreen` / `SettingsScreen`
   (and optionally on `_refresh`), dispose it, and clear focus when clearing the query. Test:
   focus search → open device → back → `tester.testTextInput.isVisible` is false.
3. **Humanise content/source labels in one helper.** Add `Device.displayBinding` and
   `formatPreviewSource(String)` in `mobile/lib/src/models.dart`; map `content_mode == 'scene'` to
   the active scene name (or “Scene”), `image` to “Image”, and strip `playlist:` / `scene:` /
   `source:image:` prefixes in the pill. Use it at `dashboard_screen.dart:885-896`,
   `device_screen.dart:226-229, 521-528`; cover with `models_test.dart`.
4. **Clear stale composer errors as soon as input becomes valid.** In
   `mobile/lib/src/widgets/composer_sheet.dart`, clear `_error` in `_onTextChanged` when
   `_text.text.trim().isNotEmpty`, and on image attach/remove. Extend the existing
   `ui_components_test.dart` composer test to type after an empty send and assert no error banner.
5. **Refresh device state after a composer send.** In `mobile/lib/src/screens/device_screen.dart`,
   `await showModalBottomSheet(...)` in `_openComposer` and then `await refreshServerState(ref)`
   when a message/image was sent so the Content card and preview reflect `image` / new source.
6. **Give pairing/password sessions their own auth label.** In `mobile/lib/src/api_client.dart`,
   add `AuthMode.devicePairing('Device pairing')` and either a password mode or rename
   `oidcCookie` to a neutral “Browser session”; set it in `onboarding_screen.dart:170-175, 348-353`
   and keep `AuthMode.fromName` backward-compatible (unknown → apiToken or session). Also make the
   delete-account bullet auth-agnostic (“Your single sign-on link…”) in `settings_screen.dart:406-411`.
7. **Stop duplicate error toasts.** In `dashboard_screen.dart:_refresh`, skip the snackbar when the
   error is already rendered by `devicesProvider` (or return early on `ApiException.isAuthFailure`),
   and avoid showing the refresh snackbar once `handleAuthFailure` has navigated to onboarding.
8. **Re-check notification availability when Settings opens/resumes.** In
   `mobile/lib/src/push/notification_controller.dart`, reuse `refresh()`; call it from
   `SettingsScreen.initState` (post-frame) and on `AppLifecycleState.resumed` via a
   `WidgetsBindingObserver`, preserving the existing “Checking with the server…” state.
9. **Fix onboarding helper copy.** Change the Server URL helper in `onboarding_screen.dart:517-519`
   to “Use the prefilled instance above, or enter another self-hosted LEDit server.” and align
   `mobile/README.md`.
10. **Make stale/offline state and transport scope explicit.** In
    `mobile/lib/src/screens/device_screen.dart`, show a one-line note under the liveness row when
    `liveness.state != online` (“Changes are saved and applied when this matrix reconnects.”) or
    disable mutation controls; rename the card at lines 454-457 to “Wall feed” with subtitle
    “Controls all matrices”. Additionally, drop the branded font override for the numeric
    brightness readout (lines 337-343) or use tabular figures so 5 and 8 cannot be confused.

## Environment / reproducibility notes

- Emulator booted headless: `emulator -avd ledit_dbg -no-window -no-audio -gpu swiftshader_indirect -no-snapshot -no-boot-anim -no-metrics`.
- Mock: `/tmp/opencode/mock-ledit.py` was extended for the audit with `/auth/device/start`,
  `/auth/device/poll` (with `/__admin/approve|deny|expire|empty|push|reject_auth` controls for
  deterministic states), `/login`, `/api/v1/me/export` and mutable device/feed/selection state,
  including a generated PNG WebSocket preview. It is outside the repo.
- No app source files were edited; `docs/ux-audit/` is untracked and nothing was committed.
