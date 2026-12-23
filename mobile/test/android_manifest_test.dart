import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

void main() {
  final manifest = File('android/app/src/main/AndroidManifest.xml')
      .readAsStringSync();
  final gradle = File('android/app/build.gradle.kts').readAsStringSync();

  test('manifest grants INTERNET', () {
    expect(manifest, contains('android.permission.INTERNET'));
  });

  test('release manifest requires HTTPS and opts out of backups', () {
    expect(manifest, contains('android:usesCleartextTraffic="false"'));
    expect(manifest, contains('android:allowBackup="false"'));
    expect(manifest, contains('android:fullBackupContent="false"'));
    expect(
      manifest,
      contains('android:dataExtractionRules="@xml/data_extraction_rules"'),
    );
  });

  test('debug manifest keeps cleartext for LAN development', () {
    final debug = File('android/app/src/debug/AndroidManifest.xml')
        .readAsStringSync();
    expect(debug, contains('android:usesCleartextTraffic="true"'));
    expect(debug, contains('tools:replace="android:usesCleartextTraffic"'));
  });

  test('backup rules exclude every domain', () {
    final rules = File('android/app/src/main/res/xml/data_extraction_rules.xml')
        .readAsStringSync();
    for (final domain in [
      'root',
      'file',
      'database',
      'sharedpref',
      'external',
    ]) {
      expect(rules, contains('<exclude domain="$domain" path="." />'));
    }
  });

  test('release build wires key.properties signing with a debug fallback', () {
    expect(gradle, contains('key.properties'));
    expect(gradle, contains('releaseSigningConfig'));
    expect(gradle, contains('signingConfigs.getByName("debug")'));
  });

  test('manifest declares the notification permission and FCM channel', () {
    expect(manifest, contains('android.permission.POST_NOTIFICATIONS'));
    expect(
      manifest,
      contains('com.google.firebase.messaging.default_notification_channel_id'),
    );
  });

  test('manifest registers the ledit://auth Custom Tab callback', () {
    expect(
      manifest,
      contains('com.linusu.flutter_web_auth_2.CallbackActivity'),
    );
    expect(manifest, contains('android:scheme="ledit"'));
    expect(manifest, contains('android:host="auth"'));
    expect(manifest, contains('android.intent.action.VIEW'));
    expect(manifest, contains('android.intent.category.BROWSABLE'));
    expect(manifest, contains('android:taskAffinity=""'));
  });

  test('launcher activity source is tracked and not hidden by .gitignore', () {
    // A bare `ledit` entry in the root .gitignore once matched the whole
    // xyz/vandijke/ledit package, so MainActivity never reached git and every
    // release APK crashed on launch with ActivityNotFoundException. Keep the
    // launcher activity's source committed and visible to a fresh checkout.
    final launcherBlock = RegExp(
      r'<activity\b.*?</activity>',
      dotAll: true,
    ).allMatches(manifest).cast<RegExpMatch>().where(
      (m) => m.group(0)!.contains('android.intent.category.LAUNCHER'),
    );
    expect(launcherBlock, hasLength(1));
    final launcherName = RegExp(
      r'android:name="([^"]+)"',
    ).firstMatch(launcherBlock.single.group(0)!)!.group(1)!;
    final namespace = RegExp(
      r'namespace\s*=\s*"([^"]+)"',
    ).firstMatch(gradle)!.group(1)!;
    final className = launcherName.startsWith('.')
        ? '$namespace$launcherName'
        : launcherName;
    final sourceBase =
        'android/app/src/main/java/${className.replaceAll('.', '/')}';
    final sources = [
      '$sourceBase.java',
      '$sourceBase.kt',
    ].where((path) => File(path).existsSync()).toList();
    expect(
      sources,
      isNotEmpty,
      reason: '$className needs a source file under $sourceBase (.java or .kt)',
    );
    for (final source in sources) {
      final tracked = Process.runSync('git', [
        'ls-files',
        '--error-unmatch',
        source,
      ]);
      expect(
        tracked.exitCode,
        0,
        reason: '$source exists but is not tracked by git',
      );
    }

    final rootGitignore = File('../.gitignore').readAsLinesSync();
    expect(rootGitignore, contains('/ledit'));
    expect(
      rootGitignore,
      isNot(contains('ledit')),
      reason: 'a bare `ledit` entry hides the app package from git',
    );
  });

  test('push is configured at runtime, not baked into the build', () {
    // The Firebase client options come from the server, so the build must not
    // depend on a google-services.json or the Gradle plugin that reads it.
    expect(File('android/app/google-services.json').existsSync(), isFalse);
    expect(gradle, isNot(contains('com.google.gms.google-services')));
  });

  test('launcher icon and splash use the LEDit brand mark', () {
    expect(
      File('android/app/src/main/res/mipmap-anydpi-v26/ic_launcher.xml')
          .existsSync(),
      isTrue,
    );
    expect(
      File('android/app/src/main/res/mipmap-xxxhdpi/ic_launcher_foreground.png')
          .existsSync(),
      isTrue,
    );
    expect(
      File('android/app/src/main/res/mipmap-xxxhdpi/launch_image.png')
          .existsSync(),
      isTrue,
    );
    final splash = File(
      'android/app/src/main/res/drawable/launch_background.xml',
    ).readAsStringSync();
    expect(splash, contains('@color/ledit_ink'));
    expect(splash, isNot(contains('@android:color/white')));
  });
}
