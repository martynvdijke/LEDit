import 'dart:async';

// ignore: deprecated_member_use
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:ledit/src/api_client.dart';
import 'package:ledit/src/device_pairing.dart';
import 'package:ledit/src/models.dart';
import 'package:ledit/src/screens/dashboard_screen.dart';
import 'package:ledit/src/screens/device_screen.dart';
import 'package:ledit/src/screens/onboarding_screen.dart';
import 'package:ledit/src/state.dart';
import 'package:ledit/src/theme.dart';
import 'package:ledit/src/widgets/composer_sheet.dart';

const _offlineDevice = Device(
  id: 3,
  name: 'Workshop Sign',
  enabled: true,
  width: 64,
  height: 64,
  liveness: 'never',
  online: false,
  live: false,
  brightness: 40,
  contentMode: 'playlist',
  playlistId: 1,
  playlistName: 'Weekend Mix',
);

const _staleLiveDevice = Device(
  id: 4,
  name: 'Hallway Matrix',
  enabled: true,
  width: 128,
  height: 32,
  liveness: 'stale',
  online: false,
  live: true,
  brightness: 60,
  contentMode: 'playlist',
  playlistId: 1,
  playlistName: 'Weekend Mix',
);

const _onlineDevice = Device(
  id: 5,
  name: 'Living Room',
  enabled: true,
  width: 64,
  height: 32,
  liveness: 'alive',
  online: true,
  live: true,
  brightness: 80,
  contentMode: 'playlist',
  playlistId: 1,
  playlistName: 'Evening Warm',
);

const _playlist = PlaylistInfo(
  id: 1,
  name: 'Evening Warm',
  enabled: true,
  itemCount: 6,
);

const _scene = SceneInfo(
  id: 2,
  name: 'Movie Night',
  enabled: true,
  active: false,
  ttlSeconds: 300,
);

class _RecordingApi extends LeditApi {
  _RecordingApi() : super(baseUrl: 'http://localhost:1');

  final brightnessCalls = <int>[];
  final selectCalls = <String>[];
  final messageCalls = <(String, int?)>[];
  final feedCalls = <String>[];

  @override
  Future<void> setBrightness(int deviceId, int level) async {
    brightnessCalls.add(level);
  }

  @override
  Future<void> select(int deviceId, String target) async {
    selectCalls.add(target);
  }

  @override
  Future<void> sendMessage(int deviceId, String text, {int? ttlSeconds}) async {
    messageCalls.add((text, ttlSeconds));
  }

  @override
  Future<void> feedNext() async => feedCalls.add('next');

  @override
  Future<void> feedPause() async => feedCalls.add('pause');

  @override
  Future<void> feedResume() async => feedCalls.add('resume');
}

Widget _phoneApp(Widget home, {double textScale = 1.0}) {
  return MaterialApp(
    theme: buildDarkTheme(),
    builder: (context, child) => MediaQuery(
      data: MediaQuery.of(context)
          .copyWith(textScaler: TextScaler.linear(textScale)),
      child: child!,
    ),
    home: home,
  );
}

void _setPhoneSize(WidgetTester tester) {
  tester.view.physicalSize = const Size(411 * 3, 914 * 3);
  tester.view.devicePixelRatio = 3;
  addTearDown(tester.view.resetPhysicalSize);
  addTearDown(tester.view.resetDevicePixelRatio);
}

