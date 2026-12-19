/// The bots' Markdown. Re-rendered on every delta while an answer streams
/// (the parser copes with half-written syntax). Never raw HTML: the
/// markdown package shows inline HTML as text. Images in answers are not
/// loaded (they could be anything on the web); links open in the browser.
/// An SVG in a code block is drawn (svg_block.dart).
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';
import 'package:markdown/markdown.dart' as md;
import 'package:url_launcher/url_launcher.dart';

import '../../chat/svg.dart';
import 'svg_block.dart';

class MarkdownView extends StatelessWidget {
  const MarkdownView(this.text, {super.key, this.live = false});
  final String text;

  /// The answer still streams: a code block it has not closed yet stays
  /// code, also when it starts like an SVG.
  final bool live;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final base = MarkdownStyleSheet.fromTheme(theme);
    final sheet = base.copyWith(
      // Intrinsic widths make wide tables scroll sideways instead of
      // squeezing their columns.
      tableColumnWidth: const IntrinsicColumnWidth(),
      // Room for the widest number of a long list: in the default
      // column "398." wraps onto two lines.
      listIndent: listIndentFor(text, base.listBullet ?? base.p, base.listIndent ?? 24),
      codeblockDecoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerHighest,
        borderRadius: BorderRadius.circular(8),
      ),
    );
    return MarkdownBody(
      data: text,
      styleSheet: sheet,
      onTapLink: (_, href, _) => openLink(href),
      imageBuilder: (uri, title, alt) => Text('[image: ${alt ?? uri}]', style: theme.textTheme.bodySmall),
      builders: {'pre': CodeBlockBuilder(unclosed: live ? unclosedFence(text) : null)},
    );
  }
}

final _numbered = RegExp(r'^\s*(\d{1,9})[.)]\s', multiLine: true);

/// The largest number a numbered list of [markdown] can show: the
/// largest written, or the first plus the items after it (the renderer
/// counts on from a list's first number, whatever the others say). 0
/// without a numbered list.
int widestListNumber(String markdown) {
  final numbers = [for (final m in _numbered.allMatches(markdown)) int.parse(m[1]!)];
  if (numbers.isEmpty) return 0;
  final largest = numbers.reduce((a, b) => a > b ? a : b);
  final counted = numbers.first + numbers.length - 1;
  return largest > counted ? largest : counted;
}

/// The width of the list marker column for [markdown]: [normal] unless
/// its widest number ("398.") needs more.
double listIndentFor(String markdown, TextStyle? style, double normal) {
  final widest = widestListNumber(markdown);
  if (widest < 100) return normal;
  final painter = TextPainter(text: TextSpan(text: '$widest.', style: style), textDirection: TextDirection.ltr, maxLines: 1)
    ..layout();
  final width = painter.width + 2;
  painter.dispose();
  return width > normal ? width.ceilToDouble() : normal;
}

/// Opens [href] outside the app; only web and mail links.
void openLink(String? href) {
  final uri = href == null ? null : Uri.tryParse(href);
  if (uri == null || !['http', 'https', 'mailto'].contains(uri.scheme)) return;
  unawaited(launchUrl(uri, mode: LaunchMode.externalApplication));
}

/// A fenced code block: scrolls sideways, with a copy button. A closed
/// one that is an SVG document is drawn as a picture ([SvgBlock]).
class CodeBlockBuilder extends MarkdownElementBuilder {
  CodeBlockBuilder({this.unclosed});

  /// The code of the block the streaming answer has not closed yet.
  final String? unclosed;

  @override
  bool isBlockElement() => true;

  @override
  Widget? visitElementAfterWithContext(
      BuildContext context, md.Element element, TextStyle? preferredStyle, TextStyle? parentStyle) {
    final code = element.textContent.replaceFirst(RegExp(r'\n$'), '');
    final first = element.children?.whereType<md.Element>().firstOrNull;
    final language = (first?.attributes['class'] ?? '').replaceFirst('language-', '');
    final streaming = unclosed != null && unclosed!.trim() == code.trim();
    if (!streaming && isSvgBlock(language, code)) return SvgBlock(code: code, language: language);
    return CodeBlock(code: code, language: language);
  }
}

class CodeBlock extends StatelessWidget {
  const CodeBlock({super.key, required this.code, this.language = ''});
  final String code;
  final String language;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      Row(children: [
        const SizedBox(width: 12),
        Expanded(child: Text(language, style: theme.textTheme.labelSmall)),
        IconButton(
          tooltip: 'Copy code',
          visualDensity: VisualDensity.compact,
          icon: const Icon(Icons.copy, size: 18),
          onPressed: () => _copy(context),
        ),
      ]),
      SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.fromLTRB(12, 0, 12, 12),
        child: Text(code, style: const TextStyle(fontFamily: 'monospace', fontSize: 13)),
      ),
    ]);
  }

  void _copy(BuildContext context) {
    unawaited(Clipboard.setData(ClipboardData(text: code)));
    ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Code copied')));
  }
}
