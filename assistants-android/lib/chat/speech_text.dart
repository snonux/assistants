/// What is said when an answer is read aloud: its Markdown as plain
/// sentences. Pure Dart; the rules are shared with the web UI and the
/// terminal client (../testdata/speech_cases.md, the reference is
/// web/src/speech.ts) and checked by the same cases in all three.
library;

import 'svg.dart';

final _quote = RegExp(r'^( {0,3}> ?)+');
final _fence = RegExp(r'^ {0,3}(`{3,}|~{3,})(.*)$');
final _language = RegExp(r'^[\w+#.-]*$');
final _heading = RegExp(r'^ {0,3}#{1,6}\s+(.*)$');
final _rule = RegExp(r'^ {0,3}([-*_])(\s*\1){2,}\s*$');
final _item = RegExp(r'^\s*([-*+]|\d{1,9}[.)])\s+(.*)$');
final _task = RegExp(r'^\[[ xX]\]\s+');
final _cell = RegExp(r'^:?-+:?$');

/// The sentences of [markdown], in order: code blocks as "code block",
/// SVG blocks as "picture", a table as "Table, N rows", links by their
/// text, without bare URLs, Markdown marks and emojis.
List<String> speechText(String markdown) {
  final lines = [
    for (final l in markdown.replaceAll('\r\n', '\n').replaceAll('\r', '\n').split('\n')) l.replaceFirst(_quote, ''),
  ];
  final out = <String>[];
  var paragraph = <String>[];
  void end() {
    if (paragraph.isNotEmpty) out.addAll(_split(_clean(paragraph.join(' '))));
    paragraph = [];
  }

  for (var i = 0; i < lines.length; i++) {
    final line = lines[i];
    final fence = _fenceOf(line);
    final heading = _heading.firstMatch(line);
    final item = _item.firstMatch(line);
    if (line.trim().isEmpty) {
      end();
    } else if (fence != null) {
      end();
      i = _block(lines, i, fence, out);
    } else if (heading != null) {
      end();
      final text = _clean(heading[1]!.replaceFirst(RegExp(r'[#\s]+$'), ''));
      if (_sayable(text)) out.add(text);
    } else if (_rule.hasMatch(line)) {
      end();
    } else if (item != null) {
      end();
      paragraph = [item[2]!.replaceFirst(_task, '')];
    } else if (line.contains('|') && i + 1 < lines.length && _separator(lines[i + 1])) {
      end();
      i = _table(lines, i, out);
    } else {
      paragraph.add(line);
    }
  }
  end();
  return out;
}

/// The fence a line opens: its marks and language; null for any other
/// line (also for a fence line whose rest is no language).
(String, String)? _fenceOf(String line) {
  final m = _fence.firstMatch(line);
  if (m == null) return null;
  final language = m[2]!.trim();
  return _language.hasMatch(language) ? (m[1]!, language) : null;
}

/// Skips the code block opened at [start] and says what it is. Returns
/// the index of its last line (the closing fence, or the text's end).
int _block(List<String> lines, int start, (String, String) fence, List<String> out) {
  final (marks, language) = fence;
  final body = <String>[];
  var i = start + 1;
  for (; i < lines.length; i++) {
    final m = _fence.firstMatch(lines[i]);
    if (m != null && m[1]![0] == marks[0] && m[1]!.length >= marks.length && m[2]!.trim().isEmpty) break;
    body.add(lines[i]);
  }
  out.add(isSvgBlock(language, body.join('\n')) ? 'picture' : 'code block');
  return i;
}

bool _separator(String line) {
  if (!line.contains('-')) return false;
  var t = line.trim();
  if (t.startsWith('|')) t = t.substring(1);
  if (t.endsWith('|')) t = t.substring(0, t.length - 1);
  return t.split('|').every((c) => _cell.hasMatch(c.trim()));
}

/// Says the table whose head is at [start]; returns its last line.
int _table(List<String> lines, int start, List<String> out) {
  var i = start + 2, rows = 0;
  while (i < lines.length && lines[i].trim().isNotEmpty && lines[i].contains('|')) {
    rows++;
    i++;
  }
  out.add('Table, $rows ${rows == 1 ? 'row' : 'rows'}');
  return i - 1;
}

final _link = RegExp(r'''!?\[([^\]]{0,1000})\]\((?:[^()\s]|\([^()\s]*\))*(?:\s+"[^"]*")?\s*\)''');
final _tag = RegExp(r'<[A-Za-z/][^<>]*>');
final _url = RegExp(r'''https?://[^\s<>]*[^\s<>.,;:!?)\]"']''');
final _empty = RegExp(r'\(\s*\)|\[\s*\]');
final _marks = RegExp(r'[`*]|~~');
final _underscore = RegExp(r'(?<![\p{L}\p{N}])_|_(?![\p{L}\p{N}])', unicode: true);
final _emoji = RegExp(
    r'[\u{1F000}-\u{1FAFF}\u{2300}-\u{23FF}\u{2600}-\u{27BF}\u{2B00}-\u{2BFF}\u{FE00}-\u{FE0F}\u{200D}\u{20E3}\u{E0020}-\u{E007F}]',
    unicode: true);

/// Markdown marks, links, URLs and emojis out of one paragraph.
String _clean(String text) => text
    .replaceAllMapped(_link, (m) => m[1]!)
    .replaceAll(_tag, ' ')
    .replaceAll(_url, '')
    .replaceAll(_empty, '')
    .replaceAll(_marks, '')
    .replaceAll(_underscore, '')
    .replaceAll(_emoji, '')
    .replaceAll(RegExp(r'\s+'), ' ')
    // Only before a mark that ends a word ("done ." after an emoji went),
    // not before one that starts something ("go test ./...").
    .replaceAllMapped(RegExp(r'\s([.,;:!?])(?=\s|$)'), (m) => m[1]!)
    .trim();

final _sentenceEnd = RegExp(r'''[.!?…]+["')\]”’»]*(?=\s+(?!\p{Ll})|\s*$)''', unicode: true);
final _letterOrDigit = RegExp(r'[\p{L}\p{N}]', unicode: true);

bool _sayable(String s) => _letterOrDigit.hasMatch(s);

/// Sentences end after ., !, ?, … (and closing quotes or brackets) when
/// white space and no lowercase letter follow. No list of abbreviations.
List<String> _split(String text) {
  final out = <String>[];
  var from = 0;
  for (final m in _sentenceEnd.allMatches(text)) {
    out.add(text.substring(from, m.end).trim());
    from = m.end;
  }
  if (from < text.length) out.add(text.substring(from).trim());
  return out.where(_sayable).toList();
}
