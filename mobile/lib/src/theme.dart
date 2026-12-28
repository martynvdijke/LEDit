import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

/// Brand typography. Pixelify Sans is bundled in assets/fonts and used for
/// display and headline text so the app shares the LEDit matrix character.
const brandFontFamily = 'PixelifySans';

/// Brand ink (near-black with a green cast) and phosphor lime.
const brandInk = Color(0xFF050806);
const brandPhosphor = Color(0xFFB7FF35);

/// True when the text scale is large enough that controls which normally sit
/// side by side should stack instead of competing for the same row.
bool isLargeTextScale(BuildContext context) {
  final scaler = MediaQuery.textScalerOf(context);
  return scaler.scale(14) > 14 * 1.5;
}

/// Consistent spacing scale (logical pixels).
abstract final class LeditSpace {
  static const double xs = 4;
  static const double sm = 8;
  static const double md = 12;
  static const double lg = 16;
  static const double xl = 20;
  static const double xxl = 24;
  static const double huge = 32;
}

/// Semantic colors that the Material [ColorScheme] has no slot for.
@immutable
class LeditColors extends ThemeExtension<LeditColors> {
  const LeditColors({
    required this.online,
    required this.stale,
    required this.offline,
    required this.onlineContainer,
    required this.staleContainer,
    required this.offlineContainer,
    required this.previewBackground,
    required this.previewForeground,
    required this.previewMuted,
  });

  /// Liveness accent: phosphor lime in the dark theme, a deep leaf green in
  /// the light theme so contrast stays high on white cards.
  final Color online;
  final Color stale;
  final Color offline;
  final Color onlineContainer;
  final Color staleContainer;
  final Color offlineContainer;

  /// The LED panel is always a dark surface, in both themes.
  final Color previewBackground;
  final Color previewForeground;
  final Color previewMuted;

  static const _dark = LeditColors(
    online: Color(0xFFB7FF35),
    stale: Color(0xFFFFC857),
    offline: Color(0xFF8A9B86),
    onlineContainer: Color(0xFF1E3A05),
    staleContainer: Color(0xFF3C2D0B),
    offlineContainer: Color(0xFF1D2620),
    previewBackground: Color(0xFF020403),
    previewForeground: Color(0xFFF2F7EF),
    previewMuted: Color(0xFFB2C0AE),
  );

  static const _light = LeditColors(
    online: Color(0xFF3C6B00),
    stale: Color(0xFF8A5A00),
    offline: Color(0xFF5F6E5B),
    onlineContainer: Color(0xFFDCF5B3),
    staleContainer: Color(0xFFFFE6B0),
    offlineContainer: Color(0xFFE5ECE1),
    previewBackground: Color(0xFF020403),
    previewForeground: Color(0xFFF2F7EF),
    previewMuted: Color(0xFFB2C0AE),
  );

  static LeditColors dark() => _dark;
  static LeditColors light() => _light;

  /// Falls back to the palette matching the active brightness, so widgets
  /// still look right inside a plain `MaterialApp` (tests, previews).
  static LeditColors of(BuildContext context) {
    final extended = Theme.of(context).extension<LeditColors>();
    if (extended != null) return extended;
    return Theme.of(context).brightness == Brightness.dark ? _dark : _light;
  }

  @override
  LeditColors copyWith({
    Color? online,
    Color? stale,
    Color? offline,
    Color? onlineContainer,
    Color? staleContainer,
    Color? offlineContainer,
    Color? previewBackground,
    Color? previewForeground,
    Color? previewMuted,
  }) {
    return LeditColors(
      online: online ?? this.online,
      stale: stale ?? this.stale,
      offline: offline ?? this.offline,
      onlineContainer: onlineContainer ?? this.onlineContainer,
      staleContainer: staleContainer ?? this.staleContainer,
      offlineContainer: offlineContainer ?? this.offlineContainer,
      previewBackground: previewBackground ?? this.previewBackground,
      previewForeground: previewForeground ?? this.previewForeground,
      previewMuted: previewMuted ?? this.previewMuted,
    );
  }

