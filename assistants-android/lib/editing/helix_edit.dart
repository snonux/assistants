/// Helix's actions on the selection: insert, delete, delete to the end
/// of the line, change, yank, paste, replace, join, switch case, undo
/// and redo.
library;

import 'doc.dart';
import 'modal.dart';

ModalResult helixAction(ModalState s, Doc d, int cur, int anchor, List<String> keys, int n) {
  final lo = cur < anchor ? cur : anchor;
  final hi = d.n == 0 ? 0 : (cur < anchor ? anchor : cur) + 1;
  final st = s.copyWith(mode: Mode.normal);
  switch (keys[0]) {
    case 'v':
      return ModalResult(s.copyWith(mode: s.mode == Mode.visual ? Mode.normal : Mode.visual));
    case 'd' || 'c' || 'y':
      return _cut(st, d, lo, hi, keys[0]);
    case 'D':
      return _killLine(st, d, lo, hi);
    case 'p' || 'P':
      return ModalResult(_paste(st, d, lo, hi, n, after: keys[0] == 'p'));
    case 'r':
      return ModalResult(_mapSelected(st, d, lo, hi, (c) => keys[1]));
    case '~':
      return ModalResult(_mapSelected(st, d, lo, hi, _switchCase));
    case 'J':
      return ModalResult(_join(st, d, lo, hi));
    case 'u':
      return ModalResult(_collapse(undoStep(st, n)));
    case 'U':
      return ModalResult(_collapse(redoStep(st, n)));
  }
  return ModalResult(_insert(st, d, lo, hi, keys[0]));
}

ModalState _collapse(ModalState s) => s.copyWith(anchor: s.cursor);

/// d c y: the selection goes to the register; d and c take it out.
ModalResult _cut(ModalState s, Doc d, int lo, int hi, String op) {
  if (hi <= lo) {
    // Empty text: c still starts typing.
    return op == 'c' ? ModalResult(enterInsert(s, d, lo, Snapshot(s.text, s.cursor), null)) : ModalResult(s);
  }
  final text = d.slice(lo, hi);
  final st = s.copyWith(register: text, linewise: text.endsWith('\n'));
  if (op == 'y') return ModalResult(st, yanked: text);
  final before = Snapshot(s.text, s.cursor);
  final nd = Doc(d.replace(lo, hi, ''));
  if (op == 'c') return ModalResult(enterInsert(st, nd, lo, before, null), yanked: text);
  final at = lo.clamp(0, nd.n > 0 ? nd.n - 1 : 0);
  return ModalResult(pushUndo(st.copyWith(text: nd.text), before).at(nd, at), yanked: text);
}

/// D: from the start of the selection (the cursor, when it is one
/// character) to the end of the line the selection ends in, so that
/// nothing selected survives. The line break stays; on it or on an
/// empty line there is nothing to delete, and no undo step is made. The
/// count is ignored, as in Helix's kill_to_line_end.
ModalResult _killLine(ModalState s, Doc d, int lo, int hi) {
  final end = d.lineEnd(hi > lo ? hi - 1 : lo);
  if (end <= lo) return ModalResult(s);
  final text = d.slice(lo, end);
  final nd = Doc(d.replace(lo, end, ''));
  final st = s.copyWith(register: text, linewise: false, text: nd.text);
  final at = lo.clamp(0, nd.n > 0 ? nd.n - 1 : 0);
  return ModalResult(pushUndo(st, Snapshot(s.text, s.cursor)).at(nd, at), yanked: text);
}

/// p P: after or before the selection; text that ends in a line break
/// goes after or before the selection's lines. The pasted text is
/// selected.
ModalState _paste(ModalState s, Doc d, int lo, int hi, int n, {required bool after}) {
  if (s.register.isEmpty) return s;
  final body = List.filled(n, s.register).join();
  var at = after ? hi : lo;
  if (s.linewise) at = after ? _afterLine(d, hi) : d.lineStart(lo);
  var text = body;
  // After a last line without a line break, the break goes first.
  if (s.linewise && after && at == d.n && d.n > 0 && !d.nl(d.n - 1)) text = '\n${body.substring(0, body.length - 1)}';
  final start = d.offset(at) + (text.startsWith('\n') && !body.startsWith('\n') ? 1 : 0);
  final end = d.offset(at) + text.length;
  return edit(s, d, at, at, text, (nd) => (nd.toIndex(end) - 1).clamp(0, nd.n)).copyWith(anchor: start);
}

int _afterLine(Doc d, int hi) {
  final end = d.lineEnd(hi > 0 ? hi - 1 : 0);
  return end < d.n ? end + 1 : d.n;
}

ModalState _mapSelected(ModalState s, Doc d, int lo, int hi, String Function(String) f) {
  if (hi <= lo) return s;
  final out = [for (var i = lo; i < hi; i++) d.nl(i) ? d.g[i] : f(d.g[i])].join();
  return edit(s, d, lo, hi, out, (_) => hi - 1).copyWith(anchor: d.offset(lo));
}

String _switchCase(String c) {
  final up = c.toUpperCase();
  return up == c ? c.toLowerCase() : up;
}

/// J: the selection's lines become one (with the next line when the
/// selection is on one line); one space where each break was.
ModalState _join(ModalState s, Doc d, int lo, int hi) {
  var doc = d;
  var end = doc.lineEnd(hi > lo ? hi - 1 : lo);
  var times = 0;
  for (var i = lo; i < end; i++) {
    if (doc.nl(i)) times++;
  }
  if (times == 0) times = 1;
  var at = lo;
  for (var t = 0; t < times; t++) {
    final le = doc.lineEnd(at);
    if (le >= doc.n) break;
    var j = le + 1;
    while (j < doc.n && !doc.nl(j) && isBlank(doc.g[j])) {
      j++;
    }
    final bare = j >= doc.n || doc.nl(j);
    doc = Doc(doc.replace(le, j, bare ? '' : ' '));
    at = le;
  }
  if (doc.text == d.text) return s;
  return pushUndo(s.copyWith(text: doc.text), Snapshot(s.text, s.cursor)).at(doc, at.clamp(0, doc.n));
}

/// i a I A o O: where typing starts.
ModalState _insert(ModalState s, Doc d, int lo, int hi, String k) {
  final before = Snapshot(s.text, s.cursor);
  switch (k) {
    case 'o':
      final le = d.lineEnd(hi > lo ? hi - 1 : lo);
      return enterInsert(s, Doc(d.replace(le, le, '\n')), le + 1, before, null);
    case 'O':
      final ls = d.lineStart(lo);
      return enterInsert(s, Doc(d.replace(ls, ls, '\n')), ls, before, null);
  }
  final at = switch (k) {
    'a' => hi,
    'I' => d.firstNonBlank(lo),
    'A' => d.lineEnd(lo),
    _ => lo,
  };
  return enterInsert(s, d, at, before, null);
}
