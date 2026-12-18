import 'package:assistants/editing/modal.dart';

/// Marked text: "|" before the cursor's character, "«" before the
/// anchor's when the selection spans more than one.
ModalState marked(String m, {Mode mode = Mode.normal}) {
  final cursorAt = m.indexOf('|');
  final anchorMark = m.indexOf('«');
  final text = m.replaceAll('|', '').replaceAll('«', '');
  int pos(int mark, int other) => other >= 0 && other < mark ? mark - 1 : mark;
  final cursor = pos(cursorAt, anchorMark);
  final anchor = anchorMark < 0 ? cursor : pos(anchorMark, cursorAt);
  return ModalState(text: text, cursor: cursor, anchor: anchor, mode: mode);
}

String show(ModalState s) {
  final marks = <(int, String)>[(s.cursor, '|'), if (s.anchor != s.cursor) (s.anchor, '«')];
  marks.sort((a, b) => b.$1.compareTo(a.$1));
  var t = s.text;
  for (final (at, mark) in marks) {
    t = t.replaceRange(at, at, mark);
  }
  return t;
}

/// Keys from a spec like `dw<Esc>`: `<Esc> <CR> <S-CR> <C-r> <A-;> <BS>`
/// and the arrows `<Left> <Right> <Up> <Down>` are named keys, everything
/// else is one character each.
List<ModalKey> keys(String spec) {
  const named = {
    'Esc': ModalKey('Escape'),
    'CR': ModalKey('Enter'),
    'S-CR': ModalKey('Enter', shift: true),
    'C-r': ModalKey('r', ctrl: true),
    'A-;': ModalKey(';', alt: true),
    'BS': ModalKey('Backspace'),
    'Left': ModalKey('ArrowLeft'),
    'Right': ModalKey('ArrowRight'),
    'Up': ModalKey('ArrowUp'),
    'Down': ModalKey('ArrowDown'),
  };
  final out = <ModalKey>[];
  final re = RegExp(r'<([^>]+)>|(.)', unicode: true);
  for (final m in re.allMatches(spec)) {
    out.add(m.group(1) != null ? named[m.group(1)]! : ModalKey(m.group(2)!));
  }
  return out;
}

/// Presses [spec] in order; the last result.
ModalResult run(EditorKeys set, ModalState s, String spec) {
  var r = ModalResult(s);
  for (final k in keys(spec)) {
    r = press(set, r.state, k);
  }
  return r;
}

/// What the text field does with typing in insert mode.
ModalState typeIn(ModalState s, String typed) => s.copyWith(
      text: s.text.replaceRange(s.cursor, s.cursor, typed),
      cursor: s.cursor + typed.length,
      anchor: s.cursor + typed.length,
    );