  @override
  LeditColors lerp(LeditColors? other, double t) {
    if (other == null) return this;
    return LeditColors(
      online: Color.lerp(online, other.online, t)!,
      stale: Color.lerp(stale, other.stale, t)!,
      offline: Color.lerp(offline, other.offline, t)!,
      onlineContainer: Color.lerp(onlineContainer, other.onlineContainer, t)!,
      staleContainer: Color.lerp(staleContainer, other.staleContainer, t)!,
      offlineContainer: Color.lerp(offlineContainer, other.offlineContainer, t)!,
      previewBackground: Color.lerp(
        previewBackground,
        other.previewBackground,
        t,
      )!,
      previewForeground: Color.lerp(
        previewForeground,
        other.previewForeground,
        t,
      )!,
      previewMuted: Color.lerp(previewMuted, other.previewMuted, t)!,
    );
  }
}

const _darkScheme = ColorScheme(
  brightness: Brightness.dark,
  primary: brandPhosphor,
  onPrimary: Color(0xFF132100),
  primaryContainer: Color(0xFF2D4500),
  onPrimaryContainer: Color(0xFFDCFFA8),
  secondary: Color(0xFF62E9FF),
  onSecondary: Color(0xFF00272E),
  secondaryContainer: Color(0xFF0E3B44),
  onSecondaryContainer: Color(0xFFB6F3FF),
  tertiary: Color(0xFFFFC857),
  onTertiary: Color(0xFF2A1C00),
  tertiaryContainer: Color(0xFF463300),
  onTertiaryContainer: Color(0xFFFFE1A6),
  error: Color(0xFFFF7A72),
  onError: Color(0xFF3D0503),
  errorContainer: Color(0xFF55110D),
  onErrorContainer: Color(0xFFFFDAD6),
  surface: Color(0xFF0A0F0B),
  onSurface: Color(0xFFEAF3E6),
  surfaceContainerLowest: Color(0xFF050806),
  surfaceContainerLow: Color(0xFF0D1410),
  surfaceContainer: Color(0xFF111A14),
  surfaceContainerHigh: Color(0xFF17231B),
  surfaceContainerHighest: Color(0xFF1E2D23),
  onSurfaceVariant: Color(0xFFB4C5AF),
  outline: Color(0xFF63765E),
  outlineVariant: Color(0xFF2A382C),
  shadow: Colors.black,
  scrim: Colors.black,
  inverseSurface: Color(0xFFEAF3E6),
  onInverseSurface: Color(0xFF101A12),
  inversePrimary: Color(0xFF3E5F00),
  surfaceTint: Colors.transparent,
);

const _lightScheme = ColorScheme(
  brightness: Brightness.light,
  primary: Color(0xFF3E6200),
  onPrimary: Colors.white,
  primaryContainer: Color(0xFFD7F5A2),
  onPrimaryContainer: Color(0xFF132100),
  secondary: Color(0xFF006876),
  onSecondary: Colors.white,
  secondaryContainer: Color(0xFFB5ECF5),
  onSecondaryContainer: Color(0xFF002026),
  tertiary: Color(0xFF7A5900),
  onTertiary: Colors.white,
  tertiaryContainer: Color(0xFFFFE2A6),
  onTertiaryContainer: Color(0xFF271A00),
  error: Color(0xFFB3261E),
  onError: Colors.white,
  errorContainer: Color(0xFFFFDAD6),
  onErrorContainer: Color(0xFF410002),
  surface: Color(0xFFF7FAF2),
  onSurface: Color(0xFF131C11),
  surfaceContainerLowest: Color(0xFFFFFFFF),
  surfaceContainerLow: Color(0xFFFBFDF7),
  surfaceContainer: Color(0xFFEFF5EA),
  surfaceContainerHigh: Color(0xFFE8EFE3),
  surfaceContainerHighest: Color(0xFFDFE8D9),
  onSurfaceVariant: Color(0xFF485A45),
  outline: Color(0xFF76866F),
  outlineVariant: Color(0xFFCFDCC8),
  shadow: Colors.black,
  scrim: Colors.black,
  inverseSurface: Color(0xFF283327),
  onInverseSurface: Color(0xFFEDF6E8),
  inversePrimary: brandPhosphor,
  surfaceTint: Colors.transparent,
);

