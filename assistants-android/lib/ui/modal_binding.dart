/// Binds the modal editing core (lib/editing/modal.dart) to a text
/// field: hardware key events in, text and selection out.
///
/// Only hardware key events are read. On Android the framework sees a
/// physical keyboard's keys before the input method; the on-screen
/// keyboard sends text through the input connection instead, which this
/// never touches, and keys during an IME composition pass untouched. With
/// the Standard key set, or before any hardware key, the field behaves
/// exactly as without this widget.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../editing/doc.dart';
import '../editing/modal.dart';

class ModalBinding extends StatefulWidget {
  const ModalBinding({
    super.key,
    required this.controller,
    required this.keySet,
    this.onSend,
    this.enterSends = false,
    this.onUpWhenEmpty,
    this.onKeyFirst,
    required this.builder,
  });

  final TextEditingController controller;
  final EditorKeys keySet;

  /// Enter in normal mode, and with [enterSends] the hardware Enter
  /// while typing; [followUp] when Alt is held (send after the answer in
  /// flight). Null: Enter does nothing there.
  final void Function({bool followUp})? onSend;

  /// The message box: a hardware Enter sends, also with the Standard
  /// keys and in insert mode, as in the web UI on a desktop; Shift+Enter
  /// is the line break. False for the editors, where Enter is a line
  /// break. The on-screen keyboard's Enter never comes here (it arrives
  /// as text), so it stays a line break.
  final bool enterSends;

  /// The hardware Up arrow in an empty field (the message box: pick a
  /// sent message to edit). Null: the key is the field's.
  final VoidCallback? onUpWhenEmpty;

  /// Asked before anything else is done with a hardware key; true: it was
  /// used (the message box, while a sent message is being picked).
  final bool Function(LogicalKeyboardKey key)? onKeyFirst;

  /// Builds the field; [indicator] is the mode chip, or null while the
  /// key set is Standard or no hardware key was seen yet.
  final Widget Function(BuildContext context, Widget? indicator) builder;

  @override
  State<ModalBinding> createState() => _ModalBindingState();
}

class _ModalBindingState extends State<ModalBinding> {
  late ModalState _s = fresh(const ModalState(), widget.controller.text);

  /// What this widget last wrote into the field: anything else came
  /// from typing or from the app (a sent message clears the field).
  TextEditingValue? _written;
  bool _hardware = false;

  @override
  void initState() {
    super.initState();
    widget.controller.addListener(_changed);
  }

  @override
  void didUpdateWidget(ModalBinding old) {
    super.didUpdateWidget(old);
    if (old.controller != widget.controller) {
      old.controller.removeListener(_changed);
      widget.controller.addListener(_changed);
    }
    if (old.keySet != widget.keySet) _reset();
  }

  @override
  void dispose() {
    widget.controller.removeListener(_changed);
    super.dispose();
  }

  void _reset() => _s = fresh(_s, widget.controller.text);

  /// A field the app emptied (a message was sent) starts over in insert
  /// mode, as the spec asks.
  void _changed() {
    final v = widget.controller.value;
    if (v == _written || v.text.isNotEmpty || _s.mode == Mode.insert) return;
    setState(_reset);
  }

  /// The hardware Enter of the message box, before the key set sees it.
  /// Null: not ours (not Enter, Shift held for a line break, or a normal
  /// mode without Alt, where the key set's own Enter sends).
  KeyEventResult? _enter(KeyEvent event) {
    final key = event.logicalKey;
    if (!widget.enterSends || (key != LogicalKeyboardKey.enter && key != LogicalKeyboardKey.numpadEnter)) return null;
    final hw = HardwareKeyboard.instance;
    final typing = widget.keySet == EditorKeys.standard || _s.mode == Mode.insert;
    if (typing ? hw.isShiftPressed : !hw.isAltPressed) return null;
    if (event is KeyDownEvent) widget.onSend?.call(followUp: hw.isAltPressed);
    return KeyEventResult.handled;
  }

  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is KeyUpEvent) return KeyEventResult.ignored;
    final value = widget.controller.value;
    if (value.composing.isValid) return KeyEventResult.ignored;
    if (event is! KeyUpEvent && (widget.onKeyFirst?.call(event.logicalKey) ?? false)) return KeyEventResult.handled;
    final enter = _enter(event);
    if (enter != null) return enter;
    if (event.logicalKey == LogicalKeyboardKey.arrowUp && value.text.isEmpty && widget.onUpWhenEmpty != null) {
      if (event is KeyDownEvent) widget.onUpWhenEmpty!();
      return KeyEventResult.handled;
    }
    if (widget.keySet == EditorKeys.standard) return KeyEventResult.ignored;
    final key = modalKeyOf(event);
    if (key == null) return KeyEventResult.ignored;
    if (!_hardware) setState(() => _hardware = true);
    final r = press(widget.keySet, _synced(value), key);
    _s = r.state;
    if (!r.handled) return KeyEventResult.ignored;
    final yanked = r.yanked;
    if (yanked != null) unawaited(Clipboard.setData(ClipboardData(text: yanked)));
    _write(r.state);
    if (r.send) widget.onSend?.call();
    return KeyEventResult.handled;
  }

  /// The core's state with the field's text and cursor when they changed
  /// outside it (typing in insert mode, a tap, the app).
  ModalState _synced(TextEditingValue v) {
    if (v == _written) return _s;
    final sel = v.selection.isValid ? v.selection : TextSelection.collapsed(offset: v.text.length);
    final at = _s.mode == Mode.insert ? sel.extentOffset : sel.start;
    final anchor = _s.mode == Mode.insert ? at : sel.baseOffset.clamp(0, v.text.length);
    return _s.copyWith(
      text: v.text,
      cursor: at,
      anchor: _s.mode == Mode.normal && widget.keySet == EditorKeys.vi ? at : anchor,
    );
  }

  void _write(ModalState s) {
    final value = TextEditingValue(text: s.text, selection: selectionOf(widget.keySet, s));
    _written = value;
    if (widget.controller.value != value) widget.controller.value = value;
    setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final show = widget.keySet != EditorKeys.standard && _hardware;
    return Focus(
      canRequestFocus: false,
      skipTraversal: true,
      onKeyEvent: _onKey,
      child: widget.builder(context, show ? ModeIndicator(keySet: widget.keySet, state: _s) : null),
    );
  }
}

