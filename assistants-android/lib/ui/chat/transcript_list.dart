import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart' show ScrollCacheExtent;
import 'package:flutter/scheduler.dart';

import '../../chat/chat_session.dart';
import '../../chat/message_edit.dart';
import '../../chat/messages.dart';
import '../../chat/outbox.dart';
import '../../chat/transcript.dart';
import '../../chat/view.dart';
import '../../models/catalog.dart';
import '../../offline/queue.dart';
import '../format.dart';
import 'answer_tile.dart';
import 'reading_scroll.dart';
import 'user_bubble.dart';

/// What a long-press offers for a message: its text, and a way to ask
/// again (the user message it answers, for an answer).
class MessageAction {
  const MessageAction(this.text, this.retry,
      {this.entries = const [], this.own = false, this.older = false, this.readKey, this.images = const [], this.live = false});
  final String text;
  final Msg? retry;
  final List<String> entries;

  /// The user's own message: "Edit" takes it into the message box.
  final bool own;

  /// An answer with newer messages after it: asking again branches the
  /// chat at its question instead of repeating the question at the end.
  final bool older;

  /// An answer: what the reader calls it (the speaker button's key).
  final Object? readKey;

  /// An answer: the pictures its tools made.
  final List<ToolImage> images;

  /// An answer still being written: nothing of it can be shared as a
  /// link yet.
  final bool live;

  bool get isAnswer => readKey != null;
}

/// The chat, newest at the bottom: settled messages, the streaming
/// answer, messages on their way, and a box when an answer is missing.
///
/// At the bottom it follows a growing answer. Scrolled away from it, the
/// text on the screen stays where it is while the answer grows below
/// (`reading_scroll.dart`), and a button leads back to the newest text.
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
    this.header,
    this.pending = const [],
    this.onPending,
    this.resetsAt,
    this.edit,
  });

  final ChatSession session;
  final void Function(MessageAction) onAction;

  /// Picking and editing a sent message: which one is framed, and what
  /// after it is dimmed. Null or nothing allowed: no pencils.
  final MessageEdit? edit;

  /// When the server's day starts again (`/api/info`), for the error
  /// that says the daily budget is used up.
  final DateTime? resetsAt;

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

  /// A quiet line above the first message ("Branched from …").
  final Widget? header;

  /// The chat's messages in the offline queue, shown after everything
  /// else, and what their buttons do ("retry", "edit", "delete").
  final List<PendingMessage> pending;
  final void Function(String action, PendingMessage message)? onPending;

  @override
  State<TranscriptList> createState() => _TranscriptListState();
}

/// What the reader calls the answer at [index] of the chat's view: the
/// same for the live answer and for itself once it has settled.
String answerKey(int index, {bool earlier = false}) => '${earlier ? 'earlier' : 'answer'}:$index';

/// How long a revealed message stays marked.
const revealFlash = Duration(seconds: 2);

class _TranscriptListState extends State<TranscriptList> {
  /// The entry still to be shown; it can only be found once the history
  /// has arrived, however long that takes.
  late String _wanted = widget.reveal;
  String _flashing = '';
  final _target = GlobalKey();

  /// The message that is picked or edited, and whether it is still to be
  /// scrolled to (once for each).
  Msg? _marking;
  bool _bringPicked = false;
  final _pickedKey = GlobalKey();
  Timer? _flash;

  /// Holds the reader's place away from the bottom.
  late final _scroll = ReadingScrollController(itemCount: () => _count);
  int _count = 0;

  /// The reader is away from the bottom: the jump button shows.
  bool _away = false;

  /// Something arrived while they were away.
  bool _unseen = false;
  String _content = '';

  /// What [_followOwnMessage] saw last: the count of messages sent, and
  /// the ones that wait on the phone.
  int _sends = 0;
  Set<String> _waiting = {};

  ChatSession get session => widget.session;

  @override
  void initState() {
    super.initState();
    _scroll.addListener(_scrolled);
    _sends = session.sends;
    _waiting = _waitingIds();
  }

  @override
  void didUpdateWidget(TranscriptList old) {
    super.didUpdateWidget(old);
    if (old.revealNonce != widget.revealNonce) _wanted = widget.reveal;
  }

