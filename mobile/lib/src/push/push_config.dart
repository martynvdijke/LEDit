/// The server's answer to `GET /api/v1/push/config`.
///
/// The Firebase client configuration is handed over at runtime instead of
/// being baked into the build, so the app ships without a google-services.json
/// and one APK can talk to any LEDit server.
class PushConfig {
  const PushConfig({
    required this.enabled,
    this.android = false,
    this.apiKey = '',
    this.appId = '',
    this.messagingSenderId = '',
    this.projectId = '',
  });

  /// The server's master switch for push alerts.
  final bool enabled;

  /// Whether the server has a complete Android/Firebase configuration.
  final bool android;

  final String apiKey;
  final String appId;
  final String messagingSenderId;
  final String projectId;

  /// Push can only start when the server switched it on for Android and
  /// supplied every field Firebase needs; a half-filled answer is treated as
  /// absent.
  bool get usable =>
      enabled &&
      android &&
      apiKey.isNotEmpty &&
      appId.isNotEmpty &&
      messagingSenderId.isNotEmpty &&
      projectId.isNotEmpty;

  factory PushConfig.fromJson(Map<String, dynamic> json) {
    final firebase = json['firebase'];
    final options = firebase is Map<String, dynamic> ? firebase : const <String, dynamic>{};
    return PushConfig(
      enabled: json['enabled'] == true,
      android: json['android'] == true,
      apiKey: (options['api_key'] as String?)?.trim() ?? '',
      appId: (options['app_id'] as String?)?.trim() ?? '',
      messagingSenderId: (options['messaging_sender_id'] as String?)?.trim() ?? '',
      projectId: (options['project_id'] as String?)?.trim() ?? '',
    );
  }
}
