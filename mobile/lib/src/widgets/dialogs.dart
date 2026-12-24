import 'package:flutter/material.dart';

/// Confirms signing out before dropping the session and returning to
/// onboarding. Returns true only when the user tapped Sign out.
Future<bool> confirmSignOut(BuildContext context, {String? host}) async {
  final result = await showDialog<bool>(
    context: context,
    builder: (context) {
      final theme = Theme.of(context);
      return AlertDialog(
        icon: Icon(Icons.logout, color: theme.colorScheme.onSurfaceVariant),
        title: const Text('Sign out?'),
        content: Text(
          host == null || host.isEmpty
              ? 'You will need to connect and sign in again to control your matrices.'
              : 'You will need to sign in again to control the matrices on $host.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Sign out'),
          ),
        ],
      );
    },
  );
  return result ?? false;
}
