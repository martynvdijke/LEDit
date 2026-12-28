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
final playlistOptionsProvider = FutureProvider<List<PickerOption>>(
  (ref) async {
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
  },
  retry: noAutoRetry,
);

/// Enabled scenes offered by the device screen's scene picker.
final sceneOptionsProvider = FutureProvider<List<PickerOption>>(
  (ref) async {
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
  },
  retry: noAutoRetry,
);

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
      if (mounted) setState(() => _confirmedBrightness = target);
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

  Future<void> _select(String target, String label, String deviceName) async {
    final api = ref.read(apiProvider);
    if (api == null) return;
    try {
      await api.select(widget.device.id, target);
      await refreshServerState(ref);
      _snack('$label is now showing on $deviceName.');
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
    await _select(chosen.target, chosen.label, device.name);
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
      emptyHint: 'Create a scene on the LEDit web dashboard, then pick it here.',
      icon: Icons.theater_comedy_outlined,
    );
    if (chosen == null || !mounted) return;
    setState(() => _selectingKind = 'scene');
    await _select(chosen.target, chosen.label, device.name);
    if (mounted) setState(() => _selectingKind = null);
  }

  Future<void> _openComposer(Device device) async {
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
          _snack(message);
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
    final device = ref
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

    return Scaffold(
      appBar: AppBar(
        title: Text(
          device.name,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        ),
        actions: [
          IconButton(
            tooltip: 'Compose priority message',
            onPressed: () => _openComposer(device),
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
                                notification:
                                    preview?.isNotification == true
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
                          Row(
                            children: [
                              LivenessChip(device: device),
                              const SizedBox(width: 8),
                              Expanded(
                                child: Align(
                                  alignment: Alignment.centerRight,
                                  child: Container(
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
                                          child: MediaQuery.withClampedTextScaling(
                                            maxScaleFactor: 1.3,
                                            child: Text(
                                              source,
                                              maxLines: 1,
                                              overflow: TextOverflow.ellipsis,
                                              style: theme.textTheme.labelMedium
                                                  ?.copyWith(
                                                    color:
                                                        scheme.onSurfaceVariant,
                                                  ),
                                            ),
                                          ),
                                        ),
                                      ],
                                    ),
                                  ),
                                ),
                              ),
                            ],
                          ),
                          if (!liveness.online) ...[
                            const SizedBox(height: LeditSpace.sm),
                            Row(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Icon(
                                  Icons.info_outline,
                                  size: 15,
                                  color: scheme.onSurfaceVariant,
                                ),
                                const SizedBox(width: 6),
                                Expanded(
                                  child: Text(
                                    'Changes are saved and applied when this '
                                    'matrix reconnects.',
                                    style: theme.textTheme.bodySmall?.copyWith(
                                      color: scheme.onSurfaceVariant,
                                    ),
                                  ),
                                ),
                              ],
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
                                        label: 'Set brightness to $preset percent',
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
                              ],
                            ),
                          ),
                          const SizedBox(height: LeditSpace.md),
                          _ControlCard(
                            icon: Icons.layers_outlined,
                            title: 'Content',
                            subtitle:
                                'Shows: ${formatDeviceBinding(device, scenes: scenes)}',
                            child: Row(
                              children: [
                                Expanded(
                                  child: FilledButton.tonalIcon(
                                    onPressed: busySelect
                                        ? null
                                        : () => _openPlaylistPicker(device),
                                    icon: _selectingKind == 'playlist'
                                        ? const SizedBox(
                                            width: 16,
                                            height: 16,
                                            child: CircularProgressIndicator(
                                              strokeWidth: 2,
                                            ),
                                          )
                                        : const Icon(Icons.queue_music),
                                    label: const Text('Playlist'),
                                  ),
                                ),
                                const SizedBox(width: 10),
                                Expanded(
                                  child: FilledButton.tonalIcon(
                                    onPressed: busySelect
                                        ? null
                                        : () => _openScenePicker(device),
                                    icon: _selectingKind == 'scene'
                                        ? const SizedBox(
                                            width: 16,
                                            height: 16,
                                            child: CircularProgressIndicator(
                                              strokeWidth: 2,
                                            ),
                                          )
                                        : const Icon(Icons.theater_comedy_outlined),
                                    label: const Text('Scene'),
                                  ),
                                ),
                              ],
                            ),
                          ),
                          const SizedBox(height: LeditSpace.md),
                          _ControlCard(
                            icon: Icons.tune_rounded,
                            title: 'Wall feed',
                            subtitle: 'Controls all matrices',
                            child: Wrap(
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
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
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
