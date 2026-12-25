import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/messages.dart';
import '../../chat/view.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import '../auth_image.dart';
import '../file_viewer.dart';
import '../format.dart' show keepUnits;
import 'markdown_view.dart';

/// One answer: the tool line (open while the answer is being written) and
/// the thinking, both folded, the
/// pictures its tools made, then the text, the memory, source and file chips,
/// and a quiet line with the model that wrote it, its speed and the
/// speaker button.
class AnswerTile extends ConsumerWidget {
  const AnswerTile(this.answer, {super.key, this.onLongPress, this.footer = '', this.onMemory, this.readKey});
  final AnswerView answer;
  final VoidCallback? onLongPress;

  /// The model that wrote the answer and its speed ([answerFooter]),
  /// shown small and muted under it; empty shows nothing.
  final String footer;

  /// Opens the bot's memory at a file ("Remembered → family.md").
  final void Function(String file)? onMemory;

  /// What the reader calls this answer ([Reader.speaking]); null: no
  /// speaker button (a conversation kept on screen from before).
  final Object? readKey;

  /// Finds the footer line in tests.
  static const footerKey = Key('answer-footer');

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final a = answer;
    final chips = [..._chips(), if (ref.watch(level3Provider)) ..._fileChips(context, ref)];
    final images = [for (final row in a.tools) ...row.images];
    // Only with an engine on the phone, and for an answer with words.
    final speaker = readKey != null && a.text.trim().isNotEmpty && (ref.watch(ttsAvailableProvider).value ?? false);
    return GestureDetector(
      onLongPress: onLongPress,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 6, 32, 6),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (a.summary.isNotEmpty) ToolLine(a.summary, a.tools, live: a.live),
          // Outside the folded tool line: a picture the bot made is the
          // answer, not a detail of how it was made.
          if (images.isNotEmpty && ref.watch(level2Provider)) ToolPictures(images),
          if (a.thinking.isNotEmpty) Folded(label: 'Thought about it', child: Text(a.thinking, style: theme.textTheme.bodySmall)),
          if (a.text.isNotEmpty) MarkdownView(a.text, live: a.live),
          if (chips.isNotEmpty) Wrap(spacing: 6, children: chips),
          if (a.stopped) Text('Stopped', style: theme.textTheme.bodySmall?.copyWith(fontStyle: FontStyle.italic)),
          if (a.error.isNotEmpty) QuietBox(a.error),
          if (footer.isNotEmpty || speaker)
            Row(children: [
              Flexible(
                child: Padding(
                  padding: const EdgeInsets.only(top: 2),
                  child: Text(keepUnits(footer),
                      key: footerKey, style: theme.textTheme.labelSmall?.copyWith(color: theme.colorScheme.outline)),
                ),
              ),
              if (speaker) SpeakerButton(readKey: readKey!, text: a.text),
            ]),
        ]),
      ),
    );
  }

  /// One chip per file the answer's tools wrote for the person
  /// (`details.files`: a report, a draft), once the answer is complete.
  /// A tap opens it in the file viewer, which renders Markdown.
  List<Widget> _fileChips(BuildContext context, WidgetRef ref) => [
        if (!answer.live)
          for (final f in answer.files)
            ActionChip(
              avatar: const Icon(Icons.description_outlined, size: 16),
              label: Text(f.name),
              tooltip: 'Open ${f.name}',
              onPressed: () => unawaited(
                  openServerFile(context, ref, path: ApiClient.filesPath, query: {'path': f.path}, name: f.name)),
            ),
      ];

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
/// While the answer is being written ([live]) the rows stand open, one
/// more with every step: a research works for minutes before its first
/// word, and a single closed line looked as if nothing were going on.
/// Afterwards they are a detail.
class ToolLine extends StatelessWidget {
  const ToolLine(this.summary, this.rows, {super.key, this.live = false});
  final String summary;
  final bool live;
  final List<ToolRow> rows;

