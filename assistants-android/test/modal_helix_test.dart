import 'package:assistants/editing/modal.dart';
import 'package:flutter_test/flutter_test.dart';

import 'modal_harness.dart';

/// (start, keys, expected) in Helix's normal mode: "|" marks the cursor,
/// "«" the anchor when the selection is more than one character. "I:"
/// expects insert mode after, "S:" select mode.
const cases = <(String, String, String)>[
  // h l j k collapse and move; they cross lines.
  ('ab|c', 'h', 'a|bc'),
  ('|abc', 'l', 'a|bc'),
  ('|abc', '2l', 'ab|c'),
  ('a\n|b', 'h', 'a|\nb'),
  ('ab|c\nde', 'j', 'abc\nd|e'),
  ('ab|c\nde', 'jk', 'ab|c\nde'),
  ('a\n|b', 'k', '|a\nb'),
  ('«ab|c', 'h', 'a|bc'),
  ('a|b', '<Left>', '|ab'),
  // Words select what they pass over.
  ('|foo bar', 'w', '«foo| bar'),
  ('|foo bar', 'ww', 'foo «ba|r'),
  ('|a b c', '2w', 'a «b| c'),
  ('|foo.bar', 'w', '«fo|o.bar'),
  ('|foo.bar baz', 'W', '«foo.bar| baz'),
  ('|foo bar', 'e', '«fo|o bar'),
  ('|a.b c', 'E', '«a.|b c'),
  ('foo ba|r', 'b', 'foo |ba«r'),
  ('a.b |c', 'B', '|a.b« c'),
  // Find.
  ('|a,b,c', 'f,', '«a|,b,c'),
  ('|a,b,c', '2f,', '«a,b|,c'),
  ('|a,b,c', 'tb', '«a|,b,c'),
  ('a,b,|c', 'F,', 'a,b|,«c'),
  ('a,b,|c', 'Ta', 'a|,b,«c'),
  ('|abc', 'fz', '|abc'),
  // Goto.
  ('ab|c', 'gh', '|abc'),
  ('|abc', 'gl', 'ab|c'),
  ('  a|b', 'gs', '  |ab'),
  ('a\n|b', 'gg', '|a\nb'),
  ('|a\nb', 'ge', 'a\n|b'),
  ('|a\nb\nc', '2gg', 'a\n|b\nc'),
  // Lines, all, collapse, flip.
  ('a\n|b\nc', 'x', 'a\n«b|\nc'),
  ('a\n|b\nc', 'xx', 'a\n«b\n|c'),
  ('|a\nb\nc', '2x', '«a\nb|\nc'),
  ('a|bc', '%', '«ab|c'),
  ('|foo bar', 'w;', 'foo| bar'),
  ('|foo bar', 'w<A-;>', '|foo« bar'),
  // Select mode extends.
  ('|abc', 'vll', 'S:«ab|c'),
  ('|abc', 'vll<Esc>', '«ab|c'),
  ('|abc', 'vlv', '«a|bc'),
  ('|foo bar', 'vww', 'S:«foo ba|r'),
  // Actions.
  ('|foo bar', 'wd', '|bar'),
  ('|foo bar', 'wc', 'I:|bar'),
  ('|ab', 'yp', 'a|ab'),
  ('|ab', 'yP', '|aab'),
  ('|foo bar', 'wyglp', 'foo bar«foo| '),
  ('a\n|b\nc', 'xyp', 'a\nb\n«b|\nc'),
  ('a\n|b\nc', 'xdp', 'a\nc\n|b'),
  ('|foo bar', 'wrx', '«xxx|xbar'),
  ('|aB', '%~', '«A|b'),
  ('|a\n  b', 'J', 'a| b'),
  ('|a\nb\nc', '%J', 'a b| c'),
  ('|abc', 'du', '|abc'),
  ('|abc', 'duU', '|bc'),
  ('a|bc', 'i', 'I:a|bc'),
  ('a|bc', 'a', 'I:ab|c'),
  ('  a|b', 'I', 'I:  |ab'),
  ('a|b', 'A', 'I:ab|'),
  ('a|b\nc', 'o', 'I:ab\n|\nc'),
  ('a|b\nc', 'O', 'I:|\nab\nc'),
  // D: from the cursor (the start of a longer selection) to the end of
  // the line; the line break stays. The same rows as in
  // web/test/modal_test.mjs and internal/modal/helix_test.go.
  ('a|bcd\nx', 'D', 'a|\nx'),
  ('ab|cd', 'D', 'a|b'),
  ('|abcd', 'D', '|'),
  ('ab\n|cd', 'D', 'ab|\n'),
  ('a |foo bar\nx', 'wD', 'a |\nx'),
  ('a |foo bar\nx', 'w<A-;>D', 'a |\nx'),
  ('|ab\ncd\ne', 'xD', '|\ncd\ne'),
  ('ab|\ncd', 'D', 'ab|\ncd'),
  ('a\n|\nb', 'D', 'a\n|\nb'),
  ('|', 'D', '|'),
  ('a|b\nc', 'dDu', 'a|b\nc'),
  ('a|bcd\nx', 'Du', 'a|bcd\nx'),
  ('a|bcd\nx', 'DP', 'a«bc|d\nx'),
  ('a|bcd\nx\ny', '3D', 'a|\nx\ny'),
  ('|abcd\nx', 'vlD', '|\nx'),
  ('a|b\ncd\ne', 'vjD', 'a|\ne'),
  ('ab|\ncd', 'vD', 'ab|\ncd'),
  ('a|😀b\nx', 'D', 'a|\nx'),
  // Match mode.
  ('f(a|b)', 'mi(', 'f(«a|b)'),
  ('f(a|b)', 'ma(', 'f«(ab|)'),
  ('f(a|b)', 'mi)', 'f(«a|b)'),
  ('x[1|2]', 'mi[', 'x[«1|2]'),
  ('x{1|2}', 'ma{', 'x«{12|}'),
  ('x "a|b" y', 'mi"', 'x "«a|b" y'),
  ("x 'a|b' y", "mi'", "x '«a|b' y"),
  ('foo b|ar', 'miw', 'foo «ba|r'),
  ('foo b|ar x', 'maw', 'foo «bar| x'),
  ('|abc', 'mi(', '|abc'),
  // Non-ASCII and empty text.
  ('|😀ab', 'l', '😀|ab'),
  ('|😀ab', 'd', '|ab'),
  ('|e\u0301x', 'l', 'e\u0301|x'),
  ('|ünï cödé', 'w', '«ünï| cödé'),
  ('|', 'w', '|'),
  ('|', 'd', '|'),
  ('|', 'x', '|'),
  ('|', 'J', '|'),
  ('|', '%d', '|'),
  ('|', 'c', 'I:|'),
];

