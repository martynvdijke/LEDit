import 'dart:convert';

import 'package:dio/dio.dart';

import 'api_client.dart';

/// Server response to `POST /auth/device/start`.
class PairingStart {
  const PairingStart({
    required this.deviceCode,
    required this.userCode,
    required this.verificationUri,
    required this.verificationUriComplete,
    required this.expiresIn,
    required this.interval,
  });

  final String deviceCode;
  final String userCode;
  final String verificationUri;
  final String verificationUriComplete;
  final int expiresIn;
  final int interval;

  /// The 6-character code grouped for display, e.g. `K7M-4QX`.
  String get displayCode {
    final code = userCode.toUpperCase();
    if (code.length == 6) return '${code.substring(0, 3)}-${code.substring(3)}';
    return code;
  }
}

/// The account signed in by an approved pairing.
class PairingUser {
  const PairingUser({
    required this.id,
    required this.name,
    required this.username,
    required this.email,
    required this.role,
  });

  final int id;
  final String name;
  final String username;
  final String email;
  final String role;

  factory PairingUser.fromJson(Map<String, dynamic> json) {
    return PairingUser(
      id: (json['id'] as num?)?.toInt() ?? 0,
      name: json['name'] as String? ?? '',
      username: json['username'] as String? ?? '',
      email: json['email'] as String? ?? '',
      role: json['role'] as String? ?? '',
    );
  }
}

/// Typed result of one `POST /auth/device/poll` call.
sealed class PairingPollResult {
  const PairingPollResult();
}

/// The user has not approved the code yet.
class PairingPending extends PairingPollResult {
  const PairingPending();
}

/// The client polled too quickly and must increase its interval.
class PairingSlowDown extends PairingPollResult {
  const PairingSlowDown({this.retryAfterSeconds = 5});

  final int retryAfterSeconds;
}

/// The device was approved and received a session credential.
class PairingApproved extends PairingPollResult {
  const PairingApproved({
    required this.token,
    required this.tokenType,
    required this.cookieName,
    required this.csrf,
    required this.expiresIn,
    required this.user,
  });

  final String token;
  final String tokenType;
  final String cookieName;
  final String csrf;
  final int expiresIn;
  final PairingUser user;
}

/// A terminal (or retryable, for server/network hiccups) pairing error.
class PairingFailure extends PairingPollResult {
  const PairingFailure(this.errorCode, this.message, {this.retryable = false});

  final String errorCode;
  final String message;
  final bool retryable;

  bool get isDenied => errorCode == 'access_denied';
  bool get isExpired => errorCode == 'expired_token';
  bool get isInvalid => errorCode == 'invalid_grant';
}

/// Client for the LEDit 6-character Device Pairing v1 endpoints.
///
/// Both endpoints are public JSON: no cookies, no CSRF token and no bearer
/// credential are required until the server returns the approved session.
class PairingClient {
  PairingClient({Dio? dio}) : _dio = dio ?? Dio();

  final Dio _dio;

  static const startPath = '/auth/device/start';
  static const pollPath = '/auth/device/poll';

  Map<String, dynamic> _decode(Response<dynamic> res) {
    final data = res.data;
    if (data is Map<String, dynamic>) {
      final nested = data['data'];
      if (nested is Map<String, dynamic>) return nested;
      return data;
    }
    if (data is String && data.isNotEmpty) {
      try {
        final decoded = jsonDecode(data);
        if (decoded is Map<String, dynamic>) {
          final nested = decoded['data'];
          if (nested is Map<String, dynamic>) return nested;
          return decoded;
        }
      } catch (_) {
        // Fall through to empty body handling below.
      }
    }
    return const {};
  }

  Options _options([String? contentType]) => Options(
    headers: {'Accept': 'application/json'},
    contentType: contentType,
    validateStatus: (_) => true,
  );

  static String _requireString(Map<String, dynamic> body, String key) {
    final value = body[key];
    if (value is String && value.isNotEmpty) return value;
    throw ApiException(
      'The server returned an incomplete pairing response ($key).',
    );
  }

  static int _requireInt(Map<String, dynamic> body, String key, int fallback) {
    final value = body[key];
    if (value is num) return value.toInt();
    return fallback;
  }

