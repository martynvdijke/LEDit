import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api_client.dart';
import '../models.dart';
import '../state.dart';
import '../theme.dart';
import '../widgets/dialogs.dart';
import '../widgets/liveness.dart';
import '../widgets/matrix_preview.dart';
import '../widgets/message_banner.dart';
import 'device_screen.dart';
import 'settings_screen.dart';

/// Fleet overview: every device with its liveness, live preview and the
/// wall-wide transport controls.
///
/// One column on phones, two on small tablets and three on wide screens, with
/// the content capped at 1100dp so landscape and tablets stay comfortable.
class DashboardScreen extends ConsumerStatefulWidget {
  const DashboardScreen({super.key});

  @override
  ConsumerState<DashboardScreen> createState() => _DashboardScreenState();
}

class _DashboardScreenState extends ConsumerState<DashboardScreen> {
  final _search = TextEditingController();
  final _searchFocus = FocusNode();
  bool _refreshing = false;

  @override
  void dispose() {
    _search.dispose();
    _searchFocus.dispose();
    super.dispose();
  }

  Future<void> _refresh() async {
    if (_refreshing) return;
    setState(() => _refreshing = true);
    try {
      await refreshServerState(ref);
    } catch (error) {
      if (!mounted) return;
      // An expired credential navigates to onboarding and shows its own
      // notice; list failures are already rendered by the error panel.
      if (error is ApiException && error.isAuthFailure) return;
      if (!ref.read(devicesProvider).hasError) {
        showLeditSnackBar(context, friendlyError(error));
      }
    } finally {
      if (mounted) setState(() => _refreshing = false);
    }
  }

  Future<void> _signOut() async {
    final session = ref.read(sessionControllerProvider).value;
    final host = session == null
        ? null
        : Uri.tryParse(session.baseUrl)?.host ?? session.baseUrl;
    final confirmed = await confirmSignOut(context, host: host);
    if (!confirmed) return;
    await ref.read(sessionControllerProvider.notifier).signOut();
  }

