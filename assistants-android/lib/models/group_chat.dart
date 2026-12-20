import 'json.dart';

class GroupChat {
  const GroupChat._({
    required this.participants,
    required this.messages,
    required this.running,
    required this.off,
    required this.error,
  });

  final List<GroupParticipant> participants;
  final List<GroupMessage> messages;
  final bool running;
  final String off;
  final String error;

  factory GroupChat.fromJson(Json json) => GroupChat._(
    participants: objects(json, 'participants').map(GroupParticipant.fromJson).toList(),
    messages: objects(json, 'messages').map(GroupMessage.fromJson).toList(),
    running: flag(json, 'running'),
    off: str(json, 'off'),
    error: str(json, 'error'),
  );
}

class GroupParticipant {
  GroupParticipant.fromJson(Json json) : id = str(json, 'id'), name = str(json, 'name'), handle = str(json, 'handle');

  final String id;
  final String name;
  final String handle;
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
}
