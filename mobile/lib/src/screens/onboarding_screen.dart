import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../api_client.dart';
import '../device_pairing.dart';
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
typedef PairingStarter = Future<PairingStart> Function(
  String serverUrl, {
  String? deviceName,
});
typedef PairingPoller = Future<PairingPollResult> Function(
  String serverUrl,
  String deviceCode,
);
typedef PairingUrlOpener = Future<bool> Function(String url);
typedef PairingDelay = Future<void> Function(Duration duration);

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
    this.pairingStart,
    this.pairingPoll,
    this.pairingOpenUrl,
    this.pairingDelay,
  });

  final BrowserLoginCallback? browserLogin;
  final ServerHealthCheck? healthCheck;
  final ServerOidcCheck? oidcCheck;
  final SessionVerifier? sessionVerifier;
  final PairingStarter? pairingStart;
  final PairingPoller? pairingPoll;
  final PairingUrlOpener? pairingOpenUrl;
  final PairingDelay? pairingDelay;

  @override
  ConsumerState<OnboardingScreen> createState() => _OnboardingScreenState();
}

class _OnboardingScreenState extends ConsumerState<OnboardingScreen> {
  final _formKey = GlobalKey<FormState>();
  final _scrollController = ScrollController();
  final _pairingCardKey = GlobalKey();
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

  // Active device pairing state. The generation counter invalidates any poll
  // loop still in flight after a cancel or a fresh start.
  PairingStart? _pairing;
  bool _pairingStarting = false;
  bool _pairingFinishing = false;
  int _pairingGeneration = 0;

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
    _pairingGeneration++;
    _scrollController.dispose();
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
          mode: AuthMode.password,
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

  String _pairingDeviceName() {
    final os = Platform.operatingSystem;
    if (os.isEmpty) return 'LEDit mobile';
    return 'LEDit ${os[0].toUpperCase()}${os.substring(1)}';
  }

  Future<bool> _defaultOpenPairingUrl(String url) async {
    try {
      return await launchUrl(
        Uri.parse(url),
        mode: LaunchMode.externalApplication,
      );
    } catch (_) {
      return false;
    }
  }

  Future<void> _startPairing() async {
    if (_busy || _pairingStarting || _pairingFinishing) return;
    if (!(_formKey.currentState?.validate() ?? false)) return;
    FocusScope.of(context).unfocus();
    setState(() {
      _pairingStarting = true;
      _error = null;
    });
    final generation = ++_pairingGeneration;
    try {
      final serverUrl = normaliseServerUrl(_serverUrl.text);
      final reachable = await (widget.healthCheck ?? LeditApi.health)(
        serverUrl,
      );
      if (!reachable) {
        throw ApiException('Could not reach a LEDit server at $serverUrl.');
      }
      final start =
          widget.pairingStart ??
          (url, {String? deviceName}) =>
              PairingClient().start(url, deviceName: deviceName);
      final session = await start(serverUrl, deviceName: _pairingDeviceName());
      if (!mounted || generation != _pairingGeneration) return;
      setState(() {
        _pairing = session;
        _pairingStarting = false;
      });
      _revealPairingCard();
      _pollPairing(generation, serverUrl, session);
    } on ApiException catch (e) {
      if (mounted && generation == _pairingGeneration) {
        setState(() {
          _pairingStarting = false;
          _error = e.message;
        });
      }
    } catch (e) {
      if (mounted && generation == _pairingGeneration) {
        setState(() {
          _pairingStarting = false;
          _error = friendlyError(e);
        });
      }
    }
  }