  void _cycleTheme() {
    final current = ref.read(themeControllerProvider);
    final next = switch (current) {
      ThemeMode.system => ThemeMode.light,
      ThemeMode.light => ThemeMode.dark,
      ThemeMode.dark => ThemeMode.system,
    };
    unawaited(ref.read(themeControllerProvider.notifier).setMode(next));
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final session = ref.watch(sessionControllerProvider).value;
    final devices = ref.watch(devicesProvider);
    final themeMode = ref.watch(themeControllerProvider);
    final textScale = MediaQuery.textScalerOf(context)
        .scale(1.0)
        .clamp(1.0, 2.0);
    final toolbarHeight = 56.0 + (textScale - 1.0) * 36.0;
    final host = session == null
        ? ''
        : Uri.tryParse(session.baseUrl)?.host ?? session.baseUrl;

    return Scaffold(
      appBar: AppBar(
        toolbarHeight: toolbarHeight,
        title: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            ClipRRect(
              borderRadius: BorderRadius.circular(8),
              child: Image.asset(
                'assets/brand/ledit-mark.png',
                width: 30,
                height: 30,
                filterQuality: FilterQuality.medium,
              ),
            ),
            const SizedBox(width: 10),
            Flexible(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  const Text('LEDit'),
                  if (host.isNotEmpty)
                    Text(
                      host,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: theme.textTheme.labelSmall?.copyWith(
                        color: theme.colorScheme.onSurfaceVariant,
                        fontFamily: null,
                      ),
                    ),
                ],
              ),
            ),
          ],
        ),
        actions: [
          IconButton(
            tooltip: _refreshing ? 'Refreshing…' : 'Refresh',
            onPressed: _refreshing ? null : _refresh,
            icon: _refreshing
                ? SizedBox(
                    width: 20,
                    height: 20,
                    child: CircularProgressIndicator(
                      strokeWidth: 2.2,
                      color: theme.colorScheme.onSurfaceVariant,
                    ),
                  )
                : const Icon(Icons.refresh),
          ),
          IconButton(
            tooltip: 'Appearance: ${themeModeLabel(themeMode)}',
            onPressed: _cycleTheme,
            icon: Icon(themeModeIcon(themeMode)),
          ),
          IconButton(
            tooltip: 'Settings',
            onPressed: () {
              _searchFocus.unfocus();
              SettingsScreen.open(context);
            },
            icon: const Icon(Icons.settings_outlined),
          ),
          PopupMenuButton<String>(
            tooltip: 'More options',
            icon: const Icon(Icons.more_vert),
            onSelected: (value) {
              if (value == 'sign-out') unawaited(_signOut());
            },
            itemBuilder: (context) => const [
              PopupMenuItem(
                value: 'sign-out',
                child: Row(
                  children: [
                    Icon(Icons.logout, size: 20),
                    SizedBox(width: 12),
                    Text('Sign out'),
                  ],
                ),
              ),
            ],
          ),
        ],
      ),
      body: RefreshIndicator(
        onRefresh: _refresh,
        child: devices.when(
          loading: () => const _DashboardSkeleton(),
          error: (error, _) => _ScrollablePanel(
            child: _StatePanel(
              icon: Icons.cloud_off_outlined,
              title: 'Couldn’t load your matrices',
              message: friendlyError(error),
              actionLabel: 'Retry',
              onAction: () {
                ref.invalidate(devicesProvider);
                ref.invalidate(feedStatusProvider);
              },
            ),
          ),
          data: (list) => _buildFleet(context, list),
        ),
      ),
    );
  }

  Widget _buildFleet(BuildContext context, List<Device> devices) {
    if (devices.isEmpty) {
      return _ScrollablePanel(
        child: _StatePanel(
          icon: Icons.grid_off_outlined,
          title: 'No matrices yet',
          message:
              'Add a device on the LEDit web dashboard and it will show up '
              'here automatically.',
          actionLabel: 'Refresh',
          onAction: _refresh,
        ),
      );
    }

    final query = _search.text.trim().toLowerCase();
    final filtered = query.isEmpty
        ? devices
        : devices
              .where(
                (d) =>
                    d.name.toLowerCase().contains(query) ||
                    d.playlistName.toLowerCase().contains(query) ||
                    d.groupName.toLowerCase().contains(query),
              )
              .toList(growable: false);
    final onlineCount = devices.where((d) => d.online).length;
    final showSearch = devices.length > 4;

    return LayoutBuilder(
      builder: (context, constraints) {
        final screenWidth = constraints.maxWidth;
        final horizontal = screenWidth >= 720 ? 24.0 : 14.0;
        final available = math.min(screenWidth - horizontal * 2, 1100.0);
        final columns = available >= 900
            ? 3
            : available >= 600
            ? 2
            : 1;
        const gap = 12.0;
        final tileWidth = (available - gap * (columns - 1)) / columns;

        return ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: EdgeInsets.only(top: 8, bottom: 32),
          children: [
            Center(
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 1100),
                child: Padding(
                  padding: EdgeInsets.symmetric(horizontal: horizontal),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      const _WallControls(),
                      const SizedBox(height: LeditSpace.xl),
                      Wrap(
                        crossAxisAlignment: WrapCrossAlignment.center,
                        spacing: 10,
                        runSpacing: 6,
                        children: [
                          Text(
                            'Matrices',
                            style: Theme.of(context).textTheme.titleLarge,
                          ),
                          _CountBadge(
                            text: onlineCount == devices.length
                                ? '${devices.length} online'
                                : '$onlineCount of ${devices.length} online',
                          ),
                        ],
                      ),
                      if (showSearch) ...[
                        const SizedBox(height: LeditSpace.md),
                        TextField(
                          controller: _search,
                          focusNode: _searchFocus,
                          onChanged: (_) => setState(() {}),
                          textInputAction: TextInputAction.search,
                          decoration: InputDecoration(
                            hintText: 'Search by name, playlist or room',
                            hintMaxLines: 2,
                            prefixIcon: const Icon(Icons.search),
                            suffixIcon: _search.text.isEmpty
                                ? null
                                : IconButton(
                                    tooltip: 'Clear search',
                                    icon: const Icon(Icons.close),
                                    onPressed: () {
                                      _search.clear();
                                      _searchFocus.unfocus();
                                      setState(() {});
                                    },
                                  ),
                            isDense: true,
                            contentPadding: const EdgeInsets.symmetric(
                              horizontal: 14,
                              vertical: 12,
                            ),
                          ),
                        ),
                      ],
                      const SizedBox(height: LeditSpace.md),
                      if (filtered.isEmpty)
                        _InlineEmptySearch(
                          query: _search.text.trim(),
                          onClear: () {
                            _search.clear();
                            _searchFocus.unfocus();
                            setState(() {});
                          },
                        )
                      else
                        Wrap(
                          spacing: gap,
                          runSpacing: gap,
                          children: [
                            for (final device in filtered)
                              SizedBox(
                                width: tileWidth,
                                child: _DeviceCard(device: device),
                              ),
                          ],
                        ),
                    ],
                  ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }
}

class _CountBadge extends StatelessWidget {
  const _CountBadge({required this.text});

  final String text;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      decoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerHigh,
        borderRadius: BorderRadius.circular(999),
        border: Border.all(color: theme.colorScheme.outlineVariant),
      ),
      child: Text(
        text,
        style: theme.textTheme.labelMedium?.copyWith(
          color: theme.colorScheme.onSurfaceVariant,
        ),
      ),
    );
  }
}

