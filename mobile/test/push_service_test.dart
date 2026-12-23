import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/api_client.dart';
import 'package:ledit/src/push/push_config.dart';
import 'package:ledit/src/push/push_service.dart';

const _usableConfig = PushConfig(
  enabled: true,
  android: true,
  apiKey: 'AIza-test',
  appId: '1:1:android:test',
  messagingSenderId: '123456789012',
  projectId: 'ledit-test',
);

const _unusableConfig = PushConfig(enabled: false);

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
  PushConfig config = _usableConfig;
  int configCalls = 0;
  final List<String> registered = [];
  final List<String> unregistered = [];

  @override
  Future<PushConfig> pushConfig() async {
    configCalls++;
    return config;
  }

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
  int initializeCalls = 0;
  int permissionRequests = 0;
  int deleteTokenCalls = 0;
  PushPermission permission = PushPermission.granted;
  String? tokenValue = 'token-1';
  Completer<void>? initializeGate;

  final _messages = StreamController<RemoteMessage>.broadcast();
  final _opened = StreamController<RemoteMessage>.broadcast();
  final _refreshes = StreamController<String>.broadcast();

  void emitTokenRefresh(String token) => _refreshes.add(token);

  @override
  bool get isInitialized => initialized;

  @override
  Future<bool> initialize(PushConfig config) async {
    initializeCalls++;
    final gate = initializeGate;
    if (gate != null) await gate.future;
    initialized = true;
    return true;
  }

  @override
  Future<PushPermission> requestPermission() async {
    permissionRequests++;
    return permission;
  }

  @override
  Future<String?> token() async => initialized ? tokenValue : null;

  @override
  Future<void> deleteToken() async {
    deleteTokenCalls++;
  }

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
  late _MemoryChoiceStore store;
  late _FakePushApi api;
  late _FakeGateway gateway;
  late PushService service;

  setUp(() {
    store = _MemoryChoiceStore();
    api = _FakePushApi();
    gateway = _FakeGateway();
    service = PushService(api, choiceStore: store, gateway: gateway);
  });

  tearDown(() async {
    service.dispose();
    await gateway.close();
  });

  group('ensureEnabled', () {
    test('auto-enables and stores on when no choice exists (null)', () async {
      expect(await service.ensureEnabled(), isTrue);

      expect(store.value, 'true');
      expect(store.writes, 1);
      expect(api.configCalls, 1);
      expect(gateway.initializeCalls, 1);
      expect(gateway.permissionRequests, 1);
      expect(api.registered, ['token-1']);
    });

    test('keeps an explicit opt-out off without prompting', () async {
      store.value = 'false';
      // Even an already initialized Firebase must not bypass the opt-out.
      gateway.initialized = true;

      expect(await service.ensureEnabled(), isFalse);

      expect(store.value, 'false');
      expect(store.writes, 0);
      expect(api.configCalls, 0);
      expect(gateway.initializeCalls, 0);
      expect(gateway.permissionRequests, 0);
      expect(api.registered, isEmpty);
    });

    test('restores a remembered on choice without prompting', () async {
      store.value = 'true';

      expect(await service.ensureEnabled(), isTrue);
      await Future<void>.delayed(Duration.zero);

      expect(store.value, 'true');
      expect(store.writes, 0);
      expect(api.configCalls, 1);
      expect(gateway.initializeCalls, 1);
      expect(gateway.permissionRequests, 0);
      expect(api.registered, ['token-1']);
    });

    test('persists opt-out on denied permission and never retries', () async {
      gateway.permission = PushPermission.denied;

      expect(await service.ensureEnabled(), isFalse);

      expect(store.value, 'false');
      expect(store.writes, 1);
      expect(gateway.permissionRequests, 1);
      expect(gateway.initializeCalls, 1);
      expect(api.registered, isEmpty);

      expect(await service.ensureEnabled(), isFalse);

      expect(store.value, 'false');
      expect(store.writes, 1);
      expect(api.configCalls, 1);
      expect(gateway.initializeCalls, 1);
      expect(gateway.permissionRequests, 1);
      expect(api.registered, isEmpty);
    });

    test(
      'does not register token refreshes before permission is granted',
      () async {
        gateway.permission = PushPermission.denied;

        expect(await service.ensureEnabled(), isFalse);
        gateway.emitTokenRefresh('token-2');
        await Future<void>.delayed(Duration.zero);

        expect(api.registered, isEmpty);
      },
    );

    test('leaves the choice unset when push is not configured', () async {
      api.config = _unusableConfig;

      expect(await service.ensureEnabled(), isFalse);

      expect(store.value, isNull);
      expect(store.writes, 0);
      expect(gateway.initializeCalls, 0);
      expect(gateway.permissionRequests, 0);
      expect(api.registered, isEmpty);
    });

    test('shares one run across concurrent calls', () async {
      gateway.initializeGate = Completer<void>();

      final first = service.ensureEnabled();
      final second = service.ensureEnabled();
      expect(identical(first, second), isTrue);

      gateway.initializeGate!.complete();
      final results = await Future.wait([first, second]);

      expect(results, [isTrue, isTrue]);
      expect(api.configCalls, 1);
      expect(gateway.initializeCalls, 1);
      expect(gateway.permissionRequests, 1);
      expect(api.registered, ['token-1']);
      expect(store.value, 'true');
    });
  });

  group('prepare and settings toggle', () {
    test(
      'prepare ignores an off choice even when Firebase is initialized',
      () async {
        store.value = 'false';
        gateway.initialized = true;

        expect(await service.prepare(), isFalse);

        expect(api.registered, isEmpty);
        expect(gateway.permissionRequests, 0);
        expect(api.configCalls, 0);
        expect(store.writes, 0);
      },
    );

    test(
      'enable from the settings toggle overrides a stored opt-out',
      () async {
        store.value = 'false';

        expect(await service.enable(), isTrue);

        expect(store.value, 'true');
        expect(api.registered, ['token-1']);
        expect(gateway.permissionRequests, 1);
      },
    );

    test('disable unregisters and stores the opt-out', () async {
      store.value = 'true';
      gateway.initialized = true;

      await service.disable();

      expect(api.unregistered, ['token-1']);
      expect(gateway.deleteTokenCalls, 1);
      expect(store.value, 'false');
      expect(store.writes, 1);
    });
  });

  group('unregisterForSignOut', () {
    test('removes the device without writing an opt-out', () async {
      for (final initial in [null, 'true']) {
        final choice = _MemoryChoiceStore(initial);
        final fakeApi = _FakePushApi();
        final fakeGateway = _FakeGateway()..initialized = true;
        final push = PushService(
          fakeApi,
          choiceStore: choice,
          gateway: fakeGateway,
        );
        addTearDown(() async {
          push.dispose();
          await fakeGateway.close();
        });

        await push.unregisterForSignOut();

        expect(choice.value, initial, reason: 'initial choice $initial');
        expect(choice.writes, 0, reason: 'initial choice $initial');
        expect(fakeApi.unregistered, ['token-1']);
        expect(fakeGateway.deleteTokenCalls, 1);
      }
    });
  });
}
