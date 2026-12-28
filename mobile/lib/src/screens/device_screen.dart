import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api_client.dart';
import '../models.dart';
import '../state.dart';
import '../theme.dart';
import '../widgets/composer_sheet.dart';
import '../widgets/liveness.dart';
import '../widgets/matrix_preview.dart';
import '../widgets/message_banner.dart';
import '../widgets/picker_sheet.dart';

/// Enabled playlists offered by the device screen's playlist picker.
final playlistOptionsProvider = FutureProvider<List<PickerOption>>((ref) async {
  final playlists = await ref.watch(playlistsProvider.future);
  return [
    for (final playlist in playlists.where((p) => p.enabled))
      PickerOption(
        label: playlist.name,
        subtitle:
            '${playlist.itemCount} item${playlist.itemCount == 1 ? '' : 's'}',
        target: playlist.selectTarget,
      ),
  ];
}, retry: noAutoRetry);

/// Enabled scenes offered by the device screen's scene picker.
final sceneOptionsProvider = FutureProvider<List<PickerOption>>((ref) async {
  final scenes = await ref.watch(scenesProvider.future);
  return [
    for (final scene in scenes.where((s) => s.enabled))
      PickerOption(
        label: scene.name,
        subtitle: scene.ttlSeconds == null
            ? 'Until replaced'
            : 'Runs for ${scene.ttlSeconds}s',
        target: scene.selectTarget,
        selected: scene.active,
      ),
  ];
}, retry: noAutoRetry);

/// Single-device control surface: live preview, brightness, playlist/scene
/// switching and the priority message composer.
class DeviceScreen extends ConsumerStatefulWidget {
  const DeviceScreen({super.key, required this.device});

  final Device device;

  @override
  ConsumerState<DeviceScreen> createState() => _DeviceScreenState();
}

class _DeviceScreenState extends ConsumerState<DeviceScreen> {
  /// Brightness changes are debounced so dragging the slider does not flood
  /// the server (see the change design: 150ms).
  static const _brightnessDebounce = Duration(milliseconds: 150);
  static const _presets = [25, 50, 75, 100];

  late int _brightness;
  late int _confirmedBrightness;
  Timer? _debounce;
  String? _selectingKind;
  String? _transportPending;

  @override
  void initState() {
    super.initState();
    _brightness = widget.device.brightness.clamp(0, 100);
    _confirmedBrightness = _brightness;
  }

  @override
  void dispose() {
    _debounce?.cancel();
    super.dispose();
  }

  /// The newest server copy of this device, falling back to the route argument
  /// while the provider reloads.
  Device _currentDevice() {
    return ref
            .read(devicesProvider)
            .value
            ?.where((d) => d.id == widget.device.id)
            .firstOrNull ??
        widget.device;
  }

  bool _isOnline(Device device) =>
      LivenessStatus.ofDevice(device, LeditColors.of(context)).online;

  void _onBrightnessChanged(double value) {
    setState(() => _brightness = value.round());
    _debounce?.cancel();
    _debounce = Timer(_brightnessDebounce, _pushBrightness);
  }

  Future<void> _pushBrightness({int? level}) async {
    final target = (level ?? _brightness).clamp(0, 100);
    final previous = _confirmedBrightness;
    final api = ref.read(apiProvider);
    if (api == null) return;
    try {
      await api.setBrightness(widget.device.id, target);
      if (mounted) {
        setState(() => _confirmedBrightness = target);
        final device = _currentDevice();
        if (!_isOnline(device)) {
          _snack(
            'Brightness saved for ${device.name} — applies when it reconnects.',
          );
        }
      }
    } catch (error) {
      if (!mounted) return;
      setState(() => _brightness = previous);
      showLeditSnackBar(
        context,
        'Couldn’t set brightness: ${friendlyError(error)}',
      );
    }
  }

  Future<void> _setBrightnessPreset(int value) async {
    _debounce?.cancel();
    setState(() => _brightness = value);
    await _pushBrightness(level: value);
  }

