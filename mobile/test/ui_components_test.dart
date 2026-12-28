import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:image_picker/image_picker.dart';
import 'package:ledit/src/api_client.dart';
import 'package:ledit/src/models.dart';
import 'package:ledit/src/screens/dashboard_screen.dart';
import 'package:ledit/src/screens/device_screen.dart';
import 'package:ledit/src/state.dart';
import 'package:ledit/src/theme.dart';
import 'package:ledit/src/widgets/composer_sheet.dart';
import 'package:ledit/src/widgets/dialogs.dart';
import 'package:ledit/src/widgets/picker_sheet.dart';

const _device = Device(
  id: 1,
  name: 'Living Room',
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

class _FakeApi extends LeditApi {
  _FakeApi() : super(baseUrl: 'http://localhost:1');

  String? sentText;
  int? sentTtl;
  Object? sendError;

  @override
  Future<void> sendMessage(int deviceId, String text, {int? ttlSeconds}) async {
    if (sendError != null) throw sendError!;
    sentText = text;
    sentTtl = ttlSeconds;
  }

  @override
  Future<void> select(int deviceId, String target) async {}
}

Future<void> _openComposer(
  WidgetTester tester, {
  required void Function(String) onSent,
  LeditApi? api,
  XFile? initialImage,
}) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [if (api != null) apiProvider.overrideWithValue(api)],
      child: MaterialApp(
        theme: buildDarkTheme(),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: FilledButton(
                onPressed: () {
                  showModalBottomSheet<void>(
                    context: context,
                    isScrollControlled: true,
                    isDismissible: false,
                    enableDrag: false,
                    showDragHandle: false,
                    builder: (_) => ComposerSheet(
                      device: _device,
                      onSent: onSent,
                      initialImage: initialImage,
                    ),
                  );
                },
                child: const Text('Open composer'),
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open composer'));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('composer asks for a message or image instead of failing silently', (
    tester,
  ) async {
    var sent = false;
    await _openComposer(tester, onSent: (_) => sent = true);

    expect(find.text('Priority message'), findsOneWidget);
    await tester.ensureVisible(find.text('Send to matrix'));
    await tester.tap(find.text('Send to matrix'));
    await tester.pumpAndSettle();

    expect(
      find.text('Enter a message or attach an image first.'),
      findsOneWidget,
    );
    expect(sent, isFalse);
    expect(
      find.text('Priority message'),
      findsOneWidget,
      reason: 'the sheet stays open so the message can be fixed',
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('composer clears validation error as soon as the message is valid', (
    tester,
  ) async {
    await _openComposer(tester, onSent: (_) {});

    await tester.ensureVisible(find.text('Send to matrix'));
    await tester.tap(find.text('Send to matrix'));
    await tester.pumpAndSettle();
    expect(
      find.text('Enter a message or attach an image first.'),
      findsOneWidget,
    );

    await tester.enterText(find.byType(TextField), 'Dinner is ready');
    await tester.pump();
    expect(
      find.text('Enter a message or attach an image first.'),
      findsNothing,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('composer ellipsizes long image names on a narrow phone', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(320 * 3, 640 * 3);
    tester.view.devicePixelRatio = 3;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);

    const name =
        'a_really_long_image_file_name_that_would_overflow_the_old_row_2026_final.png';
    await tester.pumpWidget(
      ProviderScope(
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: Scaffold(
            body: ComposerSheet(
              device: _device,
              onSent: (_) {},
              initialImage: XFile('/tmp/$name'),
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text(name), findsOneWidget);
    final label = tester.widget<Text>(find.text(name));
    expect(label.maxLines, 1);
    expect(label.overflow, TextOverflow.ellipsis);
    expect(find.byTooltip('Remove image'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('composer confirms discarding unsent input', (tester) async {
    await _openComposer(tester, onSent: (_) {});

    PopScope<dynamic> scope() => tester.widget<PopScope<dynamic>>(
      find.byWidgetPredicate((widget) => widget is PopScope),
    );
    expect(scope().canPop, isTrue);

    await tester.enterText(find.byType(TextField), 'Dinner is ready');
    await tester.pump();
    expect(scope().canPop, isFalse);

    await tester.tap(find.byTooltip('Close'));
    await tester.pumpAndSettle();
    expect(find.text('Discard message?'), findsOneWidget);

    await tester.tap(find.text('Keep editing'));
    await tester.pumpAndSettle();
    expect(find.byType(ComposerSheet), findsOneWidget);

    await tester.tap(find.byTooltip('Close'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    expect(find.byType(ComposerSheet), findsNothing);
  });

  testWidgets('composer sends text with the chosen duration', (tester) async {
    final api = _FakeApi();
    String? message;
    await _openComposer(tester, api: api, onSent: (value) => message = value);

    await tester.enterText(find.byType(TextField), 'Dinner is ready!');
    await tester.pump();
    await tester.tap(find.text('15s'));
    await tester.pump();
    await tester.ensureVisible(find.text('Send to matrix'));
    await tester.tap(find.text('Send to matrix'));
    await tester.pumpAndSettle();

    expect(api.sentText, 'Dinner is ready!');
    expect(api.sentTtl, 15);
    expect(message, 'Message sent to Living Room.');
    expect(find.byType(ComposerSheet), findsNothing);
  });

  testWidgets('composer keeps the sheet open and explains server failures', (
    tester,
  ) async {
    final api = _FakeApi()..sendError = ApiException('Matrix is busy');
    String? message;
    await _openComposer(tester, api: api, onSent: (value) => message = value);

    await tester.enterText(find.byType(TextField), 'Hello wall');
    await tester.pump();
    await tester.ensureVisible(find.text('Send to matrix'));
    await tester.tap(find.text('Send to matrix'));
    await tester.pumpAndSettle();

    expect(find.text('Matrix is busy'), findsOneWidget);
    expect(find.byType(ComposerSheet), findsOneWidget);
    expect(message, isNull);

    api.sendError = null;
    await tester.tap(find.text('Send to matrix'));
    await tester.pumpAndSettle();
    expect(api.sentText, 'Hello wall');
    expect(message, 'Message sent to Living Room.');
    expect(find.byType(ComposerSheet), findsNothing);
  });

  testWidgets('picker shows a spinner while options load', (tester) async {
    final completer = Completer<List<PickerOption>>();
    final provider = FutureProvider<List<PickerOption>>(
      (ref) => completer.future,
    );

    await tester.pumpWidget(
      ProviderScope(
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: Builder(
            builder: (context) => Scaffold(
              body: Center(
                child: FilledButton(
                  onPressed: () {
                    showPickerSheet(
                      context,
                      title: 'Activate playlist',
                      provider: provider,
                      loadingLabel: 'Loading playlists…',
                      emptyTitle: 'No playlists configured',
                      emptyHint: 'Create one on the web dashboard.',
                    );
                  },
                  child: const Text('Open picker'),
                ),
              ),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('Open picker'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));

    expect(find.text('Loading playlists…'), findsOneWidget);
    expect(find.byType(CircularProgressIndicator), findsOneWidget);

    completer.complete(const []);
    await tester.pumpAndSettle();
    expect(find.text('No playlists configured'), findsOneWidget);
    expect(find.textContaining('web dashboard'), findsOneWidget);
  });

  testWidgets('picker shows errors with retry and returns the chosen option', (
    tester,
  ) async {
    var attempts = 0;
    final provider = FutureProvider<List<PickerOption>>(
      (ref) async {
        attempts++;
        if (attempts == 1) throw ApiException('Server unavailable');
        return const [
          PickerOption(
            label: 'Evening Warm',
            subtitle: '6 items',
            target: 'playlist:1',
          ),
          PickerOption(
            label: 'Movie Night',
            subtitle: 'Runs for 300s',
            target: 'scene:2',
          ),
        ];
      },
      retry: noAutoRetry,
    );
    PickerOption? chosen;

    await tester.pumpWidget(
      ProviderScope(
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: Builder(
            builder: (context) => Scaffold(
              body: Center(
                child: FilledButton(
                  onPressed: () async {
                    chosen = await showPickerSheet(
                      context,
                      title: 'Activate playlist',
                      provider: provider,
                      loadingLabel: 'Loading playlists…',
                      emptyTitle: 'No playlists configured',
                      emptyHint: 'Create one on the web dashboard.',
                    );
                  },
                  child: const Text('Open picker'),
                ),
              ),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('Open picker'));
    await tester.pumpAndSettle();

    expect(find.textContaining('load options'), findsOneWidget);
    expect(find.text('Server unavailable'), findsOneWidget);
    expect(find.text('Retry'), findsOneWidget);

    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(find.text('Evening Warm'), findsOneWidget);
    expect(find.text('Movie Night'), findsOneWidget);

    await tester.tap(find.text('Evening Warm'));
    await tester.pumpAndSettle();
    expect(chosen?.target, 'playlist:1');
    expect(find.text('Activate playlist'), findsNothing);
  });

  testWidgets('sign-out confirmation needs an explicit choice', (tester) async {
    bool? result;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildDarkTheme(),
        home: Builder(
          builder: (context) => Scaffold(
            body: Center(
              child: FilledButton(
                onPressed: () async {
                  result = await confirmSignOut(
                    context,
                    host: 'ledit.example',
                  );
                },
                child: const Text('Open'),
              ),
            ),
          ),
        ),
      ),
    );

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    expect(find.text('Sign out?'), findsOneWidget);
    expect(find.textContaining('ledit.example'), findsOneWidget);

    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(result, isFalse);
    expect(find.text('Sign out?'), findsNothing);

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Sign out'));
    await tester.pumpAndSettle();
    expect(result, isTrue);
  });

  testWidgets('dashboard empty state explains where devices come from', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith((ref) async => <Device>[]),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DashboardScreen(),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('No matrices yet'), findsOneWidget);
    expect(find.textContaining('web dashboard'), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Refresh'), findsOneWidget);
  });

  testWidgets('dashboard error state shows a readable message and retry', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith(
            (ref) async => throw ApiException('Backend down'),
          ),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DashboardScreen(),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.textContaining('load your matrices'), findsOneWidget);
    expect(find.text('Backend down'), findsOneWidget);
    expect(find.text('Retry'), findsOneWidget);
  });

  testWidgets('dashboard renders fleet data and opens a device', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith((ref) async => const [_device]),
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
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DashboardScreen(),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Living Room'), findsOneWidget);
    expect(find.text('Online'), findsOneWidget);
    expect(find.text('Running'), findsOneWidget);
    expect(find.text('Weekend Mix'), findsOneWidget);
    expect(find.textContaining('64×32'), findsOneWidget);
    expect(find.text('Playlist · Evening Warm'), findsOneWidget);

    await tester.tap(find.text('Living Room'));
    await tester.pumpAndSettle();
    expect(find.text('Brightness'), findsOneWidget);
    expect(find.text('Content'), findsOneWidget);
    expect(find.textContaining('Shows: Playlist · Evening Warm'), findsOneWidget);
    expect(find.byTooltip('Compose priority message'), findsOneWidget);
  });

  testWidgets('dashboard unfocuses search before opening a device or settings', (
    tester,
  ) async {
    final fleet = [
      for (var i = 1; i <= 5; i++)
        Device(
          id: i,
          name: 'Matrix $i',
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
        ),
    ];
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith((ref) async => fleet),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
          scenesProvider.overrideWith((ref) async => const <SceneInfo>[]),
          devicePreviewProvider.overrideWith(
            (ref, deviceId) => const Stream<PreviewFrame>.empty(),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DashboardScreen(),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final search = find.byType(TextField);
    expect(search, findsOneWidget);
    await tester.tap(search);
    await tester.enterText(search, 'Matrix 1');
    await tester.pump();
    expect(tester.widget<TextField>(search).focusNode?.hasFocus, isTrue);

    await tester.tap(find.bySemanticsLabel(RegExp(r'^Matrix 1,')));
    await tester.pumpAndSettle();
    expect(find.text('Brightness'), findsOneWidget);

    await tester.pageBack();
    await tester.pumpAndSettle();
    final returnedSearch = find.byType(TextField);
    expect(returnedSearch, findsOneWidget);
    expect(
      tester.widget<TextField>(returnedSearch).focusNode?.hasFocus,
      isFalse,
    );

    // The settings route also starts from a freshly unfocused field.
    await tester.tap(find.byTooltip('Settings'));
    await tester.pumpAndSettle();
    expect(find.text('Settings'), findsOneWidget);
    await tester.pageBack();
    await tester.pumpAndSettle();
    expect(
      tester.widget<TextField>(find.byType(TextField)).focusNode?.hasFocus,
      isFalse,
    );
  });

  testWidgets('dashboard refresh error does not duplicate the inline error', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith(
            (ref) async => throw ApiException('Backend down'),
          ),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DashboardScreen(),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.textContaining('load your matrices'), findsOneWidget);
    expect(find.text('Backend down'), findsOneWidget);

    await tester.tap(find.byTooltip('Refresh'));
    await tester.pumpAndSettle();
    expect(find.text('Backend down'), findsOneWidget);
    expect(find.byType(SnackBar), findsNothing);
  });

  testWidgets('device screen humanizes labels and uses readable numerals', (
    tester,
  ) async {
    const device = Device(
      id: 1,
      name: 'Living Room',
      enabled: true,
      width: 64,
      height: 32,
      liveness: 'alive',
      online: true,
      live: true,
      brightness: 80,
      contentMode: 'scene',
    );
    const scenes = [
      SceneInfo(
        id: 2,
        name: 'Movie Night',
        enabled: true,
        active: true,
        ttlSeconds: 300,
      ),
    ];
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith((ref) async => const [device]),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
          scenesProvider.overrideWith((ref) async => scenes),
          devicePreviewProvider.overrideWith(
            (ref, deviceId) => Stream<PreviewFrame>.value(
              const PreviewFrame(source: 'playlist:Evening Warm'),
            ),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DeviceScreen(device: device),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Playlist · Evening Warm'), findsOneWidget);
    expect(find.text('Shows: Scene · Movie Night'), findsOneWidget);
    expect(find.text('Wall feed'), findsOneWidget);
    expect(find.text('Controls all matrices'), findsOneWidget);
    expect(
      find.textContaining('Changes are saved and applied'),
      findsNothing,
    );

    final percent = tester.widget<Text>(find.text('80%'));
    expect(percent.style?.fontFamily, isNot(brandFontFamily));
    expect(percent.style?.fontFeatures, isNotEmpty);
    expect(tester.takeException(), isNull);
  });

  testWidgets('stale device explains changes apply on reconnect', (
    tester,
  ) async {
    const device = Device(
      id: 3,
      name: 'Workshop Sign',
      enabled: true,
      width: 64,
      height: 64,
      liveness: 'stale',
      online: false,
      live: false,
      brightness: 40,
      contentMode: 'playlist',
      playlistName: 'Weekend Mix',
    );
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          devicesProvider.overrideWith((ref) async => const [device]),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
          scenesProvider.overrideWith((ref) async => const <SceneInfo>[]),
          devicePreviewProvider.overrideWith(
            (ref, deviceId) => const Stream<PreviewFrame>.empty(),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DeviceScreen(device: device),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(
      find.textContaining('Changes are saved and applied when this matrix reconnects.'),
      findsOneWidget,
    );
    expect(find.text('Shows: Playlist · Weekend Mix'), findsOneWidget);
  });

  testWidgets('device screen refreshes server state after a composer send', (
    tester,
  ) async {
    final api = _FakeApi();
    var deviceFetches = 0;
    const device = Device(
      id: 1,
      name: 'Living Room',
      enabled: true,
      width: 64,
      height: 32,
      liveness: 'alive',
      online: true,
      live: false,
      brightness: 80,
      contentMode: 'playlist',
      playlistName: 'Evening Warm',
    );
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          apiProvider.overrideWithValue(api),
          devicesProvider.overrideWith((ref) async {
            deviceFetches++;
            return const [device];
          }),
          feedStatusProvider.overrideWith(
            (ref) async => const FeedStatus(paused: false),
          ),
          scenesProvider.overrideWith((ref) async => const <SceneInfo>[]),
          devicePreviewProvider.overrideWith(
            (ref, deviceId) => const Stream<PreviewFrame>.empty(),
          ),
        ],
        child: MaterialApp(
          theme: buildDarkTheme(),
          home: const DeviceScreen(device: device),
        ),
      ),
    );
    await tester.pumpAndSettle();
    final initialFetches = deviceFetches;

    await tester.tap(find.byTooltip('Compose priority message'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'Dinner is ready');
    await tester.pump();
    await tester.ensureVisible(find.text('Send to matrix'));
    await tester.tap(find.text('Send to matrix'));
    await tester.pumpAndSettle();

    expect(api.sentText, 'Dinner is ready');
    expect(deviceFetches, greaterThan(initialFetches));
    expect(find.text('Message sent to Living Room.'), findsOneWidget);
  });
}
