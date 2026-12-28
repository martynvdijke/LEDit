import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';

import 'models.dart';
import 'push/push_config.dart';

/// How the app authenticates against the LEDit server.
///
/// LEDit accepts either a session cookie (browser login / OIDC callback) or an
/// API token as a bearer credential on every `/api/*` route. The OIDC flow
/// itself is a browser redirect, so the app captures the resulting session
/// cookie instead of driving the IdP.
enum AuthMode {
  oidc('Single sign-on (OIDC)', 'Single sign-on (OIDC)'),
  apiToken('API token', 'API token'),
  password('Username & password', 'Password'),
  oidcCookie('Browser session', 'Browser session'),
  pairing('Pairing', 'Pairing');

  const AuthMode(this.label, this.sessionLabel);

  /// Label in the onboarding authentication picker.
  final String label;

  /// Label for a stored session in Settings (accurate for pairing/password).
  final String sessionLabel;

  /// Choices offered on the onboarding screen. [pairing] is a stored session
  /// mode only; it is started with the dedicated "Sign in with code" button.
  static const loginChoices = [oidc, apiToken, password, oidcCookie];

  static AuthMode fromName(String? name) {
    return AuthMode.values.firstWhere(
      (m) => m.name == name,
      orElse: () => AuthMode.apiToken,
    );
  }
}

/// Immutable connection settings persisted in secure storage.
class SessionConfig {
  const SessionConfig({
    required this.serverUrl,
    required this.mode,
    this.apiToken,
    this.sessionCookie,
    this.username,
  });

  final String serverUrl;
  final AuthMode mode;
  final String? apiToken;
  final String? sessionCookie;
  final String? username;

  /// Normalised base URL without a trailing slash and with a scheme.
  String get baseUrl => normaliseServerUrl(serverUrl);

  /// WebSocket origin (`http` -> `ws`, `https` -> `wss`).
  String get wsBaseUrl => wsBaseUrlFor(serverUrl);

  Map<String, String> get authHeaders =>
      authHeadersFor(mode, apiToken, sessionCookie);

  String? get credential =>
      mode == AuthMode.apiToken ? apiToken : sessionCookie;
}

/// Adds a scheme when the user typed a bare host and strips trailing slashes.
String normaliseServerUrl(String raw) {
  var url = raw.trim();
  if (url.isEmpty) return url;
  if (!url.startsWith('http://') && !url.startsWith('https://')) {
    url = 'http://$url';
  }
  while (url.endsWith('/')) {
    url = url.substring(0, url.length - 1);
  }
  return url;
}

/// True when [raw] normalises to an absolute `http(s)` URL with a host.
///
/// `http://` on its own passes [normaliseServerUrl] but has no host, so the
/// onboarding form rejects it instead of trying to reach an empty address.
bool isValidServerUrl(String raw) {
  final url = normaliseServerUrl(raw);
  if (url.isEmpty) return false;
  final uri = Uri.tryParse(url);
  return uri != null &&
      (uri.scheme == 'http' || uri.scheme == 'https') &&
      uri.host.isNotEmpty;
}

/// `http`/`https` origin rewritten to `ws`/`wss` for WebSocket routes.
String wsBaseUrlFor(String baseUrl) {
  final base = normaliseServerUrl(baseUrl);
  if (base.startsWith('https://')) {
    return 'wss://${base.substring('https://'.length)}';
  }
  if (base.startsWith('http://')) {
    return 'ws://${base.substring('http://'.length)}';
  }
  return 'ws://$base';
}

/// Callback scheme/host for the native OIDC Custom Tab flow.
const mobileAuthCallbackScheme = 'ledit';
const mobileAuthCallbackHost = 'auth';

/// OIDC login URL that asks the server to answer with a one-time code on
/// `ledit://auth` instead of issuing the session cookie to the browser.
String mobileOidcLoginUrl(String baseUrl) =>
    '${normaliseServerUrl(baseUrl)}/api/auth/oidc/login?mobile=1';

/// Extracts the one-time code from a `ledit://auth` callback URI, surfacing
/// provider errors instead of silently swallowing them.
String mobileAuthCodeFromCallback(String callbackUrl) {
  // URI schemes and hosts are case-insensitive, and the Custom Tab may hand
  // back the callback with a trailing slash (`ledit://auth/?code=...`).
  final uri = Uri.tryParse(callbackUrl.trim());
  if (uri == null ||
      uri.scheme.toLowerCase() != mobileAuthCallbackScheme ||
      uri.host.toLowerCase() != mobileAuthCallbackHost) {
    throw ApiException('Invalid sign-in callback.');
  }
  final params = uri.queryParameters;
  final error = params['error']?.trim();
  if (error != null && error.isNotEmpty) {
    throw ApiException(error);
  }
  final code = params['code']?.trim();
  if (code == null || code.isEmpty) {
    throw ApiException('Sign-in did not return a code.');
  }
  return code;
}

