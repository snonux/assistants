/// pi's messages (pi docs/message-types.md) as the app keeps them, read
/// from history entries and from stream events alike.
library;

import '../models/catalog.dart';
import '../models/json.dart';

/// The server's daily caps, when pi reports the proxy's 429 as an
/// assistant error: one sentence, never the raw JSON.
const budgetUsedError = 'The daily LLM budget of this server is used up.';
const spendingLimitError =
    'The daily spending limit of this server is reached: models that are billed per request answer again tomorrow.';

/// The proxy's raw 429 (which can be `429: {"message":"..."}`) in the
/// one sentence the three clients show; any other error as it is.
String budgetErrorText(String raw) {
  final low = raw.toLowerCase();
  if (low.contains('daily llm budget')) return budgetUsedError;
  if (low.contains('daily spending limit')) return spendingLimitError;
  return raw;
}

bool isBudgetError(String text) => text == budgetUsedError || text == spendingLimitError;

/// The budget or spending-limit sentence with the reset time the app
/// already has from `/api/info`; the sentence itself when there is no
/// usable time. Each cap keeps its own wording.
String budgetWithReset(String error, DateTime? resetsAt) {
  if ((error != budgetUsedError && error != spendingLimitError) || resetsAt == null) return error;
  final local = resetsAt.toLocal();
  String two(int n) => n.toString().padLeft(2, '0');
  final clock = '${two(local.hour)}:${two(local.minute)}';
  if (error == budgetUsedError) return "Today's budget is used up. It resets at $clock.";
  return '$error It resets at $clock.';
}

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

/// A picture a tool made, in the agent's home (`details.images` of a
/// tool result): loaded with GET /api/files?path=…&inline=image.
class ToolImage {
  const ToolImage(this.path, this.name);
  final String path;
  final String name;

  /// The pictures a tool result names; entries without a path are left out.
  static List<ToolImage> of(Json message) => [
        for (final i in objects(obj(message, 'details'), 'images'))
          if (str(i, 'path').isNotEmpty) ToolImage(str(i, 'path'), str(i, 'name', str(i, 'path').split('/').last)),
      ];
}

/// A file a tool wrote in the agent's home (`details.files` of the
/// result of a `write` or `edit`, level 3): a report, a draft, a list.
/// Opened with GET /api/files?path=….
class ToolFile {
  const ToolFile(this.path, this.name);
  final String path;
  final String name;

  /// The files a tool result names; entries without a path are left out.
  static List<ToolFile> of(Json message) => [
        for (final f in objects(obj(message, 'details'), 'files'))
          if (str(f, 'path').isNotEmpty) ToolFile(str(f, 'path'), str(f, 'name', str(f, 'path').split('/').last)),
      ];
}

/// What the server measured of one answer (`stats` on an assistant
/// message, docs/API.md). Every figure is optional: the server leaves
/// out what it cannot compute, and so null here means "not known".
class AnswerStats {
  const AnswerStats({
    this.ttftMs,
    this.durationMs,
    this.outputTokens,
    this.tokensPerSecond,
    this.prefillTokensPerSecond,
    this.contextTokens,
  });

  /// From the request's start to the end of the message, and the tokens
  /// written in it: what an answer of several requests is summed from.
  final num? durationMs;
  final num? outputTokens;

  /// Time to the first token, in milliseconds.
  final num? ttftMs;

  /// Output speed.
  final num? tokensPerSecond;

  /// How fast the model read its input.
  final num? prefillTokensPerSecond;

  /// The size of the chat's context after this answer.
  final int? contextTokens;

  /// Null when the message has no usable `stats`. A figure that is not
  /// a number, or is negative, counts as absent.
  static AnswerStats? fromMessage(Json m) {
    final s = obj(m, 'stats');
    num? n(String key) {
      final v = s[key];
      return v is num && v >= 0 ? v : null;
    }

    final stats = AnswerStats(
      ttftMs: n('ttft_ms'),
      durationMs: n('duration_ms'),
      outputTokens: n('output_tokens'),
      tokensPerSecond: n('tokens_per_second'),
      prefillTokensPerSecond: n('prefill_tokens_per_second'),
      contextTokens: n('context_tokens')?.toInt(),
    );
    return stats.isEmpty ? null : stats;
  }

  bool get isEmpty =>
      ttftMs == null && tokensPerSecond == null && prefillTokensPerSecond == null && contextTokens == null;

