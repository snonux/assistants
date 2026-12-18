import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/outbox.dart';
import '../../models/catalog.dart';
import '../../state/providers.dart';
import '../auth_image.dart';
import '../file_viewer.dart';

/// A message of the user, settled or on its way. [state] is null for a
/// message the chat already has.
class UserBubble extends StatelessWidget {
  const UserBubble({
    super.key,
    required this.text,
    this.attachments = const [],
    this.state,
    this.error = '',
    this.onRetry,
    this.onLongPress,
  });

  final String text;
  final List<Attachment> attachments;
  final SendState? state;
  final String error;
  final VoidCallback? onRetry;
  final VoidCallback? onLongPress;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Align(
      alignment: Alignment.centerRight,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(48, 6, 12, 6),
        child: Column(crossAxisAlignment: CrossAxisAlignment.end, children: [
          GestureDetector(
            onLongPress: onLongPress,
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
              decoration: BoxDecoration(
                color: scheme.primaryContainer,
                borderRadius: BorderRadius.circular(18),
              ),
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                if (attachments.isNotEmpty) AttachmentStrip(attachments),
                if (text.isNotEmpty) Text(text, style: TextStyle(color: scheme.onPrimaryContainer)),
              ]),
            ),
          ),
          if (state != null) _StateLine(state: state!, error: error, onRetry: onRetry),
        ]),
      ),
    );
  }
}

class _StateLine extends StatelessWidget {
  const _StateLine({required this.state, required this.error, this.onRetry});
  final SendState state;
  final String error;
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.bodySmall;
    switch (state) {
      case SendState.sending:
        return Text('Sending…', style: style);
      case SendState.queued:
        return Text('Queued: read after the current step', style: style);
      case SendState.sent:
        return const SizedBox.shrink();
      case SendState.failed:
        return Row(mainAxisSize: MainAxisSize.min, children: [
          Flexible(child: Text('Not sent: $error', style: style?.copyWith(color: Theme.of(context).colorScheme.error))),
          TextButton(onPressed: onRetry, child: const Text('Retry')),
        ]);
    }
  }
}

/// A user message's files: images as thumbnails, the rest as chips;
/// a tap opens them.
class AttachmentStrip extends ConsumerWidget {
  const AttachmentStrip(this.attachments, {super.key});
  final List<Attachment> attachments;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.watch(apiProvider);
    return Padding(
      padding: const EdgeInsets.only(bottom: 6),
      child: Wrap(spacing: 6, runSpacing: 6, children: [
        for (final a in attachments)
          if (a.isImage && api != null)
            // A tap shows the picture full screen.
            InkWell(
              onTap: () => unawaited(openServerFile(context, ref, path: api.uploadPath(a.id), name: a.name, image: true)),
              child: ClipRRect(
                borderRadius: BorderRadius.circular(8),
                child: SizedBox.square(dimension: 120, child: AuthImage(api.uploadPath(a.id), semanticLabel: a.name)),
              ),
            )
          else
            // A tap opens the file (text) or saves it.
            ActionChip(
              avatar: const Icon(Icons.description_outlined, size: 18),
              label: Text(a.name),
              onPressed: api == null
                  ? null
                  : () => unawaited(openServerFile(context, ref, path: api.uploadPath(a.id), name: a.name)),
            ),
      ]),
    );
  }
}
