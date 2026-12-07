# Android push notifications (FCM)

The Flutter app in `mobile/` can receive LEDit's existing alerts (a source
failing, a device going offline, and their recoveries) through Firebase Cloud
Messaging. This document is the operator guide: creating the Firebase project,
entering the values in the admin settings, turning push on in the app, and
testing delivery.

The app has **no `google-services.json`**. It fetches the Firebase client
configuration from the server at runtime (`GET /api/v1/push/config`) and calls
`Firebase.initializeApp` with it, so one APK works against any LEDit instance
and the repository holds no Firebase project data.

## 1. Create the Firebase project

1. Open the [Firebase console](https://console.firebase.google.com/) and create
   (or reuse) a project.
2. Add an **Android app** to it with the package name `xyz.vandijke.ledit` (the
   `applicationId` in `mobile/android/app/build.gradle.kts`). A mismatch makes
   FCM reject tokens with `INVALID_ARGUMENT`.
3. From **Project settings → General → Your apps**, copy these four values.
   They are public client identifiers, not secrets:

   | Firebase console | LEDit admin field |
   |---|---|
   | Project ID | Firebase project ID |
   | App ID (`1:…:android:…`) | Firebase app ID |
   | API key (`AIza…`) | Firebase API key |
   | Messaging sender ID | Messaging sender ID |

4. In **Project settings → Service accounts**, click *Generate new private
   key*. The downloaded JSON is the credential the server uses to send. From it
   take `client_email` and `private_key` (the whole `-----BEGIN PRIVATE
   KEY-----` block, newlines intact).

There is nothing to download into the repository and no Gradle plugin to add.

## 2. Configure the server

Sign in as an administrator and open **Settings → Alert settings**
(`/admin/settings/alerts`), section **Android push (Firebase Cloud
Messaging)**:

- Paste the four public values from step 3.
- Paste the service-account **client email** and **private key** from step 4.
  The private key is write-only: it is never rendered back, a blank field keeps
  the stored value, and the *Clear* checkbox removes it.
- Tick **Enable Android push alerts** and save.

The server stores these in the `alert_settings` row, next to the Gotify and
email settings, and adds a push sender to the same alert dispatch. Gotify, email
and push can be enabled at the same time; each failure is logged without
stopping the others.

Saving is validated: with push enabled all six fields are required and the
private key must parse as an RSA service-account key, so a broken credential is
caught before an alert needs it.

A token Firebase reports as gone (unregistered app, reinstall) is marked
disabled and stops receiving, instead of being retried forever.

## 3. Turn push on in the app

1. Install and sign in to the Android app.
2. Open **Settings → Notifications** and switch **Alert notifications** on.
3. Android 13 and newer asks for the notification permission at that moment.
4. The app registers its FCM token with the server and remembers the choice, so
   a restart reconnects and a rotated token is re-registered automatically.

While the app is open a message is shown in-app (Android does not draw a tray
notification for a foreground message); in the background the system tray shows
it. Tap-through opens the app.

The switch is hidden only when the server has no usable configuration; a
half-filled one is treated as absent, so the app never offers a toggle that
cannot work.

## 4. Endpoints the app calls

All three use the app's normal authenticated HTTP client (session cookie or API
bearer token, the same client as every other call):

```
GET    /api/v1/push/config    -> {"enabled": true, "android": true, "firebase": {...}}
POST   /api/v1/push/devices   {"token": "<fcm-token>", "platform": "android", "device_name": "...", "app_version": "..."}
DELETE /api/v1/push/devices   {"token": "<fcm-token>"}
```

Registration happens after sign-in and on every token refresh; unregistration
happens when the user switches notifications off. `GET /push/config` never
returns the service-account credentials.

## 5. Test delivery

1. Confirm the settings saved (the private key shows as configured).
2. Turn the app's switch on.
3. Force an alert: point a configured source at an unreachable address, or
   power off a device that is being watched.
4. The alert arrives within one poll interval (subject to the cooldown and
   failure threshold on the same settings page).

If nothing arrives:

- `push: list devices` / `fcm: returned 403` in the server log usually means the
  service account belongs to a different Firebase project than the four client
  values, or the private key was truncated when pasted.
- `fcm: returned 404` with `UNREGISTERED` means the app was reinstalled; turning
  the switch off and on registers the new token.
- A missing notification permission on Android 13+ shows nothing even though the
  token registered; check the app's system settings.

## 6. Related code

| Path | Purpose |
|---|---|
| `mobile/lib/src/push/push_service.dart` | Runtime Firebase init, permission, token, register/unregister, background handler |
| `mobile/lib/src/push/push_config.dart` | `GET /api/v1/push/config` model |
| `mobile/lib/src/push/notification_controller.dart` | Settings switch state |
| `handlers/fcm.go` | FCM HTTP v1 sender (OAuth2 from the service account) |
| `handlers/push.go` | Alert sender, device endpoints, config endpoint |
| `ent/schema/alertsettings.go`, `ent/schema/pushdevice.go` | Storage |