TextTheme _textThemeFor(Brightness brightness) {
  final base = brightness == Brightness.dark
      ? Typography.material2021().white
      : Typography.material2021().black;
  TextStyle? brand(TextStyle? style, {double? fontSize, FontWeight? weight}) {
    return style?.copyWith(
      fontFamily: brandFontFamily,
      fontWeight: weight ?? FontWeight.w600,
      fontSize: fontSize,
      letterSpacing: 0,
      height: 1.15,
    );
  }

  return base.copyWith(
    displayLarge: brand(base.displayLarge, fontSize: 52),
    displayMedium: brand(base.displayMedium, fontSize: 44),
    displaySmall: brand(base.displaySmall, fontSize: 36),
    headlineLarge: brand(base.headlineLarge, fontSize: 32),
    headlineMedium: brand(base.headlineMedium, fontSize: 28),
    headlineSmall: brand(base.headlineSmall, fontSize: 24),
    titleLarge: brand(base.titleLarge, fontSize: 22),
    titleMedium: base.titleMedium?.copyWith(
      fontWeight: FontWeight.w600,
      fontSize: 17,
      letterSpacing: 0,
    ),
    titleSmall: base.titleSmall?.copyWith(
      fontWeight: FontWeight.w600,
      fontSize: 14,
      letterSpacing: 0.1,
    ),
    bodyLarge: base.bodyLarge?.copyWith(fontSize: 16, height: 1.45),
    bodyMedium: base.bodyMedium?.copyWith(fontSize: 14.5, height: 1.42),
    bodySmall: base.bodySmall?.copyWith(fontSize: 13, height: 1.36),
    labelLarge: base.labelLarge?.copyWith(
      fontWeight: FontWeight.w600,
      fontSize: 14,
      letterSpacing: 0.2,
    ),
    labelMedium: base.labelMedium?.copyWith(
      fontWeight: FontWeight.w600,
      fontSize: 12.5,
      letterSpacing: 0.3,
    ),
    labelSmall: base.labelSmall?.copyWith(
      fontWeight: FontWeight.w600,
      fontSize: 11.5,
      letterSpacing: 0.5,
    ),
  );
}

