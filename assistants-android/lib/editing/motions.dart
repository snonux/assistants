/// Word, line, find and text-object motions on a [Doc], shared by the Vi
/// and Helix key sets. All positions are grapheme indices.
library;

import 'doc.dart';

/// Vi's "w": the start of the next word; an empty line counts as one.
int wordForward(Doc d, int i, {bool big = false}) {
  if (i >= d.n) return d.n;
  final c = charClass(d.g[i], big: big);
  if (c != 0) {
    while (i < d.n && !d.nl(i) && charClass(d.g[i], big: big) == c) {
      i++;
    }
  }
  while (i < d.n) {
    if (d.nl(i)) {
      i++;
      if (i < d.n && d.nl(i)) return i; // an empty line
      continue;
    }
    if (charClass(d.g[i], big: big) != 0) break;
    i++;
  }
  return i;
}

/// Vi's "e": the end of this or the next word.
int wordEnd(Doc d, int i, {bool big = false}) {
  i++;
  while (i < d.n && charClass(d.g[i], big: big) == 0) {
    i++;
  }
  if (i >= d.n) return d.n > 0 ? d.n - 1 : 0;
  final c = charClass(d.g[i], big: big);
  while (i + 1 < d.n && !d.nl(i + 1) && charClass(d.g[i + 1], big: big) == c) {
    i++;
  }
  return i;
}

/// Vi's "b": the start of this or the previous word; an empty line
/// counts as one.
int wordBack(Doc d, int i, {bool big = false}) {
  if (i <= 0) return 0;
  i--;
  while (i > 0 && charClass(d.g[i], big: big) == 0) {
    if (d.nl(i) && d.lineStart(i) == i) return i; // an empty line
    i--;
  }
  if (charClass(d.g[i], big: big) == 0) return i;
  final c = charClass(d.g[i], big: big);
  while (i > 0 && !d.nl(i - 1) && charClass(d.g[i - 1], big: big) == c) {
    i--;
  }
  return i;
}

/// The [count]th [ch] after (or, [back], before) [i] on its line; null
/// when the line has fewer.
int? findInLine(Doc d, int i, String ch, int count, {bool back = false}) {
  var j = i;
  for (var k = 0; k < count; k++) {
    do {
      j += back ? -1 : 1;
      if (j < d.lineStart(i) || j >= d.lineEnd(i)) return null;
    } while (d.g[j] != ch);
  }
  return j;
}

/// The cluster [cols] columns into the line [line], or its last
/// character when the line is shorter.
int columnIn(Doc d, int line, int cols) {
  final s = d.startOfLine(line);
  final e = d.lineEnd(s);
  return (s + cols).clamp(s, e > s ? e - 1 : s);
}

/// A half-open range of clusters.
typedef Span = (int, int);

/// "iw"/"aw": the run of one class around [i] on its line; [around]
/// adds the blanks after it (or before it when there are none after).
Span? wordObject(Doc d, int i, {required bool around, bool big = false}) {
  if (d.n == 0 || i >= d.n || d.nl(i)) return null;
  final c = charClass(d.g[i], big: big);
  var a = i, b = i + 1;
  while (a > 0 && !d.nl(a - 1) && charClass(d.g[a - 1], big: big) == c) {
    a--;
  }
  while (b < d.n && !d.nl(b) && charClass(d.g[b], big: big) == c) {
    b++;
  }
  if (!around) return (a, b);
  if (c == 0) {
    // On blanks: the blanks and the word after them.
    final w = wordObject(d, b, around: false, big: big);
    return w == null ? (a, b) : (a, w.$2);
  }
  var e = b;
  while (e < d.n && !d.nl(e) && isBlank(d.g[e])) {
    e++;
  }
  if (e > b) return (a, e);
  var s = a;
  while (s > d.lineStart(a) && isBlank(d.g[s - 1])) {
    s--;
  }
  return (s, b);
}

/// i" a" (and i' a' for Helix's match mode): the quotes around [i] on
/// its line, or the first pair after it. [around] includes the quotes
/// and the blanks after them.
Span? quoteObject(Doc d, int i, String q, {required bool around}) {
  final ls = d.lineStart(i), le = d.lineEnd(i);
  final qs = [
    for (var j = ls; j < le; j++)
      if (d.g[j] == q) j,
  ];
  for (var p = 0; p + 1 < qs.length; p += 2) {
    final a = qs[p], b = qs[p + 1];
    if (i > b) continue;
    if (!around) return (a + 1, b);
    var e = b + 1;
    while (e < le && isBlank(d.g[e])) {
      e++;
    }
    return (a, e);
  }
  return null;
}

const _pairs = {'(': ')', ')': ')', 'b': ')', '[': ']', ']': ']', '{': '}', '}': '}'};
const _openOf = {')': '(', ']': '[', '}': '{'};

/// The closing bracket a text-object key names: ( ) b [ ] { }.
String? closerFor(String key) => _pairs[key];

/// i( a( and the like: the innermost [open]…[close] pair around [i].
/// [around] includes the brackets.
Span? bracketObject(Doc d, int i, String close, {required bool around}) {
  final open = _openOf[close]!;
  final o = _opener(d, i, open, close);
  if (o == null) return null;
  var depth = 0;
  for (var j = o + 1; j < d.n; j++) {
    if (d.g[j] == open) depth++;
    if (d.g[j] == close) {
      if (depth == 0) return around ? (o, j + 1) : (o + 1, j);
      depth--;
    }
  }
  return null;
}

int? _opener(Doc d, int i, String open, String close) {
  var depth = 0;
  for (var j = i.clamp(0, d.n - 1); j >= 0; j--) {
    if (d.g[j] == close && j != i) depth++;
    if (d.g[j] == open) {
      if (depth == 0) return j;
      depth--;
    }
  }
  return null;
}
