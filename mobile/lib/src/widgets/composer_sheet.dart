import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:image_picker/image_picker.dart';

import '../api_client.dart';
import '../models.dart';
import '../state.dart';
import 'message_banner.dart';

/// Priority message composer: text or image, with a duration (TTL) picker.
///
/// Text uses the device message endpoint, which always interrupts the current
/// content (notifications outrank every other feed tier). Images are uploaded
/// into the server's image library and then selected on the device.
class ComposerSheet extends ConsumerStatefulWidget {
  const ComposerSheet({
    super.key,
    required this.device,
    required this.onSent,
    this.pickImage,
    this.initialImage,
  });

  final Device device;
  final void Function(String message) onSent;

  /// Test seam: replaces the platform photo picker.
  final Future<XFile?> Function()? pickImage;

  /// Test seam: starts with an image already attached.
  final XFile? initialImage;

  @override
  ConsumerState<ComposerSheet> createState() => _ComposerSheetState();
}

class _ComposerSheetState extends ConsumerState<ComposerSheet> {
  static const durations = <int, String>{
    5: '5s',
    15: '15s',
    30: '30s',
    60: '1m',
    300: '5m',
  };

  static const _durationSemantics = <int, String>{
    5: '5 seconds',
    15: '15 seconds',
    30: '30 seconds',
    60: '1 minute',
    300: '5 minutes',
  };

