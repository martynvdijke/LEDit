import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/push/push_config.dart';

void main() {
  test('a complete android configuration is usable', () {
    final config = PushConfig.fromJson({
      'enabled': true,
      'android': true,
      'firebase': {
        'api_key': 'AIza-test',
        'app_id': '1:1:android:test',
        'messaging_sender_id': '123456789012',
        'project_id': 'ledit-test',
      },
    });

    expect(config.usable, isTrue);
    expect(config.apiKey, 'AIza-test');
    expect(config.projectId, 'ledit-test');
  });

  test('a disabled server is never usable', () {
    final config = PushConfig.fromJson({'enabled': false, 'android': false});

    expect(config.usable, isFalse);
    expect(config.apiKey, isEmpty);
  });

  test('a half-filled answer is treated as absent', () {
    final config = PushConfig.fromJson({
      'enabled': true,
      'android': true,
      'firebase': {'api_key': 'AIza-test', 'project_id': 'ledit-test'},
    });

    expect(config.usable, isFalse);
  });

  test('a missing firebase object does not throw', () {
    final config = PushConfig.fromJson({'enabled': true, 'android': true});

    expect(config.usable, isFalse);
    expect(config.appId, isEmpty);
  });
}
