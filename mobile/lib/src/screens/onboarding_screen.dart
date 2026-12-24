import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../api_client.dart';
import '../state.dart';
import '../widgets/message_banner.dart';
import 'browser_login_screen.dart';

typedef BrowserLoginCallback = Future<String?> Function(
  BuildContext context,
  String serverUrl,
);
typedef ServerHealthCheck = Future<bool> Function(String baseUrl);
typedef ServerOidcCheck = Future<bool> Function(String baseUrl);
typedef SessionVerifier = Future<void> Function(SessionConfig config);

/// First-run (and sign-out) screen: point the app at a server and pick how to
/// authenticate. OIDC runs in the system browser (Custom Tab) because the IdP
/// owns the login form and keeps the SSO cookie; API tokens and
/// username/password cover headless servers.
///
/// The hosted instance is prefilled so the common path (log in to
/// ledit.vandijke.xyz) takes one tap, while the field stays editable for
/// self-hosted servers. A previously saved address always takes precedence.
///
/// The optional callbacks are test seams for the connection/login flow; the
/// app uses the server probe and Custom Tab implementation by default.
class OnboardingScreen extends ConsumerStatefulWidget {
  const OnboardingScreen({
    super.key,
    this.browserLogin,
    this.healthCheck,
    this.oidcCheck,
    this.sessionVerifier,
  });

  final BrowserLoginCallback? browserLogin;
  final ServerHealthCheck? healthCheck;
  final ServerOidcCheck? oidcCheck;
  final SessionVerifier? sessionVerifier;

  @override
  ConsumerState<OnboardingScreen> createState() => _OnboardingScreenState();
}

class _OnboardingScreenState extends ConsumerState<OnboardingScreen> {
  final _formKey = GlobalKey<FormState>();
  final _serverUrl = TextEditingController(text: defaultServerUrl);
  final _credential = TextEditingController();
  final _username = TextEditingController();
  final _password = TextEditingController();