  @override
  Widget build(BuildContext context) => Folded(
        label: summary,
        open: live,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [for (final r in rows) ToolRowView(r)],
        ),
      );
}

/// Longest tool detail and output shown, as in the web UI.
const toolDetailCap = 300;

/// A research note is what was found: it is there to be read.
const toolNoteCap = 1200;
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
    final note = l.group == 'note';
    final cap = note ? toolNoteCap : toolDetailCap;
    final detail = l.detail.length > cap ? '${l.detail.substring(0, cap)}…' : l.detail;
    return Text.rich(
      TextSpan(style: theme.textTheme.bodySmall, children: [
        TextSpan(text: l.verb, style: const TextStyle(fontWeight: FontWeight.w600)),
        if (detail.isNotEmpty)
          TextSpan(
            text: ' $detail',
            style: linked
                ? TextStyle(color: theme.colorScheme.primary, decoration: TextDecoration.underline)
                : note // prose, not a command
                    ? null
                    : const TextStyle(fontFamily: 'monospace'),
          ),
        if (row.seconds != null) TextSpan(text: ' · ${row.seconds} s', style: TextStyle(color: theme.colorScheme.outline)),
      ]),
    );
  }
}

/// A small line that unfolds its [child] on tap. [open] is how it
/// stands until it is tapped; after that the tap decides.
class Folded extends StatefulWidget {
  const Folded({super.key, required this.label, required this.child, this.open = false});
  final bool open;
  final String label;
  final Widget child;

  @override
  State<Folded> createState() => _FoldedState();
}

class _FoldedState extends State<Folded> {
  bool? _chosen;
  bool get _open => _chosen ?? widget.open;

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.bodySmall?.copyWith(color: Theme.of(context).colorScheme.outline);
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      Semantics(
        button: true,
        expanded: _open,
        child: InkWell(
          onTap: () => setState(() => _chosen = !_open),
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

/// Reads an answer aloud; a second tap stops it.
class SpeakerButton extends ConsumerWidget {
  const SpeakerButton({super.key, required this.readKey, required this.text});
  final Object readKey;
  final String text;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final reader = ref.watch(readerProvider);
    return ListenableBuilder(
      listenable: reader,
      builder: (context, _) {
        final speaking = reader.isSpeaking(readKey);
        return IconButton(
          tooltip: speaking ? 'Stop reading' : 'Read aloud',
          visualDensity: VisualDensity.compact,
          iconSize: 18,
          color: speaking ? Theme.of(context).colorScheme.primary : Theme.of(context).colorScheme.outline,
          icon: Icon(speaking ? Icons.stop_circle_outlined : Icons.volume_up_outlined),
          onPressed: () => reader.toggle(readKey, text),
        );
      },
    );
  }
}

/// The pictures a tool made (`details.images` of its result), loaded
/// from the agent's home with the app's login. A tap shows one full
/// screen, with Share and Save.
class ToolPictures extends ConsumerWidget {
  const ToolPictures(this.images, {super.key});
  final List<ToolImage> images;

  @override
  Widget build(BuildContext context, WidgetRef ref) => Padding(
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: Wrap(spacing: 6, runSpacing: 6, children: [
          for (final i in images)
            InkWell(
              onTap: () => unawaited(openServerFile(context, ref,
                  path: ApiClient.filesPath, query: ApiClient.inlineImage(i.path), name: i.name, image: true)),
              child: ClipRRect(
                borderRadius: BorderRadius.circular(8),
                child: SizedBox.square(
                  dimension: images.length == 1 ? 240 : 140,
                  child: AuthImage(ApiClient.filesPath,
                      query: ApiClient.inlineImage(i.path),
                      semanticLabel: i.name,
                      fallback: const ColoredBox(color: Colors.black12, child: Center(child: Icon(Icons.image_outlined)))),
                ),
              ),
            ),
        ]),
      );
}
