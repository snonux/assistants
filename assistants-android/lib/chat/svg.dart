/// SVG in answers, the part without Flutter: which code block is a
/// picture, what is refused, and the copy that is safe to draw and save.
///
/// The model's SVG is untrusted text. The app's renderer (flutter_svg)
/// loads nothing from the network, runs no script and reads no external
/// stylesheet or font; references are removed here all the same, so that
/// neither a later version of it nor the saved file can reach out.
library;

import 'dart:convert';

/// Larger than this is shown as code.
const svgMaxBytes = 512 * 1024;

/// More elements or `<use>` than this are shown as code: a small text
/// can ask for an enormous drawing (nested `<use>`).
const svgMaxElements = 5000;
const svgMaxUses = 200;

/// Said under a picture that uses what the renderer draws wrongly
/// without saying so.
const svgInexactNote = 'May not look exactly as intended';

/// Whether a closed code block with [language] and [code] is an SVG
/// document: the fence says `svg`, or it says xml, html or nothing and
/// the content starts with `<svg` (or `<?xml` and holds `<svg`) and
/// ends with `</svg>`. The rule the three clients share
/// (testdata/speech_cases.md).
bool isSvgBlock(String language, String code) {
  final lang = language.trim().toLowerCase();
  if (lang == 'svg') return true;
  if (lang != 'xml' && lang != 'html' && lang.isNotEmpty) return false;
  final t = code.trim();
  final starts = t.startsWith('<svg') || (t.startsWith('<?xml') && t.contains('<svg'));
  return starts && t.endsWith('</svg>');
}

/// What [inspectSvg] found: a reason not to draw it, or the text to draw.
class SvgCheck {
  const SvgCheck.refused(this.refusal)
      : svg = '',
        inexact = false;
  const SvgCheck.ok(this.svg, {required this.inexact}) : refusal = '';

  /// One line for the person; empty when the picture can be drawn.
  final String refusal;

  /// The cleaned document ([cleanSvg]).
  final String svg;

  /// It uses `<style>`, filters or foreignObject, which the renderer
  /// draws wrongly without an error.
  final bool inexact;

  bool get ok => refusal.isEmpty;
}

final _doctype = RegExp(r'<!(DOCTYPE|ENTITY)', caseSensitive: false);
final _element = RegExp(r'<[A-Za-z]');
final _use = RegExp(r'<use[\s/>]');
final _inexact = RegExp(r'<(foreignObject|filter|style)[\s/>]', caseSensitive: false);

/// A cheap scan of [code], without parsing it: refuses what could be
/// expensive or is not plain SVG, and cleans the rest.
SvgCheck inspectSvg(String code) {
  final t = code.trim();
  if (utf8.encode(t).length > svgMaxBytes) return const SvgCheck.refused('Not drawn: the SVG is larger than 512 KB.');
  if (_doctype.hasMatch(t)) return const SvgCheck.refused('Not drawn: the SVG declares a document type or entities.');
  if (!t.contains('<svg')) return const SvgCheck.refused('Not drawn: this is not an SVG document.');
  if (_element.allMatches(t).length > svgMaxElements) {
    return const SvgCheck.refused('Not drawn: the SVG has more than $svgMaxElements elements.');
  }
  if (_use.allMatches(t).length > svgMaxUses) {
    return const SvgCheck.refused('Not drawn: the SVG repeats too many parts (<use>).');
  }
  return SvgCheck.ok(cleanSvg(t), inexact: _inexact.hasMatch(t));
}

final _script = RegExp(r'<script[\s>][\s\S]*?</script\s*>|<script[^>]*/>', caseSensitive: false);
final _handler = RegExp('''\\son[a-z]+\\s*=\\s*("[^"]*"|'[^']*')''', caseSensitive: false);
final _href = RegExp('''\\s((?:xlink:)?href|src)\\s*=\\s*("[^"]*"|'[^']*')''', caseSensitive: false);
final _cssUrl = RegExp(r'url\(([^)]*)\)', caseSensitive: false);
final _import = RegExp(r'@import[^;]*;?', caseSensitive: false);
final _svgTag = RegExp(r'<svg(?=[\s>])([^>]*)>');

