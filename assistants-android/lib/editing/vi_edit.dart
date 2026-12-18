/// Vi's changes: operators, put, join, replace, insert commands, visual
/// actions and ".".
library;

import 'doc.dart';
import 'modal.dart';
import 'vi.dart';
import 'vi_motion.dart';
import 'vi_parse.dart';

/// d c y with a motion, a text object or doubled (dd cc yy).
ModalResult operate(ModalState s, Doc d, int cur, ViCmd c, List<ModalKey> keys) {
  final range = _operatorRange(d, cur, c, s);
  if (range == null) return ModalResult(s);
  final (a, b, lines, find) = range;
  final st = find == null ? s : s.copyWith(lastFind: find);
  return apply(st, d, c.op!, a, b, lines, keys, cursorAfterYank: a);
}

(int, int, bool, (String, String)?)? _operatorRange(Doc d, int cur, ViCmd c, ModalState s) {
  if (c.name == c.op) {
    final last = (d.lineOf(cur) + c.n - 1).clamp(0, d.lineCount - 1);
    return (d.lineStart(cur), d.lineEnd(d.startOfLine(last)), true, null);
  }
  if (c.name == 'obj') {
    final span = viObject(d, cur, c);
    return span == null ? null : (span.$1, span.$2, false, null);
  }
  var cmd = c;
  // "cw" on a word changes to its end, not up to the next word.
  if (c.op == 'c' && (c.name == 'w' || c.name == 'W') && cur < d.n && charClass(d.g[cur]) != 0) {
    cmd = ViCmd(c.name == 'w' ? 'e' : 'E', count: c.count, op: 'c');
  }
  final t = viMotion(d, cur, cmd, s, op: true);
  if (t == null) return null;
  final (a, b, lines) = motionRange(d, cur, t);
  return (a, b, lines, t.find);
}

/// Deletes, changes or yanks [a, b) (whole lines when [lines]).
ModalResult apply(
  ModalState s,
  Doc d,
  String op,
  int a,
  int b,
  bool lines,
  List<ModalKey>? keys, {
  required int cursorAfterYank,
}) {
  final yanked = d.slice(a, b) + (lines ? '\n' : '');
  final st = s.copyWith(register: yanked, linewise: lines, mode: Mode.normal);
  if (op == 'y') {
    return ModalResult(st.at(d, normalClamp(d, cursorAfterYank), null), yanked: yanked);
  }
  final before = Snapshot(s.text, s.cursor);
  if (op == 'c') {
    final nd = Doc(d.replace(a, b, ''));
    return ModalResult(enterInsert(st, nd, a, before, keys), yanked: yanked);
  }
  final (da, db) = lines ? _lineSpan(d, a, b) : (a, b);
  final nd = Doc(d.replace(da, db, ''));
  final at = lines ? nd.firstNonBlank(da.clamp(0, nd.n)) : da;
  final next = pushUndo(st.copyWith(text: nd.text), before).at(nd, normalClamp(nd, at));
  return ModalResult(keys == null ? next : next.copyWith(lastChange: Change(keys)), yanked: yanked);
}

/// Lines [a, b) with one line break: the one after them, or before them
/// on the last line.
(int, int) _lineSpan(Doc d, int a, int b) {
  if (b < d.n) return (a, b + 1);
  return a > 0 ? (a - 1, b) : (a, b);
}

/// The commands that are not motions or operators.
ModalResult command(ModalState s, Doc d, int cur, ViCmd c, List<ModalKey> keys) {
  final le = d.lineEnd(cur);
  switch (c.name) {
    case 'x':
      return d.emptyLine(cur)
          ? ModalResult(s)
          : apply(s, d, 'd', cur, (cur + c.n).clamp(cur, le), false, keys, cursorAfterYank: cur);
    case 'X':
      final a = (cur - c.n).clamp(d.lineStart(cur), cur);
      return a == cur ? ModalResult(s) : apply(s, d, 'd', a, cur, false, keys, cursorAfterYank: a);
    case 'D' || 'C':
      final end = d.lineEnd(d.startOfLine((d.lineOf(cur) + c.n - 1).clamp(0, d.lineCount - 1)));
      return apply(s, d, c.name == 'D' ? 'd' : 'c', cur, end, false, keys, cursorAfterYank: cur);
    case 's':
      return apply(s, d, 'c', cur, (cur + c.n).clamp(cur, le), false, keys, cursorAfterYank: cur);
    case 'S' || 'Y':
      return operate(s, d, cur, ViCmd(c.name == 'S' ? 'c' : 'y', count: c.count, op: c.name == 'S' ? 'c' : 'y'), keys);
    case 'p' || 'P':
      return ModalResult(put(s, d, cur, c.n, after: c.name == 'p', keys: keys));
    case 'J':
      return ModalResult(join(s, d, cur, c.n < 2 ? 1 : c.n - 1, keys));
    case 'r':
      return ModalResult(_replace(s, d, cur, c, keys));
    case 'u':
      return ModalResult(undoStep(s, c.n));
    case '^R':
      return ModalResult(redoStep(s, c.n));
    case '.':
      return ModalResult(repeat(s, c));
    case 'v' || 'V':
      return ModalResult(s.copyWith(mode: c.name == 'v' ? Mode.visual : Mode.visualLine).at(d, cur));
  }
  return ModalResult(_insertCommand(s, d, cur, c.name, keys));
}