/// Bearer header for API tokens, `session` cookie header otherwise.
Map<String, String> authHeadersFor(
  AuthMode mode,
  String? apiToken,
  String? sessionCookie,
) {
  if (mode == AuthMode.apiToken) {
    if (apiToken == null || apiToken.isEmpty) return const {};
    return {'Authorization': 'Bearer $apiToken'};
  }
  if (sessionCookie == null || sessionCookie.isEmpty) return const {};
  return {'Cookie': 'session=$sessionCookie'};
}

/// Extracts the `session` cookie value from a `Set-Cookie` header.
String? sessionCookieFromSetCookie(String? setCookie) {
  if (setCookie == null || setCookie.isEmpty) return null;
  for (final part in setCookie.split(';')) {
    final trimmed = part.trim();
    if (trimmed.startsWith('session=')) {
      final value = trimmed.substring('session='.length);
      if (value.isNotEmpty) return value;
    }
  }
  return null;
}

/// Turns any request failure into a short line a person can act on.
///
/// Screens should catch `Object` and pass it here: a dropped connection is a
/// [DioException] rather than an [ApiException] and used to slip through
/// `on ApiException` handlers.
String friendlyError(Object error) {
  if (error is ApiException) return error.message;
  if (error is DioException) {
    switch (error.type) {
      case DioExceptionType.connectionTimeout:
      case DioExceptionType.sendTimeout:
      case DioExceptionType.receiveTimeout:
      case DioExceptionType.transformTimeout:
        return 'The server took too long to respond. Check your connection and try again.';
      case DioExceptionType.connectionError:
        return 'Could not reach the server. Check the address and your connection.';
      case DioExceptionType.badCertificate:
        return 'The server certificate could not be verified.';
      case DioExceptionType.cancel:
        return 'The request was cancelled.';
      case DioExceptionType.badResponse:
        final code = error.response?.statusCode;
        return code == null
            ? 'The server rejected the request.'
            : 'The server answered with an error ($code).';
      case DioExceptionType.unknown:
        final cause = error.error;
        if (cause is SocketException) {
          return 'Could not reach the server. Check the address and your connection.';
        }
        return 'Connection failed. Check the server address and try again.';
    }
  }
  if (error is SocketException) {
    return 'Could not reach the server. Check the address and your connection.';
  }
  return 'Something went wrong. Please try again.';
}

class ApiException implements Exception {
  ApiException(this.message, {this.statusCode});

  final String message;
  final int? statusCode;

  /// True when the server said the credential is missing, expired or invalid,
  /// rather than the request itself being wrong.
  bool get isAuthFailure => statusCode == 401 || statusCode == 403;

  @override
  String toString() => message;
}

/// Invoked once per rejected request whose status is 401 or 403.
///
/// The session layer uses it to sign out centrally instead of every screen
/// having to recognise an expired credential.
typedef AuthFailureHandler = void Function(int statusCode);

/// Push endpoints used by the notification service.
///
/// [LeditApi] implements them against the server; tests can supply a fake.
abstract class PushApi {
  Future<PushConfig> pushConfig();

  Future<void> registerDevice({
    required String token,
    required String platform,
    required String deviceName,
    required String appVersion,
  });

  Future<void> unregisterDevice(String token);
}

/// Thin REST client over the LEDit control API.
class LeditApi implements PushApi {
  LeditApi({
    required this.baseUrl,
    this.headers = const {},
    this.onAuthFailure,
    Dio? dio,
  }) : _dio = dio ?? Dio();

  final String baseUrl;
  final Map<String, String> headers;

  /// Called for every 401/403 response before [ApiException] is thrown.
  ///
  /// Detached from the thrown error so callers that want local handling still
  /// receive the exception; the session layer signs out once.
  final AuthFailureHandler? onAuthFailure;

  final Dio _dio;

  static const previewPath = '/ws/device';
  static const imageUploadPath = '/admin/datasources/images/new';

  Uri previewUri(int deviceId) =>
      Uri.parse('${wsBaseUrlFor(baseUrl)}$previewPath/$deviceId/preview');

  Options get _options =>
      Options(headers: headers, validateStatus: (_) => true);

  Map<String, dynamic> _decode(Response<dynamic> res) {
    final data = res.data;
    if (data is Map<String, dynamic>) return data;
    if (data is String && data.isNotEmpty) {
      try {
        final decoded = jsonDecode(data);
        if (decoded is Map<String, dynamic>) return decoded;
      } catch (_) {
        // fall through to the generic error below
      }
    }
    return const {};
  }

