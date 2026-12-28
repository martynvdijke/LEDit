import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../api_client.dart';
import '../push/notification_controller.dart';
import '../state.dart';
import '../theme.dart';
import '../widgets/app_version_label.dart';
import '../widgets/dialogs.dart';
import '../widgets/message_banner.dart';

/// Account and legal settings for the signed-in remote.
///
/// The Android app has no local account database: everything shown here comes
/// from the server, and deletion goes through the same `DELETE /api/v1/me`
/// endpoint as the web page.
class SettingsScreen extends ConsumerStatefulWidget {
  const SettingsScreen({super.key});

  static Future<void> open(BuildContext context) {
    return Navigator.of(context).push<void>(
      MaterialPageRoute(builder: (_) => const SettingsScreen()),
    );
  }

  @override
  ConsumerState<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends ConsumerState<SettingsScreen>
    with WidgetsBindingObserver {
  String _username = '';
  String? _error;
  bool _loading = true;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _load();
    // Push availability can change while the app is running; re-check when
    // Settings opens instead of reusing the session's first answer.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      unawaited(ref.read(notificationControllerProvider.notifier).refresh());
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      unawaited(ref.read(notificationControllerProvider.notifier).refresh());
    }
  }

  Future<void> _load() async {
    final api = ref.read(apiProvider);
    final session = ref.read(sessionControllerProvider).value;
    final fallback = session?.username ?? '';
    if (api == null) {
      setState(() {
        _username = fallback;
        _loading = false;
      });
      return;
    }
    if (mounted) {
      setState(() {
        _loading = true;
        _error = null;
      });
    }
    try {
      final profile = await api.me();
      if (!mounted) return;
      setState(() {
        _username = (profile['username'] as String?) ?? fallback;
        _loading = false;
        _error = null;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _username = fallback;
        _error = friendlyError(error);
        _loading = false;
      });
    }
  }

  Future<void> _openLegal(String path) async {
    final session = ref.read(sessionControllerProvider).value;
    if (session == null) return;
    final uri = Uri.parse('${session.baseUrl}$path');
    try {
      final launched = await launchUrl(uri, mode: LaunchMode.externalApplication);
      if (!launched && mounted) {
        showLeditSnackBar(context, 'Could not open $uri');
      }
    } catch (_) {
      if (mounted) showLeditSnackBar(context, 'Could not open $uri');
    }
  }

  Future<void> _deleteAccount() async {
    final api = ref.read(apiProvider);
    if (api == null || _username.isEmpty) return;
    final deleted = await showDialog<bool>(
      context: context,
      builder: (_) => _DeleteAccountDialog(api: api, username: _username),
    );
    if (deleted != true || !mounted) return;
    await ref.read(sessionControllerProvider.notifier).signOut();
    if (!mounted) return;
    Navigator.of(context).popUntil((route) => route.isFirst);
  }

  Future<void> _signOut() async {
    final session = ref.read(sessionControllerProvider).value;
    final host = session == null
        ? null
        : Uri.tryParse(session.baseUrl)?.host ?? session.baseUrl;
    final confirmed = await confirmSignOut(context, host: host);
    if (!confirmed || !mounted) return;
    await ref.read(sessionControllerProvider.notifier).signOut();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final session = ref.watch(sessionControllerProvider).value;
    final notifications = ref.watch(notificationControllerProvider);
    final themeMode = ref.watch(themeControllerProvider);
    final host = session == null
        ? 'No active session'
        : Uri.tryParse(session.baseUrl)?.host ?? session.baseUrl;
    final initial = _username.trim().isEmpty
        ? null
        : _username.trim().characters.first.toUpperCase();

    return Scaffold(
      appBar: AppBar(title: const Text('Settings')),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.fromLTRB(20, 8, 20, 36),
          children: [
            Center(
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 640),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    const _SectionTitle('Appearance'),
                    Card(
                      child: Padding(
                        padding: const EdgeInsets.all(14),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Row(
                              children: [
                                Icon(
                                  Icons.palette_outlined,
                                  color: scheme.onSurfaceVariant,
                                ),
                                const SizedBox(width: 12),
                                Expanded(
                                  child: Column(
                                    crossAxisAlignment:
                                        CrossAxisAlignment.start,
                                    children: [
                                      Text(
                                        'Theme',
                                        style: theme.textTheme.bodyLarge
                                            ?.copyWith(
                                              fontWeight: FontWeight.w500,
                                            ),
                                      ),
                                      Text(
                                        themeMode == ThemeMode.system
                                            ? 'Following your phone'
                                            : '${themeModeLabel(themeMode)} theme',
                                        style: theme.textTheme.bodySmall
                                            ?.copyWith(
                                              color: scheme.onSurfaceVariant,
                                            ),
                                      ),
                                    ],
                                  ),
                                ),
                              ],
                            ),
                            const SizedBox(height: 12),
                            SegmentedButton<ThemeMode>(
                              showSelectedIcon: false,
                              segments: const [
                                ButtonSegment(
                                  value: ThemeMode.system,
                                  label: Text('System'),
                                ),
                                ButtonSegment(
                                  value: ThemeMode.light,
                                  label: Text('Light'),
                                ),
                                ButtonSegment(
                                  value: ThemeMode.dark,
                                  label: Text('Dark'),
                                ),
                              ],
                              selected: {themeMode},
                              onSelectionChanged: (selection) => unawaited(
                                ref
                                    .read(themeControllerProvider.notifier)
                                    .setMode(selection.first),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                    const SizedBox(height: 24),
                    const _SectionTitle('Account'),
                    Card(
                      child: ListTile(
                        leading: CircleAvatar(
                          backgroundColor: scheme.primaryContainer,
                          foregroundColor: scheme.onPrimaryContainer,
                          child: initial == null
                              ? const Icon(Icons.person_outline)
                              : Text(
                                  initial,
                                  style: theme.textTheme.titleMedium?.copyWith(
                                    color: scheme.onPrimaryContainer,
                                  ),
                                ),
                        ),
                        title: Text(
                          _username.isEmpty ? 'Signed in' : _username,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                        subtitle: Text(
                          session == null
                              ? host
                              : '$host · ${session.mode.sessionLabel}',
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                        ),
                        trailing: _loading
                            ? const SizedBox(
                                width: 18,
                                height: 18,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                ),
                              )
                            : null,
                      ),
                    ),
                    if (_error != null) ...[
                      const SizedBox(height: 10),
                      MessageBanner(
                        message: _error!,
                        actionLabel: 'Retry',
                        onAction: _load,
                      ),
                    ],
                    const SizedBox(height: 24),
                    const _SectionTitle('Notifications'),
                    Card(
                      child: notifications.available
                          ? SwitchListTile(
                              secondary: const Icon(
                                Icons.notifications_outlined,
                              ),
                              title: const Text('Alert notifications'),
                              subtitle: Text(
                                notifications.enabled
                                    ? 'This device receives alerts when a source fails or a device goes offline.'
                                    : 'Get a push notification when a source fails or a device goes offline.',
                              ),
                              value: notifications.enabled,
                              onChanged: notifications.busy
                                  ? null
                                  : (value) => unawaited(
                                      ref
                                          .read(
                                            notificationControllerProvider
                                                .notifier,
                                          )
                                          .setEnabled(value),
                                    ),
                            )
                          : ListTile(
                              leading: const Icon(
                                Icons.notifications_off_outlined,
                              ),
                              title: const Text('Alert notifications'),
                              subtitle: Text(
                                notifications.busy
                                    ? 'Checking with the server…'
                                    : 'This server has not configured push notifications.',
                              ),
                              trailing: notifications.busy
                                  ? const SizedBox(
                                      width: 18,
                                      height: 18,
                                      child: CircularProgressIndicator(
                                        strokeWidth: 2,
                                      ),
                                    )
                                  : null,
                            ),
                    ),
                    if (notifications.error.isNotEmpty) ...[
                      const SizedBox(height: 10),
                      MessageBanner(message: notifications.error),
                    ],
                    const SizedBox(height: 24),
                    const _SectionTitle('Legal'),
                    Card(
                      clipBehavior: Clip.antiAlias,
                      child: Column(
                        children: [
                          ListTile(
                            leading: const Icon(Icons.privacy_tip_outlined),
                            title: const Text('Privacy policy'),
                            trailing: const Icon(
                              Icons.open_in_new,
                              size: 18,
                            ),
                            onTap: () => _openLegal('/privacy'),
                          ),
                          const Divider(height: 1),
                          ListTile(
                            leading: const Icon(Icons.description_outlined),
                            title: const Text('Terms of use'),
                            trailing: const Icon(
                              Icons.open_in_new,
                              size: 18,
                            ),
                            onTap: () => _openLegal('/terms'),
                          ),
                          const Divider(height: 1),
                          ListTile(
                            leading: Icon(
                              Icons.delete_forever_outlined,
                              color: scheme.error,
                            ),
                            title: Text(
                              'Delete account',
                              style: TextStyle(color: scheme.error),
                            ),
                            subtitle: const Text(
                              'Erases the account and revokes its sessions and tokens.',
                            ),
                            onTap: _username.isEmpty ? null : _deleteAccount,
                          ),
                        ],
                      ),
                    ),
                    const SizedBox(height: 24),
                    OutlinedButton.icon(
                      onPressed: _signOut,
                      icon: const Icon(Icons.logout),
                      label: const Text('Sign out'),
                    ),
                    const SizedBox(height: 24),
                    const AppVersionLabel(),
                  ],
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _SectionTitle extends StatelessWidget {
  const _SectionTitle(this.text);

  final String text;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(left: 4, bottom: 8),
      child: Semantics(
        header: true,
        child: Text(
          text.toUpperCase(),
          style: theme.textTheme.labelSmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
            letterSpacing: 1.0,
            fontWeight: FontWeight.w700,
          ),
        ),
      ),
    );
  }
}

class _DeleteAccountDialog extends StatefulWidget {
  const _DeleteAccountDialog({required this.api, required this.username});

  final LeditApi api;
  final String username;

  @override
  State<_DeleteAccountDialog> createState() => _DeleteAccountDialogState();
}

class _DeleteAccountDialogState extends State<_DeleteAccountDialog> {
  static const _effects = [
    'Your username, email address and password are erased.',
    'Your single sign-on link, browser sessions and owned API tokens are removed.',
    'Devices, playlists, schedules and guest uploads are instance content and stay.',
    'This cannot be undone.',
  ];

  final _confirm = TextEditingController();
  bool _busy = false;
  String? _error;

  @override
  void dispose() {
    _confirm.dispose();
    super.dispose();
  }

  bool get _matches {
    final text = _confirm.text.trim();
    return text == widget.username || text == '@${widget.username}';
  }

  Future<void> _submit() async {
    if (_busy || !_matches) return;
    FocusScope.of(context).unfocus();
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.api.deleteAccount(_confirm.text.trim());
      if (!mounted) return;
      Navigator.of(context).pop(true);
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = e.statusCode == 409
            ? 'This is the only administrator. Promote another admin first.'
            : e.message;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = e is ApiException ? e.message : friendlyError(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    return AlertDialog(
      icon: Icon(Icons.warning_amber_rounded, color: scheme.error),
      title: const Text('Delete account?'),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (final effect in _effects)
              Padding(
                padding: const EdgeInsets.only(bottom: 6),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('•  ', style: theme.textTheme.bodyMedium),
                    Expanded(child: Text(effect)),
                  ],
                ),
              ),
            const SizedBox(height: 12),
            Text(
              'Type ${widget.username} to confirm.',
              style: theme.textTheme.bodySmall?.copyWith(
                color: scheme.onSurfaceVariant,
              ),
            ),
            const SizedBox(height: 8),
            TextField(
              controller: _confirm,
              enabled: !_busy,
              autofocus: true,
              autocorrect: false,
              enableSuggestions: false,
              textInputAction: TextInputAction.done,
              onSubmitted: (_) => _submit(),
              decoration: InputDecoration(
                labelText: 'Username',
                hintText: widget.username,
                prefixIcon: const Icon(Icons.person_outline),
              ),
              onChanged: (_) => setState(() {}),
            ),
            if (_error != null) ...[
              const SizedBox(height: 12),
              MessageBanner(message: _error!),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: _busy ? null : () => Navigator.of(context).pop(false),
          child: const Text('Cancel'),
        ),
        FilledButton(
          style: FilledButton.styleFrom(
            backgroundColor: scheme.error,
            foregroundColor: scheme.onError,
          ),
          onPressed: _busy || !_matches ? null : _submit,
          child: _busy
              ? SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(
                    strokeWidth: 2,
                    color: scheme.onError,
                  ),
                )
              : const Text('Delete'),
        ),
      ],
    );
  }
}
