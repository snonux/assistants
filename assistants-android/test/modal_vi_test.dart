import 'package:assistants/editing/modal.dart';
import 'package:flutter_test/flutter_test.dart';

import 'modal_harness.dart';

/// (start, keys, expected): normal mode before and after, unless the
/// expected text starts with "I:" (insert mode after) or "V:" (visual).
const cases = <(String, String, String)>[
  // h l j k, counts, edges.
  ('ab|c', 'h', 'a|bc'),
  ('|abc', 'h', '|abc'),
  ('abc|d', '3h', '|abcd'),
  ('|abc', 'l', 'a|bc'),
  ('ab|c', 'l', 'ab|c'),
  ('|abc', '5l', 'ab|c'),
  ('ab|c\nde', 'j', 'abc\nd|e'),
  ('ab|c\nde', 'jk', 'ab|c\nde'),
  ('|a\nb\nc', '2j', 'a\nb\n|c'),
  ('|a\nb', 'k', '|a\nb'),
  ('a|b', '<Left>', '|ab'),
  ('|ab', '<Right>', 'a|b'),
  ('a\n|b', '<Up>', '|a\nb'),
  ('a|b', '<BS>', '|ab'),
  // Words.
  ('|foo bar', 'w', 'foo |bar'),
  ('|foo.bar', 'w', 'foo|.bar'),
  ('|foo.bar baz', 'W', 'foo.bar |baz'),
  ('fo|o\n\nbar', 'w', 'foo\n|\nbar'),
  ('|a b c', '2w', 'a b |c'),
  ('foo |bar', 'w', 'foo ba|r'),
  ('foo |bar', 'b', '|foo bar'),
  ('foo b|ar', 'b', 'foo |bar'),
  ('foo\n\n|bar', 'b', 'foo\n|\nbar'),
  ('a.b |c', 'B', '|a.b c'),
  ('|foo bar', 'e', 'fo|o bar'),
  ('|foo bar', 'ee', 'foo ba|r'),
  ('|a.b c', 'E', 'a.|b c'),
  // Line positions and lines.
  ('  ab|c', '0', '|  abc'),
  ('  ab|c', '^', '  |abc'),
  ('|abc', '\$', 'ab|c'),
  ('|a\nbc\nd', '2\$', 'a\nb|c\nd'),
  ('a\nb\n|c', 'gg', '|a\nb\nc'),
  ('|a\n  b\nc', 'G', 'a\n  b\n|c'),
  ('|a\n  b\nc', '2G', 'a\n  |b\nc'),
  // Find in line.
  ('|a,b,c', 'f,', 'a|,b,c'),
  ('|a,b,c', 'f,;', 'a,b|,c'),
  ('|a,b,c', '2f,', 'a,b|,c'),
  ('|a,b,c', 'tb', 'a|,b,c'),
  ('|a,b,c', 't,;', 'a,|b,c'),
  ('a,b,|c', 'F,', 'a,b|,c'),
  ('a,b,|c', 'Ta', 'a|,b,c'),
  ('|abc', 'fz', '|abc'),
  // Delete.
  ('|foo bar', 'dw', '|bar'),
  ('|a b c', 'd2w', '|c'),
  ('|a b c', '2dw', '|c'),
  ('foo |bar\nbaz', 'dw', 'foo| \nbaz'),
  ('|foo bar', 'de', '| bar'),
  ('ab|cd', 'd\$', 'a|b'),
  ('ab|cd', 'D', 'a|b'),
  ('ab|cd', 'd0', '|cd'),
  ('a\n|b\nc', 'dd', 'a\n|c'),
  ('a\n|b', 'dd', '|a'),
  ('|a\nb\nc', '2dd', '|c'),
  ('|abc', 'dd', '|'),
  ('|a\nb\nc', 'dj', '|c'),
  ('a\n|b\nc', 'dk', '|c'),
  ('a\n|b\nc', 'dG', '|a'),
  ('a\n|b\nc', 'dgg', '|c'),
  ('|abcd', 'dfc', '|d'),
  ('|abcd', 'dtc', '|cd'),
  ('a|bc', 'x', 'a|c'),
  ('a|bcde', '3x', 'a|e'),
  ('ab|c', 'x', 'a|b'),
  ('|', 'x', '|'),
  ('ab|c', 'X', 'a|c'),
  ('abc|d', '2X', 'a|d'),
  // Text objects.
  ('foo b|ar baz', 'diw', 'foo | baz'),
  ('foo b|ar baz', 'daw', 'foo |baz'),
  ('say "h|i there" ok', 'di"', 'say "|" ok'),
  ('say "h|i there" ok', 'da"', 'say |ok'),
  ('f(a, |b)', 'di(', 'f(|)'),
  ('f(a, |b)', 'di)', 'f(|)'),
  ('f(a, |b)', 'dib', 'f(|)'),
  ('f(a, |b)x', 'da(', 'f|x'),
  ('x[1|2]', 'di[', 'x[|]'),
  ('x[1|2]', 'da]', '|x'),
  ('{a|b}', 'di{', '{|}'),
  ('{a|b}', 'da}', '|'),
  ('f(a(b|c)d)', 'di(', 'f(a(|)d)'),
  // Change: insert mode after.
  ('|foo bar', 'cw', 'I:| bar'),
  ('|foo bar', 'c2w', 'I:|'),
  ('a\n  |b\nc', 'cc', 'I:a\n|\nc'),
  ('a\n  |b\nc', 'S', 'I:a\n|\nc'),
  ('ab|cd', 'C', 'I:ab|'),
  ('a|bc', 's', 'I:a|c'),
  ('a|bcd', '2s', 'I:a|d'),
  ('f(a|b)', 'ci(', 'I:f(|)'),
  // Insert commands.
  ('a|bc', 'i', 'I:a|bc'),
  ('a|bc', 'a', 'I:ab|c'),
  ('  a|bc', 'I', 'I:  |abc'),
  ('a|bc', 'A', 'I:abc|'),
  ('a|b\nc', 'o', 'I:ab\n|\nc'),
  ('a|b\nc', 'O', 'I:|\nab\nc'),
  // Yank and put.
  ('|a\nb', 'yyp', 'a\n|a\nb'),
  ('|a\nb', 'yyP', '|a\na\nb'),
  ('|a\nb', 'Yp', 'a\n|a\nb'),
  ('a\n|b', 'yyp', 'a\nb\n|b'),
  ('|a\nb', 'yy2p', 'a\n|a\na\nb'),
  ('|foo bar', 'ywP', 'foo| foo bar'),
  ('|ab', 'xp', 'b|a'),
  ('|ab', 'yl\$p', 'ab|a'),
  ('|ab', 'p', '|ab'),
  ('a\n|b\nc', 'ddp', 'a\nc\n|b'),
  // Replace, join.
  ('a|bc', 'rx', 'a|xc'),
  ('a|bc', '2rx', 'ax|x'),
  ('a|bc', '5rx', 'a|bc'),
  ('|a\n  b', 'J', 'a| b'),
  ('|a\n\nb', 'J', '|a\nb'),
  ('|a\nb\nc', '3J', 'a b| c'),
  ('|a', 'J', '|a'),
  // Undo, redo, repeat.
  ('|abc', 'xu', '|abc'),
  ('|abc', 'xu<C-r>', '|bc'),
  ('|abc', 'xxuu', '|abc'),
  ('|abc', 'xx2u', '|abc'),
  ('|a b c', 'dw.', '|c'),
  ('|abcd', 'x..', '|d'),
  ('|abcd', 'x2.', '|d'),
  ('|a\nb\nc', 'dd.', '|c'),
  ('|aaa', 'rb..', '|baa'),
  ('|a\nb\nc', 'J.', 'a b| c'),
  // Visual.
  ('|foo bar', 've', 'V:«fo|o bar'),
  ('|foo bar', 'ved', '| bar'),
  ('|foo bar', 'vex', '| bar'),
  ('|foo bar', 'vec', 'I:| bar'),
  ('|foo bar', 'vls', 'I:|o bar'),
  ('f|oo bar', 'viw', 'V:«fo|o bar'),
  ('f|oo bar', 'viwd', '| bar'),
  ('|a\nb\nc', 'Vjd', '|c'),
  ('|a\nb\nc', 'Vjy', '|a\nb\nc'),
  ('|a\nb\nc', 'Vjc', 'I:|\nc'),
  ('|abc', 'vlv', 'a|bc'),
  ('|abc', 'vl<Esc>', 'a|bc'),
  ('|a\nb', 'Vv', 'V:|a\nb'),
  // Multi-line and non-ASCII text.
  ('|😀b', 'l', '😀|b'),
  ('😀|b', 'h', '|😀b'),
  ('|😀b', 'x', '|b'),
  ('|e\u0301x', 'l', 'e\u0301|x'),
  ('|e\u0301x', 'x', '|x'),
  ('|ünï cödé', 'w', 'ünï |cödé'),
  ('ünï |cödé', 'diw', 'ünï| '),
  ('|👍🏽 ok', 'dw', '|ok'),
  ('|a😀\nb', 'j', 'a😀\n|b'),
  ('a😀|\nb', '\$', 'a|😀\nb'),
  // Empty text.
  ('|', 'w', '|'),
  ('|', 'dd', '|'),
  ('|', 'J', '|'),
  ('|', 'u', '|'),
  ('|', 'p', '|'),
  ('|', 'G', '|'),
  ('|', 'diw', '|'),
];

