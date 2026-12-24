import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:web_socket_channel/io.dart';

import 'api_client.dart';
import 'models.dart';
import 'preview_frame.dart';
import 'push/push_service.dart';

/// Hosted LEDit instance offered when the user has not chosen a server yet.
///
/// Defined once here so onboarding and any future defaults stay in sync.
const defaultServerUrl = 'https://ledit.vandijke.xyz';

/// Secure persistence for the connection settings.
class SessionStore {
  SessionStore(this._storage);

  static const _kServerUrl = 'ledit.server_url';
  static const _kMode = 'ledit.auth_mode';
  static const _kToken = 'ledit.api_token';
  static const _kCookie = 'ledit.session_cookie';
  static const _kUsername = 'ledit.username';

  final FlutterSecureStorage _storage;

  /// The last server URL the user connected to, or null on first run.
  Future<String?> loadServerUrl() => _storage.read(key: _kServerUrl);

  Future<SessionConfig?> load() async {
    final url = await loadServerUrl();
    if (url == null || url.isEmpty) return null;
    final mode = AuthMode.fromName(await _storage.read(key: _kMode));
    return SessionConfig(
      serverUrl: url,
      mode: mode,
      apiToken: await _storage.read(key: _kToken),
      sessionCookie: await _storage.read(key: _kCookie),
      username: await _storage.read(key: _kUsername),
    );
  }

  Future<void> save(SessionConfig config) async {
    await _storage.write(key: _kServerUrl, value: config.serverUrl);
    await _storage.write(key: _kMode, value: config.mode.name);
    await _storage.write(key: _kToken, value: config.apiToken ?? '');
    await _storage.write(key: _kCookie, value: config.sessionCookie ?? '');
    await _storage.write(key: _kUsername, value: config.username ?? '');
  }

  Future<void> clear() async {
    for (final key in [_kServerUrl, _kMode, _kToken, _kCookie, _kUsername]) {
      await _storage.delete(key: key);
    }
  }
}

final sessionStoreProvider = Provider<SessionStore>(
  (ref) => SessionStore(const FlutterSecureStorage()),
);

/// The last server URL the user connected to, if any.
///
/// Onboarding uses this to honour a saved address instead of the default
/// instance; the store itself is still the single source of truth.
final savedServerUrlProvider = FutureProvider<String?>(
  (ref) => ref.watch(sessionStoreProvider).loadServerUrl(),
);

/// One-shot message shown on the onboarding screen, e.g. after the stored
/// credential expired. In-memory only: it never survives a restart.
class SessionNotice extends Notifier<String?> {
  @override
  String? build() => null;

  void show(String message) => state = message;

  void clear() => state = null;
}

final sessionNoticeProvider =
    NotifierProvider<SessionNotice, String?>(SessionNotice.new);

/// Holds the active server + credential pair, or null when onboarding is due.
class SessionController extends AsyncNotifier<SessionConfig?> {
  bool _handlingAuthFailure = false;

  @override
  Future<SessionConfig?> build() async {
    final config = await ref.read(sessionStoreProvider).load();
    if (config != null) {
      // Validate once at startup, but never block the first frame on it: an
      // offline launch stays on the dashboard, a rejected credential drops to
      // onboarding as soon as the server answers.
      unawaited(_probe(config));
    }
    return config;
  }

  /// Confirms the stored credential still works against the cheapest endpoint.
  ///
  /// A 401/403 is routed through [handleAuthFailure] (also via the client's
  /// callback). Anything else — timeout, DNS, server down — leaves the session
  /// intact so the app remains usable offline.
  Future<void> _probe(SessionConfig config) async {
    try {
      // Wait for `build` to publish the dashboard before the probe can change
      // it; if that build failed there is nothing to validate.
      await future;
    } catch (_) {
      return;
    }
    if (state.value == null) return;
    final api = LeditApi(
      baseUrl: config.baseUrl,
      headers: config.authHeaders,
      onAuthFailure: handleAuthFailure,
    );
    try {
      await api.devices();
    } catch (_) {
      // Offline or transient: stay signed in.
    }
  }

  Future<void> save(SessionConfig config) async {
    await ref.read(sessionStoreProvider).save(config);
    ref.read(sessionNoticeProvider.notifier).clear();
    state = AsyncData(config);
  }

