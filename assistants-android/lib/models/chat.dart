import 'json.dart';

/// A chat (a pi session) as the chat list and the stream's opening show it.
class ChatInfo {
  const ChatInfo({
    required this.id,
    this.name = '',
    this.created,
    this.modified,
    this.preview = '',
    this.lastPreview = '',
    this.lastRole = '',
    this.messages = 0,
    this.model = '',
    this.thinking = '',
    this.running = false,
    this.runStarted,
  });

  final String id;
  final String name;
  final DateTime? created;
  final DateTime? modified;

  /// The first message, cut short.
  final String preview;

  /// The last message, cut short.
  final String lastPreview;
  final String lastRole;
  final int messages;
  final String model;

  /// The level chosen last in this chat with /thinking; empty: the
  /// bot's own.
  final String thinking;
  final bool running;
  final DateTime? runStarted;

  /// What the list shows as the title: the name, else the first message.
  String get title {
    if (name.isNotEmpty) return name;
    if (preview.isNotEmpty) return preview;
    return 'New chat';
  }

  factory ChatInfo.fromJson(Json j) => ChatInfo(
        id: str(j, 'id'),
        name: str(j, 'name'),
        created: time(j, 'created'),
        modified: time(j, 'modified'),
        preview: str(j, 'preview'),
        lastPreview: str(j, 'last_preview'),
        lastRole: str(j, 'last_role'),
        messages: integer(j, 'messages'),
        model: str(j, 'model'),
        thinking: str(j, 'thinking'),
        running: flag(j, 'running'),
        runStarted: time(j, 'run_started'),
      );
}

/// One hit of GET /api/bots/{bot}/search.
class SearchHit {
  const SearchHit({
    required this.chatId,
    this.chatName = '',
    this.entryId = '',
    this.role = '',
    this.when,
    this.snippet = '',
  });

  final String chatId;
  final String chatName;
  final String entryId;
  final String role;
  final DateTime? when;
  final String snippet;

  factory SearchHit.fromJson(Json j) => SearchHit(
        chatId: str(j, 'chat_id'),
        chatName: str(j, 'chat_name'),
        entryId: str(j, 'entry_id'),
        role: str(j, 'role'),
        when: time(j, 'when'),
        snippet: str(j, 'snippet'),
      );
}