  Future<void> _refresh() async {
    try {
      await refreshServerState(ref);
    } catch (error) {
      if (mounted) showLeditSnackBar(context, friendlyError(error));
    }
  }

  Future<void> _select(String target, String label, Device device) async {
    final api = ref.read(apiProvider);
    if (api == null) return;
    final wasOnline = _isOnline(_currentDevice());
    try {
      await api.select(widget.device.id, target);
      await refreshServerState(ref);
      _snack(
        wasOnline
            ? '$label is now showing on ${device.name}.'
            : '$label saved for ${device.name} — applies when it reconnects.',
      );
    } catch (error) {
      _snack(friendlyError(error));
    }
  }

  void _snack(String message) {
    if (!mounted) return;
    showLeditSnackBar(context, message);
  }

  Future<void> _transport(
    String key,
    Future<void> Function(LeditApi api) action,
  ) async {
    final api = ref.read(apiProvider);
    if (api == null || _transportPending != null) return;
    setState(() => _transportPending = key);
    try {
      await action(api);
      await refreshServerState(ref);
    } catch (error) {
      _snack(friendlyError(error));
    } finally {
      if (mounted) setState(() => _transportPending = null);
    }
  }

  Future<void> _openPlaylistPicker(Device device) async {
    ref.invalidate(playlistOptionsProvider);
    final chosen = await showPickerSheet(
      context,
      title: 'Activate playlist',
      provider: playlistOptionsProvider,
      loadingLabel: 'Loading playlists…',
      emptyTitle: 'No playlists configured',
      emptyHint:
          'Create a playlist on the LEDit web dashboard, then pick it here.',
      icon: Icons.queue_music,
      selectedTarget: device.playlistId == null
          ? null
          : 'playlist:${device.playlistId}',
    );
    if (chosen == null || !mounted) return;
    setState(() => _selectingKind = 'playlist');
    await _select(chosen.target, chosen.label, device);
    if (mounted) setState(() => _selectingKind = null);
  }

  Future<void> _openScenePicker(Device device) async {
    ref.invalidate(sceneOptionsProvider);
    final chosen = await showPickerSheet(
      context,
      title: 'Activate scene',
      provider: sceneOptionsProvider,
      loadingLabel: 'Loading scenes…',
      emptyTitle: 'No scenes configured',
      emptyHint:
          'Create a scene on the LEDit web dashboard, then pick it here.',
      icon: Icons.theater_comedy_outlined,
    );
    if (chosen == null || !mounted) return;
    setState(() => _selectingKind = 'scene');
    await _select(chosen.target, chosen.label, device);
    if (mounted) setState(() => _selectingKind = null);
  }

