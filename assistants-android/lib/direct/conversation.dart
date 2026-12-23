import 'dart:typed_data';

import '../chat/outbox.dart';
import '../models/bot.dart';
import '../models/json.dart';
import '../platform/pickers.dart';
import 'database.dart';
import 'provider.dart';

Json phoneEntry(String role, String text, String at, String id, String model) => {
  'type': 'message',
  'timestamp': at,
  'id': id,
  'message': {
    'role': role,
    'content': [
      {'type': 'text', 'text': text},
    ],
    if (role == 'assistant') ...{'model': model, 'provider': 'openrouter', 'stopReason': 'stop'},
  },
};

/// The base of a continuation whose earlier messages are not on this phone.
/// The server cannot know it, so the import is merged at the end.
const unknownBase = 'unknown';

/// One conversation with OpenRouter and its encrypted record: what was
/// said before ([entries]), the request in flight (`draft`) and the
/// exchanges the server does not have yet (`turns`).
class Conversation {
  Conversation(this.db, this.bot, this.id, this.entries, this.chat, {this.create = OpenRouter.new});
  final OpenRouter Function() create;
  final DirectDatabase db;
  final Bot bot;
  final String id;
  final List<Json> entries;
  final String chat;
  OpenRouter? router;
  bool _cancelled = false;

  /// Whether the last [send] was cut short by [cancel].
  bool get cancelled => _cancelled;

  void cancel() {
    _cancelled = true;
    router?.close();
  }

  /// The screen is gone in the middle of an answer. Unlike after [cancel],
  /// what came so far is not kept: nobody chose to end it there, and the
  /// server would take the half for the whole. The question stays a draft.
  void abandon() {
    _abandoned = true;
    cancel();
  }

  bool _abandoned = false;

  Future<List<PickedFile>> restoreFiles(Json draft) async {
    final files = <PickedFile>[];
    for (final f in objects(draft, 'files')) {
      final bytes = await db.bytes('file:${f['id']}');
      if (bytes == null) throw const FormatException();
      files.add(PickedFile(str(f, 'name'), Uint8List.fromList(bytes), str(f, 'mime')));
    }
    return files;
  }

  /// Forgets the request that was not answered, and its files: its text is
  /// back in the message box.
  Future<void> dropDraft() async {
    final draft = obj(await db.read(id) ?? {}, 'draft');
    if (draft.isEmpty) return;
    await db.change(id, (j) => j.remove('draft'));
    for (final f in objects(draft, 'files')) {
      await db.remove('file:${f['id']}');
    }
  }

  Future<Json> _start(String prompt, List<PickedFile> files, String model) async {
    final attachments = <Json>[];
    for (final file in files) {
      final local = newClientId();
      await db.putBytes('file:$local', file.bytes);
      attachments.add({'name': file.name, 'mime': file.mime, 'id': local});
    }
    final turn = <String, dynamic>{
      'id': newClientId(),
      'prompt': prompt,
      'files': attachments,
      'model': model,
      'sent': DateTime.now().toUtc().toIso8601String(),
    };
    final previous = await db.read(id);
    await db.change(id, (j) {
      if (j.isEmpty) {
        final last = str(entries.lastOrNull ?? {}, 'id');
        j.addAll({
          'id': id,
          'bot': bot.id,
          'name': bot.name,
          'chat': chat,
          'entries': entries,
          'base': chat.isNotEmpty && last.isEmpty ? unknownBase : last,
        });
      }
      j['draft'] = turn;
    });
    for (final f in objects(obj(previous ?? {}, 'draft'), 'files')) {
      await db.remove('file:${f['id']}');
    }
    return turn;
  }

  /// Asks the model. [start] hears the user's entry once it is stored: from
  /// then on the message survives the app being killed.
  Future<void> send(
    String key,
    String model,
    String prompt,
    List<PickedFile> files,
    void Function(Json) start,
    void Function(String) delta,
  ) async {
    _cancelled = false;
    if (key.isEmpty || model.isEmpty) {
      throw const FormatException('Choose a model and API key in Direct mode settings.');
    }
    if (files.length > 16 || files.where((f) => f.isImage).fold<int>(0, (n, f) => n + f.bytes.length) > 30 << 20) {
      throw const FormatException('Too many files or images.');
    }
    final parts = <Json>[
      if (prompt.isNotEmpty) {'type': 'text', 'text': prompt},
    ];
    for (final f in files) {
      try {
        parts.add(await filePart(f));
      } on Object {
        throw FormatException('Cannot read ${f.name}. Remove it, or turn Direct mode off and send it to the server.');
      }
    }
    final turn = await _start(prompt, files, model);
    final label = [if (prompt.isNotEmpty) prompt, ...files.map((f) => '📎 ${f.name}')].join('\n');
    final user = phoneEntry('user', label, str(turn, 'sent'), newClientId(), model);
    start(user);
    final answer = await _complete(key, model, parts, delta);
    await _finish(turn, user, model, answer);
  }

  Future<String> _complete(String key, String model, List<Json> parts, void Function(String) delta) async {
    // A bot whose web switch is off has no web here either. Without a bot
    // there is no such switch.
    final web = bot.id.isEmpty || bot.web;
    final answer = StringBuffer();
    void piece(String text) {
      answer.write(text);
      delta(text);
    }

    try {
      try {
        await _stream(key, model, parts, web: web, piece: piece);
      } on RouterRefused catch (e) {
        // A model without tool support: better an answer without the web
        // than none. The model is told that it has none.
        if (!web || !e.maybeTools || _cancelled) rethrow;
        await _stream(key, model, parts, web: false, piece: piece);
      }
    } on Object {
      // Stopped by the user: what they have read stays, as on the server.
      if (!_cancelled || answer.isEmpty) rethrow;
    }
    if (_abandoned) throw const FormatException('Stopped');
    if (answer.toString().trim().isEmpty) {
      throw FormatException(_cancelled ? 'Stopped' : 'The model returned no text.');
    }
    return answer.toString();
  }

  Future<void> _stream(String key, String model, List<Json> parts,
      {required bool web, required void Function(String) piece}) async {
    if (_cancelled) throw const FormatException('Stopped');
    final context = contextFor(entries);
    final messages = <Json>[
      {'role': 'system', 'content': directSystem(bot.persona, web: web)},
      ...context.skip(context.length > 80 ? context.length - 80 : 0),
      {'role': 'user', 'content': parts},
    ];
    router = create();
    try {
      await for (final text in router!.complete(key, model, messages, tools: web ? webTools : const [])) {
        if (_cancelled) break;
        piece(text);
      }
    } finally {
      router?.close();
      router = null;
    }
  }

  Future<void> _finish(Json turn, Json user, String model, String answer) async {
    turn['finished'] = DateTime.now().toUtc().toIso8601String();
    turn['answer'] = answer;
    final reply = phoneEntry('assistant', answer, str(turn, 'finished'), str(turn, 'id'), model);
    await db.change(id, (j) {
      j.remove('draft');
      j['entries'] = [...entries, user, reply];
      j['turns'] = [...objects(j, 'turns'), turn];
    });
    entries.addAll([user, reply]);
  }
}