/// The field's selection for [s]: a caret in insert mode; in normal
/// mode one character, standing in for a block cursor (a caret on an
/// empty line); the whole selection in visual and in Helix.
TextSelection selectionOf(EditorKeys set, ModalState s) {
  final d = Doc(s.text);
  final cur = d.toIndex(s.cursor);
  if (s.mode == Mode.insert) return TextSelection.collapsed(offset: s.cursor);
  if (set == EditorKeys.vi && s.mode == Mode.normal) {
    if (cur >= d.n || d.nl(cur)) return TextSelection.collapsed(offset: s.cursor);
    return TextSelection(baseOffset: d.offset(cur), extentOffset: d.offset(cur + 1));
  }
  final anchor = d.toIndex(s.anchor);
  var lo = cur < anchor ? cur : anchor, hi = cur < anchor ? anchor : cur;
  if (s.mode == Mode.visualLine) (lo, hi) = (d.lineStart(lo), d.lastOfLine(hi));
  final end = d.offset((hi + 1).clamp(0, d.n));
  return cur < anchor
      ? TextSelection(baseOffset: end, extentOffset: d.offset(lo))
      : TextSelection(baseOffset: d.offset(lo), extentOffset: end);
}

/// A hardware key event as the core's key; null for keys that are none
/// of its business (modifiers alone, Meta shortcuts, function keys).
ModalKey? modalKeyOf(KeyEvent e) {
  final hw = HardwareKeyboard.instance;
  final ctrl = hw.isControlPressed, alt = hw.isAltPressed, shift = hw.isShiftPressed;
  if (hw.isMetaPressed) return null;
  final name = _named[e.logicalKey];
  if (name != null) return ModalKey(name, ctrl: ctrl, alt: alt, shift: shift);
  final label = e.logicalKey.keyLabel;
  if (ctrl || alt) {
    if (e.logicalKey == LogicalKeyboardKey.semicolon) return ModalKey(';', ctrl: ctrl, alt: alt);
    return label.length == 1 ? ModalKey(label.toLowerCase(), ctrl: ctrl, alt: alt) : null;
  }
  final c = e.character;
  if (c == null || c.isEmpty || c.codeUnitAt(0) < 32 || c == '\u007f') return null;
  return ModalKey(c);
}

final _named = {
  LogicalKeyboardKey.escape: 'Escape',
  LogicalKeyboardKey.enter: 'Enter',
  LogicalKeyboardKey.numpadEnter: 'Enter',
  LogicalKeyboardKey.backspace: 'Backspace',
  LogicalKeyboardKey.tab: 'Tab',
  LogicalKeyboardKey.arrowLeft: 'ArrowLeft',
  LogicalKeyboardKey.arrowRight: 'ArrowRight',
  LogicalKeyboardKey.arrowUp: 'ArrowUp',
  LogicalKeyboardKey.arrowDown: 'ArrowDown',
};

/// NORMAL / INSERT / VISUAL (Vi) or NOR / INS / SEL (Helix), and the
/// keys of a command still being typed.
class ModeIndicator extends StatelessWidget {
  const ModeIndicator({super.key, required this.keySet, required this.state});

  final EditorKeys keySet;
  final ModalState state;

  static String label(EditorKeys set, Mode mode) => switch ((set, mode)) {
    (EditorKeys.helix, Mode.insert) => 'INS',
    (EditorKeys.helix, Mode.normal) => 'NOR',
    (EditorKeys.helix, _) => 'SEL',
    (_, Mode.insert) => 'INSERT',
    (_, Mode.normal) => 'NORMAL',
    (_, Mode.visual) => 'VISUAL',
    (_, Mode.visualLine) => 'VISUAL LINE',
  };

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final insert = state.mode == Mode.insert;
    final text = [label(keySet, state.mode), state.pendingLabel].where((t) => t.isNotEmpty).join(' ');
    return Semantics(
      label: 'Editor mode $text',
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
        decoration: BoxDecoration(
          color: insert ? scheme.surfaceContainerHighest : scheme.primaryContainer,
          borderRadius: BorderRadius.circular(4),
        ),
        child: Text(text, style: Theme.of(context).textTheme.labelSmall?.copyWith(fontFamily: 'monospace')),
      ),
    );
  }
}
