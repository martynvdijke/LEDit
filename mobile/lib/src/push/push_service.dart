import 'dart:async';

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import '../api_client.dart';
import 'push_config.dart';

/// Secure-storage key for the user's notification choice.
///
/// `true` means notifications are on, `false` is an explicit opt-out (or a
/// denied permission prompt), and an absent key means the user has never
/// chosen, so signing in may enable notifications automatically.
const String pushEnabledKey = 'ledit.push_enabled';

/// The app's version, passed by the Flutter tool from pubspec.yaml.
const String _appVersion = String.fromEnvironment(
  'FLUTTER_BUILD_NAME',
  defaultValue: 'unknown',
);

/// Registered before `runApp`. It does nothing but log: a notification-payload
/// message is drawn by the system tray, and data messages are handled when the
/// app opens.
@pragma('vm:entry-point')
Future<void> firebaseMessagingBackgroundHandler(RemoteMessage message) async {
  debugPrint('Push message received in the background: ${message.messageId}');
}

/// Persistent store for the tri-state push choice; injectable for tests.
abstract class PushChoiceStore {
  Future<String?> read();
  Future<void> write(String value);
}

/// Default [PushChoiceStore] backed by secure storage.
class SecurePushChoiceStore implements PushChoiceStore {
  const SecurePushChoiceStore();

  static const _storage = FlutterSecureStorage();

  @override
  Future<String?> read() => _storage.read(key: pushEnabledKey);

  @override
  Future<void> write(String value) =>
      _storage.write(key: pushEnabledKey, value: value);
}

/// Outcome of the platform notification permission request.
enum PushPermission { granted, denied, notDetermined }

/// Firebase Cloud Messaging operations; injectable for tests.
abstract class PushGateway {
  bool get isInitialized;
  Future<bool> initialize(PushConfig config);
  Future<PushPermission> requestPermission();
  Future<String?> token();
  Future<void> deleteToken();
  Future<RemoteMessage?> initialMessage();
  Stream<RemoteMessage> get onMessage;
  Stream<RemoteMessage> get onMessageOpenedApp;
  Stream<String> get onTokenRefresh;
}

/// The real FCM gateway backed by Firebase.
class FirebasePushGateway implements PushGateway {
  const FirebasePushGateway();

  @override
  bool get isInitialized => Firebase.apps.isNotEmpty;

  @override
  Future<bool> initialize(PushConfig config) async {
    try {
      await Firebase.initializeApp(
        options: FirebaseOptions(
          apiKey: config.apiKey,
          appId: config.appId,
          messagingSenderId: config.messagingSenderId,
          projectId: config.projectId,
        ),
      );
      return true;
    } on FirebaseException catch (error) {
      // A second call while the first one still runs is harmless.
      if (error.code == 'duplicate-app') return true;
      debugPrint('Firebase could not start: ${error.message ?? error.code}');
      return false;
    } catch (error) {
      debugPrint('Firebase could not start: $error');
      return false;
    }
  }

  @override
  Future<PushPermission> requestPermission() async {
    final settings = await FirebaseMessaging.instance.requestPermission();
    return switch (settings.authorizationStatus) {
      AuthorizationStatus.authorized ||
      AuthorizationStatus.provisional => PushPermission.granted,
      AuthorizationStatus.denied ||
      AuthorizationStatus.deniedPermanently => PushPermission.denied,
      AuthorizationStatus.notDetermined => PushPermission.notDetermined,
    };
  }

  @override
  Future<String?> token() async {
    if (Firebase.apps.isEmpty) return null;
    try {
      // ignore: deprecated_member_use
      final token = await FirebaseMessaging.instance.getToken();
      final value = token?.trim() ?? '';
      return value.isEmpty ? null : value;
    } catch (error) {
      debugPrint('Push token could not be read: $error');
      return null;
    }
  }

  @override
  Future<void> deleteToken() async {
    if (Firebase.apps.isEmpty) return;
    try {
      // The backend registers FCM registration tokens, which the newer
      // FID-based API does not return.
      // ignore: deprecated_member_use
      await FirebaseMessaging.instance.deleteToken();
    } catch (error) {
      debugPrint('Push token could not be deleted: $error');
    }
  }

  @override
  Future<RemoteMessage?> initialMessage() async {
    if (Firebase.apps.isEmpty) return null;
    try {
      return await FirebaseMessaging.instance.getInitialMessage();
    } catch (error) {
      debugPrint('Launching notification could not be read: $error');
      return null;
    }
  }

