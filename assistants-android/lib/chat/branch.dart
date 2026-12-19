/// Finding a message's history entry. Fork and share name messages by
/// entry id, and ids are in the history only: a message that arrived
/// live has none, so the history is loaded and the message looked up in
/// it (docs/API.md, "Branching").
library;

import '../models/json.dart';
import 'messages.dart';
import 'transcript.dart';

/// A question and the assistant messages that answer it, as entry ids.
class Located {
  const Located(this.question, this.answer);
  final String question;
  final List<String> answer;
}

/// Where [question], a user message of [shown] (the chat on screen), is
/// in [entries] (the chat's history, loaded now): it is the same user
/// message by count, and by text, or null when the two disagree (the
/// chat changed elsewhere meanwhile).
Located? locate(List<Msg> shown, Msg question, List<Json> entries) {
  final nth = shown.where((m) => m.role == 'user').toList().indexWhere((m) => identical(m, question));
  if (nth < 0) return null;
  final history = Transcript()..loadHistory(entries);
  var seen = -1;
  for (var i = 0; i < history.messages.length; i++) {
    final m = history.messages[i];
    if (m.role != 'user' || ++seen != nth) continue;
    if (m.entryId.isEmpty || m.text.trim() != question.text.trim()) return null;
    return Located(m.entryId, [
      for (final a in history.messages.skip(i + 1).takeWhile((a) => a.role != 'user'))
        if (a.role == 'assistant' && a.entryId.isNotEmpty) a.entryId,
    ]);
  }
  return null;
}

/// [question] and its answer in [shown] itself, when everything there
/// came from the history; null when a part arrived live.
Located? locateShown(List<Msg> shown, Msg question) {
  final at = shown.indexWhere((m) => identical(m, question));
  if (at < 0 || question.entryId.isEmpty) return null;
  final answer = shown.skip(at + 1).takeWhile((m) => m.role != 'user').where((m) => m.role == 'assistant').toList();
  if (answer.any((m) => m.entryId.isEmpty)) return null;
  return Located(question.entryId, [for (final m in answer) m.entryId]);
}
