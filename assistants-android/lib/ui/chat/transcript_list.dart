import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart' show ScrollCacheExtent;

import '../../chat/chat_session.dart';
import '../../chat/messages.dart';
import '../../chat/outbox.dart';
import '../../chat/transcript.dart';
import '../../chat/view.dart';
import '../../models/catalog.dart';
import '../format.dart';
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
class TranscriptList extends StatefulWidget {
  const TranscriptList({
    super.key,
    required this.session,
    required this.onAction,
    required this.onResend,
    this.empty,
    this.earlier,
    this.earlierModel = '',
    this.models = const [],
    this.reveal = '',
    this.revealNonce = '',
    this.onMemory,
  });

  final ChatSession session;
  final void Function(MessageAction) onAction;

  /// Sends a user message of the chat again.
  final void Function(Msg) onResend;

  /// Shown when the chat has nothing yet (a draft).
  final Widget? empty;

  /// The conversation this one replaced with "Start fresh": shown above
  /// a divider for copying, never sent to the model again.
  final Transcript? earlier;
  final String earlierModel;

  /// The server's models, for the model's name in the line under each
  /// answer.
  final List<ModelInfo> models;

  /// The history entry of a search hit: the list scrolls to its message
  /// once and flashes it. A new value asks again.
  final String reveal;

  /// Changes when the same entry is asked for again.
  final String revealNonce;

  /// Opens the bot's memory at a file (a "Remembered" chip).
  final void Function(String file)? onMemory;

  @override
  State<TranscriptList> createState() => _TranscriptListState();
}

/// How long a revealed message stays marked.
const revealFlash = Duration(seconds: 2);

class _TranscriptListState extends State<TranscriptList> {
  /// The entry still to be shown; it can only be found once the history
  /// has arrived, however long that takes.
  late String _wanted = widget.reveal;
  String _flashing = '';
  final _target = GlobalKey();
  Timer? _flash;

  ChatSession get session => widget.session;

  @override
  void didUpdateWidget(TranscriptList old) {
    super.didUpdateWidget(old);
    if (old.revealNonce != widget.revealNonce) _wanted = widget.reveal;
  }

  @override
  void dispose() {
    _flash?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final children = _children();
    if (children.isEmpty && widget.empty != null) return widget.empty!;
    if (_wanted.isNotEmpty) WidgetsBinding.instance.addPostFrameCallback((_) => _showWanted());
    // Reversed, so the list starts at the bottom and stays there as an
    // answer grows.
    return ListView.builder(
      reverse: true,
      // While a message is wanted every item is laid out, so that it can
      // be scrolled to wherever it is; lazily otherwise.
      scrollCacheExtent: _wanted.isEmpty ? null : const ScrollCacheExtent.pixels(1e7),
      padding: const EdgeInsets.only(top: 8, bottom: 8),
      itemCount: children.length,
      itemBuilder: (_, i) => children[children.length - 1 - i],
    );
  }

  /// Scrolls to the wanted message if it is on the list by now. Once:
  /// later redraws leave the scroll position alone.
  void _showWanted() {
    final at = _target.currentContext;
    if (!mounted || _wanted.isEmpty || at == null) return;
    setState(() {
      _flashing = _wanted;
      _wanted = '';
    });
    unawaited(Scrollable.ensureVisible(at, alignment: 0.5));
    _flash?.cancel();
    _flash = Timer(revealFlash, () {
      if (mounted) setState(() => _flashing = '');
    });
  }

  /// Marks the message of the wanted (or just revealed) entry: the key
  /// to scroll to, and a tint while it flashes.
  Widget _marked(Widget child, bool Function(String entry) has) {
    final wanted = _wanted.isNotEmpty && has(_wanted);
    final flashing = _flashing.isNotEmpty && has(_flashing);
    if (!wanted && !flashing) return child;
    return AnimatedContainer(
      key: _target,
      duration: const Duration(milliseconds: 300),
      color: flashing ? Theme.of(context).colorScheme.tertiaryContainer : null,
      child: child,
    );
  }

  List<Widget> _children() {
    final items = buildView(session.transcript);
    final out = <Widget>[...?_earlier()];
    final lastUser = _render(items, out, retry: true);
    out.addAll(session.outbox.map(_outgoing));
    final missing = _missingAnswer(items, lastUser);
    if (missing != null) out.add(missing);
    return out;
  }

  /// The replaced conversation and its divider; copy works, Retry does
  /// not (it is not this chat's).
  List<Widget>? _earlier() {
    final t = widget.earlier;
    if (t == null) return null;
    final out = <Widget>[];
    _render(buildView(t), out, retry: false);
    return [...out, _Divider('Earlier conversation with ${widget.earlierModel}, not in the context')];
  }

  /// Adds the widgets for [items] to [out]; returns the last user message.
  Msg? _render(List<ViewItem> items, List<Widget> out, {required bool retry}) {
    Msg? lastUser;
    for (final item in items) {
      switch (item) {
        case UserView(:final msg):
          lastUser = msg;
          out.add(_marked(
              UserBubble(
                text: msg.shownText,
                attachments: msg.attachments,
                onLongPress: () => widget.onAction(MessageAction(msg.shownText, retry ? msg : null)),
              ),
              (entry) => retry && msg.entryId == entry));
        case AnswerView():
          final askedBy = retry ? lastUser : null;
          out.add(_marked(
              AnswerTile(item,
                  footer: answerFooter(item.model.isEmpty ? '' : modelLabel(widget.models, item.model, name: item.modelName), item.stats),
                  onMemory: widget.onMemory,
                  onLongPress: () => widget.onAction(MessageAction(item.text, askedBy))),
              (entry) => retry && item.entries.contains(entry)));
        case NoteView(:final text):
          out.add(_Note(text));
      }
    }
    return lastUser;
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
    final retry = lastUser == null ? null : TextButton(onPressed: () => widget.onResend(lastUser), child: const Text('Retry'));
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

class _Divider extends StatelessWidget {
  const _Divider(this.text);
  final String text;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        child: Row(children: [
          const Expanded(child: Divider()),
          Flexible(
            flex: 4,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 8),
              child: Text(text, textAlign: TextAlign.center, style: Theme.of(context).textTheme.bodySmall),
            ),
          ),
          const Expanded(child: Divider()),
        ]),
      );
}