  @override
  Stream<RemoteMessage> get onMessage => FirebaseMessaging.onMessage;

  @override
  Stream<RemoteMessage> get onMessageOpenedApp =>
      FirebaseMessaging.onMessageOpenedApp;

  @override
  Stream<String> get onTokenRefresh =>
      // ignore: deprecated_member_use
      FirebaseMessaging.instance.onTokenRefresh;
}

/// Starts Firebase Cloud Messaging from configuration fetched at runtime, so
/// no google-services.json is needed in the build.
///
/// The server exposes its Firebase client options at `/api/v1/push/config` once
/// the signed-in account is authenticated; the device token is then registered
/// through the same authenticated client.
class PushService {
  PushService(this._api, {PushChoiceStore? choiceStore, PushGateway? gateway})
    : _choices = choiceStore ?? const SecurePushChoiceStore(),
      _gateway = gateway ?? const FirebasePushGateway();

  final PushApi _api;
  final PushChoiceStore _choices;
  final PushGateway _gateway;

  final _foreground = StreamController<RemoteMessage>.broadcast();
  final _opened = StreamController<RemoteMessage>.broadcast();

  StreamSubscription<RemoteMessage>? _foregroundSub;
  StreamSubscription<RemoteMessage>? _openedSub;
  StreamSubscription<String>? _tokenRefreshSub;
  Future<bool>? _starting;
  Future<bool>? _ensuring;

  /// Messages that arrive while the app is in the foreground.
  Stream<RemoteMessage> get foregroundMessages => _foreground.stream;

  /// Messages whose notification was tapped while the app was running.
  Stream<RemoteMessage> get openedMessages => _opened.stream;

  String get platform => switch (defaultTargetPlatform) {
    TargetPlatform.android => 'android',
    TargetPlatform.iOS => 'ios',
    _ => defaultTargetPlatform.name.toLowerCase(),
  };

  /// A label the server can show in its device list.
  String get deviceName => switch (defaultTargetPlatform) {
    TargetPlatform.android => 'Android device',
    TargetPlatform.iOS => 'iPhone',
    _ => defaultTargetPlatform.name,
  };

  /// Reads `/push/config`; a missing or unreachable endpoint means push is not
  /// offered on this server, which is never an error the UI has to show.
  Future<PushConfig?> fetchConfig() async {
    try {
      return await _api.pushConfig();
    } catch (error) {
      debugPrint('Push configuration could not be read: $error');
      return null;
    }
  }

  /// Restores Firebase for a device that already chose notifications on, so a
  /// tap that launched the app and token rotation keep working after a
  /// restart. An explicit opt-out or an undecided choice returns false.
  Future<bool> prepare() async {
    final choice = await _readChoice();
    if (choice != true) return false;
    return _restore();
  }

  /// Runs once after sign-in. Respects the persisted choice:
  ///
  /// * `false` (explicit opt-out or denied permission) returns false without
  ///   prompting or registering;
  /// * `true` restores Firebase and registers the device;
  /// * `null` (never chosen) asks for permission and enables push.
  ///
  /// Concurrent calls share one run.
  Future<bool> ensureEnabled() {
    final pending = _ensuring;
    if (pending != null) return pending;
    late final Future<bool> future;
    future = _ensureEnabled().whenComplete(() {
      if (identical(_ensuring, future)) _ensuring = null;
    });
    _ensuring = future;
    return future;
  }

  Future<bool> _ensureEnabled() async {
    try {
      final choice = await _readChoice();
      if (choice == false) return false;
      if (choice == true) return await _restore();
      return await _enableAndPersist();
    } catch (error) {
      debugPrint('Push could not be enabled automatically: $error');
      return false;
    }
  }

  /// Turns notifications on: starts Firebase, asks for permission, registers
  /// this device's token and remembers the choice. Returns false when the
  /// server has no usable configuration or the token cannot be obtained. A
  /// denied permission is remembered as an explicit opt-out.
  Future<bool> enable() => _enableAndPersist();

  Future<bool> _enableAndPersist() async {
    final config = await fetchConfig();
    if (config == null || !config.usable) return false;
    if (!await _initialize(config)) return false;

    PushPermission permission;
    try {
      permission = await _gateway.requestPermission();
    } catch (error) {
      debugPrint('Notification permission could not be requested: $error');
      return false;
    }
    if (permission == PushPermission.denied) {
      await _writeEnabled(false);
      return false;
    }
    if (permission != PushPermission.granted) return false;

    _listen();
    final token = await _token();
    if (token == null) return false;
    if (!await _register(token)) return false;
    await _writeEnabled(true);
    return true;
  }