  Future<void> _openComposer(Device device) async {
    // The server silently drops device messages when no in-process feed exists
    // for the matrix (`ApplyDeviceMessageTTL`), so only offer the composer while
    // `device.live` says one is available.
    if (!device.live) {
      _snack(
        'Priority messages need a live connection. This matrix is offline.',
      );
      return;
    }
    var sent = false;
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      isDismissible: false,
      enableDrag: false,
      showDragHandle: false,
      useSafeArea: true,
      builder: (context) => ComposerSheet(
        device: device,
        onSent: (message) {
          sent = true;
          if (!mounted) return;
          final offline = !_isOnline(_currentDevice());
          _snack(
            offline && message.startsWith('Message sent')
                ? 'Message queued for ${device.name} — delivered when it reconnects.'
                : message,
          );
        },
      ),
    );
    if (sent && mounted) {
      await _refresh();
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final device =
        ref
            .watch(devicesProvider)
            .value
            ?.where((d) => d.id == widget.device.id)
            .firstOrNull ??
        widget.device;
    final frame = ref.watch(devicePreviewProvider(device.id));
    final preview = frame.value;
    final scenes = ref.watch(scenesProvider).value ?? const <SceneInfo>[];
    final feed = ref.watch(feedStatusProvider);
    final paused = feed.value?.paused ?? false;
    final busyTransport = _transportPending != null;
    final busySelect = _selectingKind != null;
    final rawSource = preview?.source.isNotEmpty == true
        ? preview!.source
        : (device.online ? 'Waiting for frame' : 'No frame');
    final source = preview?.source.isNotEmpty == true
        ? formatPreviewSource(preview!.source)
        : rawSource;
    final liveness = LivenessStatus.ofDevice(device, LeditColors.of(context));
    final online = liveness.online;
    final messagesAvailable = device.live;
    final largeText = isLargeTextScale(context);
    final textScale = MediaQuery.textScalerOf(context)
        .scale(1.0)
        .clamp(1.0, 2.0);
    final toolbarHeight = 56.0 + (textScale - 1.0) * 56.0;
    final playlistButton = FilledButton.tonalIcon(
      onPressed: busySelect ? null : () => _openPlaylistPicker(device),
      icon: _selectingKind == 'playlist'
          ? const SizedBox(
              width: 16,
              height: 16,
              child: CircularProgressIndicator(strokeWidth: 2),
            )
          : const Icon(Icons.queue_music),
      label: const Text('Playlist'),
    );
    final sceneButton = FilledButton.tonalIcon(
      onPressed: busySelect ? null : () => _openScenePicker(device),
      icon: _selectingKind == 'scene'
          ? const SizedBox(
              width: 16,
              height: 16,
              child: CircularProgressIndicator(strokeWidth: 2),
            )
          : const Icon(Icons.theater_comedy_outlined),
      label: const Text('Scene'),
    );

    return Scaffold(
      appBar: AppBar(
        toolbarHeight: toolbarHeight,
        title: Text(device.name, maxLines: 2),
        actions: [
          IconButton(
            tooltip: messagesAvailable
                ? 'Compose priority message'
                : 'Priority messages need a live connection',
            onPressed: messagesAvailable ? () => _openComposer(device) : null,
            icon: const Icon(Icons.campaign_outlined),
          ),
        ],
      ),
      body: RefreshIndicator(
        onRefresh: _refresh,
        child: LayoutBuilder(
          builder: (context, constraints) {
            final horizontal = constraints.maxWidth >= 720 ? 24.0 : 16.0;
            return ListView(
              physics: const AlwaysScrollableScrollPhysics(),
              padding: const EdgeInsets.only(top: 8, bottom: 32),
              children: [
                Center(
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(maxWidth: 720),
                    child: Padding(
                      padding: EdgeInsets.symmetric(horizontal: horizontal),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Center(
                            child: ConstrainedBox(
                              constraints: const BoxConstraints(maxHeight: 320),
                              child: MatrixPreview(
                                width: device.width,
                                height: device.height,
                                png: preview?.png,
                                notification: preview?.isNotification == true
                                    ? preview?.notificationText
                                    : null,
                                status: liveness.state == LivenessState.online
                                    ? 'Waiting for frame…'
                                    : liveness.state == LivenessState.stale
                                    ? 'Stale — waiting for the device'
                                    : 'Device offline',
                              ),
                            ),
                          ),
                          const SizedBox(height: 10),
                          Wrap(
                            spacing: 8,
                            runSpacing: 6,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              LivenessChip(device: device),
                              Container(
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 10,
                                  vertical: 5,
                                ),
                                decoration: BoxDecoration(
                                  color: scheme.surfaceContainerHigh,
                                  borderRadius: BorderRadius.circular(999),
                                  border: Border.all(
                                    color: scheme.outlineVariant,
                                  ),
                                ),
                                child: Row(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    Icon(
                                      Icons.input_rounded,
                                      size: 13,
                                      color: scheme.onSurfaceVariant,
                                    ),
                                    const SizedBox(width: 5),
                                    Flexible(
                                      child: Text(
                                        source,
                                        style: theme.textTheme.labelMedium
                                            ?.copyWith(
                                              color: scheme.onSurfaceVariant,
                                            ),
                                      ),
                                    ),
                                  ],
                                ),
                              ),
                            ],
                          ),
                          if (!online) ...[
                            const SizedBox(height: LeditSpace.sm),
                            _ReconnectNote(
                              canReceiveMessages: messagesAvailable,
                            ),
                          ] else if (!messagesAvailable) ...[
                            const SizedBox(height: LeditSpace.sm),
                            const _ControlHint(
                              icon: Icons.info_outline,
                              text:
                                  'Priority messages need a live connection '
                                  'and are unavailable right now.',
                            ),
                          ],
                          const SizedBox(height: LeditSpace.lg),
                          _ControlCard(
                            icon: Icons.brightness_6_outlined,
                            title: 'Brightness',
                            trailing: Text(
                              '$_brightness%',
                              style: theme.textTheme.bodyLarge?.copyWith(
                                fontSize: 22,
                                height: 1.1,
                                color: scheme.primary,
                                fontWeight: FontWeight.w700,
                                fontFeatures: const [
                                  FontFeature.tabularFigures(),
                                ],
                              ),
                              semanticsLabel: 'Brightness $_brightness percent',
                            ),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                Row(
                                  children: [
                                    Icon(
                                      Icons.brightness_low,
                                      size: 20,
                                      color: scheme.onSurfaceVariant,
                                    ),
                                    Expanded(
                                      child: Slider(
                                        value: _brightness.toDouble(),
                                        min: 0,
                                        max: 100,
                                        divisions: 100,
                                        label: '$_brightness%',
                                        semanticFormatterCallback: (value) =>
                                            '${value.round()} percent',
                                        onChanged: _onBrightnessChanged,
                                        onChangeEnd: (value) {
                                          _debounce?.cancel();
                                          _debounce = null;
                                          unawaited(
                                            _pushBrightness(
                                              level: value.round(),
                                            ),
                                          );
                                        },
                                      ),
                                    ),
                                    Icon(
                                      Icons.brightness_high,
                                      size: 22,
                                      color: scheme.onSurfaceVariant,
                                    ),
                                  ],
                                ),
                                const SizedBox(height: 4),
                                Wrap(
                                  spacing: 8,
                                  runSpacing: 8,
                                  children: [
                                    for (final preset in _presets)
                                      Semantics(
                                        label:
                                            'Set brightness to $preset percent',
                                        selected: _brightness == preset,
                                        button: true,
                                        child: ExcludeSemantics(
                                          child: ChoiceChip(
                                            label: Text('$preset%'),
                                            selected: _brightness == preset,
                                            onSelected: (_) =>
                                                _setBrightnessPreset(preset),
                                          ),
                                        ),
                                      ),
                                  ],
                                ),
                                if (!online) ...[
                                  const SizedBox(height: 10),
                                  const _ControlHint(
                                    icon: Icons.cloud_done_outlined,
                                    text:
                                        'Saved on the server; applies when this '
                                        'matrix reconnects.',
                                  ),
                                ],
                              ],
                            ),
                          ),
                          const SizedBox(height: LeditSpace.md),
                          _ControlCard(
                            icon: Icons.layers_outlined,
                            title: 'Content',
                            subtitle:
                                'Shows: ${formatDeviceBinding(device, scenes: scenes)}',
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                if (largeText) ...[
                                  playlistButton,
                                  const SizedBox(height: 10),
                                  sceneButton,
                                ] else
                                  Row(
                                    children: [
                                      Expanded(child: playlistButton),
                                      const SizedBox(width: 10),
                                      Expanded(child: sceneButton),
                                    ],
                                  ),
                                if (!online) ...[
                                  const SizedBox(height: 10),
                                  const _ControlHint(
                                    icon: Icons.cloud_done_outlined,
                                    text:
                                        'Selection is saved on the server; '
                                        'applies when this matrix reconnects.',
                                  ),
                                ],
                              ],
                            ),
                          ),
                          const SizedBox(height: LeditSpace.md),
                          _ControlCard(
                            icon: Icons.tune_rounded,
                            title: 'Wall feed',
                            subtitle: 'Controls all matrices',
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                Wrap(
                                  spacing: 8,
                                  runSpacing: 8,
                                  children: [
                                    FilledButton.tonalIcon(
                                      onPressed: busyTransport
                                          ? null
                                          : () => _transport(
                                              paused ? 'resume' : 'pause',
                                              (api) => paused
                                                  ? api.feedResume()
                                                  : api.feedPause(),
                                            ),
                                      icon:
                                          _transportPending ==
                                              (paused ? 'resume' : 'pause')
                                          ? const SizedBox(
                                              width: 16,
                                              height: 16,
                                              child: CircularProgressIndicator(
                                                strokeWidth: 2,
                                              ),
                                            )
                                          : Icon(
                                              paused
                                                  ? Icons.play_arrow
                                                  : Icons.pause,
                                            ),
                                      label: Text(paused ? 'Resume' : 'Pause'),
                                    ),
                                    OutlinedButton.icon(
                                      onPressed: busyTransport
                                          ? null
                                          : () => _transport(
                                              'next',
                                              (api) => api.feedNext(),
                                            ),
                                      icon: _transportPending == 'next'
                                          ? const SizedBox(
                                              width: 16,
                                              height: 16,
                                              child: CircularProgressIndicator(
                                                strokeWidth: 2,
                                              ),
                                            )
                                          : const Icon(Icons.skip_next),
                                      label: const Text('Next'),
                                    ),
                                  ],
                                ),
                                if (!online) ...[
                                  const SizedBox(height: 10),
                                  const _ControlHint(
                                    icon: Icons.public_rounded,
                                    text:
                                        'Wall-wide controls stay available '
                                        'while this matrix is offline.',
                                  ),
                                ],
                              ],
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ],
            );
          },
        ),
      ),
    );
  }
}