ThemeData _buildTheme({
  required ColorScheme scheme,
  required LeditColors extension,
  required Brightness brightness,
}) {
  final textTheme = _textThemeFor(brightness);
  final isDark = brightness == Brightness.dark;
  final cardBorder = scheme.outlineVariant.withValues(alpha: isDark ? 0.85 : 1);

  return ThemeData(
    useMaterial3: true,
    brightness: brightness,
    colorScheme: scheme,
    scaffoldBackgroundColor: brightness == Brightness.dark
        ? brandInk
        : const Color(0xFFF4F7EF),
    textTheme: textTheme,
    extensions: [extension],
    visualDensity: VisualDensity.standard,
    splashFactory: InkSparkle.splashFactory,
    appBarTheme: AppBarTheme(
      backgroundColor: scheme.surface,
      foregroundColor: scheme.onSurface,
      elevation: 0,
      scrolledUnderElevation: 0,
      centerTitle: false,
      titleSpacing: 20,
      titleTextStyle: textTheme.titleLarge?.copyWith(color: scheme.onSurface),
      iconTheme: IconThemeData(color: scheme.onSurfaceVariant, size: 24),
      actionsIconTheme: IconThemeData(color: scheme.onSurfaceVariant, size: 24),
    ),
    cardTheme: CardThemeData(
      color: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      margin: EdgeInsets.zero,
      clipBehavior: Clip.antiAlias,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(18),
        side: BorderSide(color: cardBorder),
      ),
    ),
    inputDecorationTheme: InputDecorationThemeData(
      filled: true,
      fillColor: isDark ? scheme.surfaceContainer : scheme.surfaceContainerLowest,
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 16),
      labelStyle: TextStyle(color: scheme.onSurfaceVariant, fontSize: 14),
      helperStyle: TextStyle(color: scheme.onSurfaceVariant, fontSize: 12.5, height: 1.35),
      errorStyle: TextStyle(color: scheme.error, fontSize: 12.5),
      counterStyle: TextStyle(color: scheme.onSurfaceVariant, fontSize: 12),
      hintStyle: TextStyle(color: scheme.onSurfaceVariant.withValues(alpha: 0.75)),
      floatingLabelStyle: TextStyle(color: scheme.primary, fontSize: 14, fontWeight: FontWeight.w600),
      border: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: BorderSide(color: scheme.outlineVariant),
      ),
      enabledBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: BorderSide(color: scheme.outlineVariant),
      ),
      focusedBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: BorderSide(color: scheme.primary, width: 1.8),
      ),
      errorBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: BorderSide(color: scheme.error),
      ),
      focusedErrorBorder: OutlineInputBorder(
        borderRadius: BorderRadius.circular(14),
        borderSide: BorderSide(color: scheme.error, width: 1.8),
      ),
    ),
    filledButtonTheme: FilledButtonThemeData(
      style: FilledButton.styleFrom(
        minimumSize: const Size(48, 50),
        padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 14),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
        textStyle: textTheme.labelLarge,
      ),
    ),
    outlinedButtonTheme: OutlinedButtonThemeData(
      style: OutlinedButton.styleFrom(
        minimumSize: const Size(48, 48),
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
        side: BorderSide(color: scheme.outline.withValues(alpha: isDark ? 0.8 : 0.7)),
        foregroundColor: scheme.onSurface,
        textStyle: textTheme.labelLarge,
      ),
    ),
    textButtonTheme: TextButtonThemeData(
      style: TextButton.styleFrom(
        minimumSize: const Size(48, 48),
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        textStyle: textTheme.labelLarge,
      ),
    ),
    iconButtonTheme: IconButtonThemeData(
      style: IconButton.styleFrom(
        minimumSize: const Size(48, 48),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
      ),
    ),
    chipTheme: ChipThemeData(
      backgroundColor: scheme.surfaceContainerHigh,
      selectedColor: scheme.primaryContainer,
      disabledColor: scheme.surfaceContainerHigh.withValues(alpha: 0.5),
      side: BorderSide(color: scheme.outlineVariant),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
      showCheckmark: true,
      checkmarkColor: scheme.onPrimaryContainer,
      labelStyle: textTheme.labelLarge?.copyWith(color: scheme.onSurface),
      secondaryLabelStyle: textTheme.labelLarge?.copyWith(
        color: scheme.onPrimaryContainer,
        fontWeight: FontWeight.w700,
      ),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
    ),
    sliderTheme: SliderThemeData(
      activeTrackColor: scheme.primary,
      inactiveTrackColor: scheme.outlineVariant,
      thumbColor: scheme.primary,
      overlayColor: scheme.primary.withValues(alpha: 0.12),
      trackHeight: 6,
      thumbShape: const RoundSliderThumbShape(enabledThumbRadius: 9),
      overlayShape: const RoundSliderOverlayShape(overlayRadius: 20),
      valueIndicatorColor: scheme.inverseSurface,
      valueIndicatorTextStyle: TextStyle(color: scheme.onInverseSurface),
    ),
    dividerTheme: DividerThemeData(
      color: scheme.outlineVariant,
      thickness: 1,
      space: 1,
    ),
    listTileTheme: ListTileThemeData(
      iconColor: scheme.onSurfaceVariant,
      titleTextStyle: textTheme.bodyLarge?.copyWith(
        color: scheme.onSurface,
        fontWeight: FontWeight.w500,
      ),
      subtitleTextStyle: textTheme.bodySmall?.copyWith(
        color: scheme.onSurfaceVariant,
      ),
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 2),
    ),
    snackBarTheme: SnackBarThemeData(
      behavior: SnackBarBehavior.floating,
      backgroundColor: scheme.inverseSurface,
      contentTextStyle: textTheme.bodyMedium?.copyWith(
        color: scheme.onInverseSurface,
      ),
      actionTextColor: scheme.inversePrimary,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      insetPadding: const EdgeInsets.fromLTRB(16, 8, 16, 16),
    ),
    bottomSheetTheme: BottomSheetThemeData(
      backgroundColor: scheme.surfaceContainerLow,
      modalBackgroundColor: scheme.surfaceContainerLow,
      surfaceTintColor: Colors.transparent,
      showDragHandle: true,
      dragHandleColor: scheme.onSurfaceVariant.withValues(alpha: 0.5),
      shape: const RoundedRectangleBorder(
        borderRadius: BorderRadius.vertical(top: Radius.circular(24)),
      ),
      clipBehavior: Clip.antiAlias,
      constraints: const BoxConstraints(maxWidth: 640),
    ),
    dialogTheme: DialogThemeData(
      backgroundColor: scheme.surfaceContainerHigh,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
      titleTextStyle: textTheme.titleLarge?.copyWith(color: scheme.onSurface),
      contentTextStyle: textTheme.bodyMedium?.copyWith(
        color: scheme.onSurfaceVariant,
      ),
    ),
    popupMenuTheme: PopupMenuThemeData(
      color: scheme.surfaceContainerHigh,
      surfaceTintColor: Colors.transparent,
      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
      textStyle: textTheme.bodyMedium?.copyWith(color: scheme.onSurface),
    ),
    progressIndicatorTheme: ProgressIndicatorThemeData(
      color: scheme.primary,
      linearTrackColor: scheme.outlineVariant,
    ),
    tooltipTheme: TooltipThemeData(
      decoration: BoxDecoration(
        color: scheme.inverseSurface,
        borderRadius: BorderRadius.circular(8),
      ),
      textStyle: textTheme.bodySmall?.copyWith(color: scheme.onInverseSurface),
    ),
    segmentedButtonTheme: SegmentedButtonThemeData(
      style: ButtonStyle(
        visualDensity: VisualDensity.compact,
        shape: WidgetStatePropertyAll(
          RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
        ),
        backgroundColor: WidgetStateProperty.resolveWith(
          (states) => states.contains(WidgetState.selected)
              ? scheme.primaryContainer
              : Colors.transparent,
        ),
        foregroundColor: WidgetStateProperty.resolveWith(
          (states) => states.contains(WidgetState.selected)
              ? scheme.onPrimaryContainer
              : scheme.onSurface,
        ),
        side: WidgetStatePropertyAll(BorderSide(color: scheme.outlineVariant)),
      ),
    ),
  );
}

