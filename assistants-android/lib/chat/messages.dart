/// pi's messages (pi docs/message-types.md) as the app keeps them, read
/// from history entries and from stream events alike.
library;

import '../models/catalog.dart';
import '../models/json.dart';

enum BlockKind { text, thinking, toolCall, image }

/// One content block. Mutable: a streaming answer grows block by block.
class Block {
  Block(this.kind, {this.text = '', this.toolCallId = '', this.toolName = '', this.args = const {}});

  final BlockKind kind;
  String text;
  String toolCallId;
  String toolName;
  Json args;

  factory Block.fromJson(Json j) {
    switch (str(j, 'type')) {
      case 'thinking':
        return Block(BlockKind.thinking, text: str(j, 'thinking', str(j, 'text')));
      case 'toolCall':
        return Block(BlockKind.toolCall,
            toolCallId: str(j, 'id'), toolName: str(j, 'name'), args: obj(j, 'arguments'));
      case 'image':
        return Block(BlockKind.image);
      default:
        return Block(BlockKind.text, text: str(j, 'text'));
    }
  }
}

/// A message of any role: user, assistant, toolResult, bashExecution, and
/// two of the app's own for entries that are not messages: "custom"
/// (an extension's message) and "compaction".
class Msg {
  Msg({
    required this.role,
    List<Block>? blocks,
    this.attachments = const [],
    this.toolCallId = '',
    this.toolName = '',
    this.isError = false,
    this.stopReason = '',
    this.errorMessage = '',
    this.entryId = '',
    this.command = '',
  }) : blocks = blocks ?? [];

  final String role;
  final List<Block> blocks;
  final List<Attachment> attachments;

  /// toolResult: which call it answers.
  final String toolCallId;
  final String toolName;
  final bool isError;

  /// assistant: stop, toolUse, error, aborted (or pending while streaming).
  String stopReason;
  final String errorMessage;
  final String entryId;

  /// bashExecution: the command the user ran.
  final String command;

  /// user: what this client's user typed, when the server's copy differs
  /// (a prompt template like /nutrition comes back expanded). Set by the
  /// session that sent it; a reload shows the server's text.
  String typed = '';

  /// What a user bubble shows, copies and retries.
  String get shownText => typed.isNotEmpty ? typed : text;

  /// The text blocks, joined.
  String get text => blocks.where((b) => b.kind == BlockKind.text).map((b) => b.text).join('\n\n');

  String get thinking =>
      blocks.where((b) => b.kind == BlockKind.thinking).map((b) => b.text).where((t) => t.isNotEmpty).join('\n\n');

  Iterable<Block> get toolCalls => blocks.where((b) => b.kind == BlockKind.toolCall);

  factory Msg.fromJson(Json m, {String entryId = ''}) {
    final content = m['content'];
    return Msg(
      role: str(m, 'role'),
      // A user message's content may be a plain string.
      blocks: content is String
          ? [Block(BlockKind.text, text: content)]
          : content is List
              ? content.whereType<Json>().map(Block.fromJson).toList()
              : [],
      attachments: objects(m, 'attachments').map(Attachment.fromJson).toList(),
      toolCallId: str(m, 'toolCallId'),
      toolName: str(m, 'toolName'),
      isError: flag(m, 'isError'),
      stopReason: str(m, 'stopReason'),
      errorMessage: str(m, 'errorMessage'),
      entryId: entryId,
      command: str(m, 'command'),
    );
  }

  /// A line of the app's own between messages.
  factory Msg.note(String role, String text) => Msg(role: role, blocks: [Block(BlockKind.text, text: text)]);
}

/// A history entry as a message; null for entries the app does not show.
Msg? entryMessage(Json entry) {
  final id = str(entry, 'id');
  switch (str(entry, 'type')) {
    case 'message':
      final m = obj(entry, 'message');
      return m.isEmpty ? null : Msg.fromJson(m, entryId: id);
    case 'custom_message':
      final m = entry['message'] is Json ? obj(entry, 'message') : entry;
      if (m['display'] == false) return null;
      final msg = Msg.fromJson(m, entryId: id);
      return Msg(role: 'custom', blocks: msg.blocks, entryId: id);
    case 'compaction':
      return Msg(role: 'compaction', entryId: id, blocks: [Block(BlockKind.text, text: str(entry, 'summary'))]);
  }
  return null;
}
