/// Unread answers (docs/API.md, "Unread"): the server keeps one read
/// mark per chat. This file is everything the app knows about them,
/// apart from the lists that draw `unread` of a bot or chat: marking a
/// chat read, and asking which chats are unread. No Flutter here, so a
/// background worker can use [fetchUnread] as it is: its notifications
/// are lib/notify/answers.dart.
library;

import '../models/bot.dart';
import '../models/json.dart';
import '../net/api.dart';

/// One entry of GET /api/unread.
class UnreadChat {
  const UnreadChat({
    required this.bot,
    required this.chat,
    this.botName = '',
    this.botRole = '',
    this.name = '',
    this.lastAnswer,
    this.lastPreview = '',
  });

  final String bot;
  final String chat;
  final String botName;
  final String botRole; // level 5; empty without one
  final String name;
  final DateTime? lastAnswer;
  final String lastPreview;

  factory UnreadChat.fromJson(Json j) => UnreadChat(
        bot: str(j, 'bot'),
        chat: str(j, 'chat'),
        botName: str(j, 'bot_name'),
        botRole: str(j, 'bot_role'),
        name: str(j, 'name'),
        lastAnswer: time(j, 'last_answer'),
        lastPreview: str(j, 'last_preview'),
      );
}

/// The unread chats of all bots, newest first.
Future<List<UnreadChat>> fetchUnread(ApiClient api) async => (await api.unread()).map(UnreadChat.fromJson).toList();

/// How many chats of [bots] have an unread answer.
int unreadTotal(Iterable<Bot> bots) => bots.fold(0, (sum, b) => sum + b.unread);

/// Tells the server that a chat's newest answer was seen: once when the
/// chat opens, and again for every answer that arrives while it is on
/// screen, not for every redraw.
class ReadMarker {
  ReadMarker(this.api, this.bot);
  final ApiClient api;
  final String bot;
  String _marked = '';

  /// [answers] is how many assistant messages the chat shows. True when
  /// the server was told now. A failure is forgotten: the next change,
  /// or the next visit, marks it.
  Future<bool> seen(String chat, int answers) async {
    final key = '$chat/$answers';
    if (key == _marked) return false;
    _marked = key;
    try {
      await api.markRead(bot, chat);
      return true;
    } on ApiException {
      if (_marked == key) _marked = '';
      return false;
    }
  }
}
