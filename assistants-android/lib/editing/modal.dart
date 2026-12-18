/// The modal editing core: Vi and Helix key sets as a pure function
/// (state, key) -> state, without any Flutter dependency. The text field
/// binding (lib/ui/modal_binding.dart) feeds it hardware keys and writes
/// text and selection back. The key sets follow the spec shared with the
/// web UI and the terminal client.
library;

import 'doc.dart';
import 'helix.dart';
import 'vi.dart';

enum EditorKeys { standard, vi, helix }

/// Vi: insert, normal, visual (v) and visual line (V). Helix: insert,
/// normal and select (v, kept in [visual]).
enum Mode { insert, normal, visual, visualLine }

/// A key: one printable character as typed ("G", "$"), or a name:
/// Escape, Enter, Backspace, ArrowLeft, ArrowRight, ArrowUp, ArrowDown.
class ModalKey {
  const ModalKey(this.key, {this.ctrl = false, this.alt = false, this.shift = false});

  final String key;
  final bool ctrl;
  final bool alt;
  final bool shift;

  bool get isChar => key.length <= 2 && !ctrl && !alt && key != '\n';
  bool get isDigit => isChar && key.length == 1 && key.codeUnitAt(0) >= 48 && key.codeUnitAt(0) <= 57;

  /// How the mode indicator shows it in a pending command.
  String get label => ctrl ? '^${key.toUpperCase()}' : (alt ? 'M-$key' : (isChar ? key : ''));

  @override
  bool operator ==(Object other) =>
      other is ModalKey && other.key == key && other.ctrl == ctrl && other.alt == alt && other.shift == shift;

  @override
  int get hashCode => Object.hash(key, ctrl, alt, shift);
}

/// Text and cursor for undo and redo.
class Snapshot {
  const Snapshot(this.text, this.cursor);
  final String text;
  final int cursor;
}

/// The last change for Vi's ".": its keys, and the text typed in the
/// insert session it opened (null when it opened none).
class Change {
  const Change(this.keys, [this.inserted]);
  final List<ModalKey> keys;
  final String? inserted;
}

/// Everything the core knows. Positions are UTF-16 offsets into [text]
/// (what a text field uses); the core works on grapheme clusters inside.
/// In Vi's normal mode [anchor] equals [cursor]; in Vi's visual modes and
/// in Helix they span the selection, both ends inclusive (the cursor
/// stands on a character).
class ModalState {
  const ModalState({
    this.text = '',
    this.anchor = 0,
    this.cursor = 0,
    this.mode = Mode.insert,
    this.pending = const [],
    this.register = '',
    this.linewise = false,
    this.undo = const [],
    this.redo = const [],
    this.lastChange,
    this.lastFind,
    this.goal,
    this.insertStart,
    this.insertBase,
    this.insertAt = 0,
    this.insertKeys,
  });

  final String text;
  final int anchor;
  final int cursor;
  final Mode mode;

  /// Keys of a command not complete yet (count, operator, "g", "f"…).
  final List<ModalKey> pending;

  /// The unnamed register; [linewise] when it holds whole lines.
  final String register;
  final bool linewise;
  final List<Snapshot> undo;
  final List<Snapshot> redo;
  final Change? lastChange;

  /// The last f/t/F/T, for ";": the command key and the character.
  final (String, String)? lastFind;

  /// The column j and k aim for (Vi's curswant), in clusters.
  final int? goal;

  /// Insert session: the text before the command that opened it (pushed
  /// to undo when the session changed something), the text right after
  /// the command and where typing began (to learn what was typed, for
  /// "."), and the command's keys.
  final Snapshot? insertStart;
  final String? insertBase;
  final int insertAt;
  final List<ModalKey>? insertKeys;

  String get pendingLabel => pending.map((k) => k.label).join();

  ModalState copyWith({
    String? text,
    int? anchor,
    int? cursor,
    Mode? mode,
    List<ModalKey>? pending,
    String? register,
    bool? linewise,
    List<Snapshot>? undo,
    List<Snapshot>? redo,
    Change? lastChange,
    (String, String)? lastFind,
    int? Function()? goal,
    Snapshot? Function()? insertStart,
    String? Function()? insertBase,
    int? insertAt,
    List<ModalKey>? Function()? insertKeys,
  }) => ModalState(
    text: text ?? this.text,
    anchor: anchor ?? this.anchor,
    cursor: cursor ?? this.cursor,
    mode: mode ?? this.mode,
    pending: pending ?? this.pending,
    register: register ?? this.register,
    linewise: linewise ?? this.linewise,
    undo: undo ?? this.undo,
    redo: redo ?? this.redo,
    lastChange: lastChange ?? this.lastChange,
    lastFind: lastFind ?? this.lastFind,
    goal: goal != null ? goal() : this.goal,
    insertStart: insertStart != null ? insertStart() : this.insertStart,
    insertBase: insertBase != null ? insertBase() : this.insertBase,
    insertAt: insertAt ?? this.insertAt,
    insertKeys: insertKeys != null ? insertKeys() : this.insertKeys,
  );

  /// Places cursor and anchor (grapheme indices of [d]) as offsets.
  ModalState at(Doc d, int cursor, [int? anchor]) =>
      copyWith(cursor: d.offset(cursor), anchor: d.offset(anchor ?? cursor));
}

