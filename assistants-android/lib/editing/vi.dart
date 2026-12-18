/// The Vi key set: normal and visual mode commands.
library;

import 'doc.dart';
import 'modal.dart';
import 'vi_edit.dart';
import 'vi_motion.dart';
import 'vi_parse.dart';

/// One key in Vi's normal or visual mode.
ModalResult viPress(ModalState s, ModalKey k) {
  if (k.key == 'Escape') return _escape(s);
  if (k.key == 'Enter' && s.pending.isEmpty) {
    // Shift+Enter would be a line break, which normal mode does not type.
    return k.shift ? ModalResult(s) : ModalResult(s, send: true);
  }
  final key = _alias(k);
  if (key == null) return ModalResult(s, handled: false);
  final keys = [...s.pending, key];
  final cmd = parseVi(keys, visual: s.mode != Mode.normal);
  if (cmd == null) return ModalResult(s.copyWith(pending: keys));
  final idle = s.copyWith(pending: const []);
  if (identical(cmd, invalid)) return ModalResult(idle);
  return s.mode == Mode.normal ? runNormal(idle, cmd, keys) : runVisual(idle, cmd);
}

/// Esc drops a pending command, then leaves visual mode; in plain
/// normal mode it keeps its old meaning (not handled).
ModalResult _escape(ModalState s) {
  if (s.pending.isNotEmpty) return ModalResult(s.copyWith(pending: const []));
  if (s.mode == Mode.normal) return ModalResult(s, handled: false);
  final d = Doc(s.text);
  return ModalResult(s.copyWith(mode: Mode.normal).at(d, normalClamp(d, d.toIndex(s.cursor))));
}

/// Arrow keys and Backspace move as h j k l and h; Ctrl-r is redo. Other
/// keys with Ctrl or Alt, and Tab, are not the editor's (null).
ModalKey? _alias(ModalKey k) {
  const arrows = {'ArrowLeft': 'h', 'ArrowRight': 'l', 'ArrowUp': 'k', 'ArrowDown': 'j', 'Backspace': 'h'};
  final arrow = arrows[k.key];
  if (arrow != null) return ModalKey(arrow);
  if (k.ctrl) return k.key.toLowerCase() == 'r' ? const ModalKey('r', ctrl: true) : null;
  if (k.alt || !k.isChar) return null;
  return k;
}

/// A complete command in normal mode.
ModalResult runNormal(ModalState s, ViCmd c, List<ModalKey> keys) {
  final d = Doc(s.text);
  final cur = normalClamp(d, d.toIndex(s.cursor));
  if (c.op != null) return operate(s, d, cur, c, keys);
  if (!isMotion(c.name)) return command(s, d, cur, c, keys);
  final t = viMotion(d, cur, c, s);
  return ModalResult(t == null ? s : _move(s, d, t));
}

ModalState _move(ModalState s, Doc d, Target t) =>
    s.copyWith(goal: () => t.goal, lastFind: t.find).at(d, normalClamp(d, t.pos));

/// A complete command in visual mode: motions move the cursor, the
/// anchor stays; an object selects itself; d x y c s act on the selection.
ModalResult runVisual(ModalState s, ViCmd c) {
  final d = Doc(s.text);
  final cur = d.toIndex(s.cursor), anchor = d.toIndex(s.anchor);
  if (c.name == 'obj') {
    final span = viObject(d, cur, c);
    if (span == null || span.$2 <= span.$1) return ModalResult(s);
    return ModalResult(s.copyWith(mode: Mode.visual).at(d, span.$2 - 1, span.$1));
  }
  if (!isMotion(c.name)) return visualCommand(s, d, cur, anchor, c);
  final t = viMotion(d, cur, c, s);
  if (t == null) return ModalResult(s);
  return ModalResult(s.copyWith(goal: () => t.goal, lastFind: t.find).at(d, normalClamp(d, t.pos), anchor));
}
