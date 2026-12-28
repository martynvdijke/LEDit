import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state.dart';

/// What the settings switch may offer.
///
/// The server decides whether push exists at all: it answers with a complete
/// Firebase client configuration or with `enabled: false`. A server without
/// one hides the switch instead of showing a toggle that cannot work.
class NotificationState {
  const NotificationState({
    this.available = false,
    this.enabled = false,
    this.busy = false,
    this.error = '',
  });

  /// The server sent a complete Firebase configuration.
  final bool available;

  /// The user turned push on and the device is registered.
  final bool enabled;

  /// A change is being applied.
  final bool busy;

  /// A message for the settings screen; empty when the last change worked.
  final String error;

  NotificationState copyWith({
    bool? available,
    bool? enabled,
    bool? busy,
    String? error,
  }) {
    return NotificationState(
      available: available ?? this.available,
      enabled: enabled ?? this.enabled,
      busy: busy ?? this.busy,
      error: error ?? this.error,
    );
  }
}

/// The notification switch state for the signed-in session.
///
/// Rebuilt whenever the session changes, so signing in starts from the server's
/// answer and signing out drops the state.
final notificationControllerProvider =
    NotifierProvider<NotificationController, NotificationState>(
      NotificationController.new,
    );

class NotificationController extends Notifier<NotificationState> {
  bool _refreshing = false;

  @override
  NotificationState build() {
    final session = ref.watch(sessionControllerProvider).value;
    if (session == null) return const NotificationState();
    scheduleMicrotask(refresh);
    return const NotificationState();
  }

  /// Asks the server whether push is configured and reads the saved choice.
  /// Any failure leaves the switch hidden rather than raising an error.
  Future<void> refresh() async {
    if (_refreshing) return;
    _refreshing = true;
    try {
      final service = ref.read(pushServiceProvider);
      if (service == null) {
        state = const NotificationState();
        return;
      }
      if (!state.available) {
        state = const NotificationState(busy: true);
      }
      try {
        await service.prepare();
        final config = await service.fetchConfig();
        final available = config?.usable ?? false;
        final enabled = available && await service.isEnabled(config: config);
        state = NotificationState(available: available, enabled: enabled);
      } catch (error) {
        state = const NotificationState();
      }
    } finally {
      _refreshing = false;
    }
  }

  /// Turns push on or off. Turning it on asks for the Android notification
  /// permission and registers this device's FCM token with the server.
  Future<void> setEnabled(bool value) async {
    if (state.busy || !state.available) return;
    final service = ref.read(pushServiceProvider);
    if (service == null) return;

    state = state.copyWith(busy: true, error: '');
    if (value) {
      final started = await service.enable();
      if (!started) {
        state = state.copyWith(
          busy: false,
          enabled: false,
          error: 'Notifications could not be turned on. Try again later.',
        );
        return;
      }
      state = state.copyWith(busy: false, enabled: true);
      return;
    }
    await service.disable();
    state = state.copyWith(busy: false, enabled: false);
  }
}