/// What a key did. [handled] false: the text field gets the key as
/// usual (insert mode, or Esc in normal mode keeps its old meaning).
/// [send]: Enter in normal mode sends the message. [yanked]: text that
/// went into the register, for the system clipboard.
class ModalResult {
  const ModalResult(this.state, {this.handled = true, this.send = false, this.yanked});
  final ModalState state;
  final bool handled;
  final bool send;
  final String? yanked;
}

/// The core: one key in, the next state out.
ModalResult press(EditorKeys set, ModalState s, ModalKey k) {
  if (set == EditorKeys.standard) return ModalResult(s, handled: false);
  if (s.mode == Mode.insert) {
    if (k.key != 'Escape') return ModalResult(s, handled: false);
    return ModalResult(leaveInsert(set, s));
  }
  return set == EditorKeys.vi ? viPress(s, k) : helixPress(s, k);
}

/// Starts in (or returns to) insert mode with [text], as after a sent
/// message: undo history and register stay.
ModalState fresh(ModalState s, String text) => s.copyWith(
  text: text,
  cursor: text.length,
  anchor: text.length,
  mode: Mode.insert,
  pending: const [],
  insertStart: () => Snapshot(text, text.length),
  insertBase: () => null,
  insertKeys: () => null,
);

/// Esc in insert mode: the session becomes one undo step and, for Vi,
/// the last change ("." types the same text again). Vi steps the cursor
/// back onto the last typed character; Helix keeps it.
ModalState leaveInsert(EditorKeys set, ModalState s) {
  final d = Doc(s.text);
  var i = d.toIndex(s.cursor);
  if (set == EditorKeys.vi) {
    if (i > d.lineStart(i)) i--;
  } else if (i >= d.n && d.n > 0) {
    i = d.n - 1;
  }
  var next = s.copyWith(mode: Mode.normal, pending: const [], goal: () => null).at(d, i);
  final start = s.insertStart;
  if (start != null && start.text != s.text) next = pushUndo(next, start);
  final keys = s.insertKeys;
  if (keys != null) next = next.copyWith(lastChange: Change(keys, _typed(s)));
  return next.copyWith(insertStart: () => null, insertBase: () => null, insertKeys: () => null);
}

/// What was typed in the insert session, when it was typed in one place
/// (the text around the insertion point is unchanged); else null.
String? _typed(ModalState s) {
  final base = s.insertBase;
  if (base == null) return null;
  final at = s.insertAt.clamp(0, base.length);
  final grown = s.text.length - base.length;
  if (grown < 0) return null;
  final before = base.substring(0, at), after = base.substring(at);
  if (!s.text.startsWith(before) || !s.text.endsWith(after)) return null;
  return s.text.substring(at, at + grown);
}

const undoLimit = 200;

/// Records [before] as one undo step; a new change forgets the redo.
ModalState pushUndo(ModalState s, Snapshot before) {
  final undo = [...s.undo, before];
  if (undo.length > undoLimit) undo.removeAt(0);
  return s.copyWith(undo: undo, redo: const []);
}

ModalState undoStep(ModalState s, int count) {
  var cur = s;
  for (var i = 0; i < count && cur.undo.isNotEmpty; i++) {
    final back = cur.undo.last;
    cur = cur.copyWith(
      text: back.text,
      undo: cur.undo.sublist(0, cur.undo.length - 1),
      redo: [...cur.redo, Snapshot(cur.text, cur.cursor)],
    );
    cur = _placeAt(cur, back.cursor);
  }
  return cur;
}

ModalState redoStep(ModalState s, int count) {
  var cur = s;
  for (var i = 0; i < count && cur.redo.isNotEmpty; i++) {
    final fwd = cur.redo.last;
    cur = cur.copyWith(
      text: fwd.text,
      redo: cur.redo.sublist(0, cur.redo.length - 1),
      undo: [...cur.undo, Snapshot(cur.text, cur.cursor)],
    );
    cur = _placeAt(cur, fwd.cursor);
  }
  return cur;
}

ModalState _placeAt(ModalState s, int offset) {
  final d = Doc(s.text);
  return s.at(d, normalClamp(d, d.toIndex(offset)));
}

/// A normal-mode cursor stands on a character, not on a line's end,
/// unless the line is empty.
int normalClamp(Doc d, int i) {
  final j = i.clamp(0, d.n);
  if (j >= d.n || d.nl(j)) return d.lastOfLine(j);
  return j;
}

/// Replaces clusters [a, b) of the state's text with [insert], as one
/// undo step, and puts the cursor at cluster [cursor] of the new text
/// (computed by [place] from the new document).
ModalState edit(ModalState s, Doc d, int a, int b, String insert, int Function(Doc nd) place) {
  final before = Snapshot(s.text, s.cursor);
  final text = d.replace(a, b, insert);
  final nd = Doc(text);
  return pushUndo(s.copyWith(text: text), before).at(nd, place(nd));
}

/// Opens an insert session at cluster [i] of [d] (the text after the
/// command); [before] is the text before the command, [keys] the
/// command for ".".
ModalState enterInsert(ModalState s, Doc d, int i, Snapshot before, List<ModalKey>? keys) => s
    .copyWith(
      text: d.text,
      mode: Mode.insert,
      pending: const [],
      insertStart: () => before,
      insertBase: () => d.text,
      insertAt: d.offset(i),
      insertKeys: () => keys,
    )
    .at(d, i);