void main() {
  for (final (start, spec, want) in cases) {
    test('vi: $start + $spec', () {
      final r = run(EditorKeys.vi, marked(start), spec);
      final mode = want.startsWith('I:') ? Mode.insert : (want.startsWith('V:') ? null : Mode.normal);
      final text = want.startsWith('I:') || want.startsWith('V:') ? want.substring(2) : want;
      expect(show(r.state), text);
      if (mode != null) expect(r.state.mode, mode);
      if (mode == null) expect(r.state.mode, isNot(anyOf(Mode.normal, Mode.insert)));
      expect(r.state.pending, isEmpty);
    });
  }

  test('the register holds what was deleted or yanked, linewise for lines', () {
    var r = run(EditorKeys.vi, marked('|foo bar'), 'dw');
    expect([r.state.register, r.state.linewise, r.yanked], ['foo ', false, 'foo ']);
    r = run(EditorKeys.vi, marked('a\n|b\nc'), 'dd');
    expect([r.state.register, r.state.linewise], ['b\n', true]);
    r = run(EditorKeys.vi, marked('|foo bar'), 'vey');
    expect([r.state.register, show(r.state)], ['foo', '|foo bar']);
  });

  test('a pending count and operator show in the indicator', () {
    var s = marked('|a b c');
    for (final k in keys('2d')) {
      s = press(EditorKeys.vi, s, k).state;
    }
    expect(s.pendingLabel, '2d');
    expect(press(EditorKeys.vi, s, const ModalKey('Escape')).state.pending, isEmpty);
  });

  test('insert mode leaves keys to the field; Esc goes to normal and steps back', () {
    final s = marked('ab|c', mode: Mode.insert);
    expect(press(EditorKeys.vi, s, const ModalKey('x')).handled, isFalse);
    expect(press(EditorKeys.vi, s, const ModalKey('Enter')).handled, isFalse);
    final r = press(EditorKeys.vi, s, const ModalKey('Escape'));
    expect([r.handled, r.state.mode, show(r.state)], [true, Mode.normal, 'a|bc']);
    expect(show(press(EditorKeys.vi, marked('|abc', mode: Mode.insert), const ModalKey('Escape')).state), '|abc');
  });

  test('Enter in normal mode sends, Shift+Enter does nothing, Esc keeps its old meaning', () {
    final s = marked('a|b');
    expect(press(EditorKeys.vi, s, const ModalKey('Enter')).send, isTrue);
    final shifted = press(EditorKeys.vi, s, const ModalKey('Enter', shift: true));
    expect([shifted.handled, shifted.send, shifted.state.text], [true, false, 'ab']);
    expect(press(EditorKeys.vi, s, const ModalKey('Escape')).handled, isFalse);
  });

  test('an insert session is one undo step, and "." types its text again', () {
    var s = fresh(const ModalState(), '');
    s = typeIn(s, 'hello');
    s = press(EditorKeys.vi, s, const ModalKey('Escape')).state;
    expect(show(run(EditorKeys.vi, s, 'u').state), '|');

    s = run(EditorKeys.vi, marked('|foo bar'), 'cw').state;
    s = typeIn(s, 'X');
    s = run(EditorKeys.vi, s, '<Esc>w.').state;
    expect(show(s), 'X |X');
    expect(show(run(EditorKeys.vi, s, 'u').state), 'X |bar');
    expect(run(EditorKeys.vi, s, 'uu').state.text, 'foo bar');
  });

  test('o, typing and "." open another line with the same text', () {
    var s = run(EditorKeys.vi, marked('|a'), 'o').state;
    s = typeIn(s, 'b');
    s = run(EditorKeys.vi, s, '<Esc>.').state;
    expect(show(s), 'a\nb\n|b');
  });

  test('ctrl and alt keys, Tab and unknown named keys are not the editor\'s', () {
    final s = marked('a|b');
    expect(press(EditorKeys.vi, s, const ModalKey('c', ctrl: true)).handled, isFalse);
    expect(press(EditorKeys.vi, s, const ModalKey('Tab')).handled, isFalse);
    expect(press(EditorKeys.vi, s, const ModalKey('q')).handled, isTrue, reason: 'never types into the text');
    expect(press(EditorKeys.standard, s, const ModalKey('x')).handled, isFalse);
  });
}
