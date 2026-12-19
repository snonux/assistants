/// What the server offers: models, slash commands, skills, uploads and
/// memory files.
library;

import 'json.dart';

class ModelInfo {
  const ModelInfo({
    required this.id,
    this.name = '',
    this.provider = '',
    this.vision = false,
    this.reasoning = false,
    this.simulated = false,
    this.available = true,
    this.reason = '',
    this.contextWindow = 0,
    this.webBuiltin = false,
    this.hosted = '',
    this.hostedShort = '',
    this.hostKind = '',
  });

  /// "provider/id", as a bot's profile stores it.
  final String id;
  final String name;
  final String provider;

  /// Takes images. Without it the bot is told it cannot see an attached
  /// image, so the app warns before sending one.
  final bool vision;

  /// Has thinking levels.
  final bool reasoning;

  /// Paced like a Mac Studio: slow on purpose.
  final bool simulated;

  /// False when the server has no key for the provider; [reason] says so.
  final bool available;
  final String reason;
  final int contextWindow;

  /// Searches the web on its own (OpenRouter ":online").
  final bool webBuiltin;

  /// Where the model is hosted, in the server's words (0.4.4 on):
  /// "OpenRouter API, paced like a Mac Studio M5 Max 64GB", and for a
  /// place with little room "OpenRouter · simulated Mac". [hostKind] is
  /// "cloud" or "local". Empty from an older server: see [where].
  final String hosted;
  final String hostedShort;
  final String hostKind;

  String get label => name.isEmpty ? id : name;

  /// The two providers a server before 0.4.4 names, long and short. A
  /// newer one sends the words itself, so that a further host (a Mac in
  /// the room) needs no change here.
  static const _oldHosts = {
    'ollama': ['Ollama API', 'Ollama'],
    'openrouter': ['OpenRouter API', 'OpenRouter'],
  };

  String _oldWhere(int form, String sim, String alone) {
    final host = _oldHosts[provider]?[form] ?? provider;
    if (!simulated) return host;
    return host.isEmpty ? alone : '$host$sim';
  }

  /// The line every model list shows beside the name: where the model
  /// is hosted. Empty when nothing is known.
  String get where =>
      hosted.isNotEmpty ? hosted : _oldWhere(0, ', paced like a Mac Studio', 'paced like a Mac Studio');

  /// [where] for a place with little room.
  String get whereShort => hostedShort.isNotEmpty ? hostedShort : _oldWhere(1, ' · simulated Mac', 'simulated Mac');

  /// The model as a chosen value reads: "gemma4 31B · Ollama". The
  /// name first, so that a line that is cut keeps it.
  String get labelWithHost => whereShort.isEmpty ? label : '$label · $whereShort';

  factory ModelInfo.fromJson(Json j) => ModelInfo(
        id: str(j, 'id'),
        name: str(j, 'name'),
        provider: str(j, 'provider'),
        vision: flag(j, 'vision'),
        reasoning: flag(j, 'reasoning'),
        simulated: flag(j, 'simulated'),
        available: flag(j, 'available', true),
        reason: str(j, 'reason'),
        contextWindow: integer(j, 'context_window'),
        webBuiltin: flag(j, 'web_builtin'),
        hosted: str(j, 'hosted'),
        hostedShort: str(j, 'hosted_short'),
        hostKind: j['host'] is Map ? '${(j['host'] as Map)['kind'] ?? ''}' : '',
      );
}

/// The model [id] in [models], or null when the server does not list it.
ModelInfo? findModel(List<ModelInfo> models, String id) {
  for (final m in models) {
    if (m.id == id) return m;
  }
  return null;
}

/// What to call the model [id] ("provider/id") under an answer, as the
/// web UI does: its name when the server lists it; else the name of the
/// one listed model with the same bare id ([name], the id without its
/// provider), when there is exactly one; else the bare id.
String modelLabel(List<ModelInfo> models, String id, {String name = ''}) {
  final exact = findModel(models, id);
  if (exact != null) return exact.label;
  final bare = name.isEmpty ? id : name;
  final same = models.where((m) => m.id.endsWith('/$bare')).toList();
  return same.length == 1 && same.single.name.isNotEmpty ? same.single.name : bare;
}

/// A slash command for the composer's autocomplete.
class CommandInfo {
  const CommandInfo({required this.name, this.description = '', this.argumentHint = '', this.source = ''});

  /// Without the leading "/".
  final String name;
  final String description;
  final String argumentHint;

  /// builtin, prompt, skill or extension.
  final String source;

  factory CommandInfo.fromJson(Json j) => CommandInfo(
        name: str(j, 'name'),
        description: str(j, 'description'),
        argumentHint: str(j, 'argument_hint'),
        source: str(j, 'source'),
      );
}

/// A skill or a memory file: a name and Markdown.
class NamedText {
  const NamedText(this.name, this.content, {this.version = ''});
  final String name;
  final String content;

  /// Memory files: the version a save names as its precondition ("new"
  /// for a file not created yet; empty from a server without versions).
  final String version;

  factory NamedText.fromJson(Json j) => NamedText(str(j, 'name'), str(j, 'content'), version: str(j, 'version'));
}

/// An entry of a directory in the agent's home (GET /api/files).
class FileEntry {
  const FileEntry({required this.name, this.dir = false, this.size = 0});
  final String name;
  final bool dir;
  final int size;

  factory FileEntry.fromJson(Json j) => FileEntry(name: str(j, 'name'), dir: flag(j, 'dir'), size: integer(j, 'size'));
}

/// The index file every bot has; the rest live under memory/.
const memoryIndex = 'MEMORY.md';

/// A file after POST /api/uploads, or as a user message lists it.
class Attachment {
  const Attachment({required this.id, required this.name, this.kind = 'file', this.mime = '', this.size = 0, this.extracted = true});

  final String id;
  final String name;

  /// image, text, document or file.
  final String kind;
  final String mime;
  final int size;

  /// False for a document without text (usually a scan).
  final bool extracted;

  bool get isImage => kind == 'image';

  factory Attachment.fromJson(Json j) => Attachment(
        id: str(j, 'id'),
        name: str(j, 'name'),
        kind: str(j, 'kind', 'file'),
        mime: str(j, 'mime'),
        size: integer(j, 'size'),
        extracted: flag(j, 'extracted', true),
      );
}

/// Largest upload the server takes.
const uploadLimit = 25 * 1024 * 1024;