  final _text = TextEditingController();
  int _ttl = 30;
  XFile? _image;
  bool _busy = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    _image = widget.initialImage;
    _text.addListener(_onTextChanged);
  }

  @override
  void dispose() {
    _text.removeListener(_onTextChanged);
    _text.dispose();
    super.dispose();
  }

  void _onTextChanged() {
    if (!mounted) return;
    setState(() {
      // A validation error is stale as soon as the composer has valid input.
      if (_error != null && (_text.text.trim().isNotEmpty || _image != null)) {
        _error = null;
      }
    });
  }

  bool get _dirty => _text.text.trim().isNotEmpty || _image != null;

  Future<void> _pickImage() async {
    setState(() => _error = null);
    try {
      final picker = widget.pickImage ??
          () => ImagePicker().pickImage(
            source: ImageSource.gallery,
            maxWidth: 2048,
            maxHeight: 2048,
          );
      final picked = await picker();
      if (picked != null && mounted) {
        setState(() {
          _image = picked;
          _error = null;
        });
      }
    } catch (_) {
      if (mounted) {
        setState(
          () => _error = 'Could not open your photo picker. Try again.',
        );
      }
    }
  }

  Future<void> _send() async {
    if (_busy) return;
    final text = _text.text.trim();
    if (text.isEmpty && _image == null) {
      setState(() => _error = 'Enter a message or attach an image first.');
      return;
    }
    final api = ref.read(apiProvider);
    if (api == null) {
      setState(() => _error = 'Not connected to a server.');
      return;
    }
    FocusScope.of(context).unfocus();
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      if (text.isNotEmpty) {
        await api.sendMessage(widget.device.id, text, ttlSeconds: _ttl);
      }
      if (_image != null) {
        final uploaded = await api.uploadImage(
          _image!.path,
          fileName: _image!.name,
        );
        if (uploaded != null) {
          await api.select(widget.device.id, 'source:image:${uploaded.id}');
        }
      }
      if (!mounted) return;
      final sentImage = _image != null;
      Navigator.of(context).pop();
      widget.onSent(
        sentImage
            ? 'Image uploaded; it shows on ${widget.device.name} when it is part of the rotation.'
            : 'Message sent to ${widget.device.name}.',
      );
    } catch (error) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = friendlyError(error);
        });
      }
    }
  }

  Future<bool> _confirmDiscard() async {
    final discard = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Discard message?'),
        content: const Text('This priority message has not been sent yet.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(false),
            child: const Text('Keep editing'),
          ),
          TextButton(
            onPressed: () => Navigator.of(context).pop(true),
            child: const Text('Discard'),
          ),
        ],
      ),
    );
    return discard ?? false;
  }

  Future<void> _handleClose() async {
    if (_busy) return;
    if (!_dirty) {
      Navigator.of(context).pop();
      return;
    }
    if (await _confirmDiscard() && mounted) {
      Navigator.of(context).pop();
    }
  }

  void _onPopBlocked() {
    if (_busy) return;
    unawaited(_handleClose());
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final viewInsets = MediaQuery.viewInsetsOf(context).bottom;
    return PopScope(
      canPop: !_dirty && !_busy,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) _onPopBlocked();
      },
      child: Padding(
        padding: EdgeInsets.only(bottom: viewInsets),
        child: SafeArea(
          top: false,
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(20, 4, 20, 20),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Container(
                      width: 40,
                      height: 40,
                      decoration: BoxDecoration(
                        color: scheme.primaryContainer,
                        borderRadius: BorderRadius.circular(12),
                      ),
                      child: Icon(
                        Icons.campaign_outlined,
                        size: 22,
                        color: scheme.onPrimaryContainer,
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            'Priority message',
                            style: theme.textTheme.titleLarge,
                          ),
                          const SizedBox(height: 2),
                          Text(
                            'Interrupts ${widget.device.name} immediately',
                            style: theme.textTheme.bodySmall?.copyWith(
                              color: scheme.onSurfaceVariant,
                            ),
                          ),
                        ],
                      ),
                    ),
                    IconButton(
                      tooltip: 'Close',
                      onPressed: _busy ? null : _handleClose,
                      icon: const Icon(Icons.close),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                Text(
                  'Notifications outrank scenes, alarms and pins, then the '
                  'matrix resumes where it left off.',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: scheme.onSurfaceVariant,
                  ),
                ),
                const SizedBox(height: 16),
                TextField(
                  controller: _text,
                  enabled: !_busy,
                  maxLength: 255,
                  minLines: 2,
                  maxLines: 4,
                  keyboardType: TextInputType.multiline,
                  textCapitalization: TextCapitalization.sentences,
                  decoration: InputDecoration(
                    labelText: 'Message',
                    hintText: 'Dinner is ready!',
                    alignLabelWithHint: true,
                  ),
                ),
                const SizedBox(height: 8),
                Text(
                  'Duration',
                  style: theme.textTheme.titleSmall?.copyWith(
                    color: scheme.onSurfaceVariant,
                    letterSpacing: 0.4,
                  ),
                ),
                const SizedBox(height: 8),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    for (final entry in durations.entries)
                      Semantics(
                        label: 'Show for ${_durationSemantics[entry.key]}',
                        selected: _ttl == entry.key,
                        button: true,
                        child: ExcludeSemantics(
                          child: ChoiceChip(
                            label: Text(entry.value),
                            selected: _ttl == entry.key,
                            onSelected: _busy
                                ? null
                                : (_) => setState(() => _ttl = entry.key),
                          ),
                        ),
                      ),
                  ],
                ),
                const SizedBox(height: 16),
                if (_image == null)
                  Align(
                    alignment: Alignment.centerLeft,
                    child: OutlinedButton.icon(
                      onPressed: _busy ? null : _pickImage,
                      icon: const Icon(Icons.image_outlined),
                      label: const Text('Attach image'),
                    ),
                  )
                else
                  Container(
                    padding: const EdgeInsets.fromLTRB(12, 8, 4, 8),
                    decoration: BoxDecoration(
                      color: scheme.surfaceContainerHigh,
                      borderRadius: BorderRadius.circular(14),
                      border: Border.all(color: scheme.outlineVariant),
                    ),
                    child: Row(
                      children: [
                        Icon(
                          Icons.image_outlined,
                          size: 20,
                          color: scheme.onSurfaceVariant,
                        ),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                _image!.name,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: theme.textTheme.labelLarge,
                              ),
                              Text(
                                'Image attached',
                                style: theme.textTheme.bodySmall?.copyWith(
                                  color: scheme.onSurfaceVariant,
                                ),
                              ),
                            ],
                          ),
                        ),
                        IconButton(
                          tooltip: 'Remove image',
                          onPressed: _busy
                              ? null
                              : () => setState(() {
                                  _image = null;
                                  _error = null;
                                }),
                          icon: const Icon(Icons.close, size: 20),
                        ),
                      ],
                    ),
                  ),
                if (_error != null) ...[
                  const SizedBox(height: 12),
                  MessageBanner(message: _error!),
                ],
                const SizedBox(height: 16),
                FilledButton.icon(
                  onPressed: _busy ? null : _send,
                  icon: _busy
                      ? SizedBox(
                          width: 16,
                          height: 16,
                          child: CircularProgressIndicator(
                            strokeWidth: 2,
                            color: scheme.onPrimary,
                          ),
                        )
                      : const Icon(Icons.send),
                  label: Text(_busy ? 'Sending…' : 'Send to matrix'),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