void main() {
  for (final (start, spec, want) in cases) {
    test('helix: $start + $spec', () {
      final r = run(EditorKeys.helix, marked(start), spec);
      final mode = want.startsWith('I:') ? Mode.insert : (want.startsWith('S:') ? Mode.visual : Mode.normal);
      final text = want.contains(':') && want.indexOf(':') == 1 ? want.substring(2) : want;
      expect(show(r.state), text);
      expect(r.state.mode, mode);
      expect(r.state.pending, isEmpty);
    });
  }

  test('d yanks; the register goes to the clipboard', () {
    final r = run(EditorKeys.helix, marked('|foo bar'), 'wd');
    expect([r.state.register, r.yanked], ['foo ', 'foo ']);
  });

  test('D yanks what it deleted, and nothing when there is nothing', () {
    final r = run(EditorKeys.helix, marked('a|bcd\nx'), 'D');
    expect([r.state.register, r.state.linewise, r.yanked, r.state.undo.length], ['bcd', false, 'bcd', 1]);
    final none = run(EditorKeys.helix, marked('ab|\ncd'), 'D');
    expect([none.state.register, none.yanked, none.state.undo.length], ['', null, 0]);
  });

  test('D in insert mode is typed: the key is the text field\'s', () {
    final r = run(EditorKeys.helix, marked('a|bc', mode: Mode.insert), 'D');
    expect([r.handled, show(r.state), r.state.mode], [false, 'a|bc', Mode.insert]);
  });

  test('pending g and m show in the indicator; Esc drops them', () {
    var s = marked('|a');
    s = press(EditorKeys.helix, s, const ModalKey('m')).state;
    s = press(EditorKeys.helix, s, const ModalKey('i')).state;
    expect(s.pendingLabel, 'mi');
    expect(press(EditorKeys.helix, s, const ModalKey('Escape')).state.pending, isEmpty);
  });

  test('Esc: insert to normal (cursor stays), select to normal, normal keeps its old meaning', () {
    final r = press(EditorKeys.helix, marked('ab|c', mode: Mode.insert), const ModalKey('Escape'));
    expect([r.state.mode, show(r.state)], [Mode.normal, 'ab|c']);
    expect(press(EditorKeys.helix, marked('|a'), const ModalKey('Escape')).handled, isFalse);
    expect(press(EditorKeys.helix, marked('|a'), const ModalKey('Enter')).send, isTrue);
  });

  test('an insert session is one undo step', () {
    var s = run(EditorKeys.helix, marked('|foo bar'), 'wc').state;
    s = typeIn(s, 'new ');
    s = run(EditorKeys.helix, s, '<Esc>').state;
    expect(s.text, 'new bar');
    expect(run(EditorKeys.helix, s, 'u').state.text, 'foo bar');
  });
}
