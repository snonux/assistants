import 'json.dart';

/// The thinking levels a reasoning model accepts, in order.
const thinkingLevels = ['off', 'minimal', 'low', 'medium', 'high'];

/// How a thinking level reads in the editor, as in the web UI.
String thinkingLabel(String level) => level == 'off' ? 'Off (fastest)' : level;

/// The quiet line in the conversation after a chat's level was changed.
String thinkingNote(String level) => 'Thinking: ${thinkingLabel(level)}';

/// What a bot may use, as the editor offers it: a named set of disabled
/// tools. The same three as the web UI (web/src/pages.ts).
class ToolPreset {
  const ToolPreset(this.id, this.label, this.help, this.disabled);
  final String id;
  final String label;
  final String help;
  final List<String> disabled;
}

const _fileTools = ['read', 'write', 'edit', 'grep', 'find', 'ls'];
const toolPresets = [
  ToolPreset('full', 'Everything',
      'Files and a shell in its own sandbox. Needed for memory, attachments and the other bots\' knowledge.', []),
  ToolPreset('noshell', 'No shell',
      'Reads and writes its files (memory and attachments work), runs no commands. Cannot ask the other bots.', ['bash']),
  ToolPreset('chat', 'Chat only',
      'No tools: it cannot remember anything new or open attached files. Images still work.', ['bash', ..._fileTools]),
];

/// Said under every preset's own help.
const toolsNote =
    'Commands run without asking, inside the bots\' container, which can reach the internet but not your network.';

/// The preset whose tools are exactly [disabled], or null for a set
/// chosen through the API ("Custom": the editor keeps it as it is).
ToolPreset? presetOf(List<String> disabled) {
  String key(List<String> l) => ([...l]..sort()).join(',');
  for (final p in toolPresets) {
    if (key(p.disabled) == key(disabled)) return p;
  }
  return null;
}

/// The accent colours to choose from, and the first as a new bot's: the
/// web UI's palette, so the same swatch is selected in both.
const accentChoices = ['#4f6bed', '#0e9f8e', '#d9480f', '#b5179e', '#2f9e44', '#e0a100', '#5f3dc4', '#c2255c'];

/// A bot as the editor starts a new one: the web UI's defaults (web
/// access on, the "bots" skill, every tool, the first accent).
const newBot = Bot(id: '', name: '', web: true, skills: ['bots'], accent: '#4f6bed');

/// Longest persona the editor accepts (the counter's limit).
const personaLimit = 8000;

/// A bot as GET /api/bots lists it: the profile plus its activity.
class Bot {
  const Bot({
    required this.id,
    required this.name,
    this.persona = '',
    this.model = '',
    this.thinking = 'off',
    this.web = false,
    this.images = false,
    this.skills = const [],
    this.disabledTools = const [],
    this.accent = '#5b8def',
    this.created,
    this.avatarVersion = 0,
    this.chats = 0,
    this.running = 0,
    this.lastActive,
    this.lastPreview = '',
    this.lastRole = '',
    this.lastChat = '',
    this.unread = 0,
  });

  final String id;
  final String name;
  final String persona;

  /// "provider/id".
  final String model;
  final String thinking;
  final bool web;

  /// "May generate pictures": the bot has the tool `generate_image`
  /// (level 3). It only has an effect where the server makes pictures.
  final bool images;
  final List<String> skills;
  final List<String> disabledTools;

  /// "#rrggbb".
  final String accent;
  final DateTime? created;

  /// 0: no avatar of its own; the app draws the initial on [accent].
  final int avatarVersion;

  final int chats;

  /// Chats answering right now.
  final int running;
  final DateTime? lastActive;
  final String lastPreview;
  final String lastRole;

  /// The chat to continue; empty when the bot has none.
  final String lastChat;

  /// How many of its chats have an answer not read yet (level 2).
  final int unread;

  /// The first letter of the name, for a bot without an avatar. Runes, not
  /// UTF-16 units, so a name starting with an emoji is not cut in half.
  String get initial {
    final t = name.trim();
    return t.isEmpty ? '?' : String.fromCharCode(t.runes.first).toUpperCase();
  }

  factory Bot.fromJson(Json j) => Bot(
        id: str(j, 'id'),
        name: str(j, 'name'),
        persona: str(j, 'persona'),
        model: str(j, 'model'),
        thinking: str(j, 'thinking', 'off'),
        web: flag(j, 'web'),
        images: flag(j, 'images'),
        skills: strings(j, 'skills'),
        disabledTools: strings(j, 'disabled_tools'),
        accent: str(j, 'accent', '#5b8def'),
        created: time(j, 'created'),
        avatarVersion: integer(j, 'avatar_version'),
        chats: integer(j, 'chats'),
        running: integer(j, 'running'),
        lastActive: time(j, 'last_active'),
        lastPreview: str(j, 'last_preview'),
        lastRole: str(j, 'last_role'),
        lastChat: str(j, 'last_chat'),
        unread: integer(j, 'unread'),
      );

  /// The editable fields, as POST and PATCH take them.
  Json toProfile() => {
        'name': name,
        'persona': persona,
        'model': model,
        'thinking': thinking,
        'web': web,
        'images': images,
        'skills': skills,
        'disabled_tools': disabledTools,
        'accent': accent,
      };

  Bot copyWith({
    String? name,
    String? persona,
    String? model,
    String? thinking,
    bool? web,
    bool? images,
    List<String>? skills,
    List<String>? disabledTools,
    String? accent,
    int? avatarVersion,
  }) =>
      Bot(
        id: id,
        name: name ?? this.name,
        persona: persona ?? this.persona,
        model: model ?? this.model,
        thinking: thinking ?? this.thinking,
        web: web ?? this.web,
        images: images ?? this.images,
        skills: skills ?? this.skills,
        disabledTools: disabledTools ?? this.disabledTools,
        accent: accent ?? this.accent,
        created: created,
        avatarVersion: avatarVersion ?? this.avatarVersion,
        chats: chats,
        running: running,
        lastActive: lastActive,
        lastPreview: lastPreview,
        lastRole: lastRole,
        lastChat: lastChat,
        unread: unread,
      );
}

/// Bots with the most recently active first; a bot that never chatted
/// goes by its creation time.
List<Bot> byActivity(List<Bot> bots) {
  DateTime when(Bot b) => b.lastActive ?? b.created ?? DateTime(1970);
  return [...bots]..sort((a, b) => when(b).compareTo(when(a)));
}
