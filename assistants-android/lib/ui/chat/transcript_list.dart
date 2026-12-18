import 'package:flutter/material.dart';

import '../../chat/chat_session.dart';
import '../../chat/messages.dart';
import '../../chat/outbox.dart';
import '../../chat/view.dart';
import 'answer_tile.dart';
import 'user_bubble.dart';

/// What a long-press offers for a message: its text, and a way to ask
/// again (the user message it answers, for an answer).
class MessageAction {
  const MessageAction(this.text, this.retry);
  final String text;
  final Msg? retry;
}

/// The chat, newest at the bottom: settled messages, the streaming
/// answer, messages on their way, and a box when an answer is missing.
class TranscriptList extends StatelessWidget {
  const TranscriptList({
    super.key,
    required this.session,
    required this.onAction,
    required this.onResend,
    this.empty,
  });

  final ChatSession session;
  final void Function(MessageAction) onAction;

  /// Sends a user message of the chat again.
  final void Function(Msg) onResend;

  /// Shown when the chat has nothing yet (a draft).
  final Widget? empty;

  @override
  Widget build(BuildContext context) {
    final children = _children();
    if (children.isEmpty && empty != null) return empty!;
    // Reversed, so the list starts at the bottom and stays there as an
    // answer grows.
    return ListView.builder(
      reverse: true,
      padding: const EdgeInsets.only(top: 8, bottom: 8),
      itemCount: children.length,
      itemBuilder: (_, i) => children[children.length - 1 - i],
    );
  }

  List<Widget> _children() {
    final t = session.transcript;
    final items = buildView(t);
    final out = <Widget>[];
    Msg? lastUser;
    for (final item in items) {
      switch (item) {
        case UserView(:final msg):
          lastUser = msg;
          out.add(UserBubble(
            text: msg.shownText,
            attachments: msg.attachments,
            onLongPress: () => onAction(MessageAction(msg.shownText, msg)),
          ));
        case AnswerView():
          final askedBy = lastUser;
          out.add(AnswerTile(item, onLongPress: () => onAction(MessageAction(item.text, askedBy))));
        case NoteView(:final text):
          out.add(_Note(text));
      }
    }
    out.addAll(session.outbox.map(_outgoing));
    final missing = _missingAnswer(items, lastUser);
    if (missing != null) out.add(missing);
    return out;
  }

  Widget _outgoing(Outgoing o) => UserBubble(
        key: ValueKey(o.clientId),
        text: o.text,
        attachments: o.attachments,
        state: o.state,
        error: o.error,
        onRetry: () => session.retry(o),
      );

  /// A dead run gets a quiet box with Retry; a chat that is idle with a
  /// question at its end lost its answer (stopped process, restart).
  Widget? _missingAnswer(List<ViewItem> items, Msg? lastUser) {
    final t = session.transcript;
    if (t.running || session.outbox.isNotEmpty) return null;
    final retry = lastUser == null ? null : TextButton(onPressed: () => onResend(lastUser), child: const Text('Retry'));
    if (t.fatal != null) return Padding(padding: const EdgeInsets.all(12), child: QuietBox(t.fatal!, action: retry));
    if (items.isNotEmpty && items.last is UserView) {
      return Padding(padding: const EdgeInsets.all(12), child: QuietBox('No answer (interrupted)', action: retry));
    }
    return null;
  }
}

class _Note extends StatelessWidget {
  const _Note(this.text);
  final String text;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 6),
        child: Text(text,
            textAlign: TextAlign.center,
            style: Theme.of(context).textTheme.bodySmall?.copyWith(fontStyle: FontStyle.italic)),
      );
}
