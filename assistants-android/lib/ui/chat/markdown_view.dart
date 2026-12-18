/// The bots' Markdown. Re-rendered on every delta while an answer streams
/// (the parser copes with half-written syntax). Never raw HTML: the
/// markdown package shows inline HTML as text. Images in answers are not
/// loaded (they could be anything on the web); links open in the browser.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';
import 'package:markdown/markdown.dart' as md;
import 'package:url_launcher/url_launcher.dart';

class MarkdownView extends StatelessWidget {
  const MarkdownView(this.text, {super.key});
  final String text;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final sheet = MarkdownStyleSheet.fromTheme(theme).copyWith(
      // Intrinsic widths make wide tables scroll sideways instead of
      // squeezing their columns.
      tableColumnWidth: const IntrinsicColumnWidth(),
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
      builders: {'pre': CodeBlockBuilder()},
    );
  }
}

/// Opens [href] outside the app; only web and mail links.
void openLink(String? href) {
  final uri = href == null ? null : Uri.tryParse(href);
  if (uri == null || !['http', 'https', 'mailto'].contains(uri.scheme)) return;
  unawaited(launchUrl(uri, mode: LaunchMode.externalApplication));
}

/// A fenced code block: scrolls sideways, with a copy button.
class CodeBlockBuilder extends MarkdownElementBuilder {
  @override
  bool isBlockElement() => true;

  @override
  Widget? visitElementAfterWithContext(
      BuildContext context, md.Element element, TextStyle? preferredStyle, TextStyle? parentStyle) {
    final code = element.textContent.replaceFirst(RegExp(r'\n$'), '');
    final first = element.children?.whereType<md.Element>().firstOrNull;
    final language = (first?.attributes['class'] ?? '').replaceFirst('language-', '');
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