Future<void> _pumpDevice(
  WidgetTester tester, {
  required Device device,
  required _RecordingApi api,
  List<PlaylistInfo> playlists = const [_playlist],
  List<SceneInfo> scenes = const [_scene],
  PreviewFrame? frame,
  double textScale = 1.0,
}) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        apiProvider.overrideWithValue(api),
        devicesProvider.overrideWith((ref) async => [device]),
        playlistsProvider.overrideWith((ref) async => playlists),
        scenesProvider.overrideWith((ref) async => scenes),
        feedStatusProvider.overrideWith(
          (ref) async => const FeedStatus(
            paused: false,
            current: 'Evening Warm',
            next: 'Weekend Mix',
          ),
        ),
        devicePreviewProvider.overrideWith(
          (ref, deviceId) => frame == null
              ? const Stream<PreviewFrame>.empty()
              : Stream<PreviewFrame>.value(frame),
        ),
      ],
      child: _phoneApp(DeviceScreen(device: device), textScale: textScale),
    ),
  );
  await tester.pumpAndSettle();
}

void _expectNotTruncated(WidgetTester tester, Finder finder, {String? reason}) {
  expect(finder, findsOneWidget, reason: reason);
  final paragraph = tester.renderObject<RenderParagraph>(finder);
  expect(
    paragraph.didExceedMaxLines,
    isFalse,
    reason: reason ?? 'label must not be clipped or ellipsized',
  );
}

Future<void> _expectAccessible(WidgetTester tester) async {
  final handle = tester.ensureSemantics();
  try {
    await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
    await expectLater(tester, meetsGuideline(androidTapTargetGuideline));
  } finally {
    handle.dispose();
  }
}

