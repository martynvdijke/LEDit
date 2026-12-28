import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/api_client.dart';
import 'package:ledit/src/device_pairing.dart';
import 'package:ledit/src/screens/onboarding_screen.dart';
import 'package:ledit/src/state.dart';

class _RecordingAdapter implements HttpClientAdapter {
  _RecordingAdapter(this.handler);

  final ResponseBody Function(RequestOptions options) handler;
  final List<RequestOptions> requests = [];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add(options);
    return handler(options);
  }

  @override
  void close({bool force = false}) {}
}

ResponseBody _json(
  Object body, {
  int status = 200,
  Map<String, List<String>> headers = const {},
}) => ResponseBody.fromString(
  jsonEncode(body),
  status,
  headers: {
    Headers.contentTypeHeader: [Headers.jsonContentType],
    ...headers,
  },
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

PairingStart _start() => const PairingStart(
  deviceCode: 'device-code-value',
  userCode: 'K7M4QX',
  verificationUri: 'https://ledit.example/auth/device',
  verificationUriComplete: 'https://ledit.example/auth/device?code=K7M4QX',
  expiresIn: 600,
  interval: 2,
);

PairingApproved _approved() => const PairingApproved(
  token: 'paired-session-token',
  tokenType: 'Cookie',
  cookieName: 'session',
  csrf: 'csrf',
  expiresIn: 7776000,
  user: PairingUser(
    id: 7,
    name: 'pairuser',
    username: 'pairuser',
    email: 'pair@example.com',
    role: 'admin',
  ),
);

void main() {
  group('PairingClient', () {
    test(
      'start posts JSON and parses top-level and wrapped responses',
      () async {
        for (final wrapped in [false, true]) {
          final adapter = _RecordingAdapter(
            (_) => _json(
              wrapped
                  ? {
                      'data': {
                        'device_code': 'dc',
                        'user_code': 'K7M4QX',
                        'verification_uri': 'https://x/auth/device',
                        'verification_uri_complete':
                            'https://x/auth/device?code=K7M4QX',
                        'expires_in': 600,
                        'interval': 2,
                      },
                    }
                  : {
                      'device_code': 'dc',
                      'user_code': 'K7M4QX',
                      'verification_uri': 'https://x/auth/device',
                      'verification_uri_complete':
                          'https://x/auth/device?code=K7M4QX',
                      'expires_in': 600,
                      'interval': 2,
                    },
            ),
          );
          final dio = Dio()..httpClientAdapter = adapter;
          final start = await PairingClient(dio: dio)
              .start('https://x/', deviceName: '  Test device  ');
          expect(start.deviceCode, 'dc');
          expect(start.userCode, 'K7M4QX');
          expect(start.displayCode, 'K7M-4QX');
          expect(start.expiresIn, 600);
          expect(start.interval, 2);
          final request = adapter.requests.single;
          expect(request.uri.toString(), 'https://x/auth/device/start');
          expect(jsonDecode(request.data as String), {
            'device_name': 'Test device',
          });
        }
      },
    );

    test('start rejects an incomplete response', () async {
      final adapter = _RecordingAdapter((_) => _json({'device_code': 'dc'}));
      final dio = Dio()..httpClientAdapter = adapter;
      await expectLater(
        PairingClient(dio: dio).start('https://x'),
        throwsA(isA<ApiException>()),
      );
    });

    test('poll maps protocol errors', () async {
      Future<PairingPollResult> pollWith(
        Object body, {
        int status = 400,
        Map<String, List<String>> headers = const {},
      }) async {
        final adapter = _RecordingAdapter(
          (_) => _json(body, status: status, headers: headers),
        );
        final dio = Dio()..httpClientAdapter = adapter;
        final result = await PairingClient(dio: dio).poll('https://x', 'dc');
        expect(
          adapter.requests.single.uri.toString(),
          'https://x/auth/device/poll',
        );
        expect(jsonDecode(adapter.requests.single.data as String), {
          'device_code': 'dc',
        });
        return result;
      }

      expect(
        await pollWith({
          'error': 'authorization_pending',
          'error_description': 'waiting',
        }),
        isA<PairingPending>(),
      );
      final slow = await pollWith(
        {'error': 'slow_down'},
        headers: {
          'retry-after': ['5'],
        },
      );
      expect(slow, isA<PairingSlowDown>());
      expect((slow as PairingSlowDown).retryAfterSeconds, 5);

      for (final entry in {
        'access_denied': 'access_denied',
        'expired_token': 'expired_token',
        'invalid_grant': 'invalid_grant',
      }.entries) {
        final result = await pollWith({
          'error': entry.key,
          'error_description': 'msg',
        });
        expect(result, isA<PairingFailure>());
        final failure = result as PairingFailure;
        expect(failure.errorCode, entry.value);
        expect(failure.message, 'msg');
        expect(failure.retryable, isFalse);
      }

      final transient = await pollWith({'error': 'server_error'}, status: 500);
      expect((transient as PairingFailure).retryable, isTrue);
    });

    test('poll parses an approved credential', () async {
      final adapter = _RecordingAdapter(
        (_) => _json({
          'token': 'tok',
          'token_type': 'Cookie',
          'cookie_name': 'session',
          'csrf': 'abc',
          'expires_in': 60,
          'user': {
            'id': 3,
            'name': 'Admin',
            'username': 'admin',
            'email': 'a@example.com',
            'role': 'admin',
          },
        }),
      );
      final dio = Dio()..httpClientAdapter = adapter;
      final result = await PairingClient(dio: dio).poll('https://x', 'dc');
      expect(result, isA<PairingApproved>());
      final approved = result as PairingApproved;
      expect(approved.token, 'tok');
      expect(approved.tokenType, 'Cookie');
      expect(approved.cookieName, 'session');
      expect(approved.csrf, 'abc');
      expect(approved.expiresIn, 60);
      expect(approved.user.id, 3);
      expect(approved.user.username, 'admin');
    });
  });

  test('formatPairingCode groups six characters', () {
    expect(formatPairingCode('k7m4qx'), 'K7M-4QX');
    expect(formatPairingCode('ABC'), 'ABC');
  });

  Widget _app({
    required PairingStarter pairingStart,
    required PairingPoller pairingPoll,
    required _MemorySessionStore store,
    SessionVerifier? verifier,
    PairingUrlOpener? openUrl,
    PairingDelay? delay,
  }) {
    return ProviderScope(
      overrides: [sessionStoreProvider.overrideWithValue(store)],
      child: MaterialApp(
        home: OnboardingScreen(
          healthCheck: (_) async => true,
          pairingStart: pairingStart,
          pairingPoll: pairingPoll,
          sessionVerifier: verifier,
          pairingOpenUrl: openUrl,
          pairingDelay: delay,
        ),
      ),
    );
  }

  Future<void> _tapPairingButton(WidgetTester tester) async {
    await tester.pumpAndSettle();
    await tester.drag(find.byType(ListView), const Offset(0, -600));
    await tester.pumpAndSettle();
    final button = find.widgetWithText(OutlinedButton, 'Sign in with code');
    await tester.ensureVisible(button);
    await tester.tap(button);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
  }

  testWidgets('pairing card shows code, instructions, opens URL and cancels', (
    tester,
  ) async {
    final store = _MemorySessionStore();
    final pending = Completer<void>();
    String? openedUrl;
    String? copiedText;

    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            copiedText = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
    });

    await tester.pumpWidget(
      _app(
        store: store,
        pairingStart: (url, {deviceName}) async => _start(),
        pairingPoll: (url, code) async => const PairingPending(),
        openUrl: (url) async {
          openedUrl = url;
          return true;
        },
        delay: (_) => pending.future,
      ),
    );
    await _tapPairingButton(tester);

    expect(find.byKey(const Key('pairing-card')), findsOneWidget);
    expect(find.text('K7M-4QX'), findsOneWidget);
    expect(
      find.textContaining(
        'On a signed-in phone or computer, open '
        'https://ledit.example/auth/device and enter this code.',
      ),
      findsOneWidget,
    );

    final openButton = find.widgetWithText(OutlinedButton, 'Open browser');
    await tester.ensureVisible(openButton);
    await tester.pumpAndSettle();
    await tester.tap(openButton);
    await tester.pump();
    expect(openedUrl, 'https://ledit.example/auth/device?code=K7M4QX');

    final copyButton = find.widgetWithText(OutlinedButton, 'Copy code');
    await tester.ensureVisible(copyButton);
    await tester.pumpAndSettle();
    await tester.tap(copyButton);
    await tester.pump();
    expect(copiedText, 'K7M-4QX');

    final cancelButton = find.widgetWithText(TextButton, 'Cancel');
    await tester.ensureVisible(cancelButton);
    await tester.pumpAndSettle();
    await tester.tap(cancelButton);
    await tester.pump();
    expect(find.byKey(const Key('pairing-card')), findsNothing);
    expect(store.saved, isNull);
  });

  testWidgets('pairing approval verifies and saves a cookie session', (
    tester,
  ) async {
    final store = _MemorySessionStore();
    final delays = <Duration>[];
    SessionConfig? verified;
    var polls = 0;

    await tester.pumpWidget(
      _app(
        store: store,
        pairingStart: (url, {deviceName}) async => _start(),
        pairingPoll: (url, code) async {
          polls++;
          if (polls == 1) return const PairingPending();
          return _approved();
        },
        verifier: (config) async => verified = config,
        delay: (duration) async => delays.add(duration),
      ),
    );
    await _tapPairingButton(tester);
    await tester.pumpAndSettle();

    expect(polls, 2);
    expect(delays, [const Duration(seconds: 2)]);
    expect(verified, isNotNull);
    expect(verified!.mode, AuthMode.pairing);
    expect(verified!.sessionCookie, 'paired-session-token');
    expect(verified!.authHeaders, {'Cookie': 'session=paired-session-token'});
    expect(store.saved, isNotNull);
    expect(store.saved!.mode, AuthMode.pairing);
    expect(store.saved!.sessionCookie, 'paired-session-token');
    expect(store.saved!.username, 'pairuser');
    expect(find.byKey(const Key('pairing-card')), findsNothing);
  });

  testWidgets('pairing card scrolls Cancel and waiting status into view', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(411 * 3, 914 * 3);
    tester.view.devicePixelRatio = 3;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    final store = _MemorySessionStore();
    final pending = Completer<void>();
    await tester.pumpWidget(
      _app(
        store: store,
        pairingStart: (url, {deviceName}) async => _start(),
        pairingPoll: (url, code) async => const PairingPending(),
        delay: (_) => pending.future,
      ),
    );
    await _tapPairingButton(tester);
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('pairing-card')), findsOneWidget);
    final cancel = find.widgetWithText(TextButton, 'Cancel');
    final waiting = find.text('Waiting for approval…');
    expect(cancel.hitTestable(), findsOneWidget);
    expect(waiting.hitTestable(), findsOneWidget);

    final screenHeight =
        tester.view.physicalSize.height / tester.view.devicePixelRatio;
    final cancelRect = tester.getRect(cancel);
    final waitingRect = tester.getRect(waiting);
    expect(cancelRect.top, greaterThanOrEqualTo(0));
    expect(cancelRect.bottom, lessThanOrEqualTo(screenHeight));
    expect(waitingRect.bottom, lessThanOrEqualTo(screenHeight));
    expect(tester.takeException(), isNull);
  });

  testWidgets('slow_down increases the poll interval by five seconds', (
    tester,
  ) async {
    final store = _MemorySessionStore();
    final delays = <Duration>[];
    var polls = 0;

    await tester.pumpWidget(
      _app(
        store: store,
        pairingStart: (url, {deviceName}) async => _start(),
        pairingPoll: (url, code) async {
          polls++;
          if (polls == 1) return const PairingSlowDown(retryAfterSeconds: 5);
          return _approved();
        },
        verifier: (config) async {},
        delay: (duration) async => delays.add(duration),
      ),
    );
    await _tapPairingButton(tester);
    await tester.pumpAndSettle();

    expect(delays, [const Duration(seconds: 7)]);
  });

  testWidgets('terminal pairing error closes the card and shows a message', (
    tester,
  ) async {
    final store = _MemorySessionStore();

    await tester.pumpWidget(
      _app(
        store: store,
        pairingStart: (url, {deviceName}) async => _start(),
        pairingPoll: (url, code) async =>
            const PairingFailure('access_denied', 'Denied on your phone.'),
        verifier: (config) async {},
      ),
    );
    await _tapPairingButton(tester);
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('pairing-card')), findsNothing);
    expect(find.text('Denied on your phone.'), findsOneWidget);
    expect(store.saved, isNull);
  });
}
