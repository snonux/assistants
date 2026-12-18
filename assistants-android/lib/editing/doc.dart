/// Text as a list of grapheme clusters, for the modal editing core.
///
/// Every motion and edit works on grapheme indices, so a cursor never
/// stands inside an emoji, a surrogate pair or a combining sequence. The
/// text field speaks UTF-16 offsets: [toIndex] and [offset] translate.
library;

import 'package:characters/characters.dart';

class Doc {
  factory Doc(String text) {
    final g = text.characters.toList();
    final off = List<int>.filled(g.length + 1, 0);
    for (var i = 0; i < g.length; i++) {
      off[i + 1] = off[i] + g[i].length;
    }
    return Doc._(text, g, off);
  }

  Doc._(this.text, this.g, this.off);

  final String text;

  /// The grapheme clusters.
  final List<String> g;

  /// UTF-16 offset of each cluster's start; one more entry for the end.
  final List<int> off;

  int get n => g.length;

  /// The cluster at or before UTF-16 [offset] (an offset inside a
  /// cluster belongs to it).
  int toIndex(int offset) {
    if (offset <= 0) return 0;
    if (offset >= text.length) return n;
    var lo = 0, hi = n;
    while (lo < hi) {
      final mid = (lo + hi + 1) >> 1;
      if (off[mid] <= offset) {
        lo = mid;
      } else {
        hi = mid - 1;
      }
    }
    return lo;
  }

  int offset(int i) => off[i.clamp(0, n)];

  /// Whether cluster [i] ends a line ("\r\n" is one cluster).
  bool nl(int i) => i >= 0 && i < n && (g[i] == '\n' || g[i] == '\r\n');

  int lineStart(int i) {
    var j = i.clamp(0, n);
    while (j > 0 && !nl(j - 1)) {
      j--;
    }
    return j;
  }

  /// The index of the line's newline, or [n] on the last line.
  int lineEnd(int i) {
    var j = i.clamp(0, n);
    while (j < n && !nl(j)) {
      j++;
    }
    return j;
  }

  /// The last character of the line, or its start when it is empty.
  int lastOfLine(int i) {
    final s = lineStart(i), e = lineEnd(i);
    return e > s ? e - 1 : s;
  }

  int firstNonBlank(int i) {
    var j = lineStart(i);
    while (j < n && !nl(j) && isBlank(g[j])) {
      j++;
    }
    return j;
  }

  bool emptyLine(int i) => lineStart(i) == lineEnd(i);

  /// 0-based line number of index [i].
  int lineOf(int i) {
    var line = 0;
    for (var j = 0; j < i && j < n; j++) {
      if (nl(j)) line++;
    }
    return line;
  }

  int get lineCount => lineOf(n) + 1;

  /// The index where 0-based [line] starts (clamped to the last line).
  int startOfLine(int line) {
    var j = 0;
    for (var l = 0; l < line; l++) {
      final e = lineEnd(j);
      if (e >= n) return lineStart(j);
      j = e + 1;
    }
    return j;
  }

  String slice(int a, int b) => text.substring(offset(a), offset(b));

  /// The text with clusters [a, b) replaced by [s].
  String replace(int a, int b, String s) => text.substring(0, offset(a)) + s + text.substring(offset(b));
}

/// Blank: white space other than a line break.
bool isBlank(String c) => c != '\n' && c != '\r\n' && _space.hasMatch(c);

final _space = RegExp(r'^\s+$');
final _wordAscii = RegExp(r'^[A-Za-z0-9_]$');

/// 0 blank or line break, 1 word character, 2 punctuation. Non-ASCII
/// characters that are not white space count as word characters (as in
/// Vim for letters, and good enough for emoji). [big]: every non-blank
/// is one class (W, B, E).
int charClass(String c, {bool big = false}) {
  if (c == '\n' || c == '\r\n' || _space.hasMatch(c)) return 0;
  if (big) return 1;
  if (c.length == 1 && c.codeUnitAt(0) < 128) return _wordAscii.hasMatch(c) ? 1 : 2;
  return 1;
}
