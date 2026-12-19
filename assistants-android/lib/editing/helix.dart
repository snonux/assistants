/// The Helix key set: selection first. Every motion selects (in select
/// mode, extends); actions work on the selection, which spans anchor to
/// cursor with both ends included.
library;

import 'doc.dart';
import 'helix_edit.dart';
import 'modal.dart';
import 'motions.dart';

/// One key in Helix's normal or select mode.
ModalResult helixPress(ModalState s, ModalKey k) {
  if (k.key == 'Escape') {
    if (s.pending.isNotEmpty) return ModalResult(s.copyWith(pending: const []));
    if (s.mode == Mode.visual) return ModalResult(s.copyWith(mode: Mode.normal));
    return ModalResult(s, handled: false);
  }
  if (k.key == 'Enter' && s.pending.isEmpty) return k.shift ? ModalResult(s) : ModalResult(s, send: true);
  final key = _alias(k);
  if (key == null) return ModalResult(s, handled: false);
  final keys = [...s.pending, key];
  final (count, rest) = _count(keys);
  if (rest.isEmpty) return ModalResult(s.copyWith(pending: keys));
  final idle = s.copyWith(pending: const []);
  final need = _needs(rest);
  if (need == null) return ModalResult(idle); // never a command
  if (rest.length < need) return ModalResult(s.copyWith(pending: keys));
  return _run(idle, rest.map((k) => k.alt ? 'A-${k.key}' : k.key).toList(), count);
}

ModalKey? _alias(ModalKey k) {
  const arrows = {'ArrowLeft': 'h', 'ArrowRight': 'l', 'ArrowUp': 'k', 'ArrowDown': 'j'};
  final arrow = arrows[k.key];
  if (arrow != null) return ModalKey(arrow);
  if (k.alt && k.key == ';') return k;
  if (k.ctrl || k.alt || !k.isChar) return null;
  return k;
}

(int?, List<ModalKey>) _count(List<ModalKey> keys) {
  int? count;
  var p = 0;
  while (p < keys.length && keys[p].isDigit && (count != null || keys[p].key != '0')) {
    count = ((count ?? 0) * 10 + int.parse(keys[p].key)).clamp(0, 9999);
    p++;
  }
  return (count, keys.sublist(p));
}

const _single = {
  'h', 'j', 'k', 'l', 'w', 'b', 'e', 'W', 'B', 'E', 'x', '%', ';', 'A-;', 'v', //
  'i', 'a', 'I', 'A', 'o', 'O', 'd', 'D', 'c', 'y', 'p', 'P', 'u', 'U', 'J', '~',
};

/// How many keys the command starting with keys[0] takes; null when
/// keys[0] (or keys[1] after g or m) starts none.
int? _needs(List<ModalKey> keys) {
  final k = keys[0].alt ? 'A-${keys[0].key}' : keys[0].key;
  if (_single.contains(k)) return 1;
  if ('ftFTr'.contains(k) && k.length == 1) return 2;
  if (k == 'g') return keys.length < 2 || 'hlsge'.contains(keys[1].key) ? 2 : null;
  if (k == 'm') return keys.length < 2 || 'ia'.contains(keys[1].key) ? 3 : null;
  return null;
}

ModalResult _run(ModalState s, List<String> keys, int? count) {
  final d = Doc(s.text);
  final cur = d.toIndex(s.cursor).clamp(0, d.n > 0 ? d.n - 1 : 0);
  final anchor = d.toIndex(s.anchor).clamp(0, d.n > 0 ? d.n - 1 : 0);
  final sel = _select(d, cur, anchor, keys, count ?? 1, count, s.mode == Mode.visual, s);
  if (sel != null) {
    return ModalResult(s.copyWith(goal: () => sel.goal, lastFind: sel.find).at(d, sel.cursor, sel.anchor));
  }
  return helixAction(s, d, cur, anchor, keys, count ?? 1);
}

/// A new selection: [anchor] to [cursor], both included.
class Sel {
  const Sel(this.anchor, this.cursor, {this.goal, this.find});
  final int anchor;
  final int cursor;
  final int? goal;
  final (String, String)? find;
}