  Never _fail(Response<dynamic> res) {
    final status = res.statusCode;
    final body = _decode(res);
    final message =
        (body['error'] as String?) ??
        '${res.requestOptions.method} ${res.requestOptions.path} failed (${res.statusCode})';
    final exception = ApiException(message, statusCode: status);
    if (exception.isAuthFailure) {
      onAuthFailure?.call(status!);
    }
    throw exception;
  }

  Future<Response<dynamic>> _get(String path) async {
    final res = await _dio.get<dynamic>('$baseUrl$path', options: _options);
    if (res.statusCode == null || res.statusCode! >= 400) _fail(res);
    return res;
  }

  Future<Response<dynamic>> _postJson(
    String path,
    Map<String, dynamic> body,
  ) async {
    final res = await _dio.post<dynamic>(
      '$baseUrl$path',
      data: jsonEncode(body),
      options: _options.copyWith(contentType: Headers.jsonContentType),
    );
    if (res.statusCode == null || res.statusCode! >= 400) _fail(res);
    return res;
  }

  Future<Response<dynamic>> _deleteJson(
    String path,
    Map<String, dynamic> body,
  ) async {
    final res = await _dio.delete<dynamic>(
      '$baseUrl$path',
      data: jsonEncode(body),
      options: _options.copyWith(contentType: Headers.jsonContentType),
    );
    if (res.statusCode == null || res.statusCode! >= 400) _fail(res);
    return res;
  }

  /// The signed-in account profile. Used to confirm the typed username before
  /// deletion; the endpoint also accepts an API token whose owner maps to a
  /// user row.
  Future<Map<String, dynamic>> me() async {
    final res = await _get('/api/v1/me/export');
    final body = _decode(res);
    final profile = body['profile'];
    return profile is Map<String, dynamic> ? profile : const {};
  }

  /// Deletes the current account. [confirm] must equal the username exactly.
  Future<void> deleteAccount(String confirm) async {
    await _deleteJson('/api/v1/me', {'confirm': confirm});
  }

  /// The server's runtime push configuration (`GET /api/v1/push/config`).
  ///
  /// Client Firebase options only; the server never exposes the service
  /// account. A server without push configured answers `{"enabled": false}`.
  @override
  Future<PushConfig> pushConfig() async {
    final res = await _get('/api/v1/push/config');
    return PushConfig.fromJson(_decode(res));
  }

  /// Registers (or refreshes) this device's FCM token for alert delivery.
  @override
  Future<void> registerDevice({
    required String token,
    required String platform,
    required String deviceName,
    required String appVersion,
  }) async {
    await _postJson('/api/v1/push/devices', {
      'token': token,
      'platform': platform,
      'device_name': deviceName,
      'app_version': appVersion,
    });
  }

  /// Forgets a push token, so the device stops receiving alerts.
  @override
  Future<void> unregisterDevice(String token) async {
    await _deleteJson('/api/v1/push/devices', {'token': token});
  }

  Future<List<Device>> devices() async {
    final res = await _get('/api/devices');
    final list = (_decode(res)['devices'] as List<dynamic>?) ?? const [];
    return list
        .whereType<Map<String, dynamic>>()
        .map(Device.fromJson)
        .toList(growable: false);
  }

  Future<List<PlaylistInfo>> playlists() async {
    final res = await _get('/api/playlists');
    final list = (_decode(res)['playlists'] as List<dynamic>?) ?? const [];
    return list
        .whereType<Map<String, dynamic>>()
        .map(PlaylistInfo.fromJson)
        .toList(growable: false);
  }

  Future<List<SceneInfo>> scenes() async {
    final res = await _get('/api/scenes');
    final list = (_decode(res)['scenes'] as List<dynamic>?) ?? const [];
    return list
        .whereType<Map<String, dynamic>>()
        .map(SceneInfo.fromJson)
        .toList(growable: false);
  }

  Future<List<ImageInfo>> images() async {
    final res = await _get('/api/images');
    final list = (_decode(res)['images'] as List<dynamic>?) ?? const [];
    return list
        .whereType<Map<String, dynamic>>()
        .map(ImageInfo.fromJson)
        .toList(growable: false);
  }

  Future<FeedStatus> feedStatus() async {
    final res = await _get('/api/feed/current');
    return FeedStatus.fromJson(_decode(res));
  }

  Future<void> feedNext() => _postJson('/api/feed/next', const {});
  Future<void> feedPause() => _postJson('/api/feed/pause', const {});
  Future<void> feedResume() => _postJson('/api/feed/resume', const {});

