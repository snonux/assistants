import 'json.dart';

/// The thinking levels a reasoning model accepts, in order.
const thinkingLevels = ['off', 'minimal', 'low', 'medium', 'high'];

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
  });

  final String id;
  final String name;
  final String persona;

  /// "provider/id".
  final String model;
  final String thinking;
  final bool web;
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
      );

  /// The editable fields, as POST and PATCH take them.
  Json toProfile() => {
        'name': name,
        'persona': persona,
        'model': model,
        'thinking': thinking,
        'web': web,
        'skills': skills,
        'accent': accent,
      };

  Bot copyWith({
    String? name,
    String? persona,
    String? model,
    String? thinking,
    bool? web,
    List<String>? skills,
    String? accent,
  }) =>
      Bot(
        id: id,
        name: name ?? this.name,
        persona: persona ?? this.persona,
        model: model ?? this.model,
        thinking: thinking ?? this.thinking,
        web: web ?? this.web,
        skills: skills ?? this.skills,
        disabledTools: disabledTools,
        accent: accent ?? this.accent,
        created: created,
        avatarVersion: avatarVersion,
        chats: chats,
        running: running,
        lastActive: lastActive,
        lastPreview: lastPreview,
        lastRole: lastRole,
        lastChat: lastChat,
      );
}

/// Bots with the most recently active first; a bot that never chatted
/// goes by its creation time.
List<Bot> byActivity(List<Bot> bots) {
  DateTime when(Bot b) => b.lastActive ?? b.created ?? DateTime(1970);
  return [...bots]..sort((a, b) => when(b).compareTo(when(a)));
}
