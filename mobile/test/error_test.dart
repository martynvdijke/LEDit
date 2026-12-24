import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:ledit/src/api_client.dart';

void main() {
  final request = RequestOptions(path: '/api/devices');

  test('ApiException keeps the server message', () {
    expect(friendlyError(ApiException('Server said no')), 'Server said no');
  });

  test('timeouts ask the user to try again', () {
    for (final type in [
      DioExceptionType.connectionTimeout,
      DioExceptionType.sendTimeout,
      DioExceptionType.receiveTimeout,
      DioExceptionType.transformTimeout,
    ]) {
      expect(
        friendlyError(DioException(requestOptions: request, type: type)),
        contains('took too long'),
      );
    }
  });

  test('connection failures point at the address and connection', () {
    expect(
      friendlyError(
        DioException(
          requestOptions: request,
          type: DioExceptionType.connectionError,
        ),
      ),
      contains('Could not reach the server'),
    );
    expect(
      friendlyError(
        DioException(
          requestOptions: request,
          type: DioExceptionType.unknown,
          error: const SocketException('refused'),
        ),
      ),
      contains('Could not reach the server'),
    );
    expect(
      friendlyError(const SocketException('refused')),
      contains('Could not reach the server'),
    );
  });

  test('bad responses mention the status code', () {
    final error = DioException(
      requestOptions: request,
      type: DioExceptionType.badResponse,
      response: Response<dynamic>(requestOptions: request, statusCode: 502),
    );
    expect(friendlyError(error), contains('502'));
  });

  test('unknown errors get a neutral message instead of an exception dump', () {
    final message = friendlyError(StateError('boom'));
    expect(message, contains('Something went wrong'));
    expect(message, isNot(contains('StateError')));
  });
}
