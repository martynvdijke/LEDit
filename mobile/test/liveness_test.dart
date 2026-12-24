import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/models.dart';
import 'package:ledit/src/theme.dart';
import 'package:ledit/src/widgets/liveness.dart';

Device _device({bool online = false, String liveness = 'never'}) {
  return Device(
    id: 1,
    name: 'Test panel',
    enabled: true,
    width: 64,
    height: 32,
    liveness: liveness,
    online: online,
    live: false,
    brightness: 100,
    contentMode: '',
  );
}

void main() {
  final colors = LeditColors.dark();

  test('liveness maps server states to one shared verdict', () {
    final alive = LivenessStatus.ofDevice(
      _device(online: true, liveness: 'alive'),
      colors,
    );
    expect(alive.state, LivenessState.online);
    expect(alive.online, isTrue);
    expect(alive.label, 'Online');
    expect(alive.color, colors.online);

    final stale = LivenessStatus.ofDevice(
      _device(liveness: 'stale'),
      colors,
    );
    expect(stale.state, LivenessState.stale);
    expect(stale.online, isFalse);
    expect(stale.label, 'Stale');
    expect(stale.color, colors.stale);

    final never = LivenessStatus.ofDevice(_device(), colors);
    expect(never.state, LivenessState.offline);
    expect(never.label, 'Offline');
    expect(never.color, colors.offline);
  });

  test('an online flag alone counts as online', () {
    expect(
      LivenessStatus.ofDevice(_device(online: true), colors).state,
      LivenessState.online,
    );
  });

  test('device screen and dashboard read the same labels', () {
    // Both screens use LivenessChip; this guards the strings they show.
    expect(
      LivenessStatus.ofDevice(_device(online: true, liveness: 'alive'), colors)
          .label,
      'Online',
    );
    expect(
      LivenessStatus.ofDevice(_device(liveness: 'stale'), colors).label,
      'Stale',
    );
    expect(LivenessStatus.ofDevice(_device(), colors).label, 'Offline');
  });

  testWidgets('LivenessChip shows its label and semantic status', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        theme: buildDarkTheme(),
        home: Scaffold(
          body: LivenessChip(
            device: _device(online: true, liveness: 'alive'),
          ),
        ),
      ),
    );

    expect(find.text('Online'), findsOneWidget);
    expect(find.bySemanticsLabel('Status: Online'), findsOneWidget);
  });
}