class _InlineEmptySearch extends StatelessWidget {
  const _InlineEmptySearch({required this.query, required this.onClear});

  final String query;
  final VoidCallback onClear;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 20),
      decoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerLow,
        borderRadius: BorderRadius.circular(18),
        border: Border.all(color: theme.colorScheme.outlineVariant),
      ),
      child: Column(
        children: [
          Icon(
            Icons.search_off,
            size: 32,
            color: theme.colorScheme.onSurfaceVariant,
          ),
          const SizedBox(height: 10),
          Text(
            'No matrices match “$query”',
            style: theme.textTheme.titleMedium,
            textAlign: TextAlign.center,
          ),
          const SizedBox(height: 4),
          Text(
            'Try a device name, playlist or room.',
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
            textAlign: TextAlign.center,
          ),
          const SizedBox(height: 12),
          TextButton(onPressed: onClear, child: const Text('Clear search')),
        ],
      ),
    );
  }
}

/// Keeps a state panel scrollable so pull-to-refresh keeps working on empty
/// and error screens.
class _ScrollablePanel extends StatelessWidget {
  const _ScrollablePanel({required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    return ListView(
      physics: const AlwaysScrollableScrollPhysics(),
      padding: const EdgeInsets.fromLTRB(24, 0, 24, 32),
      children: [
        SizedBox(
          height: math.max(MediaQuery.sizeOf(context).height - 220, 320),
          child: Center(child: child),
        ),
      ],
    );
  }
}

class _StatePanel extends StatelessWidget {
  const _StatePanel({
    required this.icon,
    required this.title,
    required this.message,
    this.actionLabel,
    this.onAction,
  });

  final IconData icon;
  final String title;
  final String message;
  final String? actionLabel;
  final VoidCallback? onAction;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return ConstrainedBox(
      constraints: const BoxConstraints(maxWidth: 380),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 64,
            height: 64,
            decoration: BoxDecoration(
              color: theme.colorScheme.surfaceContainerHigh,
              shape: BoxShape.circle,
              border: Border.all(color: theme.colorScheme.outlineVariant),
            ),
            child: Icon(
              icon,
              size: 30,
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
          const SizedBox(height: 16),
          Text(
            title,
            style: theme.textTheme.titleLarge,
            textAlign: TextAlign.center,
          ),
          const SizedBox(height: 8),
          Text(
            message,
            textAlign: TextAlign.center,
            style: theme.textTheme.bodyMedium?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
          if (actionLabel != null && onAction != null) ...[
            const SizedBox(height: 20),
            FilledButton.tonalIcon(
              onPressed: onAction,
              icon: const Icon(Icons.refresh),
              label: Text(actionLabel!),
            ),
          ],
        ],
      ),
    );
  }
}

class _DashboardSkeleton extends StatelessWidget {
  const _DashboardSkeleton();

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final block = scheme.surfaceContainerHigh.withValues(alpha: 0.7);
    Widget bar(double width, double height) => Container(
      width: width,
      height: height,
      decoration: BoxDecoration(
        color: block,
        borderRadius: BorderRadius.circular(8),
      ),
    );

    return Semantics(
      label: 'Loading devices',
      liveRegion: true,
      child: ExcludeSemantics(
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: const EdgeInsets.all(14),
          children: [
            Container(
              height: 148,
              decoration: BoxDecoration(
                color: scheme.surfaceContainerLow,
                borderRadius: BorderRadius.circular(18),
                border: Border.all(color: scheme.outlineVariant),
              ),
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  bar(120, 18),
                  const SizedBox(height: 12),
                  bar(220, 12),
                  const Spacer(),
                  bar(180, 38),
                ],
              ),
            ),
            const SizedBox(height: 20),
            for (var i = 0; i < 2; i++) ...[
              Container(
                padding: const EdgeInsets.all(14),
                decoration: BoxDecoration(
                  color: scheme.surfaceContainerLow,
                  borderRadius: BorderRadius.circular(18),
                  border: Border.all(color: scheme.outlineVariant),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(children: [bar(150, 18), const Spacer(), bar(70, 24)]),
                    const SizedBox(height: 10),
                    bar(200, 12),
                    const SizedBox(height: 12),
                    AspectRatio(
                      aspectRatio: 2,
                      child: Container(
                        decoration: BoxDecoration(
                          color: scheme.surfaceContainerHigh,
                          borderRadius: BorderRadius.circular(14),
                        ),
                      ),
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 12),
            ],
          ],
        ),
      ),
    );
  }
}

