import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_web_auth_2/flutter_web_auth_2.dart';

import '../api_client.dart';

/// Opens the URL with the platform's external authentication UI.
///
/// On Android this is a Custom Tab in the system browser, so the Authelia SSO
/// cookie and any other browser session persist across logins.
typedef ExternalAuthLauncher = Future<String> Function({
  required String url,
  required String callbackUrlScheme,
});

Future<String> launchExternalAuth({
  required String url,
  required String callbackUrlScheme,
}) {
  return FlutterWebAuth2.authenticate(
    url: url,
    callbackUrlScheme: callbackUrlScheme,
  );
}

/// Browser-based login against a LEDit server.
///
/// The OIDC dance (discovery, Authelia's own login form, callback) happens in
/// the system browser via [FlutterWebAuth2.authenticate]. The server marks the
/// flow as mobile (`?mobile=1`) and redirects back to `ledit://auth?code=...`;
/// this helper validates the callback, exchanges the one-time code for a
/// normal `session` value, and returns it. Returns `null` when the user backs
/// out of the browser.
class BrowserLoginScreen {
  BrowserLoginScreen._();

  /// Runs the Custom Tab flow and resolves with the session cookie value.
  static Future<String?> show(
    BuildContext context,
    String serverUrl, {
    ExternalAuthLauncher? launcher,
    Future<String> Function(String baseUrl, String code)? exchange,
  }) async {
    final baseUrl = normaliseServerUrl(serverUrl);
    final launch = launcher ?? launchExternalAuth;
    final String callback;
    try {
      callback = await launch(
        url: mobileOidcLoginUrl(baseUrl),
        callbackUrlScheme: mobileAuthCallbackScheme,
      );
    } on PlatformException catch (e) {
      if (e.code == 'CANCELED') return null;
      throw ApiException(
        (e.message != null && e.message!.isNotEmpty)
            ? e.message!
            : 'Could not open the sign-in browser.',
      );
    }
    final code = mobileAuthCodeFromCallback(callback);
    final doExchange =
        exchange ?? (base, value) => LeditApi.exchangeMobileCode(base, value);
    return doExchange(baseUrl, code);
  }
}