void main() {
  group('offline and stale device commands', () {
    testWidgets('offline device keeps persisted controls enabled, disables messages, '
        'and explains what is saved', (tester) async {
      _setPhoneSize(tester);
      final api = _RecordingApi();
      await _pumpDevice(tester, device: _offlineDevice, api: api);

      expect(
        find.textContaining(
          'Changes are saved and applied when this matrix reconnects.',
        ),
        findsOneWidget,
      );
      expect(
        find.textContaining(
          'Priority messages need a live connection and are unavailable',
        ),
        findsOneWidget,
      );
      expect(
        find.text('Saved on the server; applies when this matrix reconnects.'),
        findsOneWidget,
      );
      expect(
        find.text(
          'Selection is saved on the server; applies when this matrix '
          'reconnects.',
        ),
        findsOneWidget,
      );
      expect(
        find.text(
          'Wall-wide controls stay available while this matrix is offline.',
        ),
        findsOneWidget,
      );

      final compose = find.widgetWithIcon(IconButton, Icons.campaign_outlined);
      expect(tester.widget<IconButton>(compose).onPressed, isNull);
      expect(
        find.byTooltip('Priority messages need a live connection'),
        findsOneWidget,
      );

      // Brightness is persisted by the server, so it stays available.
      await tester.ensureVisible(find.text('50%'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('50%'));
      await tester.pumpAndSettle();
      expect(api.brightnessCalls, [50]);
      expect(
        find.textContaining(
          'Brightness saved for Workshop Sign — applies when it reconnects.',
        ),
        findsOneWidget,
      );

      // Playlist and scene activation are persisted/queued, not rejected.
      await tester.ensureVisible(find.text('Playlist'));
      await tester.tap(find.text('Playlist'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Evening Warm'));
      await tester.pumpAndSettle();
      expect(api.selectCalls, ['playlist:1']);
      expect(
        find.textContaining(
          'Evening Warm saved for Workshop Sign — applies when it reconnects.',
        ),
        findsOneWidget,
      );

      await tester.ensureVisible(find.text('Scene'));
      await tester.tap(find.text('Scene'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Movie Night'));
      await tester.pumpAndSettle();
      expect(api.selectCalls, ['playlist:1', 'scene:2']);

      // Global wall feed controls do not depend on the device connection.
      await tester.ensureVisible(find.text('Pause'));
      await tester.tap(find.text('Pause'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Next'));
      await tester.pumpAndSettle();
      expect(api.feedCalls, ['pause', 'next']);
      expect(tester.takeException(), isNull);
    });

    testWidgets(
      'an online device without a server feed disables and explains messages',
      (tester) async {
        const device = Device(
          id: 8,
          name: 'Server-restarted Panel',
          enabled: true,
          width: 64,
          height: 32,
          liveness: 'alive',
          online: true,
          live: false,
          brightness: 80,
          contentMode: 'playlist',
          playlistId: 1,
          playlistName: 'Evening Warm',
        );
        _setPhoneSize(tester);
        final api = _RecordingApi();
        await _pumpDevice(tester, device: device, api: api);

        final compose = find.widgetWithIcon(
          IconButton,
          Icons.campaign_outlined,
        );
        expect(tester.widget<IconButton>(compose).onPressed, isNull);
        expect(
          find.text(
            'Priority messages need a live connection and are unavailable '
            'right now.',
          ),
          findsOneWidget,
        );
        expect(
          find.textContaining('Changes are saved and applied'),
          findsNothing,
        );
        expect(tester.takeException(), isNull);
      },
    );

    testWidgets(
      'stale device with a live server feed queues messages for delivery',
      (tester) async {
        final api = _RecordingApi();
        await _pumpDevice(tester, device: _staleLiveDevice, api: api);

        expect(
          find.textContaining(
            'Priority messages are queued for the chosen duration.',
          ),
          findsOneWidget,
        );
        final compose = find.widgetWithIcon(
          IconButton,
          Icons.campaign_outlined,
        );
        expect(tester.widget<IconButton>(compose).onPressed, isNotNull);

        await tester.tap(compose);
        await tester.pumpAndSettle();
        await tester.enterText(find.byType(TextField), 'Lunch is ready');
        await tester.pump();
        await tester.ensureVisible(find.text('Send to matrix'));
        await tester.tap(find.text('Send to matrix'));
        await tester.pumpAndSettle();

        expect(api.messageCalls, [('Lunch is ready', 30)]);
        expect(
          find.textContaining(
            'Message queued for Hallway Matrix — delivered when it reconnects.',
          ),
          findsOneWidget,
        );
        expect(tester.takeException(), isNull);
      },
    );
  });

  group('200% text scale', () {
    testWidgets('onboarding and pairing card fit at 200% text scale', (
      tester,
    ) async {
      _setPhoneSize(tester);
      final pending = Completer<void>();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [savedServerUrlProvider.overrideWith((ref) async => null)],
          child: _phoneApp(
            OnboardingScreen(
              healthCheck: (_) async => true,
              pairingStart: (url, {deviceName}) async => const PairingStart(
                deviceCode: 'device-code',
                userCode: 'K7M4QX',
                verificationUri: 'https://ledit.example/auth/device',
                verificationUriComplete:
                    'https://ledit.example/auth/device?code=K7M4QX',
                expiresIn: 600,
                interval: 2,
              ),
              pairingPoll: (url, code) async => const PairingPending(),
              pairingDelay: (_) => pending.future,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(
        find.textContaining('Use the prefilled instance above'),
        findsOneWidget,
      );
      _expectNotTruncated(tester, find.text('Connect to LEDit'));
      _expectNotTruncated(tester, find.text('Single sign-on (OIDC)'));

      // The auth menu shows every choice at 200% without overflow.
      await tester.tap(find.byType(DropdownButtonFormField<AuthMode>));
      await tester.pumpAndSettle();
      expect(find.text('API token'), findsOneWidget);
      expect(find.text('Username & password'), findsOneWidget);
      expect(find.text('Browser session'), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.tap(find.text('Single sign-on (OIDC)').last);
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);

      final browser = find.widgetWithText(FilledButton, 'Sign in with browser');
      await tester.ensureVisible(browser);
      await tester.pumpAndSettle();
      expect(browser.hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);

      final code = find.widgetWithText(OutlinedButton, 'Sign in with code');
      await tester.ensureVisible(code);
      await tester.pumpAndSettle();
      expect(code.hitTestable(), findsOneWidget);
      await tester.tap(code);
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('pairing-card')), findsOneWidget);
      expect(find.text('K7M-4QX'), findsOneWidget);
      final cancel = find.widgetWithText(TextButton, 'Cancel');
      await tester.ensureVisible(cancel);
      await tester.pumpAndSettle();
      expect(cancel.hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('dashboard fits and keeps key actions tappable at 200%', (
      tester,
    ) async {
      _setPhoneSize(tester);
      final fleet = [
        _onlineDevice,
        _staleLiveDevice,
        _offlineDevice,
        const Device(
          id: 6,
          name: 'A very long matrix name in the upstairs corridor',
          enabled: true,
          width: 64,
          height: 32,
          liveness: 'alive',
          online: true,
          live: true,
          brightness: 70,
          contentMode: 'scene',
        ),
        const Device(
          id: 7,
          name: 'Kitchen',
          enabled: true,
          width: 32,
          height: 32,
          liveness: 'never',
          online: false,
          live: false,
          brightness: 100,
          contentMode: 'image',
        ),
      ];
      final api = _RecordingApi();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            apiProvider.overrideWithValue(api),
            devicesProvider.overrideWith((ref) async => fleet),
            scenesProvider.overrideWith((ref) async => const [_scene]),
            feedStatusProvider.overrideWith(
              (ref) async => const FeedStatus(
                paused: false,
                current: 'Evening Warm',
                next: 'Weekend Mix',
              ),
            ),
            devicePreviewProvider.overrideWith(
              (ref, deviceId) => const Stream<PreviewFrame>.empty(),
            ),
          ],
          child: _phoneApp(const DashboardScreen(), textScale: 2.0),
        ),
      );
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);

      expect(
        find.bySemanticsLabel('Wall feed status: Running'),
        findsOneWidget,
      );
      expect(find.bySemanticsLabel('Now: Evening Warm'), findsOneWidget);
      expect(find.byTooltip('Settings'), findsOneWidget);
      expect(find.byTooltip('Refresh').hitTestable(), findsOneWidget);
      expect(find.byTooltip('Settings').hitTestable(), findsOneWidget);
      expect(find.text('Pause').hitTestable(), findsOneWidget);
      expect(find.byType(TextField).hitTestable(), findsOneWidget);

      _expectNotTruncated(
        tester,
        find.text('A very long matrix name in the upstairs corridor'),
      );
      await tester.scrollUntilVisible(
        find.text('Kitchen'),
        300,
        scrollable: find.byType(Scrollable).first,
      );
      await tester.pumpAndSettle();
      expect(find.text('Kitchen').hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('offline device screen fits all controls at 200%', (
      tester,
    ) async {
      _setPhoneSize(tester);
      final api = _RecordingApi();
      await _pumpDevice(
        tester,
        device: _offlineDevice,
        api: api,
        textScale: 2.0,
      );
      expect(tester.takeException(), isNull);
      expect(
        find.textContaining(
          'Changes are saved and applied when this matrix reconnects.',
        ),
        findsOneWidget,
      );
      _expectNotTruncated(tester, find.text('Workshop Sign'));
      final brightnessPreset = find.text('50%');
      await tester.ensureVisible(brightnessPreset);
      await tester.pumpAndSettle();
      expect(brightnessPreset.hitTestable(), findsOneWidget);

      final playlist = find.text('Playlist');
      final scene = find.text('Scene');
      await tester.ensureVisible(playlist);
      await tester.pumpAndSettle();
      expect(playlist.hitTestable(), findsOneWidget);
      expect(scene.hitTestable(), findsOneWidget);
      expect(
        tester.getTopLeft(playlist).dy,
        lessThan(tester.getTopLeft(scene).dy),
        reason: 'side-by-side controls stack at large text scales',
      );

      final pause = find.text('Pause');
      final next = find.text('Next');
      await tester.ensureVisible(pause);
      await tester.pumpAndSettle();
      expect(pause.hitTestable(), findsOneWidget);
      expect(next.hitTestable(), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('device source pill wraps long humanized labels at 200%', (
      tester,
    ) async {
      _setPhoneSize(tester);
      final api = _RecordingApi();
      await _pumpDevice(
        tester,
        device: _onlineDevice,
        api: api,
        frame: const PreviewFrame(source: 'playlist:Evening Warm'),
        textScale: 2.0,
      );
      expect(tester.takeException(), isNull);
      final source = find.text('Playlist · Evening Warm');
      expect(source, findsOneWidget);
      _expectNotTruncated(tester, source);
      expect(
        tester.getSize(source).height,
        greaterThan(40),
        reason: 'the long source label wraps onto more than one line',
      );
    });

    testWidgets('composer fits and sends at 200% text scale', (tester) async {
      _setPhoneSize(tester);
      final api = _RecordingApi();
      await tester.pumpWidget(
        ProviderScope(
          overrides: [apiProvider.overrideWithValue(api)],
          child: _phoneApp(
            Scaffold(
              body: ComposerSheet(device: _onlineDevice, onSent: (_) {}),
            ),
            textScale: 2.0,
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      _expectNotTruncated(tester, find.text('Priority message'));

      await tester.enterText(find.byType(TextField), 'Dinner is ready');
      await tester.pump();
      final send = find.text('Send to matrix');
      await tester.ensureVisible(send);
      await tester.pumpAndSettle();
      expect(send.hitTestable(), findsOneWidget);
      await tester.tap(send);
      await tester.pumpAndSettle();
      expect(api.messageCalls, [('Dinner is ready', 30)]);
      expect(tester.takeException(), isNull);
    });
  });

  group('accessibility guidelines', () {
    testWidgets('onboarding meets label and Android tap target guidelines', (
      tester,
    ) async {
      _setPhoneSize(tester);
      await tester.pumpWidget(
        ProviderScope(
          overrides: [savedServerUrlProvider.overrideWith((ref) async => null)],
          child: _phoneApp(const OnboardingScreen()),
        ),
      );
      await tester.pumpAndSettle();
      await _expectAccessible(tester);
    });

    testWidgets('dashboard meets label and Android tap target guidelines', (
      tester,
    ) async {
      _setPhoneSize(tester);
      final fleet = [
        _onlineDevice,
        _staleLiveDevice,
        _offlineDevice,
        for (var i = 0; i < 2; i++)
          Device(
            id: 10 + i,
            name: 'Matrix ${i + 1}',
            enabled: true,
            width: 64,
            height: 32,
            liveness: 'alive',
            online: true,
            live: true,
            brightness: 50,
            contentMode: 'playlist',
            playlistId: 1,
            playlistName: 'Evening Warm',
          ),
      ];
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            devicesProvider.overrideWith((ref) async => fleet),
            scenesProvider.overrideWith((ref) async => const [_scene]),
            feedStatusProvider.overrideWith(
              (ref) async => const FeedStatus(paused: false),
            ),
            devicePreviewProvider.overrideWith(
              (ref, deviceId) => const Stream<PreviewFrame>.empty(),
            ),
          ],
          child: _phoneApp(const DashboardScreen()),
        ),
      );
      await tester.pumpAndSettle();
      await _expectAccessible(tester);
    });

    testWidgets('device screen meets label and Android tap target guidelines', (
      tester,
    ) async {
      _setPhoneSize(tester);
      final api = _RecordingApi();
      await _pumpDevice(tester, device: _onlineDevice, api: api);
      await _expectAccessible(tester);
    });

    testWidgets('composer meets label and Android tap target guidelines', (
      tester,
    ) async {
      _setPhoneSize(tester);
      await tester.pumpWidget(
        ProviderScope(
          child: _phoneApp(
            Scaffold(
              body: ComposerSheet(device: _onlineDevice, onSent: (_) {}),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await _expectAccessible(tester);
    });
  });
}