  Future<bool> _restore() async {
    if (!_gateway.isInitialized) {
      final config = await fetchConfig();
      if (config == null || !config.usable) return false;
      if (!await _initialize(config)) return false;
    }
    _listen();
    // The token outlives the app process, but the account may not: register
    // it again so the row belongs to the session that is now signed in.
    final token = await _token();
    if (token != null) unawaited(_register(token));
    return true;
  }

  /// Turns notifications off: removes the token from the server and from
  /// Firebase, then remembers the choice.
  Future<void> disable() async {
    await _unregister();
    await _writeEnabled(false);
  }

  /// Removes this device's token when signing out, without touching the
  /// stored choice: signing back in restores push if it was on, and stays
  /// quiet if the user had opted out.
  Future<void> unregisterForSignOut() => _unregister();

  Future<void> _unregister() async {
    final token = await _token();
    if (token != null) {
      try {
        await _api.unregisterDevice(token);
      } catch (error) {
        debugPrint('Push token could not be removed from the server: $error');
      }
    }
    await _tokenRefreshSub?.cancel();
    _tokenRefreshSub = null;
    if (_gateway.isInitialized) {
      try {
        await _gateway.deleteToken();
      } catch (error) {
        debugPrint('Push token could not be deleted: $error');
      }
    }
  }

  /// The stored choice, but only true while the server still offers push.
  /// A configuration the caller already fetched can be passed in.
  Future<bool> isEnabled({PushConfig? config}) async {
    if (await _readChoice() != true) return false;
    final resolved = config ?? await fetchConfig();
    return resolved?.usable ?? false;
  }

  /// The notification that launched the app, if it was opened from one.
  Future<RemoteMessage?> initialMessage() async {
    if (!_gateway.isInitialized) return null;
    try {
      return await _gateway.initialMessage();
    } catch (error) {
      debugPrint('Launching notification could not be read: $error');
      return null;
    }
  }

  void dispose() {
    _foregroundSub?.cancel();
    _openedSub?.cancel();
    _tokenRefreshSub?.cancel();
    _foreground.close();
    _opened.close();
  }

  Future<bool> _initialize(PushConfig config) {
    final pending = _starting;
    if (pending != null) return pending;
    final future = _start(config).then((started) {
      if (!started) _starting = null;
      return started;
    });
    _starting = future;
    return future;
  }

  Future<bool> _start(PushConfig config) async {
    try {
      return await _gateway.initialize(config);
    } catch (error) {
      debugPrint('Firebase could not start: $error');
      return false;
    }
  }

  void _listen() {
    _foregroundSub ??= _gateway.onMessage.listen(_foreground.add);
    _openedSub ??= _gateway.onMessageOpenedApp.listen(_opened.add);
    _tokenRefreshSub ??= _gateway.onTokenRefresh.listen(
      (token) => unawaited(_register(token)),
    );
  }

  Future<String?> _token() async {
    if (!_gateway.isInitialized) return null;
    try {
      final token = await _gateway.token();
      final value = token?.trim() ?? '';
      return value.isEmpty ? null : value;
    } catch (error) {
      debugPrint('Push token could not be read: $error');
      return null;
    }
  }

  Future<bool> _register(String token) async {
    try {
      await _api.registerDevice(
        token: token,
        platform: platform,
        deviceName: deviceName,
        appVersion: _appVersion,
      );
      return true;
    } on ApiException catch (error) {
      debugPrint('Push token could not be registered: ${error.message}');
      return false;
    } catch (error) {
      debugPrint('Push token could not be registered: $error');
      return false;
    }
  }

  /// The stored choice: null when never chosen, true when on, false when the
  /// user opted out or denied the permission prompt.
  Future<bool?> _readChoice() async {
    try {
      final value = await _choices.read();
      if (value == 'true') return true;
      if (value == 'false') return false;
      return null;
    } catch (error) {
      debugPrint('Notification setting could not be read: $error');
      return null;
    }
  }

  Future<void> _writeEnabled(bool value) async {
    try {
      await _choices.write(value ? 'true' : 'false');
    } catch (error) {
      debugPrint('Notification setting could not be saved: $error');
    }
  }
}