  /// The figures of one answer from those of its requests (an answer
  /// with tool calls is several), summed as the web UI does
  /// (web/src/transcript.ts answerFigures): the speed is all tokens
  /// written over all the time spent writing, not the last request's
  /// alone (a closing line of ten tokens says little); the first token
  /// and the prefill speed are the first request's, the wait after
  /// sending and the one prompt read cold. Null without any request.
  static AnswerStats? ofAnswer(List<AnswerStats> requests) {
    if (requests.isEmpty) return null;
    num written = 0, ms = 0;
    for (final r in requests) {
      final speed = r.tokensPerSecond ?? 0, tokens = r.outputTokens ?? 0, took = r.durationMs ?? 0;
      if (speed == 0 || tokens == 0 || took == 0) continue;
      written += tokens;
      ms += took - (r.ttftMs ?? 0);
    }
    return AnswerStats(
      ttftMs: requests.first.ttftMs,
      // A lone request that gives its speed but not what it is made of
      // keeps it.
      tokensPerSecond: ms > 0 ? written / ms * 1000 : (requests.length == 1 ? requests.first.tokensPerSecond : null),
      prefillTokensPerSecond: requests.first.prefillTokensPerSecond,
      contextTokens: requests.last.contextTokens,
    );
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
    this.provider = '',
    this.model = '',
    this.stats,
    this.entryId = '',
    this.command = '',
    this.images = const [],
    this.files = const [],
    this.timestamp,
  }) : blocks = blocks ?? [];

  final String role;
  final List<Block> blocks;

  /// user: the files sent with it. The server gives them as data; the
  /// session that sent the message fills in its own when the server's
  /// copy has none (see [ChatSession], UserArrived).
  List<Attachment> attachments;

  /// toolResult: which call it answers.
  final String toolCallId;
  final String toolName;
  final bool isError;

  /// assistant: stop, toolUse, error, aborted (or pending while streaming).
  String stopReason;
  final String errorMessage;

  /// assistant: who wrote it, as pi names them ("ollama-cloud",
  /// "gemma4:31b-cloud"). Empty from a server that does not say.
  final String provider;
  final String model;

  /// The writer as /api/models names it: "provider/model"; empty when
  /// the message does not say.
  String get modelId => model.isEmpty || provider.isEmpty ? model : '$provider/$model';

  /// assistant: the server's measurements, once the answer has ended.
  final AnswerStats? stats;

  final String entryId;

  /// bashExecution: the command the user ran.
  final String command;

  /// toolResult: the pictures the tool made.
  final List<ToolImage> images;

  /// toolResult: the files the tool wrote for the person.
  final List<ToolFile> files;

  /// When the entry was written; null for a message that arrived live.
  final DateTime? timestamp;

  /// user: what this client's user typed, when the server's copy differs
  /// (a prompt template like /nutrition comes back expanded). Set by the
  /// session that sent it; a reload shows the server's text.
  String typed = '';

  /// The originating outbox ID, only for this client's live messages.
  String localClientId = '';

  /// What a user bubble shows, copies and retries.
  String get shownText => typed.isNotEmpty ? typed : text;

  /// The text blocks, joined.
  String get text => blocks.where((b) => b.kind == BlockKind.text).map((b) => b.text).join('\n\n');

  String get thinking =>
      blocks.where((b) => b.kind == BlockKind.thinking).map((b) => b.text).where((t) => t.isNotEmpty).join('\n\n');

  /// toolResult: what the tool returned, for display: its text, with
  /// images named.
  String get resultText => blocks
      .map((b) => b.kind == BlockKind.text ? b.text : (b.kind == BlockKind.image ? '[image]' : ''))
      .join('\n');

  Iterable<Block> get toolCalls => blocks.where((b) => b.kind == BlockKind.toolCall);

  factory Msg.fromJson(Json m, {String entryId = '', DateTime? timestamp}) {
    final content = m['content'];
    return Msg(
      role: str(m, 'role'),
      // A user message's content may be a plain string.
      blocks: content is String
          ? [Block(BlockKind.text, text: content)]
          : content is List
              ? content.whereType<Json>().map(Block.fromJson).toList()
              // A command the user ran has its output in a field of its own.
              : [if (str(m, 'output').trim().isNotEmpty) Block(BlockKind.text, text: str(m, 'output').trimRight())],
      attachments: objects(m, 'attachments').map(Attachment.fromJson).toList(),
      toolCallId: str(m, 'toolCallId'),
      toolName: str(m, 'toolName'),
      isError: flag(m, 'isError'),
      stopReason: str(m, 'stopReason'),
      errorMessage: budgetErrorText(str(m, 'errorMessage')),
      provider: str(m, 'provider'),
      model: str(m, 'model'),
      stats: AnswerStats.fromMessage(m),
      entryId: entryId,
      command: str(m, 'command'),
      images: ToolImage.of(m),
      files: ToolFile.of(m),
      timestamp: timestamp,
    );
  }

  /// A line of the app's own between messages.
  factory Msg.note(String role, String text) => Msg(role: role, blocks: [Block(BlockKind.text, text: text)]);
}

/// The role of an app's own note that is drawn as a divider.
const dividerRole = 'divider';

/// A history entry as a message; null for entries the app does not show.
Msg? entryMessage(Json entry) {
  final id = str(entry, 'id');
  switch (str(entry, 'type')) {
    case 'message':
      final m = obj(entry, 'message');
      return m.isEmpty ? null : Msg.fromJson(m, entryId: id, timestamp: time(entry, 'timestamp'));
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
