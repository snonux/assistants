import 'json.dart';

class GroupChat {
  const GroupChat._({
    required this.participants,
    required this.messages,
    required this.running,
    required this.off,
    required this.error,
    this.settings,
  });

  final List<GroupParticipant> participants;
  final List<GroupMessage> messages;
  final bool running;
  final String off;
  final String error;

  /// Null from a server that has no settings for the room.
  final GroupSettings? settings;

  factory GroupChat.fromJson(Json json) => GroupChat._(
    participants: objects(json, 'participants').map(GroupParticipant.fromJson).toList(),
    messages: objects(json, 'messages').map(GroupMessage.fromJson).toList(),
    running: flag(json, 'running'),
    off: str(json, 'off'),
    error: str(json, 'error'),
    settings: json['settings'] is Map ? GroupSettings.fromJson(obj(json, 'settings')) : null,
  );
}

class GroupParticipant {
  GroupParticipant.fromJson(Json json) : id = str(json, 'id'), name = str(json, 'name'), handle = str(json, 'handle'), muted = flag(json, 'muted');

  final String id;
  final String name;
  final String handle;

  /// It takes no part: the owner muted it in the room.
  final bool muted;
}

/// How the bots behave in the room. The server keeps it, so it is the
/// same in all clients.
class GroupSettings {
  GroupSettings.fromJson(Json json)
    : enabled = flag(json, 'enabled', true),
      replyChance = integer(json, 'reply_chance'),
      followupChance = integer(json, 'followup_chance'),
      maxReplies = integer(json, 'max_replies'),
      handoffs = flag(json, 'handoffs'),
      replyLength = str(json, 'reply_length'),
      muted = [
        for (final id in json['muted'] is List ? json['muted'] as List : const [])
          if (id is String) id,
      ];

  final bool enabled;

  /// Percent: a message that names no bot is answered.
  final int replyChance;

  /// Percent: one more bot joins in after a reply.
  final int followupChance;

  /// How many bots (1 to 8) a message is put to at most.
  final int maxReplies;
  final bool handoffs;

  /// brief, normal or detailed.
  final String replyLength;

  /// The ids of the bots that sit out.
  final List<String> muted;
}

class GroupMessage {
  GroupMessage.fromJson(Json json)
    : id = str(json, 'id'),
      botId = str(json, 'bot_id'),
      name = str(json, 'name'),
      text = str(json, 'text'),
      at = time(json, 'at');

  final String id;
  final String botId;
  final String name;
  final String text;
  final DateTime? at;

  /// Whether this message gets a head (picture, name, time) or stands
  /// right under [before]: what one sender writes within five minutes
  /// is one block, as in chat apps for teams.
  bool startsRun(GroupMessage? before) {
    if (before == null || before.botId != botId || before.name != name) return true;
    final a = before.at, b = at;
    return a != null && b != null && b.difference(a) > const Duration(minutes: 5);
  }
}
