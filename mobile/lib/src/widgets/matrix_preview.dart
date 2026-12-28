import 'dart:typed_data';

import 'package:flutter/material.dart';

import '../theme.dart';

/// Renders a matrix frame at its true pixel ratio with no smoothing, so the
/// LEDs stay crisp and the aspect ratio matches the physical panel.
///
/// The panel itself is always dark, in both app themes: it is a lit LED
/// matrix, not a themed surface.
class MatrixPreview extends StatelessWidget {
  const MatrixPreview({
    super.key,
    required this.width,
    required this.height,
    this.png,
    this.notification,
    this.status = '',
  });

  final int width;
  final int height;
  final List<int>? png;

  /// Notification text currently held on the matrix, if any.
  final String? notification;

  /// Fallback label (e.g. "waiting for frame").
  final String status;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final colors = LeditColors.of(context);
    final rows = height > 0 ? height : 32;
    final cols = width > 0 ? width : 64;
    final hasFrame = png != null && png!.isNotEmpty;
    final placeholder = status.isEmpty ? 'Waiting for frame…' : status;
    final semanticLabel = hasFrame
        ? 'Live matrix preview'
        : 'Matrix preview, $placeholder';

    return Semantics(
      label: semanticLabel,
      image: true,
      container: true,
      child: ExcludeSemantics(
        child: AspectRatio(
          aspectRatio: cols / rows,
          child: DecoratedBox(
            decoration: BoxDecoration(
              color: colors.previewBackground,
              borderRadius: BorderRadius.circular(14),
              border: Border.all(color: scheme.outlineVariant),
            ),
            child: ClipRRect(
              borderRadius: BorderRadius.circular(13),
              child: Stack(
                fit: StackFit.expand,
                children: [
                  if (hasFrame)
                    Image.memory(
                      Uint8List.fromList(png!),
                      fit: BoxFit.fill,
                      filterQuality: FilterQuality.none,
                      gaplessPlayback: true,
                      semanticLabel: 'Live matrix frame',
                    )
                  else
                    Center(
                      child: Padding(
                        padding: const EdgeInsets.all(12),
                        // Wide/short panels leave very little height: scale the
                        // whole placeholder down instead of overflowing or
                        // hiding the status label.
                        child: FittedBox(
                          fit: BoxFit.scaleDown,
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(
                                Icons.grid_on_rounded,
                                size: 22,
                                color: colors.previewMuted.withValues(
                                  alpha: 0.7,
                                ),
                              ),
                              const SizedBox(height: 8),
                              Text(
                                placeholder,
                                maxLines: 1,
                                softWrap: false,
                                style: theme.textTheme.bodySmall?.copyWith(
                                  color: colors.previewMuted,
                                ),
                                textAlign: TextAlign.center,
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  if (notification != null && notification!.isNotEmpty)
                    Align(
                      alignment: Alignment.bottomCenter,
                      child: Container(
                        width: double.infinity,
                        color: Colors.black.withValues(alpha: 0.72),
                        padding: const EdgeInsets.symmetric(
                          horizontal: 10,
                          vertical: 6,
                        ),
                        child: Text(
                          notification!,
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.labelMedium?.copyWith(
                            color: colors.previewForeground,
                          ),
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
}