  /// Begins pairing and returns the code plus verification URIs.
  Future<PairingStart> start(String serverUrl, {String? deviceName}) async {
    final baseUrl = normaliseServerUrl(serverUrl);
    final payload = <String, dynamic>{
      if (deviceName != null && deviceName.trim().isNotEmpty)
        'device_name': deviceName.trim(),
    };
    final res = await _dio.post<dynamic>(
      '$baseUrl$startPath',
      data: jsonEncode(payload),
      options: _options(Headers.jsonContentType),
    );
    final body = _decode(res);
    if (res.statusCode == null || res.statusCode! >= 400) {
      final message =
          body['error_description'] as String? ??
          body['error'] as String? ??
          'Could not start device pairing (${res.statusCode}).';
      throw ApiException(message, statusCode: res.statusCode);
    }
    return PairingStart(
      deviceCode: _requireString(body, 'device_code'),
      userCode: _requireString(body, 'user_code'),
      verificationUri: _requireString(body, 'verification_uri'),
      verificationUriComplete: body['verification_uri_complete'] is String
          ? body['verification_uri_complete'] as String
          : _requireString(body, 'verification_uri'),
      expiresIn: _requireInt(body, 'expires_in', 600),
      interval: _requireInt(body, 'interval', 2),
    );
  }

  /// Checks the current state of a pairing request.
  Future<PairingPollResult> poll(String serverUrl, String deviceCode) async {
    final baseUrl = normaliseServerUrl(serverUrl);
    final res = await _dio.post<dynamic>(
      '$baseUrl$pollPath',
      data: jsonEncode({'device_code': deviceCode}),
      options: _options(Headers.jsonContentType),
    );
    final body = _decode(res);
    final status = res.statusCode;
    if (status == 200) {
      final token = body['token'];
      if (token is! String || token.isEmpty) {
        throw ApiException(
          'The server approved pairing but returned no credential.',
          statusCode: status,
        );
      }
      final userRaw = body['user'];
      final user = userRaw is Map<String, dynamic>
          ? PairingUser.fromJson(userRaw)
          : const PairingUser(
              id: 0,
              name: '',
              username: '',
              email: '',
              role: '',
            );
      return PairingApproved(
        token: token,
        tokenType: body['token_type'] as String? ?? 'Cookie',
        cookieName: body['cookie_name'] as String? ?? '',
        csrf: body['csrf'] as String? ?? '',
        expiresIn: _requireInt(body, 'expires_in', 0),
        user: user,
      );
    }

    final code =
        body['error'] as String? ?? body['error_code'] as String? ?? '';
    final description =
        body['error_description'] as String? ??
        body['message'] as String? ??
        '';
    switch (code) {
      case 'authorization_pending':
        return const PairingPending();
      case 'slow_down':
        var retry = 5;
        final header = res.headers.value('retry-after');
        if (header != null) {
          final parsed = int.tryParse(header.trim());
          if (parsed != null && parsed > 0) retry = parsed;
        }
        return PairingSlowDown(retryAfterSeconds: retry);
      case 'access_denied':
        return PairingFailure(
          code,
          description.isNotEmpty
              ? description
              : 'The sign-in request was denied on the other device.',
        );
      case 'expired_token':
        return PairingFailure(
          code,
          description.isNotEmpty
              ? description
              : 'This pairing code has expired. Start again for a new code.',
        );
      case 'invalid_grant':
        return PairingFailure(
          code,
          description.isNotEmpty
              ? description
              : 'This pairing request is no longer valid. Start again.',
        );
      case 'rate_limited':
        return PairingFailure(
          code,
          description.isNotEmpty ? description : 'Too many requests. Waiting…',
          retryable: true,
        );
    }

    if (status == null || status >= 500 || status == 429) {
      return PairingFailure(
        code.isEmpty ? 'server_error' : code,
        description.isNotEmpty
            ? description
            : 'The server could not check the pairing right now.',
        retryable: true,
      );
    }
    return PairingFailure(
      code.isEmpty ? 'invalid_response' : code,
      description.isNotEmpty ? description : 'Pairing failed ($status).',
    );
  }
}

/// Formats a raw 6-character code as `ABC-123` for display or copying.
String formatPairingCode(String code) {
  final upper = code.trim().toUpperCase();
  if (upper.length == 6) {
    return '${upper.substring(0, 3)}-${upper.substring(3)}';
  }
  return upper;
}
