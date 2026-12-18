import 'package:flutter/material.dart';

import '../../chat/view.dart';
import 'markdown_view.dart';

/// One answer: the tool line and the thinking, both folded, then the
/// text. Tools stay quiet unless asked: a single line per turn.
class AnswerTile extends StatelessWidget {
  const AnswerTile(this.answer, {super.key, this.onLongPress});
  final AnswerView answer;
  final VoidCallback? onLongPress;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final a = answer;
    return GestureDetector(
      onLongPress: onLongPress,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 6, 32, 6),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (a.summary.isNotEmpty) ToolLine(a.summary, a.tools),
          if (a.thinking.isNotEmpty) Folded(label: 'Thought', child: Text(a.thinking, style: theme.textTheme.bodySmall)),
          if (a.text.isNotEmpty) MarkdownView(a.text),
          if (a.stopped) Text('Stopped', style: theme.textTheme.bodySmall?.copyWith(fontStyle: FontStyle.italic)),
          if (a.error.isNotEmpty) QuietBox(a.error),
        ]),
      ),
    );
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
          children: [for (final r in rows) _row(context, r)],
        ),
      );

  Widget _row(BuildContext context, ToolRow r) {
    final scheme = Theme.of(context).colorScheme;
    final icon = switch (r.state) {
      ToolState.running => const SizedBox.square(dimension: 14, child: CircularProgressIndicator(strokeWidth: 2)),
      ToolState.failed => Icon(Icons.error_outline, size: 16, color: scheme.error),
      ToolState.done => Icon(r.memory ? Icons.bookmark_added_outlined : Icons.check, size: 16),
    };
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        icon,
        const SizedBox(width: 8),
        Expanded(child: Text(r.label, style: Theme.of(context).textTheme.bodySmall)),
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
