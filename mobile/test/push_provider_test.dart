import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/api_client.dart';
import 'package:ledit/src/push/notification_controller.dart';
import 'package:ledit/src/push/push_config.dart';
import 'package:ledit/src/push/push_service.dart';
import 'package:ledit/src/state.dart';

const _usableConfig = PushConfig(
  enabled: true,
  android: true,
  apiKey: 'AIza-test',
  appId: '1:1:android:test',
  messagingSenderId: '123456789012',
  projectId: 'ledit-test',
);

const _session = SessionConfig(
  serverUrl: 'http://127.0.0.1:1',
  mode: AuthMode.apiToken,
  apiToken: 'tok',
);

class _MemorySessionStore implements SessionStore {
  SessionConfig? saved;

  @override
  Future<String?> loadServerUrl() async => saved?.serverUrl;

  @override
  Future<SessionConfig?> load() async => saved;

  @override
  Future<void> save(SessionConfig config) async {
    saved = config;
  }

  @override
  Future<void> clear() async {
    saved = null;
  }
}

class _MemoryChoiceStore implements PushChoiceStore {
  _MemoryChoiceStore([this.value]);

  String? value;
  int writes = 0;

  @override
  Future<String?> read() async => value;

  @override
  Future<void> write(String value) async {
    this.value = value;
    writes++;
  }
}

class _FakePushApi implements PushApi {
  final List<String> registered = [];
  final List<String> unregistered = [];
  PushConfig config = _usableConfig;

  @override
  Future<PushConfig> pushConfig() async => config;

  @override
  Future<void> registerDevice({
    required String token,
    required String platform,
    required String deviceName,
    required String appVersion,
  }) async {
    registered.add(token);
  }

  @override
  Future<void> unregisterDevice(String token) async {
    unregistered.add(token);
  }
}

class _FakeGateway implements PushGateway {
  bool initialized = false;
  int permissionRequests = 0;
  String? tokenValue = 'token-1';

  final _messages = StreamController<RemoteMessage>.broadcast();
  final _opened = StreamController<RemoteMessage>.broadcast();
  final _refreshes = StreamController<String>.broadcast();

  @override
  bool get isInitialized => initialized;

  @override
  Future<bool> initialize(PushConfig config) async {
    initialized = true;
    return true;
  }

  @override
  Future<PushPermission> requestPermission() async {
    permissionRequests++;
    return PushPermission.granted;
  }

  @override
  Future<String?> token() async => initialized ? tokenValue : null;

  @override
  Future<void> deleteToken() async {}

  @override
  Future<RemoteMessage?> initialMessage() async => null;

  @override
  Stream<RemoteMessage> get onMessage => _messages.stream;

  @override
  Stream<RemoteMessage> get onMessageOpenedApp => _opened.stream;

  @override
  Stream<String> get onTokenRefresh => _refreshes.stream;

  Future<void> close() async {
    await _messages.close();
    await _opened.close();
    await _refreshes.close();
  }
}

void main() {
  test('signOut unregisters the device without writing an opt-out', () async {
    final sessionStore = _MemorySessionStore()..saved = _session;
    final choiceStore = _MemoryChoiceStore('true');
    final api = _FakePushApi();
    final gateway = _FakeGateway()..initialized = true;
    final push = PushService(api, choiceStore: choiceStore, gateway: gateway);
    final container = ProviderContainer(
      overrides: [
        sessionStoreProvider.overrideWithValue(sessionStore),
        pushServiceProvider.overrideWithValue(push),
      ],
    );
    addTearDown(() async {
      container.dispose();
      push.dispose();
      await gateway.close();
    });

    final session = await container.read(sessionControllerProvider.future);
    expect(session, isNotNull);

    await container.read(sessionControllerProvider.notifier).signOut();

    expect(api.unregistered, ['token-1']);
    expect(choiceStore.value, 'true');
    expect(choiceStore.writes, 0);
    expect(sessionStore.saved, isNull);
    expect(container.read(sessionControllerProvider).value, isNull);
  });

  test(
    'settings controller keeps an unset choice off until toggled on',
    () async {
      final sessionStore = _MemorySessionStore()..saved = _session;
      final choiceStore = _MemoryChoiceStore();
      final api = _FakePushApi();
      final gateway = _FakeGateway();
      final push = PushService(api, choiceStore: choiceStore, gateway: gateway);
      final container = ProviderContainer(
        overrides: [
          sessionStoreProvider.overrideWithValue(sessionStore),
          pushServiceProvider.overrideWithValue(push),
        ],
      );
      final subscription = container.listen(
        notificationControllerProvider,
        (_, _) {},
      );
      addTearDown(() async {
        subscription.close();
        container.dispose();
        push.dispose();
        await gateway.close();
      });

      await container.read(sessionControllerProvider.future);
      for (var i = 0; i < 50; i++) {
        if (container.read(notificationControllerProvider).available) break;
        await Future<void>.delayed(Duration.zero);
      }

      var state = container.read(notificationControllerProvider);
      expect(state.available, isTrue);
      expect(state.enabled, isFalse);
      expect(gateway.permissionRequests, 0);
      expect(api.registered, isEmpty);
      expect(choiceStore.value, isNull);

      await container
          .read(notificationControllerProvider.notifier)
          .setEnabled(true);

      state = container.read(notificationControllerProvider);
      expect(state.available, isTrue);
      expect(state.enabled, isTrue);
      expect(gateway.permissionRequests, 1);
      expect(api.registered, ['token-1']);
      expect(choiceStore.value, 'true');
    },
  );

  test('notification availability refreshes when server config changes', () async {
    final sessionStore = _MemorySessionStore()..saved = _session;
    final choiceStore = _MemoryChoiceStore('true');
    final api = _FakePushApi();
    final gateway = _FakeGateway()..initialized = true;
    final push = PushService(api, choiceStore: choiceStore, gateway: gateway);
    final container = ProviderContainer(
      overrides: [
        sessionStoreProvider.overrideWithValue(sessionStore),
        pushServiceProvider.overrideWithValue(push),
      ],
    );
    final subscription = container.listen(
      notificationControllerProvider,
      (_, _) {},
    );
    addTearDown(() async {
      subscription.close();
      container.dispose();
      push.dispose();
      await gateway.close();
    });

    await container.read(sessionControllerProvider.future);
    for (var i = 0; i < 50; i++) {
      if (container.read(notificationControllerProvider).available) break;
      await Future<void>.delayed(Duration.zero);
    }
    expect(container.read(notificationControllerProvider).available, isTrue);

    api.config = const PushConfig(enabled: false);
    await container.read(notificationControllerProvider.notifier).refresh();
    final state = container.read(notificationControllerProvider);
    expect(state.available, isFalse);
    expect(state.enabled, isFalse);
  });
}
