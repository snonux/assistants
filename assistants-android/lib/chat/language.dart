/// A rough guess of the language a text is written in, so that "Read
/// aloud" on Automatic can pick a voice for the answer instead of the
/// phone's language. Common short words are counted; it knows a handful
/// of languages and says nothing when unsure, which leaves the engine's
/// default. No library: the F-Droid build takes no language models.
library;

const _words = <String, Set<String>>{
  'en': {'the', 'and', 'is', 'of', 'to', 'in', 'that', 'it', 'you', 'for', 'with', 'this', 'are', 'was', 'not', 'have'},
  'de': {'der', 'die', 'das', 'und', 'ist', 'nicht', 'ich', 'ein', 'eine', 'mit', 'für', 'auf', 'sie', 'den', 'zu', 'wir'},
  'fr': {'le', 'la', 'les', 'et', 'est', 'des', 'une', 'pas', 'pour', 'que', 'dans', 'vous', 'avec', 'ce', 'sur', 'du'},
  'es': {'el', 'los', 'las', 'y', 'es', 'una', 'que', 'por', 'para', 'con', 'no', 'del', 'como', 'pero', 'más', 'está'},
  'it': {'il', 'gli', 'che', 'è', 'non', 'per', 'una', 'con', 'sono', 'della', 'di', 'più', 'anche', 'come', 'questo', 'nel'},
  'nl': {'de', 'het', 'een', 'en', 'van', 'is', 'niet', 'dat', 'op', 'voor', 'met', 'zijn', 'ik', 'je', 'maar', 'ook'},
  'pt': {'o', 'os', 'as', 'e', 'é', 'não', 'uma', 'que', 'para', 'com', 'por', 'mais', 'como', 'mas', 'está', 'você'},
};

/// Cyrillic letters only Bulgarian words commonly end in or hold, and
/// those that Bulgarian does not have: enough to tell it from Russian.
final _cyrillic = RegExp(r'[\u0400-\u04FF]');
final _notBulgarian = RegExp('[ыэёЫЭЁ]');
final _word = RegExp(r"[\p{L}']+", unicode: true);

/// "en", "de", … for [text], or empty when it cannot be told (too
/// short, a language not known here, two languages level).
String guessLanguage(String text) {
  final words = [for (final m in _word.allMatches(text.toLowerCase())) m[0]!];
  if (words.length < 4) return '';
  final cyrillic = words.where(_cyrillic.hasMatch).length;
  if (cyrillic * 2 > words.length) return _notBulgarian.hasMatch(text) ? 'ru' : 'bg';
  final scores = {
    for (final e in _words.entries) e.key: words.where(e.value.contains).length,
  };
  final ranked = scores.entries.toList()..sort((a, b) => b.value.compareTo(a.value));
  final best = ranked.first, second = ranked[1];
  // A clear lead, and more than a stray word.
  if (best.value < 2 || best.value * 20 < words.length || best.value == second.value) return '';
  return best.key;
}