/// i a I A o O: where typing starts, after opening a line for o and O.
ModalState _insertCommand(ModalState s, Doc d, int cur, String name, List<ModalKey> keys) {
  final before = Snapshot(s.text, s.cursor);
  final ls = d.lineStart(cur), le = d.lineEnd(cur);
  switch (name) {
    case 'o':
      return enterInsert(s, Doc(d.replace(le, le, '\n')), le + 1, before, keys);
    case 'O':
      return enterInsert(s, Doc(d.replace(ls, ls, '\n')), ls, before, keys);
  }
  final at = switch (name) {
    'a' => d.emptyLine(cur) ? cur : cur + 1,
    'I' => d.firstNonBlank(cur),
    'A' => le,
    _ => cur,
  };
  return enterInsert(s, d, at, before, keys);
}

/// p and P: lines go below or above the current line, characters after
/// or at the cursor; [count] copies.
ModalState put(ModalState s, Doc d, int cur, int count, {required bool after, List<ModalKey>? keys}) {
  if (s.register.isEmpty) return s;
  final body = List.filled(count, s.register).join();
  final ModalState next;
  if (s.linewise) {
    final le = d.lineEnd(cur);
    final at = after ? (le < d.n ? le + 1 : d.n) : d.lineStart(cur);
    final text = after && le >= d.n ? '\n${body.substring(0, body.length - 1)}' : body;
    final first = after && le >= d.n ? at + 1 : at;
    next = edit(s, d, at, at, text, (nd) => nd.firstNonBlank(first));
  } else {
    final at = after && !d.emptyLine(cur) ? cur + 1 : cur;
    final end = d.offset(at) + body.length;
    next = edit(s, d, at, at, body, (nd) => normalClamp(nd, nd.toIndex(end) - 1));
  }
  return keys == null ? next : next.copyWith(lastChange: Change(keys));
}

/// J: joins [times] following lines onto the cursor's, dropping their
/// indent; one space between, none before an empty line or a ")".
ModalState join(ModalState s, Doc d, int cur, int times, List<ModalKey>? keys) {
  var doc = d;
  var at = -1;
  for (var t = 0; t < times; t++) {
    final le = doc.lineEnd(at < 0 ? cur : at);
    if (le >= doc.n) break;
    var j = le + 1;
    while (j < doc.n && !doc.nl(j) && isBlank(doc.g[j])) {
      j++;
    }
    final bare = j >= doc.n || doc.nl(j) || doc.g[j] == ')' || (le > doc.lineStart(le) && isBlank(doc.g[le - 1]));
    doc = Doc(doc.replace(le, j, bare ? '' : ' '));
    at = le;
  }
  if (at < 0) return s;
  final next = pushUndo(s.copyWith(text: doc.text), Snapshot(s.text, s.cursor)).at(doc, normalClamp(doc, at));
  return keys == null ? next : next.copyWith(lastChange: Change(keys));
}

ModalState _replace(ModalState s, Doc d, int cur, ViCmd c, List<ModalKey> keys) {
  if (cur + c.n > d.lineEnd(cur)) return s;
  final next = edit(s, d, cur, cur + c.n, List.filled(c.n, c.arg).join(), (_) => cur + c.n - 1);
  return next.copyWith(lastChange: Change(keys));
}

/// ".": the last change again, with its typed text. A count replaces the
/// change's own leading count.
ModalState repeat(ModalState s, ViCmd c) {
  final last = s.lastChange;
  if (last == null) return s;
  var keys = last.keys;
  if (c.count != null) {
    keys = [for (final ch in '${c.count}'.split('')) ModalKey(ch), ...keys.skipWhile((k) => k.isDigit)];
  }
  var st = s;
  for (final k in keys) {
    st = viPress(st, k).state;
  }
  if (st.mode != Mode.insert) return st;
  final typed = last.inserted ?? '';
  final at = st.cursor;
  st = st.copyWith(text: st.text.replaceRange(at, at, typed), cursor: at + typed.length);
  return leaveInsert(EditorKeys.vi, st);
}

/// d x y c s in visual mode act on the selection; v and V switch or
/// leave the visual mode.
ModalResult visualCommand(ModalState s, Doc d, int cur, int anchor, ViCmd c) {
  final lines = s.mode == Mode.visualLine;
  if (c.name == 'v' || c.name == 'V') {
    final want = c.name == 'v' ? Mode.visual : Mode.visualLine;
    final mode = s.mode == want ? Mode.normal : want;
    if (mode == Mode.normal) return ModalResult(s.copyWith(mode: mode).at(d, normalClamp(d, cur)));
    return ModalResult(s.copyWith(mode: mode).at(d, cur, anchor));
  }
  final lo = cur < anchor ? cur : anchor, hi = cur < anchor ? anchor : cur;
  final (a, b) = lines ? (d.lineStart(lo), d.lineEnd(hi)) : (lo, (hi + 1).clamp(0, d.n));
  final op = switch (c.name) {
    'x' => 'd',
    's' => 'c',
    _ => c.name,
  };
  return apply(s, d, op, a, b, lines, null, cursorAfterYank: lines ? d.lineStart(lo) : lo);
}