  /// Brings the newly created pairing card fully into view so its code,
  /// Cancel button and waiting status are never left below the fold.
  void _revealPairingCard() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final target = _pairingCardKey.currentContext;
      if (target == null) return;
      Scrollable.ensureVisible(
        target,
        alignment: 0.04,
        duration: const Duration(milliseconds: 250),
        curve: Curves.easeOutCubic,
      );
    });
  }

  Future<void> _pollPairing(
    int generation,
    String serverUrl,
    PairingStart start,
  ) async {
    final poll =
        widget.pairingPoll ??
        (url, deviceCode) => PairingClient().poll(url, deviceCode);
    final delay = widget.pairingDelay ?? Future<void>.delayed;
    final deadline = DateTime.now().add(
      Duration(seconds: start.expiresIn > 0 ? start.expiresIn : 600),
    );
    var interval = Duration(seconds: start.interval > 0 ? start.interval : 2);
    var backoff = interval;

    bool stale() => !mounted || generation != _pairingGeneration;

    while (!stale()) {
      if (DateTime.now().isAfter(deadline)) {
        _failPairing(
          generation,
          'This pairing code has expired. Start again for a new code.',
        );
        return;
      }
      PairingPollResult result;
      try {
        result = await poll(serverUrl, start.deviceCode);
      } catch (e) {
        if (stale()) return;
        // Transient network/server failure: keep trying with backoff until
        // the pairing deadline or cancellation.
        await delay(backoff);
        backoff = backoff * 2 > const Duration(seconds: 10)
            ? const Duration(seconds: 10)
            : backoff * 2;
        continue;
      }
      if (stale()) return;

      if (result is PairingApproved) {
        await _finishPairing(generation, serverUrl, result);
        return;
      }
      if (result is PairingPending) {
        backoff = interval;
        await delay(interval);
        continue;
      }
      if (result is PairingSlowDown) {
        interval += Duration(
          seconds: result.retryAfterSeconds > 0 ? result.retryAfterSeconds : 5,
        );
        backoff = interval;
        await delay(interval);
        continue;
      }
      if (result is PairingFailure) {
        if (result.retryable) {
          await delay(backoff);
          backoff = backoff * 2 > const Duration(seconds: 10)
              ? const Duration(seconds: 10)
              : backoff * 2;
          continue;
        }
        _failPairing(generation, result.message);
        return;
      }
    }
  }

  Future<void> _finishPairing(
    int generation,
    String serverUrl,
    PairingApproved approved,
  ) async {
    if (!mounted || generation != _pairingGeneration) return;
    setState(() => _pairingFinishing = true);
    final config = SessionConfig(
      serverUrl: serverUrl,
      mode: AuthMode.pairing,
      sessionCookie: approved.token,
      username: approved.user.username.isEmpty ? null : approved.user.username,
    );
    try {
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
      if (!mounted || generation != _pairingGeneration) return;
      await ref.read(sessionControllerProvider.notifier).save(config);
      if (!mounted) return;
      setState(() {
        _pairing = null;
        _pairingFinishing = false;
      });
    } on ApiException catch (e) {
      if (mounted && generation == _pairingGeneration) {
        setState(() {
          _pairing = null;
          _pairingFinishing = false;
          _error = e.message;
        });
      }
    } catch (e) {
      if (mounted && generation == _pairingGeneration) {
        setState(() {
          _pairing = null;
          _pairingFinishing = false;
          _error = friendlyError(e);
        });
      }
    }
  }

  void _failPairing(int generation, String message) {
    if (!mounted || generation != _pairingGeneration) return;
    setState(() {
      _pairing = null;
      _pairingStarting = false;
      _pairingFinishing = false;
      _error = message;
    });
  }

  void _cancelPairing() {
    _pairingGeneration++;
    setState(() {
      _pairing = null;
      _pairingStarting = false;
      _pairingFinishing = false;
    });
  }

  Future<void> _openPairingBrowser(PairingStart start) async {
    final opener = widget.pairingOpenUrl ?? _defaultOpenPairingUrl;
    final preferred = start.verificationUriComplete.isNotEmpty
        ? start.verificationUriComplete
        : start.verificationUri;
    final opened = await opener(preferred);
    if (!opened &&
        preferred != start.verificationUri &&
        start.verificationUri.isNotEmpty) {
      await opener(start.verificationUri);
    }
  }

  Future<void> _copyPairingCode(PairingStart start) async {
    await Clipboard.setData(
      ClipboardData(text: formatPairingCode(start.userCode)),
    );
  }

  IconData _modeIcon(AuthMode mode) => switch (mode) {
    AuthMode.oidc => Icons.travel_explore,
    AuthMode.apiToken => Icons.key_outlined,
    AuthMode.password => Icons.person_outline,
    AuthMode.oidcCookie => Icons.cookie_outlined,
    AuthMode.pairing => Icons.qr_code_2_outlined,
  };

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final notice = ref.watch(sessionNoticeProvider);
    final textScale = MediaQuery.textScalerOf(context)
        .scale(1.0)
        .clamp(1.0, 2.0);
    final toolbarHeight = 56.0 + (textScale - 1.0) * 56.0;

    return Scaffold(
      appBar: AppBar(
        toolbarHeight: toolbarHeight,
        title: const Text('Connect to LEDit', maxLines: 2),
      ),
      body: SafeArea(
        child: Form(
          key: _formKey,
          child: ListView(
            controller: _scrollController,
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
                                      'Use the prefilled instance above, or '
                                      'enter another self-hosted LEDit server.',
                                  helperMaxLines: 4,
                                ),
                                validator: (value) =>
                                    isValidServerUrl(value ?? '')
                                    ? null
                                    : 'Enter the LEDit server address',
                              ),
                              const SizedBox(height: 16),
                              DropdownButtonFormField<AuthMode>(
                                initialValue: _mode,
                                isExpanded: true,
                                itemHeight: null,
                                decoration: const InputDecoration(
                                  labelText: 'Authentication',
                                ),
                                items: [
                                  for (final mode in AuthMode.loginChoices)
                                    DropdownMenuItem(
                                      value: mode,
                                      child: _AuthOption(
                                        icon: _modeIcon(mode),
                                        label: mode.label,
                                      ),
                                    ),
                                ],
                                // The closed field has a fixed single-line
                                // height; scale the full label down if needed
                                // instead of clipping it at large text sizes.
                                selectedItemBuilder: (context) => [
                                  for (final mode in AuthMode.loginChoices)
                                    FittedBox(
                                      fit: BoxFit.scaleDown,
                                      alignment: Alignment.centerLeft,
                                      child: _AuthOption(
                                        icon: _modeIcon(mode),
                                        label: mode.label,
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
                                  maxLines: _mode == AuthMode.oidcCookie
                                      ? 3
                                      : 1,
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
                                    helperMaxLines: 5,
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
                      FilledButton(
                        onPressed: _busy ? null : _connect,
                        child: _ButtonLabel(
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
                          label: _busy
                              ? 'Connecting…'
                              : _mode == AuthMode.oidc
                              ? 'Sign in with browser'
                              : 'Connect',
                        ),
                      ),
                      const SizedBox(height: 10),
                      OutlinedButton(
                        onPressed:
                            (_busy ||
                                _pairingStarting ||
                                _pairingFinishing ||
                                _pairing != null)
                            ? null
                            : _startPairing,
                        child: _ButtonLabel(
                          icon: _pairingStarting
                              ? const SizedBox(
                                  width: 16,
                                  height: 16,
                                  child: CircularProgressIndicator(
                                    strokeWidth: 2,
                                  ),
                                )
                              : const Icon(Icons.qr_code_2_outlined),
                          label: _pairingStarting
                              ? 'Starting…'
                              : 'Sign in with code',
                        ),
                      ),
                      if (_pairing != null) ...[
                        const SizedBox(height: 14),
                        KeyedSubtree(
                          key: _pairingCardKey,
                          child: _PairingCard(
                            start: _pairing!,
                            busy: _pairingFinishing,
                            onOpen: () => _openPairingBrowser(_pairing!),
                            onCopy: () => _copyPairingCode(_pairing!),
                            onCancel: _cancelPairing,
                          ),
                        ),
                      ],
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
        border: Border.all(color: scheme.secondary.withValues(alpha: 0.25)),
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

/// Shows the 6-character code, instructions and actions for device pairing.
class _PairingCard extends StatelessWidget {
  const _PairingCard({
    required this.start,
    required this.busy,
    required this.onOpen,
    required this.onCopy,
    required this.onCancel,
  });

  final PairingStart start;
  final bool busy;
  final VoidCallback onOpen;
  final VoidCallback onCopy;
  final VoidCallback onCancel;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return Card(
      key: const Key('pairing-card'),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Icon(Icons.qr_code_scanner, color: scheme.primary),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'Pair this device',
                    style: theme.textTheme.titleMedium,
                  ),
                ),
                if (busy)
                  const SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
              ],
            ),
            const SizedBox(height: 12),
            Center(
              child: FittedBox(
                fit: BoxFit.scaleDown,
                child: SelectableText(
                  start.displayCode,
                  key: const Key('pairing-code'),
                  textAlign: TextAlign.center,
                  style: theme.textTheme.displaySmall?.copyWith(
                    fontFamily: 'monospace',
                    fontWeight: FontWeight.bold,
                    letterSpacing: 6,
                  ),
                ),
              ),
            ),
            const SizedBox(height: 12),
            Text(
              'On a signed-in phone or computer, open '
              '${start.verificationUri} and enter this code.',
              textAlign: TextAlign.center,
              style: theme.textTheme.bodySmall?.copyWith(
                color: scheme.onSurfaceVariant,
                height: 1.4,
              ),
            ),
            const SizedBox(height: 12),
            Wrap(
              alignment: WrapAlignment.center,
              spacing: 8,
              runSpacing: 8,
              children: [
                OutlinedButton.icon(
                  onPressed: onOpen,
                  icon: const Icon(Icons.open_in_browser, size: 18),
                  label: const Text('Open browser'),
                ),
                OutlinedButton.icon(
                  onPressed: onCopy,
                  icon: const Icon(Icons.copy, size: 18),
                  label: const Text('Copy code'),
                ),
                TextButton(onPressed: onCancel, child: const Text('Cancel')),
              ],
            ),
            const SizedBox(height: 6),
            Text(
              busy ? 'Finishing sign-in…' : 'Waiting for approval…',
              textAlign: TextAlign.center,
              style: theme.textTheme.bodySmall?.copyWith(
                color: scheme.onSurfaceVariant,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Button content that keeps its icon centred while allowing a long label to
/// wrap at large text scales instead of overflowing.
class _ButtonLabel extends StatelessWidget {
  const _ButtonLabel({required this.icon, required this.label});

  final Widget icon;
  final String label;

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        icon,
        const SizedBox(width: 8),
        Flexible(child: Text(label, textAlign: TextAlign.center)),
      ],
    );
  }
}

/// One authentication choice shown in the onboarding dropdown.
///
/// Menu entries may wrap at large text scales; the closed field wraps the
/// option in a [FittedBox] so the full label stays visible.
class _AuthOption extends StatelessWidget {
  const _AuthOption({required this.icon, required this.label});

  final IconData icon;
  final String label;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Icon(icon, size: 18, color: scheme.onSurfaceVariant),
        const SizedBox(width: 10),
        Flexible(child: Text(label)),
      ],
    );
  }
}
