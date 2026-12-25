import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/outbox.dart';
import '../../models/catalog.dart';
import '../../offline/queue.dart';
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
    this.followUp = false,
    this.onRetry,
    this.onDelete,
    this.onLongPress,
    this.onEdit,
    this.picked = false,
    this.localFiles = const [],
    this.footer,
  });

  final String text;
  final List<Attachment> attachments;
  final SendState? state;
  final String error;

  /// Sent with "Send after this answer": what the line of a queued
  /// message says depends on it.
  final bool followUp;
  final VoidCallback? onRetry;

  /// "Delete" beside Retry under a message that failed: for one that
  /// has no queue to go to (a temporary chat's).
  final VoidCallback? onDelete;
  final VoidCallback? onLongPress;

  /// The pencil beside the message; null hides it.
  final VoidCallback? onEdit;

  /// The message is picked or being edited: it gets a frame.
  final bool picked;

  /// The names of files that are still on the phone (a message that
  /// waits in the offline queue): shown as plain chips.
  final List<String> localFiles;

  /// In place of the state line: what a waiting message says and offers.
  final Widget? footer;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Align(
      alignment: Alignment.centerRight,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(8, 6, 12, 6),
        child: Column(crossAxisAlignment: CrossAxisAlignment.end, children: [
          _beside(context, GestureDetector(
            onLongPress: onLongPress,
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
              decoration: BoxDecoration(
                color: scheme.primaryContainer,
                border: picked ? Border.all(color: scheme.primary, width: 2, strokeAlign: BorderSide.strokeAlignOutside) : null,
                borderRadius: BorderRadius.circular(18),
              ),
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
                if (attachments.isNotEmpty) AttachmentStrip(attachments),
                if (localFiles.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(bottom: 6),
                    child: Wrap(spacing: 6, runSpacing: 6, children: [
                      for (final name in localFiles)
                        Chip(avatar: const Icon(Icons.attach_file, size: 16), label: Text(name), visualDensity: VisualDensity.compact),
                    ]),
                  ),
                if (text.isNotEmpty) Text(text, style: TextStyle(color: scheme.onPrimaryContainer)),
              ]),
            ),
          )),
          if (state != null) _StateLine(state: state!, error: error, followUp: followUp, onRetry: onRetry, onDelete: onDelete),
          ?footer,
        ]),
      ),
    );
  }

  /// The bubble with the pencil on its left, in the room that is kept
  /// free there anyway: no message gets higher or narrower by it.
  Widget _beside(BuildContext context, Widget bubble) => Row(mainAxisSize: MainAxisSize.min, children: [
        SizedBox(
          width: 40,
          child: onEdit == null
              ? null
              : IconButton(
                  tooltip: 'Edit this message',
                  visualDensity: VisualDensity.compact,
                  icon: Icon(Icons.edit_outlined, size: 18, color: Theme.of(context).colorScheme.outline),
                  onPressed: onEdit,
                ),
        ),
        Flexible(child: bubble),
      ]);
}

class _StateLine extends StatelessWidget {
  const _StateLine({required this.state, required this.error, required this.followUp, this.onRetry, this.onDelete});
  final SendState state;
  final String error;
  final bool followUp;
  final VoidCallback? onRetry;
  final VoidCallback? onDelete;

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.bodySmall;
    switch (state) {
      case SendState.sending:
        return Text('Sending…', style: style);
      case SendState.queued:
        return Text(followUp ? 'Queued: read after this answer' : 'Queued: read after the current step', style: style);
      case SendState.sent:
        return const SizedBox.shrink();
      case SendState.failed:
        return Row(mainAxisSize: MainAxisSize.min, children: [
          Flexible(child: Text('Not sent: $error', style: style?.copyWith(color: Theme.of(context).colorScheme.error))),
          TextButton(onPressed: onRetry, child: const Text('Retry')),
          if (onDelete != null) TextButton(onPressed: onDelete, child: const Text('Delete')),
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

/// Under a message of the offline queue: why it waits, and Try again,
/// Edit (back into the composer) and Delete.
class PendingLine extends StatelessWidget {
  const PendingLine({super.key, required this.message, required this.onRetry, required this.onEdit, required this.onDelete});
  final PendingMessage message;
  final VoidCallback onRetry;
  final VoidCallback onEdit;
  final VoidCallback onDelete;

  /// What the line says for [m].
  static String text(PendingMessage m) => switch (m.state) {
        // A held message is not listed (its chat shows it as "Sending…").
        PendingState.waiting || PendingState.sending => 'Waiting for the server',
        PendingState.refused => 'Could not be sent: ${m.error}',
      };

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final problem = message.state != PendingState.waiting;
    final style = theme.textTheme.bodySmall?.copyWith(color: problem ? theme.colorScheme.error : null);
    const dense = ButtonStyle(visualDensity: VisualDensity.compact, tapTargetSize: MaterialTapTargetSize.shrinkWrap);
    return Column(crossAxisAlignment: CrossAxisAlignment.end, children: [
      Row(mainAxisSize: MainAxisSize.min, children: [
        if (!problem) Padding(padding: const EdgeInsets.only(right: 4), child: Icon(Icons.schedule, size: 14, color: style?.color)),
        Flexible(child: Text(text(message), style: style, textAlign: TextAlign.right)),
      ]),
      Wrap(alignment: WrapAlignment.end, children: [
        TextButton(style: dense, onPressed: onRetry, child: const Text('Try again')),
        TextButton(style: dense, onPressed: onEdit, child: const Text('Edit')),
        TextButton(style: dense, onPressed: onDelete, child: const Text('Delete')),
      ]),
    ]);
  }
}
