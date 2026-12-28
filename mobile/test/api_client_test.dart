import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/api_client.dart';

/// Records every request and answers from a scripted handler.
class _RecordingAdapter implements HttpClientAdapter {
  _RecordingAdapter(this.handler);

  ResponseBody Function(RequestOptions options) handler;
  final List<RequestOptions> requests = [];

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    requests.add(options);
    return handler(options);
  }

  @override
  void close({bool force = false}) {}
}

ResponseBody _json(Object body, {int status = 200}) => ResponseBody.fromString(
  jsonEncode(body),
  status,
  headers: {
    Headers.contentTypeHeader: [Headers.jsonContentType],
  },
);

void main() {
  late _RecordingAdapter adapter;
  late LeditApi api;

  LeditApi buildApi(ResponseBody Function(RequestOptions) handler) {
    adapter = _RecordingAdapter(handler);
    final dio = Dio()..httpClientAdapter = adapter;
    return LeditApi(
      baseUrl: 'http://ledit.local:8081',
      headers: const {'Authorization': 'Bearer tok'},
      dio: dio,
    );
  }

  test('devices() reads the fleet payload', () async {
    api = buildApi(
      (_) => _json({
        'devices': [
          {
            'id': 1,
            'name': 'Matrix',
            'enabled': true,
            'width': 64,
            'height': 32,
            'online': true,
          },
        ],
      }),
    );

    final devices = await api.devices();

    expect(devices, hasLength(1));
    expect(devices.first.name, 'Matrix');
    expect(adapter.requests.single.uri.path, '/api/devices');
    expect(adapter.requests.single.headers['Authorization'], 'Bearer tok');
  });

  test('setBrightness posts the level to the device route', () async {
    api = buildApi((_) => _json({'status': 'ok'}));

    await api.setBrightness(7, 35);

    final request = adapter.requests.single;
    expect(request.uri.path, '/api/devices/7/brightness');
    expect(jsonDecode(request.data as String), {'level': 35});
  });

  test('select posts the target grammar', () async {
    api = buildApi((_) => _json({'status': 'ok'}));

    await api.select(7, 'scene:3');

    final request = adapter.requests.single;
    expect(request.uri.path, '/api/devices/7/select');
    expect(jsonDecode(request.data as String), {'target': 'scene:3'});
  });

  test('sendMessage includes the TTL only when set', () async {
    api = buildApi((_) => _json({'status': 'ok'}));

    await api.sendMessage(7, 'Dinner time', ttlSeconds: 30);
    expect(jsonDecode(adapter.requests.last.data as String), {
      'text': 'Dinner time',
      'ttl': 30,
    });

    await api.sendMessage(7, 'Dinner time');
    expect(jsonDecode(adapter.requests.last.data as String), {
      'text': 'Dinner time',
    });
  });

  test('errors surface the server message', () async {
    api = buildApi((_) => _json({'error': 'device not found'}, status: 404));

    expect(
      () => api.setBrightness(999, 50),
      throwsA(
        isA<ApiException>()
            .having((e) => e.message, 'message', 'device not found')
            .having((e) => e.statusCode, 'statusCode', 404),
      ),
    );
  });

  test('previewUri targets the device preview WebSocket', () {
    api = buildApi((_) => _json({}));
    expect(
      api.previewUri(4).toString(),
      'ws://ledit.local:8081/ws/device/4/preview',
    );
  });

  test('login captures the session cookie from Set-Cookie', () {
    expect(
      sessionCookieFromSetCookieFrom('session=xyz; Path=/; HttpOnly'),
      'xyz',
    );
  });

  test('server URL validation requires a real host', () {
    expect(isValidServerUrl('ledit.local:8081'), isTrue);
    expect(isValidServerUrl('https://ledit.example.com'), isTrue);
    expect(isValidServerUrl('  http://192.168.1.10:8081/  '), isTrue);
    expect(isValidServerUrl(''), isFalse);
    expect(isValidServerUrl('   '), isFalse);
    expect(isValidServerUrl('http://'), isFalse);
    expect(isValidServerUrl('https://'), isFalse);
  });

  test('mobile OIDC login URL marks the flow as mobile', () {
    expect(
      mobileOidcLoginUrl('ledit.local:8081/'),
      'http://ledit.local:8081/api/auth/oidc/login?mobile=1',
    );
  });

  test('mobile callback parsing accepts ledit://auth code', () {
    expect(
      mobileAuthCodeFromCallback('ledit://auth?code=one-time-code'),
      'one-time-code',
    );
  });

  test('mobile callback parsing surfaces provider errors', () {
    expect(
      () => mobileAuthCodeFromCallback('ledit://auth?error=access_denied'),
      throwsA(
        isA<ApiException>().having(
          (e) => e.message,
          'message',
          'access_denied',
        ),
      ),
    );
  });

  test('mobile callback parsing rejects wrong origin and missing code', () {
    for (final bad in [
      'https://auth?code=x',
      'ledit://other?code=x',
      'ledit://auth?error=',
      'ledit://auth',
      'not a url',
    ]) {
      expect(
        () => mobileAuthCodeFromCallback(bad),
        throwsA(isA<ApiException>()),
        reason: bad,
      );
    }
  });

  test('mobile callback parsing handles real Custom Tab variations', () {
    // Uri decodes query values and ignores unrelated parameters.
    expect(
      mobileAuthCodeFromCallback(
        'ledit://auth?code=a%2Bb_c-1&state=s&iss=https%3A%2F%2Fidp.example',
      ),
      'a+b_c-1',
    );
    // Trailing slash, mixed-case scheme/host and surrounding whitespace.
    expect(
      mobileAuthCodeFromCallback('  LEDIT://Auth/?code=trailing-slash  '),
      'trailing-slash',
    );
    // A provider error wins even if a stale code is also present.
    expect(
      () => mobileAuthCodeFromCallback(
        'ledit://auth?code=stale&error=Invalid+OIDC+state',
      ),
      throwsA(
        isA<ApiException>().having(
          (e) => e.message,
          'message',
          'Invalid OIDC state',
        ),
      ),
    );
  });

  test('exchangeMobileCode posts the code and parses session', () async {
    final adapter = _RecordingAdapter((_) => _json({'session': 'sess-123'}));
    final dio = Dio()..httpClientAdapter = adapter;

    final session = await LeditApi.exchangeMobileCode(
      'http://ledit.local:8081/',
      'one-time-code',
      dio: dio,
    );

    expect(session, 'sess-123');
    final request = adapter.requests.single;
    expect(request.method, 'POST');
    expect(
      request.uri.toString(),
      'http://ledit.local:8081/api/auth/mobile/exchange',
    );
    expect(jsonDecode(request.data as String), {'code': 'one-time-code'});
  });

  test('exchangeMobileCode surfaces server errors', () async {
    final adapter = _RecordingAdapter(
      (_) => _json({'error': 'invalid_code'}, status: 400),
    );
    final dio = Dio()..httpClientAdapter = adapter;

    await expectLater(
      LeditApi.exchangeMobileCode('http://ledit.local:8081', 'used', dio: dio),
      throwsA(
        isA<ApiException>()
            .having((e) => e.message, 'message', 'invalid_code')
            .having((e) => e.statusCode, 'statusCode', 400),
      ),
    );
  });

  test('exchangeMobileCode rejects a response without a session', () async {
    final adapter = _RecordingAdapter((_) => _json({'session': ''}));
    final dio = Dio()..httpClientAdapter = adapter;

    await expectLater(
      LeditApi.exchangeMobileCode('http://ledit.local:8081', 'code', dio: dio),
      throwsA(isA<ApiException>()),
    );
  });

  test(
    'exchangeMobileCode handles non-JSON error bodies and 404 disabled',
    () async {
      final adapter = _RecordingAdapter(
        (_) => ResponseBody.fromString('<html>bad gateway</html>', 502),
      );
      final dio = Dio()..httpClientAdapter = adapter;
      await expectLater(
        LeditApi.exchangeMobileCode(
          'http://ledit.local:8081',
          'code',
          dio: dio,
        ),
        throwsA(
          isA<ApiException>()
              .having((e) => e.message, 'message', contains('502'))
              .having((e) => e.statusCode, 'statusCode', 502),
        ),
      );

      adapter.handler = (_) => _json({'error': 'oidc_disabled'}, status: 404);
      await expectLater(
        LeditApi.exchangeMobileCode(
          'http://ledit.local:8081',
          'code',
          dio: dio,
        ),
        throwsA(
          isA<ApiException>()
              .having((e) => e.message, 'message', 'oidc_disabled')
              .having((e) => e.statusCode, 'statusCode', 404),
        ),
      );
    },
  );

  test('exchangeMobileCode lets network errors reach friendlyError', () async {
    final dio = Dio()
      ..httpClientAdapter = _RecordingAdapter((_) {
        throw DioException(
          requestOptions: RequestOptions(path: '/api/auth/mobile/exchange'),
          type: DioExceptionType.connectionError,
        );
      });
    await expectLater(
      LeditApi.exchangeMobileCode('http://ledit.local:8081', 'code', dio: dio),
      throwsA(
        isA<DioException>().having(
          (e) => friendlyError(e),
          'friendlyError',
          contains('Could not reach the server'),
        ),
      ),
    );
  });
}

/// Local indirection so the assertion documents the header format the login
/// flow depends on.
String? sessionCookieFromSetCookieFrom(String header) =>
    sessionCookieFromSetCookie(header);