  AuthMode _mode = AuthMode.oidc;
  bool _busy = false;
  bool _serverEdited = false;
  bool _obscurePassword = true;
  bool _obscureCredential = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    _restoreSavedServerUrl();
  }

  /// Prefills the address the user connected to before, if storage has one.
  ///
  /// A saved URL wins over [defaultServerUrl], but never over text the user
  /// has already typed on this screen.
  Future<void> _restoreSavedServerUrl() async {
    try {
      final saved = await ref.read(savedServerUrlProvider.future);
      if (!mounted || _serverEdited || saved == null || saved.isEmpty) return;
      setState(() {
        _serverUrl.text = saved;
        _serverUrl.selection = TextSelection.collapsed(offset: saved.length);
      });
    } catch (_) {
      // Unreadable storage falls back to the default instance.
    }
  }

  @override
  void dispose() {
    _serverUrl.dispose();
    _credential.dispose();
    _username.dispose();
    _password.dispose();
    super.dispose();
  }

  void _clearError() {
    if (_error != null) setState(() => _error = null);
  }

  Future<void> _connect() async {
    if (_busy) return;
    if (!(_formKey.currentState?.validate() ?? false)) return;
    FocusScope.of(context).unfocus();
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final serverUrl = normaliseServerUrl(_serverUrl.text);
      final reachable = await (widget.healthCheck ?? LeditApi.health)(
        serverUrl,
      );
      if (!reachable) {
        throw ApiException('Could not reach a LEDit server at $serverUrl.');
      }

      SessionConfig? config;
      if (_mode == AuthMode.oidc) {
        if (!await (widget.oidcCheck ?? LeditApi.oidcEnabled)(serverUrl)) {
          throw ApiException(
            'This server does not have OIDC enabled. '
            'Use an API token or username & password instead.',
          );
        }
        if (!mounted) return;
        final browserLogin =
            widget.browserLogin ??
            (BuildContext context, String url) =>
                BrowserLoginScreen.show(context, url);
        final cookie = await browserLogin(context, serverUrl);
        if (cookie == null) return; // The user closed the login page.
        config = SessionConfig(
          serverUrl: serverUrl,
          mode: AuthMode.oidc,
          sessionCookie: cookie,
        );
      } else if (_mode == AuthMode.password) {
        final cookie = await LeditApi.login(
          serverUrl,
          _username.text.trim(),
          _password.text,
        );
        config = SessionConfig(
          serverUrl: serverUrl,
          mode: AuthMode.oidcCookie,
          sessionCookie: cookie,
          username: _username.text.trim(),
        );
      } else {
        config = SessionConfig(
          serverUrl: serverUrl,
          mode: _mode,
          apiToken: _mode == AuthMode.apiToken ? _credential.text.trim() : null,
          sessionCookie: _mode == AuthMode.oidcCookie
              ? _credential.text.trim()
              : null,
        );
      }

      // Verify the credential against an authenticated read before persisting.
      final verifier = widget.sessionVerifier;
      if (verifier != null) {
        await verifier(config);
      } else {
        final api = LeditApi(
          baseUrl: config.baseUrl,
          headers: config.authHeaders,
        );
        await api.devices();
      }
      await ref.read(sessionControllerProvider.notifier).save(config);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } catch (e) {
      if (mounted) setState(() => _error = friendlyError(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  IconData _modeIcon(AuthMode mode) => switch (mode) {
    AuthMode.oidc => Icons.travel_explore,
    AuthMode.apiToken => Icons.key_outlined,
    AuthMode.password => Icons.person_outline,
    AuthMode.oidcCookie => Icons.cookie_outlined,
  };

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final notice = ref.watch(sessionNoticeProvider);

    return Scaffold(
      appBar: AppBar(title: const Text('Connect to LEDit')),
      body: SafeArea(
        child: Form(
          key: _formKey,
          child: ListView(
            padding: const EdgeInsets.fromLTRB(20, 8, 20, 32),
            children: [
              Center(
                child: ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 520),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Row(
                        children: [
                          Container(
                            padding: const EdgeInsets.all(8),
                            decoration: BoxDecoration(
                              color: scheme.surfaceContainerHigh,
                              borderRadius: BorderRadius.circular(20),
                              border: Border.all(color: scheme.outlineVariant),
                            ),
                            child: Image.asset(
                              'assets/brand/ledit-mark.png',
                              width: 56,
                              height: 56,
                              filterQuality: FilterQuality.medium,
                            ),
                          ),
                          const SizedBox(width: 16),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  'LED matrix remote',
                                  style: theme.textTheme.headlineSmall,
                                ),
                                const SizedBox(height: 4),
                                Text(
                                  'Control your matrices, switch playlists and '
                                  'scenes, and push priority messages from '
                                  'your phone.',
                                  style: theme.textTheme.bodyMedium?.copyWith(
                                    color: scheme.onSurfaceVariant,
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ],
                      ),
                      const SizedBox(height: 20),
                      Card(
                        child: Padding(
                          padding: const EdgeInsets.all(16),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              TextFormField(
                                controller: _serverUrl,
                                keyboardType: TextInputType.url,
                                textInputAction: TextInputAction.next,
                                autocorrect: false,
                                enableSuggestions: false,
                                autofillHints: const [AutofillHints.url],
                                onChanged: (_) {
                                  _serverEdited = true;
                                  _clearError();
                                },
                                decoration: const InputDecoration(
                                  labelText: 'Server URL',
                                  hintText: 'ledit.vandijke.xyz',
                                  prefixIcon: Icon(Icons.dns_outlined),
                                  helperText:
                                      'Use the default instance below, or '
                                      'enter another self-hosted LEDit server.',
                                  helperMaxLines: 2,
                                ),
                                validator: (value) => isValidServerUrl(
                                  value ?? '',
                                )
                                    ? null
                                    : 'Enter the LEDit server address',
                              ),
                              const SizedBox(height: 16),
                              DropdownButtonFormField<AuthMode>(
                                initialValue: _mode,
                                decoration: const InputDecoration(
                                  labelText: 'Authentication',
                                ),
                                items: [
                                  for (final mode in AuthMode.values)
                                    DropdownMenuItem(
                                      value: mode,
                                      child: Row(
                                        mainAxisSize: MainAxisSize.min,
                                        children: [
                                          Icon(
                                            _modeIcon(mode),
                                            size: 18,
                                            color: scheme.onSurfaceVariant,
                                          ),
                                          const SizedBox(width: 10),
                                          Text(mode.label),
                                        ],
                                      ),
                                    ),
                                ],
                                onChanged: (mode) {
                                  if (mode == null) return;
                                  setState(() {
                                    _mode = mode;
                                    _error = null;
                                  });
                                },
                              ),
                              const SizedBox(height: 16),
                              if (_mode == AuthMode.oidc)
                                _InfoPanel(
                                  icon: Icons.travel_explore,
                                  text:
                                      'Sign-in happens on your server\'s own '
                                      'login page, opened in your browser. '
                                      'Authelia (or the configured OIDC '
                                      'provider) handles your credentials; '
                                      'the app only keeps the session it '
                                      'issues.',
                                )
                              else if (_mode == AuthMode.password) ...[
                                TextFormField(
                                  controller: _username,
                                  autocorrect: false,
                                  enableSuggestions: false,
                                  textInputAction: TextInputAction.next,
                                  autofillHints: const [AutofillHints.username],
                                  onChanged: (_) => _clearError(),
                                  decoration: const InputDecoration(
                                    labelText: 'Username',
                                    prefixIcon: Icon(Icons.person_outline),
                                  ),
                                  validator: (value) =>
                                      (value == null || value.trim().isEmpty)
                                      ? 'Enter your username'
                                      : null,
                                ),
                                const SizedBox(height: 16),
                                TextFormField(
                                  controller: _password,
                                  obscureText: _obscurePassword,
                                  autocorrect: false,
                                  enableSuggestions: false,
                                  textInputAction: TextInputAction.done,
                                  autofillHints: const [AutofillHints.password],
                                  onChanged: (_) => _clearError(),
                                  onFieldSubmitted: (_) => _connect(),
                                  decoration: InputDecoration(
                                    labelText: 'Password',
                                    prefixIcon: const Icon(Icons.lock_outline),
                                    suffixIcon: IconButton(
                                      tooltip: _obscurePassword
                                          ? 'Show password'
                                          : 'Hide password',
                                      onPressed: () => setState(
                                        () => _obscurePassword =
                                            !_obscurePassword,
                                      ),
                                      icon: Icon(
                                        _obscurePassword
                                            ? Icons.visibility_outlined
                                            : Icons.visibility_off_outlined,
                                      ),
                                    ),
                                  ),
                                  validator: (value) =>
                                      (value == null || value.isEmpty)
                                      ? 'Enter your password'
                                      : null,
                                ),
                              ] else
                                TextFormField(
                                  controller: _credential,
                                  obscureText: _mode == AuthMode.apiToken
                                      ? _obscureCredential
                                      : false,
                                  autocorrect: false,
                                  enableSuggestions: false,
                                  maxLines: _mode == AuthMode.oidcCookie ? 3 : 1,
                                  textInputAction: _mode == AuthMode.oidcCookie
                                      ? TextInputAction.newline
                                      : TextInputAction.done,
                                  autofillHints: const [AutofillHints.password],
                                  onChanged: (_) => _clearError(),
                                  onFieldSubmitted: (_) => _connect(),
                                  decoration: InputDecoration(
                                    labelText: _mode == AuthMode.apiToken
                                        ? 'API token'
                                        : 'Session cookie value',
                                    prefixIcon: const Icon(Icons.key_outlined),
                                    prefixIconConstraints:
                                        _mode == AuthMode.oidcCookie
                                        ? const BoxConstraints(
                                            minWidth: 44,
                                            minHeight: 44,
                                          )
                                        : null,
                                    suffixIcon: _mode == AuthMode.apiToken
                                        ? IconButton(
                                            tooltip: _obscureCredential
                                                ? 'Show token'
                                                : 'Hide token',
                                            onPressed: () => setState(
                                              () => _obscureCredential =
                                                  !_obscureCredential,
                                            ),
                                            icon: Icon(
                                              _obscureCredential
                                                  ? Icons.visibility_outlined
                                                  : Icons
                                                        .visibility_off_outlined,
                                            ),
                                          )
                                        : null,
                                    helperText: _mode == AuthMode.apiToken
                                        ? 'Create one under Admin → API tokens.'
                                        : 'Sign in to LEDit in a browser, then '
                                              'copy the value of the '
                                              '"session" cookie.',
                                    helperMaxLines: 3,
                                  ),
                                  validator: (value) =>
                                      _mode != AuthMode.password &&
                                          (value == null ||
                                              value.trim().isEmpty)
                                      ? 'Required'
                                      : null,
                                ),
                            ],
                          ),
                        ),
                      ),
                      const SizedBox(height: 16),
                      if (notice != null) ...[
                        MessageBanner(
                          message: notice,
                          kind: MessageKind.warning,
                        ),
                        const SizedBox(height: 12),
                      ],
                      if (_error != null) ...[
                        MessageBanner(message: _error!),
                        const SizedBox(height: 12),
                      ],
                      FilledButton.icon(
                        onPressed: _busy ? null : _connect,
                        icon: _busy
                            ? SizedBox(
                                width: 16,
                                height: 16,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                  color: scheme.onPrimary,
                                ),
                              )
                            : const Icon(Icons.link),
                        label: Text(
                          _busy
                              ? 'Connecting…'
                              : _mode == AuthMode.oidc
                              ? 'Sign in with browser'
                              : 'Connect',
                        ),
                      ),
                      const SizedBox(height: 14),
                      Row(
                        mainAxisAlignment: MainAxisAlignment.center,
                        children: [
                          Icon(
                            Icons.verified_user_outlined,
                            size: 14,
                            color: scheme.onSurfaceVariant,
                          ),
                          const SizedBox(width: 6),
                          Flexible(
                            child: Text(
                              'Your password never leaves your server.',
                              style: theme.textTheme.bodySmall?.copyWith(
                                color: scheme.onSurfaceVariant,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ],
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _InfoPanel extends StatelessWidget {
  const _InfoPanel({required this.icon, required this.text});

  final IconData icon;
  final String text;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: scheme.secondaryContainer.withValues(alpha: 0.45),
        borderRadius: BorderRadius.circular(14),
        border: Border.all(
          color: scheme.secondary.withValues(alpha: 0.25),
        ),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(icon, size: 20, color: scheme.secondary),
          const SizedBox(width: 12),
          Expanded(
            child: Text(
              text,
              style: theme.textTheme.bodySmall?.copyWith(
                color: scheme.onSurface,
                height: 1.4,
              ),
            ),
          ),
        ],
      ),
    );
  }
}
