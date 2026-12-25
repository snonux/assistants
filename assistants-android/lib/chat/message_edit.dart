/// Editing a sent message, in two steps. One of the person's messages is
/// picked in the conversation itself (the pencil beside it, "Edit" in
/// its sheet, or the Up arrow of a hardware keyboard and then the
/// arrows), and then it is in the message box, with what came after it
/// dimmed. Nothing is asked of the server before the message is sent:
/// only then the branch is made (ui/chat/branching.dart). It used to be
/// made when the editing began, and a change of mind left a chat behind
/// that nobody wanted.
library;

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'chat_session.dart';
import 'composer_controller.dart';
import 'messages.dart';

class MessageEdit extends ChangeNotifier {
  MessageEdit({required this.session, required this.composer, required this.allowed, required this.locate}) {
    composer.text.addListener(_typed);
  }

  final ChatSession session;
  final ComposerController composer;

  /// This chat can be branched (level 2, not temporary, not Direct mode).
  final bool Function() allowed;

  /// The history's entry id of a message that arrived live; null when it
  /// is not there.
  final Future<String?> Function(Msg message) locate;

  Msg? _picked, _edited;

  /// The entry id of the edited message, once it is known.
  String entry = '';

  /// A message is marked, and Enter would take it into the box.
  bool get picking => _picked != null;

  /// A message is in the box.
  bool get editing => _edited != null;
  bool get active => picking || editing;

  /// What can be edited, oldest first.
  List<Msg> get choices => [
        if (allowed())
          for (final m in session.transcript.messages)
            if (m.role == 'user' && (m.shownText.isNotEmpty || m.attachments.isNotEmpty)) m,
      ];

  /// The picked or edited message as the chat has it now: a history that
  /// was loaded again has new objects, and the entry id names it.
  Msg? get current {
    final was = _picked ?? _edited;
    if (was == null) return null;
    final id = picking ? was.entryId : entry;
    for (final m in session.transcript.messages) {
      if (identical(m, was) || (id.isNotEmpty && m.role == 'user' && m.entryId == id)) return m;
    }
    return was;
  }

  /// "2 of 5" of [current]; zero when it is not among them.
  (int, int) get place {
    final all = choices, now = current;
    return (all.indexWhere((m) => identical(m, now)) + 1, all.length);
  }

  /// The Up arrow in the empty box: marks the last message. False: there
  /// is none.
  bool pick() {
    final all = choices;
    if (all.isEmpty) return false;
    _picked = all.last;
    notifyListeners();
    return true;
  }

  /// The edited text is still the message's: going to another message
  /// loses nothing.
  bool get unchanged => editing && composer.text.text == _edited!.shownText;

  /// Another message can be reached from here with [step].
  bool canStep(int by) {
    final (at, all) = place;
    return (picking || unchanged) && at > 0 && at + by >= 1 && at + by <= all;
  }

  /// Goes [by] messages down (up when negative), while picking and also
  /// with an unchanged one in the box.
  void step(int by) {
    if (!canStep(by)) return;
    final to = choices[place.$1 - 1 + by];
    if (editing) return begin(to);
    _picked = to;
    notifyListeners();
  }

  /// A hardware key while a message is being picked; true when it was
  /// one of the picking.
  bool key(LogicalKeyboardKey k) {
    if (!picking) return false;
    if (k == LogicalKeyboardKey.arrowUp) {
      step(-1);
    } else if (k == LogicalKeyboardKey.arrowDown) {
      step(1);
    } else if (k == LogicalKeyboardKey.enter || k == LogicalKeyboardKey.numpadEnter) {
      begin(current!);
    } else {
      return false;
    }
    return true;
  }

  /// Takes [m] into the box. An edit that was going on gives way to it;
  /// what was typed before the first one stays put aside.
  void begin(Msg m) {
    _picked = null;
    if (editing) composer.giveBack();
    _edited = m;
    entry = m.entryId;
    composer.putAside(m.shownText, m.attachments);
    composer.focus.requestFocus();
    notifyListeners();
    if (entry.isEmpty) _resolve(m);
  }

  /// At once and not when it is sent: an edit can take minutes, in which
  /// the chat may go on, and a message that arrived live is found by its
  /// place in the chat. Failing is no harm here, sending asks again.
  Future<void> _resolve(Msg m) async {
    try {
      final found = await locate(m);
      if (identical(_edited, m) && found != null) entry = found;
    } on Exception {
      return;
    }
  }

  /// Leaves both steps; the box holds again what it held before. False:
  /// there was nothing to leave.
  bool end() {
    if (!active) return false;
    final was = editing;
    _picked = _edited = null;
    entry = '';
    if (was) composer.giveBack();
    notifyListeners();
    return true;
  }

  /// What was changed in an edit that is being left with the chat, where
  /// no draft waits: it becomes the draft. Null: nothing to keep.
  String? get leftOver => editing && !unchanged && composer.draftText.isEmpty ? composer.text.text : null;

  /// Typing ends the picking.
  void _typed() {
    if (!picking || composer.text.text.isEmpty) return;
    _picked = null;
    notifyListeners();
  }

  @override
  void dispose() {
    composer.text.removeListener(_typed);
    super.dispose();
  }
}