  Future<void> setBrightness(int deviceId, int level) =>
      _postJson('/api/devices/$deviceId/brightness', {'level': level});

  /// Activates a playlist/scene or pins a rotation source on one device.
  Future<void> select(int deviceId, String target) =>
      _postJson('/api/devices/$deviceId/select', {'target': target});

  Future<void> sendMessage(int deviceId, String text, {int? ttlSeconds}) =>
      _postJson('/api/devices/$deviceId/message', {
        'text': text,
        if (ttlSeconds != null && ttlSeconds > 0) 'ttl': ttlSeconds,
      });

  /// Uploads an image into the server's image datasource library.
  ///
  /// Returns the newest library entry, which the caller can hand to
  /// [select] as `source:image:<id>`.
  Future<ImageInfo?> uploadImage(String filePath, {String? fileName}) async {
    final form = FormData.fromMap({
      'file': await MultipartFile.fromFile(filePath, filename: fileName),
    });
    final res = await _dio.post<dynamic>(
      '$baseUrl$imageUploadPath',
      data: form,
      options: Options(
        headers: headers,
        followRedirects: false,
        validateStatus: (_) => true,
      ),
    );
    final code = res.statusCode ?? 0;
    if (code >= 400) _fail(res);
    final entries = await images();
    if (entries.isEmpty) return null;
    return entries.reduce((a, b) => a.id > b.id ? a : b);
  }

  /// Exchanges username/password for a session cookie via `POST /login`.
  static Future<String> login(
    String baseUrl,
    String username,
    String password,
  ) async {
    final dio = Dio();
    final res = await dio.post<dynamic>(
      '${normaliseServerUrl(baseUrl)}/login',
      data: {'username': username, 'password': password},
      options: Options(
        contentType: Headers.formUrlEncodedContentType,
        validateStatus: (_) => true,
        followRedirects: false,
      ),
    );
    final cookie = sessionCookieFromSetCookie(res.headers.value('set-cookie'));
    if (cookie == null) {
      if (res.statusCode == 302 || res.statusCode == 303) {
        throw ApiException('The server rejected those credentials.');
      }
      throw ApiException('Log in failed (${res.statusCode}).');
    }
    return cookie;
  }

  static Future<bool> health(String baseUrl) async {
    try {
      final res = await Dio().get<dynamic>(
        '${normaliseServerUrl(baseUrl)}/api/health',
        options: Options(validateStatus: (_) => true),
      );
      return res.statusCode != null && res.statusCode! < 500;
    } catch (_) {
      return false;
    }
  }

  /// Exchanges the one-time code from `ledit://auth` for a session value.
  ///
  /// The server also sets the normal `session` cookie; native clients keep the
  /// value returned in JSON as their `Cookie: session=<value>` credential.
  static Future<String> exchangeMobileCode(
    String baseUrl,
    String code, {
    Dio? dio,
  }) async {
    final res = await (dio ?? Dio()).post<dynamic>(
      '${normaliseServerUrl(baseUrl)}/api/auth/mobile/exchange',
      data: jsonEncode({'code': code}),
      options: Options(
        contentType: Headers.jsonContentType,
        validateStatus: (_) => true,
      ),
    );
    Map<String, dynamic> body = const {};
    final data = res.data;
    if (data is Map<String, dynamic>) {
      body = data;
    } else if (data is String && data.isNotEmpty) {
      try {
        final decoded = jsonDecode(data);
        if (decoded is Map<String, dynamic>) body = decoded;
      } catch (_) {
        // fall through to the generic error below
      }
    }
    if (res.statusCode == null || res.statusCode! >= 400) {
      final message =
          body['error'] as String? ??
          'Sign-in exchange failed (${res.statusCode}).';
      throw ApiException(message, statusCode: res.statusCode);
    }
    final session = body['session'];
    if (session is! String || session.isEmpty) {
      throw ApiException(
        'Sign-in exchange returned no session.',
        statusCode: res.statusCode,
      );
    }
    return session;
  }

  /// Whether the server exposes the OIDC (Authelia) login flow.
  static Future<bool> oidcEnabled(String baseUrl) async {
    try {
      final res = await Dio().get<dynamic>(
        '${normaliseServerUrl(baseUrl)}/api/auth/config',
        options: Options(validateStatus: (_) => true),
      );
      final data = res.data;
      if (data is Map<String, dynamic>) return data['oidc_enabled'] == true;
      if (data is String && data.isNotEmpty) {
        final decoded = jsonDecode(data);
        if (decoded is Map<String, dynamic>) {
          return decoded['oidc_enabled'] == true;
        }
      }
      return false;
    } catch (_) {
      return false;
    }
  }
}
