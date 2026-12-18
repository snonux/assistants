import 'package:flutter/material.dart';

import '../../chat/view.dart';
import 'markdown_view.dart';

/// One answer: the tool line and the thinking, both folded, then the
/// text, the memory and source chips, and a quiet line with the model
/// that wrote it and its speed.
class AnswerTile extends StatelessWidget {
  const AnswerTile(this.answer, {super.key, this.onLongPress, this.footer = '', this.onMemory});
  final AnswerView answer;
  final VoidCallback? onLongPress;

  /// The model that wrote the answer and its speed ([answerFooter]),
  /// shown small and muted under it; empty shows nothing.
  final String footer;

  /// Opens the bot's memory at a file ("Remembered → family.md").
  final void Function(String file)? onMemory;

  /// Finds the footer line in tests.
  static const footerKey = Key('answer-footer');

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final a = answer;
    final chips = _chips();
    return GestureDetector(
      onLongPress: onLongPress,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 6, 32, 6),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (a.summary.isNotEmpty) ToolLine(a.summary, a.tools),
          if (a.thinking.isNotEmpty) Folded(label: 'Thought about it', child: Text(a.thinking, style: theme.textTheme.bodySmall)),
          if (a.text.isNotEmpty) MarkdownView(a.text),
          if (chips.isNotEmpty) Wrap(spacing: 6, children: chips),
          if (a.stopped) Text('Stopped', style: theme.textTheme.bodySmall?.copyWith(fontStyle: FontStyle.italic)),
          if (a.error.isNotEmpty) QuietBox(a.error),
          if (footer.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Text(footer,
                  key: footerKey, style: theme.textTheme.labelSmall?.copyWith(color: theme.colorScheme.outline)),
            ),
        ]),
      ),
    );
  }

  /// What the answer left behind and where it read: one chip per memory
  /// file written and, once the answer is complete, per page read.
  List<Widget> _chips() {
    final seen = <String>{};
    final chips = <Widget>[];
    for (final row in answer.tools) {
      final l = row.label;
      if (l.memory.isNotEmpty && row.state == ToolState.done && seen.add(l.memory)) {
        chips.add(ActionChip(
          avatar: const Icon(Icons.bookmark_added_outlined, size: 16),
          label: Text('Remembered → ${l.memory}'),
          onPressed: onMemory == null ? null : () => onMemory!(l.memory),
        ));
      }
      if (l.host.isNotEmpty && !answer.live && seen.add(l.url)) {
        chips.add(ActionChip(
          avatar: const Icon(Icons.public, size: 16),
          label: Text(l.host),
          tooltip: l.url,
          onPressed: () => openLink(l.url),
        ));
      }
    }
    return chips;
  }
}

/// "Searched the web · read 2 pages ▸", unfolding to one row per call.
class ToolLine extends StatelessWidget {
  const ToolLine(this.summary, this.rows, {super.key});
  final String summary;
  final List<ToolRow> rows;

  @override
  Widget build(BuildContext context) => Folded(
        label: summary,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [for (final r in rows) ToolRowView(r)],
        ),
      );
}

/// Longest tool detail and output shown, as in the web UI.
const toolDetailCap = 300;
const toolOutputCap = 6000;

/// A tool's output for display. What a tool returns may come from the
/// web: it is shown as plain text, without the markers around it, and
/// cut when it is very long.
String toolOutputText(String output) {
  final text = output.replaceAll(RegExp(r'</?untrusted-content[^>]*>'), '').trim();
  if (text.length <= toolOutputCap) return text;
  return '${text.substring(0, toolOutputCap)}\n… (${text.length - toolOutputCap} more characters)';
}

/// One tool call: what it did and to what, how long it took, and its
/// result (or what went wrong) behind a tap.
class ToolRowView extends StatelessWidget {
  const ToolRowView(this.row, {super.key});
  final ToolRow row;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final small = theme.textTheme.bodySmall;
    final l = row.label;
    final linked = l.host.isNotEmpty;
    final output = toolOutputText(row.output);
    final icon = switch (row.state) {
      ToolState.running => const SizedBox.square(dimension: 14, child: CircularProgressIndicator(strokeWidth: 2)),
      ToolState.failed => Icon(Icons.error_outline, size: 16, color: theme.colorScheme.error),
      ToolState.done => Icon(l.memory.isNotEmpty ? Icons.bookmark_added_outlined : Icons.check, size: 16),
    };
    final line = _line(theme, linked);
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        icon,
        const SizedBox(width: 8),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            linked ? InkWell(onTap: () => openLink(l.url), child: line) : line,
            if (output.isNotEmpty)
              Folded(
                label: row.state == ToolState.failed ? 'What went wrong' : 'Result',
                child: SelectableText(output, style: small?.copyWith(fontFamily: 'monospace')),
              ),
          ]),
        ),
      ]),
    );
  }

  /// "Read example.org/a · 3 s": the verb, what it was applied to (a
  /// page's address as a link), and how long it took when that is known.
  Widget _line(ThemeData theme, bool linked) {
    final l = row.label;
    final detail = l.detail.length > toolDetailCap ? '${l.detail.substring(0, toolDetailCap)}…' : l.detail;
    return Text.rich(
      TextSpan(style: theme.textTheme.bodySmall, children: [
        TextSpan(text: l.verb, style: const TextStyle(fontWeight: FontWeight.w600)),
        if (detail.isNotEmpty)
          TextSpan(
            text: ' $detail',
            style: linked
                ? TextStyle(color: theme.colorScheme.primary, decoration: TextDecoration.underline)
                : const TextStyle(fontFamily: 'monospace'),
          ),
        if (row.seconds != null) TextSpan(text: ' · ${row.seconds} s', style: TextStyle(color: theme.colorScheme.outline)),
      ]),
    );
  }
}

/// A small line that unfolds its [child] on tap.
class Folded extends StatefulWidget {
  const Folded({super.key, required this.label, required this.child});
  final String label;
  final Widget child;

  @override
  State<Folded> createState() => _FoldedState();
}

class _FoldedState extends State<Folded> {
  bool _open = false;

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.bodySmall?.copyWith(color: Theme.of(context).colorScheme.outline);
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      Semantics(
        button: true,
        expanded: _open,
        child: InkWell(
          onTap: () => setState(() => _open = !_open),
          child: Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Text('${widget.label} ${_open ? '▾' : '▸'}', style: style),
          ),
        ),
      ),
      if (_open) Padding(padding: const EdgeInsets.only(left: 8, bottom: 6), child: widget.child),
    ]);
  }
}

/// A muted box for errors that need no alarm: a failed answer, a dead
/// process. [action] (usually Retry) sits at its end.
class QuietBox extends StatelessWidget {
  const QuietBox(this.text, {super.key, this.action});
  final String text;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Container(
      margin: const EdgeInsets.symmetric(vertical: 6),
      padding: const EdgeInsets.fromLTRB(12, 8, 8, 8),
      decoration: BoxDecoration(
        color: scheme.surfaceContainerHigh,
        borderRadius: BorderRadius.circular(8),
      ),
      child: Row(children: [
        Icon(Icons.info_outline, size: 18, color: scheme.outline),
        const SizedBox(width: 8),
        Expanded(child: Text(text)),
        ?action,
      ]),
    );
  }
}
