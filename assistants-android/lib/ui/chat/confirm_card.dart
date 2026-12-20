/// The browser's question, pinned above the message box: "Send this
/// form?" with where it goes and what is in it, and the two answers.
///
/// It is part of the chat's bottom bar, not a dialog and not a
/// SnackBar: the Scaffold lays its notices over the body and never
/// over the bottom bar, so nothing can lie on the buttons, and the
/// conversation above stays readable while the question waits.
library;

import 'dart:async';

import 'package:clock/clock.dart';
import 'package:flutter/material.dart';

import '../../chat/chat_session.dart';
import '../../chat/confirmations.dart';

/// What stands above the status line: the question that waits (the
/// first of them: they are answered one after another), or the line
/// about the one that closed last.
class ConfirmArea extends StatelessWidget {
  const ConfirmArea({super.key, required this.session});
  final ChatSession session;

  @override
  Widget build(BuildContext context) {
    final waiting = session.confirmations;
    final note = session.confirmNote;
    return Column(mainAxisSize: MainAxisSize.min, children: [
      if (note != null) ConfirmNote(note, onDismiss: session.dismissConfirmNote),
      if (waiting.isNotEmpty)
        ConfirmCard(
          // A new card for the next question: its own countdown, and
          // the focus goes to its safe button again.
          key: ValueKey('confirm-${waiting.first.id}'),
          confirmation: waiting.first,
          more: waiting.length - 1,
          busy: session.confirmBusy,
          error: session.confirmError,
          onAnswer: (yes) => unawaited(session.answerConfirmation(waiting.first, yes: yes)),
        ),
    ]);
  }
}

/// One line about a question that is over.
class ConfirmNote extends StatelessWidget {
  const ConfirmNote(this.text, {super.key, required this.onDismiss});
  final String text;
  final VoidCallback onDismiss;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Semantics(
      liveRegion: true,
      child: Container(
        key: const ValueKey('confirm-note'),
        color: theme.colorScheme.surfaceContainerHighest,
        padding: const EdgeInsets.only(left: 16),
        child: Row(children: [
          Expanded(child: Text(text, style: theme.textTheme.bodySmall)),
          IconButton(
              tooltip: 'Dismiss', visualDensity: VisualDensity.compact, icon: const Icon(Icons.close, size: 18), onPressed: onDismiss),
        ]),
      ),
    );
  }
}

class ConfirmCard extends StatefulWidget {
  const ConfirmCard({
    super.key,
    required this.confirmation,
    required this.onAnswer,
    this.more = 0,
    this.busy = false,
    this.error,
  });
  final Confirmation confirmation;

  /// How many further questions wait behind this one.
  final int more;
  final bool busy;
  final String? error;
  final void Function(bool yes) onAnswer;

  @override
  State<ConfirmCard> createState() => _ConfirmCardState();
}

class _ConfirmCardState extends State<ConfirmCard> {
  Timer? _tick;
  final _safe = FocusNode(debugLabel: 'confirm: no');

  @override
  void initState() {
    super.initState();
    // The countdown; the server ends the question itself at its time.
    _tick = Timer.periodic(const Duration(seconds: 1), (_) => setState(() {}));
    WidgetsBinding.instance.addPostFrameCallback((_) => _focusSafe());
  }

  /// The safe answer is where a keyboard's Enter lands, unless the
  /// person is typing: the message box keeps its focus (and its
  /// keyboard), and Enter there is the message's, never an answer.
  void _focusSafe() {
    if (!mounted) return;
    final typing = FocusManager.instance.primaryFocus?.context?.findAncestorWidgetOfExactType<EditableText>() != null;
    if (!typing) _safe.requestFocus();
  }

