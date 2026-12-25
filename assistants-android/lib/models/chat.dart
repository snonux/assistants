import 'catalog.dart';
import 'json.dart';
import 'label.dart';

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
    this.unread = false,
    this.lastAnswer,
    this.forkedFrom = '',
    this.scheduledBy = '',
    this.scheduledTitle = '',
    this.temporary = false,
    this.expires,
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

  /// The newest answer is later than what was marked read (level 2).
  final bool unread;

  /// When the newest assistant message was written; null: none yet.
  final DateTime? lastAnswer;

  /// The chat this one was branched from; empty for any other chat.
  /// That chat may be gone.
  final String forkedFrom;

  /// The id of the schedule whose run made this chat (level 3); empty
  /// for any other chat. That schedule may be gone.
  final String scheduledBy;

  /// The title that schedule had when the run started, kept with the
  /// chat (it outlives a rename or the schedule itself); empty when the
  /// schedule had none, and from a server before 0.4.1.
  final String scheduledTitle;

  /// A temporary chat (level 4): not kept on the server, in no list.
  final bool temporary;

  /// When a temporary chat ends unless something is said in it before;
  /// null for any other chat.
  final DateTime? expires;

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
        unread: flag(j, 'unread'),
        lastAnswer: time(j, 'last_answer'),
        forkedFrom: str(j, 'forked_from'),
        scheduledBy: str(j, 'scheduled_by'),
        scheduledTitle: str(j, 'scheduled_title'),
        temporary: flag(j, 'temporary'),
        expires: time(j, 'expires'),
      );
}

/// What POST …/fork answers: the new chat, and the message it was
/// branched at, to put into the composer.
class Fork {
  const Fork(this.chat, this.text, this.attachments);
  final ChatInfo chat;
  final String text;
  final List<Attachment> attachments;

  factory Fork.fromJson(Json j) => Fork(
        ChatInfo.fromJson(obj(j, 'chat')),
        str(j, 'text'),
        objects(j, 'attachments').map(Attachment.fromJson).toList(),
      );
}

/// One chat of GET …/tree: the chat asked about, what it was branched
/// from and what was branched off it, every chat before its branches.
class TreeChat {
  const TreeChat({
    required this.id,
    this.depth = 0,
    this.name = '',
    this.question = '',
    this.at = 0,
    this.messages = 0,
    this.modified,
    this.running = false,
    this.gone = false,
  });

  final String id;
  final int depth;
  final String name;

  /// The message with which the chat goes its own way, and which of the
  /// user's messages that is, from 1 (0: none yet).
  final String question;
  final int at;
  final int messages;
  final DateTime? modified;
  final bool running;

  /// Deleted, but there are branches of it.
  final bool gone;

  factory TreeChat.fromJson(Json j) => TreeChat(
        id: str(j, 'id'),
        depth: integer(j, 'depth'),
        name: str(j, 'name'),
        question: str(j, 'question'),
        at: integer(j, 'at'),
        messages: integer(j, 'messages'),
        modified: time(j, 'modified'),
        running: flag(j, 'running'),
        gone: flag(j, 'gone'),
      );
}

/// A file as the server hands it out for keeping: an exported chat.
class Download {
  const Download(this.name, this.bytes);
  final String name;
  final List<int> bytes;
}

/// A share link (docs/API.md, "Shares"): a public, read-only snapshot
/// of a chat or of some of its messages.
class ShareInfo {
  const ShareInfo({
    required this.id,
    this.path = '',
    this.url = '',
    this.title = '',
    this.botName = '',
    this.botRole = '',
    this.created,
    this.expires,
    this.messages = 0,
    this.photos = false,
  });

  final String id;

  /// `/s/<id>`, under the server's address.
  final String path;

  /// The whole address, when the server knows its public one; else empty.
  final String url;
  final String title;

  /// Whose chat it is: the bot's name as it is now (level 3; empty
  /// from an older server).
  final String botName;

  /// The bot's role (level 5), and both as a list names the bot.
  final String botRole;
  String get botLabelText => botName.isEmpty ? '' : botLabel(botName, botRole);
  final DateTime? created;

  /// Null for a share that stays until it is revoked.
  final DateTime? expires;
  final int messages;
  final bool photos;

  factory ShareInfo.fromJson(Json j) => ShareInfo(
        id: str(j, 'id'),
        path: str(j, 'path'),
        url: str(j, 'url'),
        title: str(j, 'title'),
        botName: str(j, 'bot_name'),
        botRole: str(j, 'bot_role'),
        created: time(j, 'created'),
        expires: time(j, 'expires'),
        // The count; a server that lists the messages instead is counted.
        messages: j['messages'] is List ? (j['messages'] as List).length : integer(j, 'messages'),
        photos: j['photos'] is bool ? j['photos'] as bool : integer(j, 'photos') > 0,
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

/// One open temporary chat as GET /api/temporary lists it: where it
/// is and when it ends, and nothing of what was said in it.
class TempOpen {
  const TempOpen({
    required this.bot,
    required this.botName,
    this.botRole = '',
    required this.id,
    required this.name,
    this.expires,
    this.running = false,
  });

  final String bot;
  final String botName;

  /// The bot's role (level 5), and both as a list names the bot.
  final String botRole;
  String get botLabelText => botLabel(botName, botRole);
  final String id;

  /// "Temporary chat" unless the person renamed it: the server makes
  /// no title from the conversation.
  final String name;
  final DateTime? expires;

  /// The bot is answering in it: it does not end meanwhile.
  final bool running;

  factory TempOpen.fromJson(Json j) => TempOpen(
        bot: str(j, 'bot'),
        botName: str(j, 'bot_name'),
        botRole: str(j, 'bot_role'),
        id: str(j, 'id'),
        name: str(j, 'name', 'Temporary chat'),
        expires: time(j, 'expires'),
        running: flag(j, 'running'),
      );
}

/// GET /api/temporary: the open temporary chats of all bots, oldest
/// first, and how many may be open at once (the limit is global).
class TempList {
  const TempList(this.chats, this.limit);
  final List<TempOpen> chats;
  final int limit;

  factory TempList.fromJson(Json j) =>
      TempList(objects(j, 'chats').map(TempOpen.fromJson).toList(), integer(j, 'limit'));
}