  /// Central handler for a 401/403 from any request: sign out once and leave a
  /// notice for the onboarding screen.
  void handleAuthFailure(int statusCode) {
    if (_handlingAuthFailure) return;
    _handlingAuthFailure = true;
    ref
        .read(sessionNoticeProvider.notifier)
        .show('Your session has expired. Please sign in again.');
    unawaited(_signOutAfterAuthFailure());
  }

  Future<void> _signOutAfterAuthFailure() async {
    try {
      await signOut();
    } finally {
      _handlingAuthFailure = false;
    }
  }

  Future<void> signOut() async {
    try {
      await ref.read(pushServiceProvider)?.unregisterForSignOut();
    } catch (error) {
      debugPrint('Push token could not be removed on sign-out: $error');
    }
    await ref.read(sessionStoreProvider).clear();
    state = const AsyncData(null);
  }
}

final sessionControllerProvider =
    AsyncNotifierProvider<SessionController, SessionConfig?>(SessionController.new);

/// REST client for the active session; null before onboarding completes.
///
/// Every rejected credential (401/403) is reported to [SessionController], so a
/// token that expires mid-session signs the app out once instead of surfacing
/// per-screen errors.
final apiProvider = Provider<LeditApi?>((ref) {
  final session = ref.watch(sessionControllerProvider).value;
  if (session == null || session.baseUrl.isEmpty) return null;
  return LeditApi(
    baseUrl: session.baseUrl,
    headers: session.authHeaders,
    onAuthFailure: (statusCode) =>
        ref.read(sessionControllerProvider.notifier).handleAuthFailure(statusCode),
  );
});

/// Push (FCM) service for the active session; null before onboarding.
///
/// Rebuilt whenever the server or credentials change, which is what makes
/// login start Firebase and sign-out drop it.
final pushServiceProvider = Provider<PushService?>((ref) {
  final api = ref.watch(apiProvider);
  if (api == null) return null;
  final service = PushService(api);
  ref.onDispose(service.dispose);
  return service;
});

/// Turns off Riverpod 3's silent automatic retries for the list providers.
///
/// Screens show the failure and an explicit Retry button instead: a background
/// retry loop would hide the error behind a spinner and keep hammering an
/// offline server.
Duration? noAutoRetry(int retryCount, Object error) => null;

final devicesProvider = FutureProvider<List<Device>>(
  (ref) async {
    final api = ref.watch(apiProvider);
    if (api == null) return const [];
    return api.devices();
  },
  retry: noAutoRetry,
);

final playlistsProvider = FutureProvider<List<PlaylistInfo>>(
  (ref) async {
    final api = ref.watch(apiProvider);
    if (api == null) return const [];
    return api.playlists();
  },
  retry: noAutoRetry,
);

final scenesProvider = FutureProvider<List<SceneInfo>>(
  (ref) async {
    final api = ref.watch(apiProvider);
    if (api == null) return const [];
    return api.scenes();
  },
  retry: noAutoRetry,
);

final imagesProvider = FutureProvider<List<ImageInfo>>(
  (ref) async {
    final api = ref.watch(apiProvider);
    if (api == null) return const [];
    return api.images();
  },
  retry: noAutoRetry,
);

final feedStatusProvider = FutureProvider<FeedStatus>(
  (ref) async {
    final api = ref.watch(apiProvider);
    if (api == null) return const FeedStatus(paused: false);
    return api.feedStatus();
  },
  retry: noAutoRetry,
);

/// Live frame stream for one device, straight from the server's preview feed.
///
/// The server owns cadence (one frame per refresh interval) and never writes
/// device liveness for preview connections, so this is safe to leave open.
final devicePreviewProvider =
    StreamProvider.autoDispose.family<PreviewFrame, int>((ref, deviceId) {
  final session = ref.watch(sessionControllerProvider).value;
  final api = ref.watch(apiProvider);
  if (session == null || api == null) {
    return const Stream<PreviewFrame>.empty();
  }
  final channel = IOWebSocketChannel.connect(
    api.previewUri(deviceId),
    headers: session.authHeaders,
    pingInterval: const Duration(seconds: 30),
  );
  ref.onDispose(() => channel.sink.close());
  return channel.stream
      .map(decodePreviewFrame)
      .where((frame) => frame != null)
      .cast<PreviewFrame>();
});

/// Refreshes every server-side list after a mutation.
Future<void> refreshServerState(WidgetRef ref) async {
  ref.invalidate(devicesProvider);
  ref.invalidate(playlistsProvider);
  ref.invalidate(scenesProvider);
  ref.invalidate(feedStatusProvider);
  await ref.read(devicesProvider.future);
}