/// [svg] without anything that points outside the document or runs:
/// `href`, `xlink:href` and `src` stay only when they name a `#fragment`
/// or hold a `data:image/…`; `url(…)` likewise; scripts, event handlers
/// and `@import` go. `xmlns` is added to the root when missing, so the
/// saved file opens elsewhere too.
String cleanSvg(String svg) {
  var out = svg.replaceAll(_script, '').replaceAll(_handler, '').replaceAll(_import, '');
  out = out.replaceAllMapped(_href, (m) {
    final quoted = m[2]!;
    final value = quoted.substring(1, quoted.length - 1).trim().toLowerCase();
    return value.startsWith('#') || value.startsWith('data:image/') ? m[0]! : '';
  });
  out = out.replaceAllMapped(_cssUrl, (m) {
    final value = m[1]!.replaceAll(RegExp('["\'\\s]'), '').toLowerCase();
    return value.startsWith('#') || value.startsWith('data:image/') ? m[0]! : 'none';
  });
  return out.replaceFirstMapped(_svgTag, (m) {
    final attrs = m[1]!;
    if (RegExp(r'\sxmlns\s*=').hasMatch(attrs)) return m[0]!;
    return '<svg xmlns="http://www.w3.org/2000/svg"$attrs>';
  });
}

/// The pixel size of the PNG of a picture of [width] × [height]: small
/// drawings (an icon of 24 units) are enlarged to [pngWanted] on the
/// long side, and nothing is larger than [pngCap].
const pngWanted = 1024;
const pngCap = 2048;

(int, int) pngSize(double width, double height) {
  if (!(width > 0) || !(height > 0) || !width.isFinite || !height.isFinite) return (pngWanted, pngWanted);
  final long = width > height ? width : height;
  final scale = (long < pngWanted ? pngWanted / long : (long > pngCap ? pngCap / long : 1.0));
  int px(double v) => (v * scale).round().clamp(1, pngCap);
  return (px(width), px(height));
}

/// The code of the fence that [markdown] ends in without closing it (an
/// answer still streaming), or null when every fence is closed. Such a
/// block is shown as code until it is complete.
String? unclosedFence(String markdown) {
  final fence = RegExp(r'^ {0,3}(`{3,}|~{3,})(.*)$');
  String? open;
  var body = <String>[];
  for (final line in markdown.replaceAll('\r\n', '\n').split('\n')) {
    final m = fence.firstMatch(line);
    if (open == null) {
      if (m != null) {
        open = m[1]!;
        body = [];
      }
    } else if (m != null && m[1]![0] == open[0] && m[1]!.length >= open.length && m[2]!.trim().isEmpty) {
      open = null;
    } else {
      body.add(line);
    }
  }
  return open == null ? null : body.join('\n');
}

/// The SVG pictures of an answer, cleaned, in order: its closed code
/// blocks that are SVG documents and pass [inspectSvg]. What "Share
/// picture" offers.
List<String> svgPictures(String markdown) {
  final fence = RegExp(r'^ {0,3}(`{3,}|~{3,})(.*)$');
  final out = <String>[];
  String? open;
  var language = '';
  var body = <String>[];
  for (final line in markdown.replaceAll('\r\n', '\n').split('\n')) {
    final m = fence.firstMatch(line);
    if (open == null) {
      if (m == null) continue;
      open = m[1]!;
      language = m[2]!.trim();
      body = [];
    } else if (m != null && m[1]![0] == open[0] && m[1]!.length >= open.length && m[2]!.trim().isEmpty) {
      open = null;
      final code = body.join('\n');
      if (!isSvgBlock(language, code)) continue;
      final check = inspectSvg(code);
      if (check.ok) out.add(check.svg);
    } else {
      body.add(line);
    }
  }
  return out;
}