/// Wall-wide feed transport: pause/resume and skip to the next source.
class _WallControls extends ConsumerStatefulWidget {
  const _WallControls();

  @override
  ConsumerState<_WallControls> createState() => _WallControlsState();
}

class _WallControlsState extends ConsumerState<_WallControls> {
  String? _pending;

  Future<void> _run(
    String key,
    Future<void> Function(LeditApi api) action,
  ) async {
    final api = ref.read(apiProvider);
    if (api == null || _pending != null) return;
    setState(() => _pending = key);
    try {
      await action(api);
      await refreshServerState(ref);
    } catch (error) {
      if (mounted) showLeditSnackBar(context, friendlyError(error));
    } finally {
      if (mounted) setState(() => _pending = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final feed = ref.watch(feedStatusProvider);
    final status = feed.value;
    final paused = status?.paused ?? false;
    final busy = _pending != null;
    final String statusLabel;
    final Color statusColor;
    final Color statusBackground;
    if (feed.hasError) {
      statusLabel = 'Unavailable';
      statusColor = theme.colorScheme.onSurfaceVariant;
      statusBackground = scheme.surfaceContainerHighest;
    } else if (paused) {
      statusLabel = 'Paused';
      statusColor = LeditColors.of(context).stale;
      statusBackground = LeditColors.of(context).staleContainer;
    } else {
      statusLabel = status == null ? 'Checking…' : 'Running';
      statusColor = LeditColors.of(context).online;
      statusBackground = LeditColors.of(context).onlineContainer;
    }

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(LeditSpace.lg),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(Icons.playlist_play_rounded, color: scheme.primary),
                const SizedBox(width: 8),
                Expanded(
                  child: Text('Wall feed', style: theme.textTheme.titleMedium),
                ),
                Semantics(
                  container: true,
                  label: 'Wall feed status: $statusLabel',
                  child: ExcludeSemantics(
                    child: Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 10,
                        vertical: 5,
                      ),
                      decoration: BoxDecoration(
                        color: statusBackground,
                        borderRadius: BorderRadius.circular(999),
                        border: Border.all(
                          color: statusColor.withValues(alpha: 0.35),
                        ),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Container(
                            width: 7,
                            height: 7,
                            decoration: BoxDecoration(
                              color: statusColor,
                              shape: BoxShape.circle,
                            ),
                          ),
                          const SizedBox(width: 6),
                          Text(
                            statusLabel,
                            style: theme.textTheme.labelMedium?.copyWith(
                              color: statusColor,
                              fontWeight: FontWeight.w700,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: LeditSpace.md),
            _FeedLine(label: 'Now', value: status?.current ?? '—'),
            const SizedBox(height: 6),
            _FeedLine(label: 'Next', value: status?.next ?? '—'),
            const SizedBox(height: LeditSpace.lg),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                FilledButton.icon(
                  onPressed: busy
                      ? null
                      : () => _run(
                          paused ? 'resume' : 'pause',
                          (a) => paused ? a.feedResume() : a.feedPause(),
                        ),
                  icon: _pending == (paused ? 'resume' : 'pause')
                      ? SizedBox(
                          width: 16,
                          height: 16,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: scheme.onPrimary,
                          ),
                        )
                      : Icon(paused ? Icons.play_arrow : Icons.pause),
                  label: Text(paused ? 'Resume' : 'Pause'),
                ),
                OutlinedButton.icon(
                  onPressed: busy
                      ? null
                      : () => _run('next', (a) => a.feedNext()),
                  icon: _pending == 'next'
                      ? SizedBox(
                          width: 16,
                          height: 16,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: scheme.onSurface,
                          ),
                        )
                      : const Icon(Icons.skip_next),
                  label: const Text('Next'),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _FeedLine extends StatelessWidget {
  const _FeedLine({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Semantics(
      container: true,
      label: '$label: $value',
      child: ExcludeSemantics(
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            ConstrainedBox(
              constraints: const BoxConstraints(minWidth: 46),
              child: Padding(
                padding: const EdgeInsets.only(right: 8),
                child: Text(
                  label,
                  style: theme.textTheme.labelMedium?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
              ),
            ),
            Expanded(
              child: Text(
                value,
                style: theme.textTheme.bodyMedium?.copyWith(
                  fontWeight: FontWeight.w500,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _DeviceCard extends ConsumerWidget {
  const _DeviceCard({required this.device});

  final Device device;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final frame = ref.watch(devicePreviewProvider(device.id));
    final scenes = ref.watch(scenesProvider).value ?? const <SceneInfo>[];
    final notification = frame.value?.isNotification == true
        ? frame.value?.notificationText
        : null;
    final liveness = LivenessStatus.ofDevice(device, LeditColors.of(context));
    final binding = _binding(device, scenes);
    final largeText = isLargeTextScale(context);
    final placeholder = liveness.state == LivenessState.online
        ? 'Waiting for frame…'
        : liveness.state == LivenessState.stale
        ? 'Stale — waiting for the device'
        : 'Device offline';

    void open() {
      // Do not carry the search field's focus (and keyboard) onto the pushed
      // route or back onto the dashboard when the route pops.
      FocusManager.instance.primaryFocus?.unfocus();
      Navigator.of(context).push(
        MaterialPageRoute<void>(builder: (_) => DeviceScreen(device: device)),
      );
    }

    return Semantics(
      button: true,
      label:
          '${device.name}, ${liveness.label}, ${device.width} by '
          '${device.height}, ${binding.label}',
      onTap: open,
      child: ExcludeSemantics(
        child: Card(
          child: InkWell(
            onTap: open,
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              device.name,
                              style: theme.textTheme.titleMedium,
                            ),
                            if (device.groupName.isNotEmpty) ...[
                              const SizedBox(height: 2),
                              Text(
                                device.groupName,
                                style: theme.textTheme.bodySmall?.copyWith(
                                  color: scheme.onSurfaceVariant,
                                ),
                              ),
                            ],
                          ],
                        ),
                      ),
                      const SizedBox(width: 8),
                      LivenessChip(device: device),
                    ],
                  ),
                  const SizedBox(height: 8),
                  Builder(
                    builder: (context) {
                      final size = Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            Icons.aspect_ratio,
                            size: 15,
                            color: scheme.onSurfaceVariant,
                          ),
                          const SizedBox(width: 5),
                          Text(
                            '${device.width}×${device.height}',
                            style: theme.textTheme.bodySmall?.copyWith(
                              color: scheme.onSurfaceVariant,
                              fontFeatures: const [
                                FontFeature.tabularFigures(),
                              ],
                            ),
                          ),
                        ],
                      );
                      final bindingText = Text(
                        binding.label,
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: scheme.onSurfaceVariant,
                        ),
                      );
                      if (largeText) {
                        return Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            size,
                            const SizedBox(height: 4),
                            Row(
                              children: [
                                Icon(
                                  binding.icon,
                                  size: 15,
                                  color: scheme.onSurfaceVariant,
                                ),
                                const SizedBox(width: 5),
                                Expanded(child: bindingText),
                              ],
                            ),
                          ],
                        );
                      }
                      return Row(
                        children: [
                          size,
                          Padding(
                            padding: const EdgeInsets.symmetric(horizontal: 6),
                            child: Text(
                              '·',
                              style: theme.textTheme.bodySmall?.copyWith(
                                color: scheme.onSurfaceVariant,
                              ),
                            ),
                          ),
                          Icon(
                            binding.icon,
                            size: 15,
                            color: scheme.onSurfaceVariant,
                          ),
                          const SizedBox(width: 5),
                          Expanded(child: bindingText),
                        ],
                      );
                    },
                  ),
                  const SizedBox(height: 12),
                  Center(
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(maxHeight: 240),
                      child: MatrixPreview(
                        width: device.width,
                        height: device.height,
                        png: frame.value?.png,
                        notification: notification,
                        status: placeholder,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  static ({IconData icon, String label}) _binding(
    Device device,
    List<SceneInfo> scenes,
  ) {
    final mode = device.contentMode.trim().toLowerCase();
    final icon = switch (mode) {
      'playlist' => Icons.queue_music,
      'scheduled' => Icons.schedule,
      'scene' => Icons.theater_comedy_outlined,
      'image' => Icons.image_outlined,
      _ => Icons.sync,
    };
    return (icon: icon, label: formatDeviceBinding(device, scenes: scenes));
  }
}
