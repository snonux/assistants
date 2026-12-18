/// Vi motions: where a motion goes and how an operator takes the text
/// it passes over.
library;

import 'doc.dart';
import 'modal.dart';
import 'motions.dart';
import 'vi_parse.dart';

enum Kind { exclusive, inclusive, linewise }

/// Where a motion lands; [goal] is the column j and k aim for next.
class Target {
  const Target(this.pos, this.kind, {this.goal, this.find});
  final int pos;
  final Kind kind;
  final int? goal;

  /// The f/t/F/T to remember for ";".
  final (String, String)? find;
}

const _motionNames = {
  'h',
  'j',
  'k',
  'l',
  'w',
  'b',
  'e',
  'W',
  'B',
  'E',
  '0',
  '^',
  '\$',
  'G',
  'gg',
  ';',
  'f',
  't',
  'F',
  'T',
};

bool isMotion(String name) => _motionNames.contains(name);

/// "$" sets the goal column past any line's end.
const _endGoal = 1 << 30;

/// The target of motion [c] from [cur]; null when it cannot move (an f
/// without a match). [op]: an operator waits, so "l" may reach the
/// line's end and "w" stops at it.
Target? viMotion(Doc d, int cur, ViCmd c, ModalState s, {bool op = false}) {
  if (!isMotion(c.name)) return null;
  final n = c.n;
  switch (c.name) {
    case 'h':
      return Target((cur - n).clamp(d.lineStart(cur), cur), Kind.exclusive);
    case 'l':
      final last = op ? d.lineEnd(cur) : d.lastOfLine(cur);
      return Target((cur + n).clamp(cur, last < cur ? cur : last), Kind.exclusive);
    case 'j' || 'k':
      return _vertical(d, cur, c, s.goal);
    case 'w' || 'W':
      return _words(d, cur, c, op);
    case 'b' || 'B':
      var i = cur;
      for (var k = 0; k < n; k++) {
        i = wordBack(d, i, big: c.name == 'B');
      }
      return Target(i, Kind.exclusive);
    case 'e' || 'E':
      var i = cur;
      for (var k = 0; k < n; k++) {
        i = wordEnd(d, i, big: c.name == 'E');
      }
      return Target(i, Kind.inclusive);
    case '0':
      return Target(d.lineStart(cur), Kind.exclusive);
    case '^':
      return Target(d.firstNonBlank(cur), Kind.exclusive);
    case '\$':
      return _lineEnd(d, cur, n);
    case 'gg' || 'G':
      final last = d.lineCount - 1;
      final line = c.count != null ? (c.count! - 1).clamp(0, last) : (c.name == 'G' ? last : 0);
      return Target(d.firstNonBlank(d.startOfLine(line)), Kind.linewise);
  }
  return _find(d, cur, c, s);
}

Target? _vertical(Doc d, int cur, ViCmd c, int? goal) {
  final line = d.lineOf(cur);
  final to = (line + (c.name == 'j' ? c.n : -c.n)).clamp(0, d.lineCount - 1);
  if (to == line) return null;
  final col = goal ?? (cur - d.lineStart(cur));
  return Target(columnIn(d, to, col), Kind.linewise, goal: col);
}

/// "w" with an operator stops at the end of the line the last word is
/// on, instead of taking the line break and the next line's indent.
Target _words(Doc d, int cur, ViCmd c, bool op) {
  var i = cur;
  for (var k = 0; k < c.n; k++) {
    i = wordForward(d, i, big: c.name == 'W');
  }
  if (op && i > d.lineEnd(cur)) {
    final end = d.lineStart(i) - 1;
    if (end > cur) i = end;
  }
  return Target(i, Kind.exclusive);
}

Target _lineEnd(Doc d, int cur, int n) {
  final line = (d.lineOf(cur) + n - 1).clamp(0, d.lineCount - 1);
  final s = d.startOfLine(line);
  // On an empty line there is nothing to include.
  if (d.emptyLine(s)) return Target(s, Kind.exclusive, goal: _endGoal);
  return Target(d.lineEnd(s) - 1, Kind.inclusive, goal: _endGoal);
}

Target? _find(Doc d, int cur, ViCmd c, ModalState s) {
  var key = c.name, ch = c.arg;
  final repeat = key == ';';
  if (repeat) {
    final last = s.lastFind;
    if (last == null) return null;
    (key, ch) = last;
  }
  final back = key == 'F' || key == 'T';
  final till = key == 't' || key == 'T';
  // A repeated t/T skips the character it stands before.
  final from = repeat && till ? cur + (back ? -1 : 1) : cur;
  final j = findInLine(d, from, ch, c.n, back: back);
  if (j == null) return null;
  final pos = till ? j + (back ? 1 : -1) : j;
  return Target(pos, back ? Kind.exclusive : Kind.inclusive, find: (key, ch));
}

/// The half-open range a motion from [cur] to [t] covers, and whether
/// it is whole lines (then the range spans line starts to line ends,
/// without the last line break).
(int, int, bool) motionRange(Doc d, int cur, Target t) {
  final a = cur < t.pos ? cur : t.pos, b = cur < t.pos ? t.pos : cur;
  return switch (t.kind) {
    Kind.linewise => (d.lineStart(a), d.lineEnd(b), true),
    Kind.inclusive => (a, (b + 1).clamp(0, d.n), false),
    Kind.exclusive => (a, b, false),
  };
}

/// The text object [c] around [cur] (iw aw i" a" i( a( …).
Span? viObject(Doc d, int cur, ViCmd c) {
  final around = c.object == 'a';
  if (c.arg == 'w') return wordObject(d, cur, around: around);
  if (c.arg == '"') return quoteObject(d, cur, '"', around: around);
  return bracketObject(d, cur, closerFor(c.arg)!, around: around);
}