  @override
  void dispose() {
    _flash?.cancel();
    _scroll.dispose();
    super.dispose();
  }

  /// Shows or hides the jump button as the reader leaves or reaches the
  /// bottom. A scroll can be reported in the middle of a frame, when
  /// setState is not allowed: then it waits for the frame's end.
  void _scrolled() {
    if (_scroll.away == _away) return;
    if (SchedulerBinding.instance.schedulerPhase == SchedulerPhase.persistentCallbacks) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _scrolled());
      return;
    }
    if (mounted) setState(() => _away = _scroll.away);
  }

  Set<String> _waitingIds() => {for (final m in widget.pending) m.id};

  /// A message of one's own on its way is what one wants to see: the
  /// list goes to the bottom and follows again. After the frame, since
  /// the bubble is only laid out by then.
  void _followOwnMessage() {
    final now = _waitingIds();
    final sent = session.sends != _sends || now.difference(_waiting).isNotEmpty;
    _sends = session.sends;
    _waiting = now;
    if (!sent) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      // Not while a search hit is still to be shown: that one wins.
      if (mounted && _wanted.isEmpty) _scroll.toNewest(animate: false);
    });
  }

  /// Notes that the chat changed while the reader was away (the mark on
  /// the jump button); back at the bottom there is nothing unseen.
  void _noteUnseen(List<ViewItem> items) {
    final last = items.isEmpty ? null : items.last;
    final tail = last is AnswerView ? '${last.text.length}/${last.thinking.length}/${last.tools.length}' : '';
    final content = '${items.length}/${session.outbox.length}/${widget.pending.length}/$tail';
    if (!_away) {
      _unseen = false;
    } else if (content != _content) {
      _unseen = true;
    }
    _content = content;
  }

  @override
  Widget build(BuildContext context) {
    final children = _children();
    final header = widget.header;
    if (children.isEmpty && widget.empty != null) {
      return header == null ? widget.empty! : Column(children: [header, Expanded(child: widget.empty!)]);
    }
    if (header != null) children.insert(0, header);
    if (_wanted.isNotEmpty) WidgetsBinding.instance.addPostFrameCallback((_) => _showWanted());
    if (_bringPicked) WidgetsBinding.instance.addPostFrameCallback((_) => _showPicked());
    _count = children.length;
    _followOwnMessage();
    return Stack(children: [
      _list(children),
      if (_away)
        Positioned(right: 12, bottom: 8, child: JumpToNewest(unseen: _unseen, onTap: _scroll.toNewest)),
    ]);
  }

  /// Reversed, so the list starts at the bottom and stays there as an
  /// answer grows. One lazy sliver, whose key lets the scroll position
  /// see where the messages are.
  Widget _list(List<Widget> children) => CustomScrollView(
        controller: _scroll,
        reverse: true,
        // While a message is wanted every item is laid out, so that it can
        // be scrolled to wherever it is; lazily otherwise.
        scrollCacheExtent: _wanted.isEmpty && !_bringPicked ? null : const ScrollCacheExtent.pixels(1e7),
        slivers: [
          SliverPadding(
            padding: const EdgeInsets.only(top: 8, bottom: 8),
            sliver: SliverList.builder(
              key: _scroll.sliver,
              itemCount: children.length,
              itemBuilder: (_, i) => Measured(child: children[children.length - 1 - i]),
            ),
          ),
        ],
      );

  /// Scrolls to the wanted message if it is on the list by now. Once:
  /// later redraws leave the scroll position alone, and so does a
  /// growing answer, as the message is away from the bottom.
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

  /// Scrolls to the message that was just picked.
  void _showPicked() {
    final at = _pickedKey.currentContext;
    if (!mounted || !_bringPicked || at == null) return;
    setState(() => _bringPicked = false);
    unawaited(Scrollable.ensureVisible(at, alignment: 0.5));
  }

  /// Follows [TranscriptList.edit]; returns the message to frame.
  Msg? _followEdit() {
    final now = widget.edit?.current;
    if (!identical(now, _marking)) {
      _marking = now;
      _bringPicked = now != null;
    }
    return now;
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
    final items = buildView(session.transcript, resetsAt: widget.resetsAt);
    _noteUnseen(items);
    final out = <Widget>[...?_earlier()];
    final lastUser = _render(items, out, retry: true);
    out.addAll(session.outbox.map(_outgoing));
    out.addAll(widget.pending.map(_pending));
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
    _render(buildView(t, resetsAt: widget.resetsAt), out, retry: false);
    return [...out, _Divider('Earlier conversation with ${widget.earlierModel}, not in the context')];
  }

  /// Adds the widgets for [items] to [out]; returns the last user message.
  Msg? _render(List<ViewItem> items, List<Widget> out, {required bool retry}) {
    Msg? lastUser;
    final edit = retry ? widget.edit : null;
    final framed = retry ? _followEdit() : null;
    final editable = edit?.choices ?? const <Msg>[];
    var after = false; // the edited message was passed: the branch will not have the rest
    void add(Widget w) => out.add(after ? Opacity(opacity: 0.35, child: w) : w);
    for (final (index, item) in items.indexed) {
      switch (item) {
        case UserView(:final msg):
          lastUser = msg;
          final picked = identical(msg, framed);
          add(_marked(
              UserBubble(
                key: picked ? _pickedKey : null,
                picked: picked,
                onEdit: editable.any((m) => identical(m, msg)) ? () => edit!.begin(msg) : null,
                text: msg.shownText,
                attachments: msg.attachments,
                onLongPress: () => widget.onAction(MessageAction(msg.shownText, retry ? msg : null, own: retry, entries: [if (retry && msg.entryId.isNotEmpty) msg.entryId])),
              ),
              (entry) => retry && msg.entryId == entry));
          after = after || (picked && edit!.editing);
        case AnswerView():
          final askedBy = retry ? lastUser : null;
          add(_marked(
              AnswerTile(item,
                  footer: answerFooter(item.model.isEmpty ? '' : modelLabel(widget.models, item.model, name: item.modelName), item.stats),
                  onMemory: widget.onMemory,
                  // The earlier conversation is for copying: no voice.
                  readKey: retry ? answerKey(index) : null,
                  onLongPress: () => widget.onAction(MessageAction(item.text, askedBy,
                      entries: retry ? item.entries.toList() : const [],
                      older: index < items.length - 1,
                      readKey: answerKey(index, earlier: !retry),
                      images: item.images,
                      live: item.live))),
              (entry) => retry && item.entries.contains(entry)));
        case NoteView(:final text, :final line, :final output):
          add(line ? _Divider(text) : _Note(text));
          if (output.isNotEmpty) add(_Output(output));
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
        followUp: o.followUp,
        onRetry: () => session.retry(o),
        // A temporary chat's failed message cannot wait in the queue:
        // it is sent again or dropped here.
        onDelete: session.temporary ? () => session.discard(o) : null,
      );

  /// A message that waits for the server, with what can be done about it.
  Widget _pending(PendingMessage m) => UserBubble(
        key: ValueKey('pending-${m.id}'),
        text: m.text,
        attachments: [for (final f in m.files) ?f.uploaded],
        localFiles: [for (final f in m.files) if (f.uploaded == null) f.name],
        footer: PendingLine(
          message: m,
          onRetry: () => widget.onPending?.call('retry', m),
          onEdit: () => widget.onPending?.call('edit', m),
          onDelete: () => widget.onPending?.call('delete', m),
        ),
      );

  /// A dead run gets a quiet box with Retry; a chat that is idle with a
  /// question at its end lost its answer (stopped process, restart).
  Widget? _missingAnswer(List<ViewItem> items, Msg? lastUser) {
    final t = session.transcript;
    if (t.running || session.outbox.isNotEmpty || widget.pending.isNotEmpty) return null;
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

/// What a command of the user printed. Its columns need a font of one
/// width and lines that are not broken.
class _Output extends StatelessWidget {
  const _Output(this.text);
  final String text;

  @override
  Widget build(BuildContext context) => SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.fromLTRB(16, 0, 16, 6),
        child: SelectableText(text, style: Theme.of(context).textTheme.bodySmall?.copyWith(fontFamily: 'monospace')),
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