class _ControlCard extends StatelessWidget {
  const _ControlCard({
    required this.icon,
    required this.title,
    required this.child,
    this.subtitle,
    this.trailing,
  });

  final IconData icon;
  final String title;
  final String? subtitle;
  final Widget? trailing;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Card(
      child: Padding(
        padding: const EdgeInsets.all(LeditSpace.lg),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Icon(icon, size: 20, color: scheme.primary),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(title, style: theme.textTheme.titleMedium),
                ),
                ?trailing,
              ],
            ),
            if (subtitle != null) ...[
              const SizedBox(height: 4),
              Text(
                subtitle!,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
              ),
            ],
            const SizedBox(height: 12),
            child,
          ],
        ),
      ),
    );
  }
}

/// Compact status row shown while a matrix is stale or offline.
class _ReconnectNote extends StatelessWidget {
  const _ReconnectNote({required this.canReceiveMessages});

  final bool canReceiveMessages;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final message = canReceiveMessages
        ? 'Changes are saved and applied when this matrix reconnects. '
              'Priority messages are queued for the chosen duration.'
        : 'Changes are saved and applied when this matrix reconnects. '
              'Priority messages need a live connection and are unavailable '
              'until it reconnects.';
    return Semantics(
      container: true,
      liveRegion: true,
      label: message,
      child: ExcludeSemantics(
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Icon(Icons.info_outline, size: 15, color: scheme.onSurfaceVariant),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                message,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Per-control note under saved controls when a matrix is offline.
class _ControlHint extends StatelessWidget {
  const _ControlHint({required this.icon, required this.text});

  final IconData icon;
  final String text;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Semantics(
      container: true,
      label: text,
      child: ExcludeSemantics(
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Icon(icon, size: 15, color: scheme.onSurfaceVariant),
            const SizedBox(width: 6),
            Expanded(
              child: Text(
                text,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: scheme.onSurfaceVariant,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
