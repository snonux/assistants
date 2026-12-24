/// The search of the help (/help). The web UI and the terminal client
/// have the same rules (internal/tui/helpsearch.go says why they are
/// these), and testdata/help_search.json holds the three to one result.
library;

import 'dart:math';

/// What a typed word is worth by how it fits a word of the text.
const _whole = 100, _start = 80, _inside = 60;
const _joined = 50; // "newchat" for "new chat"
const _typo = 40;
const _letters = 20; // "kbd" for "keyboard"
const _strongTimes = 3; // in the command itself, not in what is said about it
const _noiseTimes = 5; // beside a good match one that is this many times worse is noise

/// The words of a text in lower case. What is neither a letter nor a
/// digit only separates them.
List<String> _words(String s) =>
    s.toLowerCase().split(RegExp(r'[^\p{L}\p{N}]+', unicode: true)).where((w) => w.isNotEmpty).toList();

/// How well a topic fits what was typed; 0: not at all. [strong] is the
/// command itself with its other names, [weak] what is said about it.
/// Every typed word must be found somewhere.
int helpScore(String query, String strong, String weak) {
  final words = _words(query);
  if (words.isEmpty) {
    // No letter in it: a key such as ↑, or nothing typed at all.
    final sign = query.trim();
    if (strong.contains(sign)) return _strongTimes * _whole;
    return weak.contains(sign) ? _whole : 0;
  }
  var sum = 0;
  for (final q in words) {
    final best = max(_strongTimes * _fieldFit(q, strong), _fieldFit(q, weak));
    if (best == 0) return 0;
    sum += best;
  }
  return sum;
}

int _fieldFit(String q, String text) {
  final words = _words(text);
  final best = words.fold(0, (best, w) => max(best, _wordFit(q, w)));
  return q.length >= 5 && words.join().contains(q) ? max(best, _joined) : best;
}

/// Compares a typed word with one word of the text. The looser ways need
/// a few letters and the same first one: of short words nearly all are
/// alike.
int _wordFit(String q, String w) {
  if (q == w) return _whole;
  if (w.startsWith(q)) return _start;
  if (q.length < 3) return 0;
  if (w.contains(q)) return _inside;
  if (q[0] != w[0]) return 0;
  if (q.length >= 4 && _startDistance(q, w) <= 1 + q.length ~/ 8) return _typo;
  return w.length <= 3 * q.length && _lettersInOrder(q, w) ? _letters : 0;
}

/// How many typing mistakes (a letter wrong, missing, too many, or two
/// exchanged) lie between [q] and the start of [w] it is most like: the
/// word may not be finished yet.
int _startDistance(String q, String w) {
  var before = <int>[];
  var row = List.generate(w.length + 1, (j) => j);
  for (var i = 1; i <= q.length; i++) {
    final next = [i];
    for (var j = 1; j <= w.length; j++) {
      var d = min(min(row[j] + 1, next[j - 1] + 1), row[j - 1] + (q[i - 1] == w[j - 1] ? 0 : 1));
      if (i > 1 && j > 1 && q[i - 1] == w[j - 2] && q[i - 2] == w[j - 1]) d = min(d, before[j - 2] + 1);
      next.add(d);
    }
    before = row;
    row = next;
  }
  return row.reduce(min);
}

/// [w] has the letters of [q], others between them.
bool _lettersInOrder(String q, String w) {
  var at = 0;
  for (var i = 0; i < w.length && at < q.length; i++) {
    if (w[i] == q[at]) at++;
  }
  return at == q.length;
}

/// The items that fit, best first; of equally good ones the order of the
/// list decides (Dart's own sort does not keep it, hence the index).
List<T> searchHelp<T>(List<T> items, String query, (String strong, String weak) Function(T) topic) {
  final all = <(int score, int index)>[];
  for (final (i, item) in items.indexed) {
    final (strong, weak) = topic(item);
    final score = helpScore(query, strong, weak);
    if (score > 0) all.add((score, i));
  }
  all.sort((a, b) => a.$1 != b.$1 ? b.$1 - a.$1 : a.$2 - b.$2);
  return [
    for (final (score, i) in all)
      if (score * _noiseTimes >= all.first.$1) items[i],
  ];
}
