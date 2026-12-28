import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/screens/browser_login_screen.dart';
import 'package:ledit/src/screens/onboarding_screen.dart';
import 'package:ledit/src/api_client.dart';
import 'package:ledit/src/state.dart';
import 'package:ledit/src/widgets/matrix_preview.dart';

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

void main() {
  testWidgets('onboarding prefills the default instance and offers OIDC', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          // First run: nothing saved yet.
          savedServerUrlProvider.overrideWith((ref) async => null),
        ],
        child: const MaterialApp(home: OnboardingScreen()),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Connect to LEDit'), findsOneWidget);
    expect(find.text('Server URL'), findsOneWidget);
    expect(find.text('Authentication'), findsOneWidget);
    expect(
      find.textContaining('Use the prefilled instance above'),
      findsOneWidget,
    );
    // The hosted instance is prefilled so logging in is the primary path.
    final serverField = tester.widget<EditableText>(
      find.byType(EditableText).first,
    );
    expect(serverField.controller.text, defaultServerUrl);
    // OIDC is preselected and explains that the server owns the login form.
    expect(find.text('Single sign-on (OIDC)'), findsOneWidget);
    await tester.drag(find.byType(ListView), const Offset(0, -400));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Sign-in happens on your server'),
      findsOneWidget,
    );
    expect(
      find.widgetWithText(FilledButton, 'Sign in with browser'),
      findsOneWidget,
    );
    expect(find.text('API token'), findsNothing);
  });

  testWidgets('onboarding honours a saved server URL over the default', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          savedServerUrlProvider.overrideWith(
            (ref) async => 'https://matrix.example.com',
          ),
        ],
        child: const MaterialApp(home: OnboardingScreen()),
      ),
    );
    await tester.pumpAndSettle();

    final serverField = tester.widget<EditableText>(
      find.byType(EditableText).first,
    );
    expect(serverField.controller.text, 'https://matrix.example.com');
    expect(serverField.controller.text, isNot(defaultServerUrl));
  });

  testWidgets('onboarding OIDC sign-in uses browser seam and saves session', (
    tester,
  ) async {
    final store = _MemorySessionStore();
    String? launchedServer;
    SessionConfig? verified;

    await tester.pumpWidget(
      ProviderScope(
        overrides: [sessionStoreProvider.overrideWithValue(store)],
        child: MaterialApp(
          home: OnboardingScreen(
            healthCheck: (_) async => true,
            oidcCheck: (_) async => true,
            browserLogin: (context, serverUrl) async {
              launchedServer = serverUrl;
              return 'oidc-session';
            },
            sessionVerifier: (config) async {
              verified = config;
            },
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.drag(find.byType(ListView), const Offset(0, -600));
    await tester.pumpAndSettle();
    final button = find.widgetWithText(FilledButton, 'Sign in with browser');
    await tester.ensureVisible(button);
    await tester.tap(button);
    await tester.pumpAndSettle();

    expect(launchedServer, defaultServerUrl);
    expect(verified, isNotNull);
    expect(verified!.mode, AuthMode.oidc);
    expect(verified!.sessionCookie, 'oidc-session');
    expect(verified!.authHeaders, {'Cookie': 'session=oidc-session'});
    expect(store.saved, isNotNull);
    expect(store.saved!.serverUrl, defaultServerUrl);
    expect(store.saved!.mode, AuthMode.oidc);
    expect(store.saved!.sessionCookie, 'oidc-session');
  });

  testWidgets('BrowserLoginScreen launches Custom Tab and exchanges code', (
    tester,
  ) async {
    await tester.pumpWidget(
      const MaterialApp(home: Scaffold(body: SizedBox())),
    );
    final context = tester.element(find.byType(Scaffold));

    String? launchedUrl;
    String? launchedScheme;
    String? exchangedBase;
    String? exchangedCode;

    final session = await BrowserLoginScreen.show(
      context,
      'https://ledit.example/',
      launcher: ({required url, required callbackUrlScheme}) async {
        launchedUrl = url;
        launchedScheme = callbackUrlScheme;
        return 'ledit://auth?code=one-time-code';
      },
      exchange: (baseUrl, code) async {
        exchangedBase = baseUrl;
        exchangedCode = code;
        return 'session-value';
      },
    );

    expect(session, 'session-value');
    expect(launchedUrl, 'https://ledit.example/api/auth/oidc/login?mobile=1');
    expect(launchedScheme, 'ledit');
    expect(exchangedBase, 'https://ledit.example');
    expect(exchangedCode, 'one-time-code');
  });

  testWidgets('BrowserLoginScreen returns null when the user cancels', (
    tester,
  ) async {
    await tester.pumpWidget(
      const MaterialApp(home: Scaffold(body: SizedBox())),
    );
    final context = tester.element(find.byType(Scaffold));

    final session = await BrowserLoginScreen.show(
      context,
      'https://ledit.example',
      launcher: ({required url, required callbackUrlScheme}) async {
        throw PlatformException(code: 'CANCELED');
      },
      exchange: (baseUrl, code) async => fail('must not exchange on cancel'),
    );

    expect(session, isNull);
  });

  testWidgets('BrowserLoginScreen surfaces exchange errors', (tester) async {
    await tester.pumpWidget(
      const MaterialApp(home: Scaffold(body: SizedBox())),
    );
    final context = tester.element(find.byType(Scaffold));

    await expectLater(
      BrowserLoginScreen.show(
        context,
        'https://ledit.example',
        launcher: ({required url, required callbackUrlScheme}) async =>
            'ledit://auth?code=expired-code',
        exchange: (baseUrl, code) async =>
            throw ApiException('invalid_code', statusCode: 400),
      ),
      throwsA(
        isA<ApiException>().having((e) => e.message, 'message', 'invalid_code'),
      ),
    );
  });

  testWidgets('BrowserLoginScreen surfaces callback error query', (
    tester,
  ) async {
    await tester.pumpWidget(
      const MaterialApp(home: Scaffold(body: SizedBox())),
    );
    final context = tester.element(find.byType(Scaffold));

    await expectLater(
      BrowserLoginScreen.show(
        context,
        'https://ledit.example',
        launcher: ({required url, required callbackUrlScheme}) async =>
            'ledit://auth?error=access_denied',
        exchange: (baseUrl, code) async => fail('must not exchange on error'),
      ),
      throwsA(
        isA<ApiException>().having(
          (e) => e.message,
          'message',
          'access_denied',
        ),
      ),
    );
  });

  testWidgets('onboarding switches to username/password fields', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [savedServerUrlProvider.overrideWith((ref) async => null)],
        child: const MaterialApp(home: OnboardingScreen()),
      ),
    );

    await tester.tap(find.byType(DropdownButtonFormField<AuthMode>));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Username & password').last);
    await tester.pumpAndSettle();

    expect(find.text('Username'), findsOneWidget);
    expect(find.text('Password'), findsOneWidget);
    expect(find.text('API token'), findsNothing);
  });

  testWidgets('onboarding auth choices use accurate labels and hide pairing', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [savedServerUrlProvider.overrideWith((ref) async => null)],
        child: const MaterialApp(home: OnboardingScreen()),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.byType(DropdownButtonFormField<AuthMode>));
    await tester.pumpAndSettle();
    expect(find.text('Browser session'), findsOneWidget);
    expect(find.text('OIDC session cookie'), findsNothing);
    expect(find.text('Pairing'), findsNothing);
  });

  testWidgets('matrix preview shows a placeholder until a frame arrives', (
    tester,
  ) async {
    await tester.pumpWidget(
      const MaterialApp(
        home: Scaffold(
          body: MatrixPreview(width: 64, height: 32, status: 'Offline'),
        ),
      ),
    );

    expect(find.text('Offline'), findsOneWidget);
    final aspect = tester.widget<AspectRatio>(find.byType(AspectRatio));
    expect(aspect.aspectRatio, 2.0);
  });

  testWidgets('matrix preview renders decoded frame bytes', (tester) async {
    // 1x1 PNG.
    const png = <int>[
      137,
      80,
      78,
      71,
      13,
      10,
      26,
      10,
      0,
      0,
      0,
      13,
      73,
      72,
      68,
      82,
      0,
      0,
      0,
      1,
      0,
      0,
      0,
      1,
      8,
      6,
      0,
      0,
      0,
      31,
      21,
      196,
      137,
      0,
      0,
      0,
      10,
      73,
      68,
      65,
      84,
      120,
      156,
      99,
      0,
      1,
      0,
      0,
      5,
      0,
      1,
      13,
      10,
      45,
      180,
      0,
      0,
      0,
      0,
      73,
      69,
      78,
      68,
      174,
      66,
      96,
      130,
    ];
    await tester.pumpWidget(
      const MaterialApp(
        home: Scaffold(body: MatrixPreview(width: 64, height: 32, png: png)),
      ),
    );

    expect(find.byType(Image), findsOneWidget);
    expect(find.text('Waiting for frame…'), findsNothing);
  });
}
