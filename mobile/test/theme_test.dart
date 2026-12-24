import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/theme.dart';

class _FakeThemeStore implements ThemeStore {
  _FakeThemeStore([this.stored = ThemeMode.dark]);

  ThemeMode stored;

  @override
  Future<ThemeMode> load() async => stored;

  @override
  Future<void> save(ThemeMode mode) async {
    stored = mode;
  }
}

double _contrast(Color a, Color b) {
  final la = a.computeLuminance();
  final lb = b.computeLuminance();
  final lighter = la > lb ? la : lb;
  final darker = la > lb ? lb : la;
  return (lighter + 0.05) / (darker + 0.05);
}

void main() {
  test('dark and light themes carry the brand tokens and display font', () {
    final dark = buildDarkTheme();
    final light = buildLightTheme();

    expect(dark.brightness, Brightness.dark);
    expect(light.brightness, Brightness.light);
    expect(dark.colorScheme.primary, brandPhosphor);
    expect(dark.scaffoldBackgroundColor, brandInk);
    expect(dark.extension<LeditColors>(), isNotNull);
    expect(light.extension<LeditColors>(), isNotNull);
    expect(dark.textTheme.titleLarge?.fontFamily, brandFontFamily);
    expect(light.textTheme.headlineSmall?.fontFamily, brandFontFamily);
    expect(light.textTheme.bodyMedium?.fontFamily, isNot(brandFontFamily));
    expect(dark.cardTheme.elevation, 0);
  });

  test('themes keep body and secondary text readable', () {
    for (final theme in [buildDarkTheme(), buildLightTheme()]) {
      final scheme = theme.colorScheme;
      expect(
        _contrast(scheme.onSurface, scheme.surface),
        greaterThan(7),
        reason: '${theme.brightness} body text',
      );
      expect(
        _contrast(scheme.onSurfaceVariant, scheme.surfaceContainerLow),
        greaterThan(4.5),
        reason: '${theme.brightness} secondary text on cards',
      );
      expect(
        _contrast(scheme.onSurface, scheme.surfaceContainerLow),
        greaterThan(7),
        reason: '${theme.brightness} text on cards',
      );
    }
    final light = buildLightTheme();
    expect(
      _contrast(light.colorScheme.onPrimary, light.colorScheme.primary),
      greaterThan(4.5),
    );
    expect(
      _contrast(light.colorScheme.onError, light.colorScheme.error),
      greaterThan(4.5),
    );
  });

  test('theme controller restores the saved mode and persists changes', () async {
    final store = _FakeThemeStore(ThemeMode.light);
    final container = ProviderContainer(
      overrides: [themeStoreProvider.overrideWithValue(store)],
    );
    addTearDown(container.dispose);

    expect(container.read(themeControllerProvider), ThemeMode.system);
    await Future<void>.delayed(Duration.zero);
    expect(container.read(themeControllerProvider), ThemeMode.light);

    await container
        .read(themeControllerProvider.notifier)
        .setMode(ThemeMode.dark);
    expect(container.read(themeControllerProvider), ThemeMode.dark);
    expect(store.stored, ThemeMode.dark);

    await container
        .read(themeControllerProvider.notifier)
        .setMode(ThemeMode.system);
    expect(store.stored, ThemeMode.system);
  });

  test('theme mode helpers label and icon every mode', () {
    expect(themeModeLabel(ThemeMode.system), 'System');
    expect(themeModeLabel(ThemeMode.light), 'Light');
    expect(themeModeLabel(ThemeMode.dark), 'Dark');
    expect(themeModeIcon(ThemeMode.light), Icons.light_mode_outlined);
    expect(themeModeIcon(ThemeMode.dark), Icons.dark_mode_outlined);
    expect(themeModeIcon(ThemeMode.system), Icons.brightness_auto_outlined);
  });

  testWidgets('LeditColors falls back when a plain MaterialApp is used', (
    tester,
  ) async {
    late LeditColors resolved;
    await tester.pumpWidget(
      MaterialApp(
        theme: ThemeData(brightness: Brightness.light),
        home: Builder(
          builder: (context) {
            resolved = LeditColors.of(context);
            return const SizedBox();
          },
        ),
      ),
    );
    expect(resolved.online, LeditColors.light().online);
  });
}
