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

  String get label => name.isEmpty ? id : name;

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
