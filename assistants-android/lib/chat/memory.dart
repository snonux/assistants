/// A bot's memory files, as the editor changes them: the same rules as
/// the web UI (web/src/memory.ts). The bot writes these files too, so
/// every write names the version it is based on and the server refuses
/// it when the file has moved on. No Flutter here.
library;

import 'dart:convert';

import '../models/catalog.dart';
import '../net/api.dart';

/// The index is cut off after this many bytes before the bot sees it.
const indexCap = 16 * 1024;

/// A topic file's name without "memory/" and ".md": lower-case letters,
/// digits and dashes. Anything else is refused, not rewritten.
final topicName = RegExp(r'^[a-z0-9][a-z0-9-]*$');

/// What the user typed as a topic's name, ready for [topicName].
String typedTopic(String typed) => typed.trim().toLowerCase().replaceFirst(RegExp(r'\.md$'), '');

/// The "if" of a write: the version that was loaded, or "new" for a
/// file the editor believes does not exist.
String precondition(NamedText? file) => (file?.version ?? '').isEmpty ? 'new' : file!.version;

/// The index entry of a topic file.
String indexLine(String short, String about) {
  final name = short.replaceFirst(RegExp(r'\.md$'), '');
  return '- [$name](memory/$name.md): ${about.isEmpty ? name : about}';
}

String withIndexLine(String index, String line) => '${index.trimRight()}\n$line\n'.trimLeft();

/// Drops the lines that link to one topic file ([short] is "family.md").
/// The link target is matched whole: deleting family.md leaves the line
/// of extended-family.md alone.
String withoutIndexLine(String index, String short) {
  final target = '(memory/$short)';
  return index.split('\n').where((l) => !l.contains(target)).join('\n');
}

/// Whether the index names the topic file [short], as a whole word:
/// extended-family.md in the index does not make family.md listed.
bool inIndex(String index, String short) => index.split(RegExp(r'[\s()\[\]/]+')).contains(short);

/// The index's size as the server counts it.
int indexBytes(String content) => utf8.encode(content).length;

/// Applies [change] to the index as it is on the server now, not as it
/// was when a screen loaded it. If the bot writes between the read and
/// the write, the server says so and the change is applied to the newer
/// text: a change of one line merges by itself.
Future<void> updateIndex(ApiClient api, String bot, String Function(String) change) async {
  for (var attempt = 0;; attempt++) {
    final index = (await api.memory(bot)).where((f) => f.name == memoryIndex).firstOrNull;
    final before = index?.content ?? '';
    final after = change(before);
    if (after == before) return;
    try {
      await api.putMemory(bot, memoryIndex, after, ifVersion: precondition(index));
      return;
    } on ApiException catch (e) {
      if (!isConflict(e) || attempt >= 3) rethrow;
    }
  }
}
