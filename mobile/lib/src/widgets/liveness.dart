import 'package:flutter/material.dart';

import '../models.dart';
import '../theme.dart';

/// One interpretation of a device's liveness for every screen.
///
/// The server's `liveness` string is `alive`, `stale` or `never`, and `online`
/// is the convenience flag for `alive`. Both the dashboard card and the device
/// header read this so the label and color never disagree.
enum LivenessState { online, stale, offline }

@immutable
class LivenessStatus {
  const LivenessStatus({
    required this.state,
    required this.label,
    required this.color,
    required this.container,
  });

  final LivenessState state;
  final String label;
  final Color color;
  final Color container;

  bool get online => state == LivenessState.online;

  /// Resolves the device verdict against the active theme's palette.
  static LivenessStatus ofDevice(Device device, LeditColors colors) {
    if (device.online || device.liveness == 'alive') {
      return LivenessStatus(
        state: LivenessState.online,
        label: 'Online',
        color: colors.online,
        container: colors.onlineContainer,
      );
    }
    if (device.liveness == 'stale') {
      return LivenessStatus(
        state: LivenessState.stale,
        label: 'Stale',
        color: colors.stale,
        container: colors.staleContainer,
      );
    }
    return LivenessStatus(
      state: LivenessState.offline,
      label: 'Offline',
      color: colors.offline,
      container: colors.offlineContainer,
    );
  }
}

/// Compact pill showing whether a device is reporting in.
class LivenessChip extends StatelessWidget {
  const LivenessChip({super.key, required this.device});

  final Device device;

  @override
  Widget build(BuildContext context) {
    final status = LivenessStatus.ofDevice(device, LeditColors.of(context));
    final theme = Theme.of(context);
    return Semantics(
      label: 'Status: ${status.label}',
      container: true,
      child: ExcludeSemantics(
        child: MediaQuery.withClampedTextScaling(
          maxScaleFactor: 1.3,
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            decoration: BoxDecoration(
              color: status.container,
              borderRadius: BorderRadius.circular(999),
              border: Border.all(
                color: status.color.withValues(alpha: 0.35),
              ),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Container(
                  width: 8,
                  height: 8,
                  decoration: BoxDecoration(
                    color: status.color,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 6),
                Text(
                  status.label,
                  style: theme.textTheme.labelMedium?.copyWith(
                    color: status.color,
                    fontWeight: FontWeight.w700,
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
