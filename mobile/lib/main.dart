import 'dart:async';

import 'package:firebase_messaging/firebase_messaging.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'src/api_client.dart';
import 'src/push/push_service.dart';
import 'src/screens/dashboard_screen.dart';
import 'src/screens/onboarding_screen.dart';
import 'src/state.dart';
import 'src/telemetry/telemetry.dart';
import 'src/theme.dart';

/// Lets a notification that arrives while the app is open be shown anywhere,
/// without a BuildContext.
final scaffoldMessengerKey = GlobalKey<ScaffoldMessengerState>();

/// Lets the session layer return to the first route after a credential expires,
/// even when a detail screen is pushed on top of the dashboard.
final navigatorKey = GlobalKey<NavigatorState>();

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  // Registered before the app starts so a data message that wakes the
  // background isolate finds a handler. The handler only logs; the tray draws
  // notification messages by itself.
  FirebaseMessaging.onBackgroundMessage(firebaseMessagingBackgroundHandler);
  runApp(const ProviderScope(child: LeditApp()));
}

class LeditApp extends ConsumerWidget {
  const LeditApp({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final session = ref.watch(sessionControllerProvider);
    // A session that ends (expired credential or explicit sign-out) must not
    // leave a pushed detail screen stranded above the onboarding route.
    ref.listen<AsyncValue<SessionConfig?>>(sessionControllerProvider, (
      previous,
      next,
    ) {
      final hadSession = previous?.value != null;
      if (hadSession && next is AsyncData<SessionConfig?> && next.value == null) {
        navigatorKey.currentState?.popUntil((route) => route.isFirst);
      }
    });
    final themeMode = ref.watch(themeControllerProvider);
    return TelemetryBootstrap(
      child: MaterialApp(
        title: 'LEDit',
        scaffoldMessengerKey: scaffoldMessengerKey,
        navigatorKey: navigatorKey,
        debugShowCheckedModeBanner: false,
        theme: buildLightTheme(),
        darkTheme: buildDarkTheme(),
        themeMode: themeMode,
        home: PushBootstrap(
          child: session.when(
            loading: () => const _SessionLoadingScreen(),
            error: (error, _) => Scaffold(
              body: Center(
                child: Padding(
                  padding: const EdgeInsets.all(32),
                  child: Text(
                    'Could not read stored settings: $error',
                    textAlign: TextAlign.center,
                  ),
                ),
              ),
            ),
            data: (config) =>
                config == null ? const OnboardingScreen() : const DashboardScreen(),
          ),
        ),
      ),
    );
  }
}

/// First frame while the stored session is read: the brand mark on the ink
/// background, so the launch does not flash an empty spinner.
class _SessionLoadingScreen extends StatelessWidget {
  const _SessionLoadingScreen();

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Scaffold(
      body: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Image.asset(
              'assets/brand/ledit-mark.png',
              width: 72,
              height: 72,
              filterQuality: FilterQuality.medium,
            ),
            const SizedBox(height: 20),
            SizedBox(
              width: 26,
              height: 26,
              child: CircularProgressIndicator(
                strokeWidth: 2.5,
                color: theme.colorScheme.primary,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Connects the push service for the active session.
///
/// Signing in (or changing server) rebuilds [pushServiceProvider]; this widget
/// follows that rebuild, restores Firebase for a device that already had
/// notifications on, enables them automatically on a first sign-in unless the
/// user opted out, and shows a message that arrives while the app is open.
/// It never blocks the first frame and never throws.
class PushBootstrap extends ConsumerStatefulWidget {
  const PushBootstrap({super.key, required this.child});

  final Widget child;

  @override
  ConsumerState<PushBootstrap> createState() => _PushBootstrapState();
}

class _PushBootstrapState extends ConsumerState<PushBootstrap> {
  /// The service whose streams are currently wired up.
  PushService? _bound;
  StreamSubscription<RemoteMessage>? _messages;
  bool _binding = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => unawaited(_bind()));
  }

  @override
  void dispose() {
    _messages?.cancel();
    super.dispose();
  }

  Future<void> _bind() async {
    if (_binding) return;
    final service = ref.read(pushServiceProvider);
    if (identical(service, _bound)) return;
    _binding = true;
    try {
      await _messages?.cancel();
      _messages = null;
      _bound = service;
      if (service != null) {
        await service.ensureEnabled();
        if (mounted && identical(ref.read(pushServiceProvider), service)) {
          _messages = service.foregroundMessages.listen(_showMessage);
        }
      }
    } catch (_) {
      // Push must never affect the rest of the app.
    } finally {
      _binding = false;
    }
    // The session changed while Firebase was starting: bind again.
    if (!identical(ref.read(pushServiceProvider), _bound)) {
      unawaited(_bind());
    }
  }

  /// Draws a foreground message in the app: Android does not show a tray
  /// notification for a message that arrives while the app is visible.
  void _showMessage(RemoteMessage message) {
    final title = message.notification?.title ?? message.data['title'] ?? 'LEDit';
    final body = message.notification?.body ?? message.data['body'] ?? '';
    final text = body.isEmpty ? title : '$title\n$body';
    scaffoldMessengerKey.currentState?.showSnackBar(
      SnackBar(content: Text(text), duration: const Duration(seconds: 6)),
    );
  }

  @override
  Widget build(BuildContext context) {
    ref.listen<PushService?>(pushServiceProvider, (previous, next) {
      unawaited(_bind());
    });
    return widget.child;
  }
}

/// Starts telemetry once the saved server is known.
///
/// This never blocks the first frame and never throws: the server URL lookup
/// and the settings fetch both run detached, so an offline device simply
/// exports nothing.
class TelemetryBootstrap extends ConsumerStatefulWidget {
  const TelemetryBootstrap({super.key, required this.child});

  final Widget child;

  @override
  ConsumerState<TelemetryBootstrap> createState() => _TelemetryBootstrapState();
}

class _TelemetryBootstrapState extends ConsumerState<TelemetryBootstrap> {
  String? _startedFor;

  @override
  void initState() {
    super.initState();
    unawaited(_startTelemetry());
  }

  Future<void> _startTelemetry() async {
    try {
      String? saved;
      try {
        saved = await ref.read(savedServerUrlProvider.future);
      } catch (_) {
        saved = null;
      }
      final url = normaliseServerUrl(saved ?? defaultServerUrl);
      if (url.isEmpty || _startedFor == url) return;
      _startedFor = url;
      await Telemetry.instance.startFromServer(url);
    } catch (_) {
      // Telemetry must never affect the app.
    }
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