ThemeData buildDarkTheme() => _buildTheme(
  scheme: _darkScheme,
  extension: LeditColors.dark(),
  brightness: Brightness.dark,
);

ThemeData buildLightTheme() => _buildTheme(
  scheme: _lightScheme,
  extension: LeditColors.light(),
  brightness: Brightness.light,
);

/// Persists the chosen appearance mode.
abstract class ThemeStore {
  Future<ThemeMode> load();
  Future<void> save(ThemeMode mode);
}

class SecureThemeStore implements ThemeStore {
  const SecureThemeStore(this._storage);

  static const _key = 'ledit.theme_mode';
  final FlutterSecureStorage _storage;

  @override
  Future<ThemeMode> load() async {
    final raw = await _storage.read(key: _key);
    return switch (raw) {
      'light' => ThemeMode.light,
      'dark' => ThemeMode.dark,
      _ => ThemeMode.system,
    };
  }

  @override
  Future<void> save(ThemeMode mode) async {
    final value = switch (mode) {
      ThemeMode.light => 'light',
      ThemeMode.dark => 'dark',
      ThemeMode.system => 'system',
    };
    await _storage.write(key: _key, value: value);
  }
}

final themeStoreProvider = Provider<ThemeStore>(
  (ref) => const SecureThemeStore(FlutterSecureStorage()),
);

/// Active appearance mode; follows the system until the user picks one.
class ThemeController extends Notifier<ThemeMode> {
  @override
  ThemeMode build() {
    unawaited(_restore());
    return ThemeMode.system;
  }

  Future<void> _restore() async {
    try {
      final mode = await ref.read(themeStoreProvider).load();
      if (mode != state) state = mode;
    } catch (_) {
      // Unreadable storage keeps the system default.
    }
  }

  Future<void> setMode(ThemeMode mode) async {
    state = mode;
    try {
      await ref.read(themeStoreProvider).save(mode);
    } catch (_) {
      // The choice still applies for this run even if it cannot be saved.
    }
  }
}

final themeControllerProvider =
    NotifierProvider<ThemeController, ThemeMode>(ThemeController.new);

/// Human label for the appearance toggle.
String themeModeLabel(ThemeMode mode) => switch (mode) {
  ThemeMode.system => 'System',
  ThemeMode.light => 'Light',
  ThemeMode.dark => 'Dark',
};

IconData themeModeIcon(ThemeMode mode) => switch (mode) {
  ThemeMode.system => Icons.brightness_auto_outlined,
  ThemeMode.light => Icons.light_mode_outlined,
  ThemeMode.dark => Icons.dark_mode_outlined,
};
