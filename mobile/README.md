# LEDit Android remote

Flutter app (`xyz.vandijke.ledit`) that turns a phone into a remote for a
[self-hosted LEDit server](../README.md): live matrix preview, brightness,
playlist/scene switching, and priority text/image pushes.

## Features

- **Onboarding** — server URL prefilled with the hosted instance
  (`https://ledit.vandijke.xyz`, editable for self-hosted servers) plus
  browser-based OIDC sign-in: the app opens the server's login flow in the
  system browser / Android Custom Tab via `flutter_web_auth_2`, lets Authelia
  (or the configured provider) handle credentials and keep its SSO cookie, then
  exchanges the one-time `ledit://auth` callback code for the `session` value.
  API tokens (Admin → API tokens), username/password and a 6-character pairing
  code ("Sign in with code") remain available for servers without OIDC.
- **Branded icon** — the launcher/adaptive icon and splash screen use the PWA
  mark (`web/static/pwa/icon.svg`) and the ink/phosphor palette from
  `web/static/brand/brand.css`.
- **Dashboard** — every device with liveness, live preview thumbnail, wall-wide
  pause/resume/next.
- **Device screen** — full-resolution live preview, debounced (150ms)
  brightness slider, playlist and scene activation, priority message composer
  with duration picker and image attachment.

Live frames come from the server's `/ws/device/<id>/preview` WebSocket; control
uses the REST endpoints `GET /api/devices`, `GET /api/playlists`,
`GET /api/scenes`, `GET /api/images`, `POST /api/devices/:id/brightness`,
`POST /api/devices/:id/select` and `POST /api/devices/:id/message`.

## Development

```sh
flutter pub get
flutter analyze
flutter test
flutter run              # against a reachable LEDit server
flutter build apk --release
```

A release APK build needs JDK 17+ (the generated Gradle wrapper targets Java
17). Release APKs are signed with Flutter's debug keystore, so they install as
sideload builds; replace the signing config before distributing on a store.

## Accessibility and offline verification

Widget coverage lives in `test/offline_and_accessibility_test.dart`:

- Onboarding, dashboard, device and composer are pumped at 200% text scale
  (`TextScaler.linear(2.0)`) on a phone-size viewport and asserted free of
  layout overflow, with key actions still tappable and labels not clipped.
- `labeledTapTargetGuideline` and `androidTapTargetGuideline` pass on those
  four screens.
- Offline/stale device behaviour mirrors the server: brightness and
  playlist/scene selection are persisted/queued, stay enabled and show
  "saved, applies when it reconnects" feedback; priority messages are disabled
  when the server has no live feed (`device.live == false`, where the API would
  silently drop them) and queue for their TTL when a live feed exists; global
  wall feed controls remain available.
- `ledit://auth` callback parsing and mobile-code exchange failures are
  covered by `test/api_client_test.dart` and `test/widget_test.dart`.

Semantics assertions cover the reconnect note, saved/queued hints, disabled
composer explanation, wall feed status and live feed lines. TalkBack speech
output itself and a real Authelia/OIDC browser round-trip remain manual checks
outside the automated suite.
