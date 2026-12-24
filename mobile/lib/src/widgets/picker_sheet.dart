import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api_client.dart';

/// One row in a [PickerSheet]: a playlist or scene that can be activated.
class PickerOption {
  const PickerOption({
    required this.label,
    required this.subtitle,
    required this.target,
    this.selected = false,
  });

  final String label;
  final String subtitle;

  /// Selection grammar sent to `POST /api/devices/:id/select`.
  final String target;
  final bool selected;
}

/// Loads and presents a list of selectable server objects, handling loading,
/// empty and error states instead of throwing out of the sheet.
class PickerSheet extends ConsumerWidget {
  const PickerSheet({
    super.key,
    required this.title,
    required this.provider,
    required this.loadingLabel,
    required this.emptyTitle,
    required this.emptyHint,
    this.icon = Icons.layers_outlined,
    this.selectedTarget,
  });

  final String title;
  final FutureProvider<List<PickerOption>> provider;
  final String loadingLabel;
  final String emptyTitle;
  final String emptyHint;
  final IconData icon;

  /// [PickerOption.target] currently active on the device, if any.
  final String? selectedTarget;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final options = ref.watch(provider);
    final maxHeight = MediaQuery.sizeOf(context).height * 0.72;

    return SafeArea(
      top: false,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: maxHeight),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(20, 0, 8, 8),
              child: Row(
                children: [
                  Icon(icon, size: 22, color: theme.colorScheme.primary),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(title, style: theme.textTheme.titleLarge),
                  ),
                  IconButton(
                    tooltip: 'Close',
                    onPressed: () => Navigator.of(context).pop(),
                    icon: const Icon(Icons.close),
                  ),
                ],
              ),
            ),
            Flexible(
              child: options.when(
                loading: () => _Notice(
                  leading: const SizedBox(
                    width: 28,
                    height: 28,
                    child: CircularProgressIndicator(strokeWidth: 2.5),
                  ),
                  title: loadingLabel,
                ),
                error: (error, _) => _Notice(
                  icon: Icons.cloud_off_outlined,
                  title: 'Couldn’t load options',
                  message: friendlyError(error),
                  actionLabel: 'Retry',
                  onAction: () => ref.invalidate(provider),
                ),
                data: (list) {
                  if (list.isEmpty) {
                    return _Notice(
                      icon: Icons.inbox_outlined,
                      title: emptyTitle,
                      message: emptyHint,
                    );
                  }
                  return ListView.separated(
                    shrinkWrap: true,
                    padding: const EdgeInsets.fromLTRB(16, 4, 16, 20),
                    itemCount: list.length,
                    separatorBuilder: (_, _) => const SizedBox(height: 8),
                    itemBuilder: (context, index) {
                      final option = list[index];
                      final isSelected =
                          option.selected || option.target == selectedTarget;
                      return _OptionTile(
                        option: option,
                        selected: isSelected,
                        onTap: () => Navigator.of(context).pop(option),
                      );
                    },
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _OptionTile extends StatelessWidget {
  const _OptionTile({
    required this.option,
    required this.selected,
    required this.onTap,
  });

  final PickerOption option;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Semantics(
      button: true,
      selected: selected,
      label: '${option.label}, ${option.subtitle}',
      onTap: onTap,
      child: ExcludeSemantics(
        child: Material(
          color: selected
              ? scheme.primaryContainer.withValues(alpha: 0.55)
              : scheme.surfaceContainerHigh.withValues(alpha: 0.5),
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(14),
            side: BorderSide(
              color: selected
                  ? scheme.primary.withValues(alpha: 0.7)
                  : scheme.outlineVariant,
            ),
          ),
          clipBehavior: Clip.antiAlias,
          child: InkWell(
            onTap: onTap,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 14),
              child: Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          option.label,
                          style: theme.textTheme.titleMedium?.copyWith(
                            color: selected
                                ? scheme.onPrimaryContainer
                                : scheme.onSurface,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          option.subtitle,
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: selected
                                ? scheme.onPrimaryContainer.withValues(
                                    alpha: 0.85,
                                  )
                                : scheme.onSurfaceVariant,
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Icon(
                    selected
                        ? Icons.check_circle
                        : Icons.chevron_right_rounded,
                    color: selected ? scheme.primary : scheme.onSurfaceVariant,
                    size: selected ? 22 : 24,
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _Notice extends StatelessWidget {
  const _Notice({
    this.icon,
    this.leading,
    required this.title,
    this.message,
    this.actionLabel,
    this.onAction,
  });

  final IconData? icon;
  final Widget? leading;
  final String title;
  final String? message;
  final String? actionLabel;
  final VoidCallback? onAction;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(24, 20, 24, 32),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (leading != null)
            leading!
          else
            Icon(
              icon ?? Icons.info_outline,
              size: 36,
              color: theme.colorScheme.onSurfaceVariant,
            ),
          const SizedBox(height: 14),
          Text(
            title,
            style: theme.textTheme.titleMedium,
            textAlign: TextAlign.center,
          ),
          if (message != null) ...[
            const SizedBox(height: 6),
            Text(
              message!,
              style: theme.textTheme.bodyMedium?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
              textAlign: TextAlign.center,
            ),
          ],
          if (actionLabel != null && onAction != null) ...[
            const SizedBox(height: 16),
            FilledButton.tonal(onPressed: onAction, child: Text(actionLabel!)),
          ],
        ],
      ),
    );
  }
}

/// Opens the modal sheet and resolves with the chosen option, or null.
Future<PickerOption?> showPickerSheet(
  BuildContext context, {
  required String title,
  required FutureProvider<List<PickerOption>> provider,
  required String loadingLabel,
  required String emptyTitle,
  required String emptyHint,
  IconData icon = Icons.layers_outlined,
  String? selectedTarget,
}) {
  return showModalBottomSheet<PickerOption>(
    context: context,
    showDragHandle: true,
    isScrollControlled: true,
    useSafeArea: true,
    builder: (context) => PickerSheet(
      title: title,
      provider: provider,
      loadingLabel: loadingLabel,
      emptyTitle: emptyTitle,
      emptyHint: emptyHint,
      icon: icon,
      selectedTarget: selectedTarget,
    ),
  );
}