  @override
  void dispose() {
    _tick?.cancel();
    _safe.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final c = widget.confirmation;
    return Semantics(
      container: true,
      liveRegion: true,
      label: 'The browser asks: ${c.title}',
      child: Container(
        margin: const EdgeInsets.fromLTRB(8, 4, 8, 4),
        padding: const EdgeInsets.fromLTRB(12, 10, 12, 8),
        decoration: BoxDecoration(
          color: scheme.surfaceContainerHigh,
          border: Border.all(color: scheme.primary, width: 1.5),
          borderRadius: BorderRadius.circular(12),
        ),
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          _head(theme, c),
          const SizedBox(height: 4),
          // The details scroll; the origin above and the buttons below
          // them are always in view, however long a form is.
          ConstrainedBox(
            constraints: BoxConstraints(maxHeight: MediaQuery.sizeOf(context).height * 0.3),
            child: SingleChildScrollView(child: _details(theme, c)),
          ),
          if (widget.more > 0)
            Text(widget.more == 1 ? 'One more question follows.' : '${widget.more} more questions follow.',
                style: theme.textTheme.bodySmall),
          if (widget.error != null) Text(widget.error!, style: theme.textTheme.bodySmall?.copyWith(color: scheme.error)),
          const SizedBox(height: 6),
          _buttons(c),
        ]),
      ),
    );
  }

  /// What is asked, how long there is to answer, and where it goes.
  Widget _head(ThemeData theme, Confirmation c) {
    final left = countdown(c.expiresAt, clock.now());
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      Row(children: [
        Icon(c.isLogin ? Icons.key_outlined : Icons.outbox_outlined, size: 18, color: theme.colorScheme.primary),
        const SizedBox(width: 6),
        Expanded(child: Text(c.title, style: theme.textTheme.titleSmall)),
        if (left.isNotEmpty)
          Semantics(
            label: 'Time left to answer: $left',
            child: ExcludeSemantics(
              child: Text(left,
                  key: const ValueKey('confirm-countdown'),
                  style: theme.textTheme.labelMedium?.copyWith(fontFeatures: const [FontFeature.tabularFigures()])),
            ),
          ),
      ]),
      const SizedBox(height: 4),
      Text(c.isMail ? 'To:' : c.isLogin ? 'On this site:' : 'To this site:', style: theme.textTheme.bodySmall),
      // Plain text, whole: the origin is what the answer is about, so
      // it is never cut short and never a link.
      Text(c.origin.isEmpty ? '(the server named no site)' : c.origin,
          key: const ValueKey('confirm-origin'),
          style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.bold)),
    ]);
  }

  Widget _details(ThemeData theme, Confirmation c) {
    if (c.isLogin) {
      return Text(
          ['Saved login: ${c.loginLabel}', if (c.loginUsername.isNotEmpty) 'User name: ${c.loginUsername}'].join('\n'),
          style: theme.textTheme.bodyMedium);
    }
    // Without the structured form the server's own words are the question.
    if (c.requests.isEmpty) return Text(c.text, style: theme.textTheme.bodyMedium);
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      for (final (i, r) in c.requests.indexed) ..._request(theme, r, first: i == 0),
    ]);
  }

  /// One held request: its fields as "label → value", the files it
  /// sends, and what it carries that the browser did not type.
  List<Widget> _request(ThemeData theme, ConfirmRequest r, {required bool first}) {
    final small = theme.textTheme.bodySmall;
    return [
      // A second request names its own site: it may differ from the first.
      Text([if (!first) r.origin, '${r.method} ${r.path}'.trim()].where((s) => s.isNotEmpty).join(' · '), style: small),
      for (final f in r.fields)
        Padding(
          padding: const EdgeInsets.only(top: 2),
          child: Text.rich(TextSpan(children: [
            TextSpan(text: '${f.label.isEmpty ? '(no label)' : f.label} → ', style: small),
            TextSpan(text: f.value),
            if (f.masked) TextSpan(text: '  (hidden)', style: small),
          ])),
        ),
      if (r.fields.isEmpty && r.files.isEmpty) Text('Nothing the browser typed.', style: small),
      if (r.files.isNotEmpty) Text('Files: ${r.files.join(', ')}', style: theme.textTheme.bodyMedium),
      if (r.otherFields.isNotEmpty)
        Text('Also in the request, not typed by the browser: ${r.otherFields.join(', ')}', style: small),
      const SizedBox(height: 4),
    ];
  }

  /// The safe answer is the prominent one and the one a keyboard
  /// reaches; saying yes takes a deliberate tap on the other.
  Widget _buttons(Confirmation c) => Row(children: [
        Expanded(
          // The button that sends never has the keyboard's focus: Enter
          // or Space on a hardware keyboard cannot say yes, only a tap can.
          child: ExcludeFocus(
            child: OutlinedButton(
              key: const ValueKey('confirm-yes'),
              onPressed: widget.busy ? null : () => widget.onAnswer(true),
              child: Text(c.yesLabel),
            ),
          ),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: FilledButton(
            key: const ValueKey('confirm-no'),
            focusNode: _safe,
            onPressed: widget.busy ? null : () => widget.onAnswer(false),
            child: Text(c.noLabel),
          ),
        ),
      ]);
}