/// The selection a motion key makes, or null when the keys are an
/// action. [extend]: select mode keeps the anchor.
Sel? _select(Doc d, int cur, int anchor, List<String> keys, int n, int? count, bool extend, ModalState s) {
  Sel to(int a, int c, {int? goal, (String, String)? find}) => Sel(extend ? anchor : a, c, goal: goal, find: find);
  final last = d.n > 0 ? d.n - 1 : 0;
  switch (keys[0]) {
    case 'h' || 'l':
      final c = (cur + (keys[0] == 'h' ? -n : n)).clamp(0, last);
      return to(c, c);
    case 'j' || 'k':
      final line = (d.lineOf(cur) + (keys[0] == 'j' ? n : -n)).clamp(0, d.lineCount - 1);
      final col = s.goal ?? (cur - d.lineStart(cur));
      final c = (d.startOfLine(line) + col).clamp(d.startOfLine(line), d.lineEnd(d.startOfLine(line)));
      return to(c.clamp(0, last), c.clamp(0, last), goal: col);
    case 'w' || 'W' || 'e' || 'E' || 'b' || 'B':
      final (a, c) = helixWord(d, cur, keys[0], n);
      return to(a, c);
    case 'x':
      return _line(d, cur, anchor, n);
    case '%':
      return Sel(0, last);
    case ';':
      return Sel(cur, cur);
    case 'A-;':
      return Sel(cur, anchor);
    case 'f' || 't' || 'F' || 'T':
      // Nothing found: the selection stays.
      return _find(d, cur, keys, n, to) ?? Sel(anchor, cur);
    case 'g':
      return _goto(d, cur, keys[1], count, to) ?? Sel(anchor, cur);
    case 'm':
      return _match(d, cur, keys[1] == 'a', keys[2]) ?? Sel(anchor, cur);
  }
  return null;
}

Sel? _find(Doc d, int cur, List<String> keys, int n, Sel Function(int, int, {int? goal, (String, String)? find}) to) {
  final back = keys[0] == 'F' || keys[0] == 'T';
  final j = findInLine(d, cur, keys[1], n, back: back);
  if (j == null) return null;
  final till = keys[0] == 't' || keys[0] == 'T';
  return to(cur, till ? j + (back ? 1 : -1) : j, find: (keys[0], keys[1]));
}

/// gh gl gs: line start, end, first non-blank; gg ge: first and last
/// line (gg with a count: that line).
Sel? _goto(Doc d, int cur, String k, int? count, Sel Function(int, int) to) {
  final int c;
  switch (k) {
    case 'h':
      c = d.lineStart(cur);
    case 'l':
      c = d.lastOfLine(cur);
    case 's':
      c = d.firstNonBlank(cur);
    case 'g':
      c = d.startOfLine(count == null ? 0 : count - 1);
    case 'e':
      c = d.startOfLine(d.lineCount - 1);
    default:
      return null;
  }
  final i = c.clamp(0, d.n > 0 ? d.n - 1 : 0);
  return to(i, i);
}

/// x: the whole line, line break included; again (the selection is
/// already whole lines) the next line too.
Sel _line(Doc d, int cur, int anchor, int n) {
  final lo = cur < anchor ? cur : anchor, hi = cur < anchor ? anchor : cur;
  final whole = lo == d.lineStart(lo) && (d.nl(hi) || hi == d.n - 1);
  var end = whole ? hi + 1 : hi;
  for (var k = 0; k < n; k++) {
    end = d.lineEnd(end);
    if (k < n - 1 && end < d.n) end++;
  }
  final last = d.n > 0 ? d.n - 1 : 0;
  return Sel(d.lineStart(lo), end.clamp(0, last));
}

/// mi/ma with ( [ { " ' or w: inside or around the pair or word.
Sel? _match(Doc d, int cur, bool around, String k) {
  final Span? span;
  if (k == 'w') {
    span = wordObject(d, cur, around: around);
  } else if (k == '"' || k == "'") {
    span = quoteObject(d, cur, k, around: around);
  } else {
    final close = closerFor(k);
    span = close == null || k == 'b' ? null : bracketObject(d, cur, close, around: around);
  }
  if (span == null || span.$2 <= span.$1) return null;
  return Sel(span.$1, span.$2 - 1);
}

/// w b e (W B E): Helix selects the word it passes over: from the
/// cursor (one further when the cursor sits at a word boundary) to
/// before the next word's start, back to the word's start, or to the
/// word's end.
(int, int) helixWord(Doc d, int cur, String k, int n) {
  final big = k == k.toUpperCase();
  var a = cur, c = cur;
  for (var t = 0; t < n; t++) {
    final back = k.toLowerCase() == 'b';
    final step = back ? -1 : 1;
    final next = c + step;
    if (next < 0 || next >= d.n) break;
    a = charClass(d.g[c], big: big) != charClass(d.g[next], big: big) || d.nl(c) ? next : c;
    if (back) {
      c = wordBack(d, c, big: big);
    } else if (k.toLowerCase() == 'e') {
      c = wordEnd(d, c, big: big);
    } else {
      c = _beforeNextWord(d, a, big);
    }
  }
  return (a, c);
}

int _beforeNextWord(Doc d, int a, bool big) {
  var i = a;
  while (i < d.n && d.nl(i)) {
    i++;
  }
  final c = i < d.n ? charClass(d.g[i], big: big) : 0;
  while (i < d.n && !d.nl(i) && charClass(d.g[i], big: big) == c) {
    i++;
  }
  while (i < d.n && !d.nl(i) && isBlank(d.g[i])) {
    i++;
  }
  return (i - 1).clamp(a, d.n - 1);
}
