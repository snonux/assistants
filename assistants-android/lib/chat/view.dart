/// The transcript as the chat screen shows it: user bubbles, and each
/// answer as one item that folds its assistant messages, tool calls and
/// thinking together, so tools stay quiet (one line per turn).
library;

import '../models/json.dart';
import 'messages.dart';
import 'tool_labels.dart';
import 'transcript.dart';

enum ToolState { running, done, failed }

class ToolRow {
  const ToolRow(this.label, this.state, {this.output = '', this.seconds, this.images = const []});
  final ToolLabel label;
  final ToolState state;

  /// What the tool returned (or why it failed); empty while it runs.
  final String output;

  /// How long it took, for a call this client watched; null otherwise.
  final int? seconds;

  /// The pictures the tool made (`details.images` of its result).
  final List<ToolImage> images;
}

sealed class ViewItem {
  const ViewItem();
}

class UserView extends ViewItem {
  const UserView(this.msg);
  final Msg msg;
}

class AnswerView extends ViewItem {
  const AnswerView({
    required this.text,
    this.thinking = '',
    this.tools = const [],
    this.summary = '',
    this.entries = const {},
    this.model = '',
    this.modelName = '',
    this.stats,
    this.error = '',
    this.stopped = false,
    this.live = false,
    this.images = const [],
    this.files = const [],
  });

  /// Markdown of all the turn's assistant texts.
  final String text;
  final String thinking;
  final List<ToolRow> tools;

  /// The collapsed tool line, e.g. "Searched the web · read 2 pages".
  final String summary;

  /// The history entries the answer is made of (a search hit names one).
  final Set<String> entries;

  /// The model that wrote the answer, "provider/id"; empty when the
  /// server does not say. One per answer: of its last assistant message
  /// that names one (the others of a turn are the same model's steps
  /// between tool calls).
  final String model;

  /// The same model without its provider, as the message names it: what
  /// to show when the server no longer lists the model.
  final String modelName;

  /// The speed figures of the answer, summed over its requests
  /// ([AnswerStats.ofAnswer]). Null while it streams and from a server
  /// without them.
  final AnswerStats? stats;

  /// The provider's error, when the answer ended with one.
  final String error;

  /// Stopped by the user before it finished.
  final bool stopped;

  /// Still streaming.
  final bool live;

  /// The pictures its tools made, in order.
  final List<ToolImage> images;

  /// The files its tools wrote for the person (`details.files`), one
  /// per distinct path: a file written twice is one chip.
  final List<ToolFile> files;
}

/// A line between messages: a summary of compacted history, an
/// extension's message, a command the user ran.
class NoteView extends ViewItem {
  const NoteView(this.text, {this.line = false, this.output = ''});
  final String text;

  /// What the user's command printed.
  final String output;

  /// Drawn as a divider: the conversation goes on in another way below it.
  final bool line;
}

/// The stop reasons after which pi's run is over. Not "toolUse", and not
/// "error": pi may try such a request again in the same run.
const _endsRun = {'stop', 'length', 'aborted'};

List<ViewItem> buildView(Transcript t, {DateTime? resetsAt}) {
  final items = <ViewItem>[];
  var answer = <Msg>[];
  void flush({bool live = false}) {
    if (answer.isNotEmpty) items.add(_answer(answer, t, live: live, resetsAt: resetsAt));
    answer = [];
  }

  for (final m in t.messages) {
    switch (m.role) {
      case 'assistant':
        // The question between two answers may have been deleted. As one
        // answer they would be deleted, copied and shared together.
        if (answer.any((a) => _endsRun.contains(a.stopReason))) flush();
        answer.add(m);
      case 'toolResult':
        answer.add(m);
      case 'user':
        flush();
        items.add(UserView(m));
      case 'bashExecution':
        flush();
        items.add(NoteView('Ran `${m.command}`', output: m.text));
      default:
        flush();
        if (m.text.isNotEmpty) items.add(NoteView(m.text, line: m.role == dividerRole));
    }
  }
  final live = t.live;
  if (live != null) answer.add(live);
  flush(live: live != null || (t.running && answer.isNotEmpty));
  return items;
}

AnswerView _answer(List<Msg> msgs, Transcript t, {required bool live, DateTime? resetsAt}) {
  final results = {for (final m in msgs.where((m) => m.role == 'toolResult')) m.toolCallId: m};
  final calls = <(String, Json)>[];
  final rows = <ToolRow>[];
  for (final b in msgs.expand((m) => m.toolCalls)) {
    calls.add((b.toolName, b.args));
    final run = t.tools[b.toolCallId];
    final took = run?.started != null && run?.ended != null ? run!.ended!.difference(run.started!).inMilliseconds : null;
    rows.add(ToolRow(toolLabel(b.toolName, b.args), _state(b.toolCallId, results, t),
        output: results[b.toolCallId]?.resultText ?? '',
        images: results[b.toolCallId]?.images ?? const [],
        // At least a second, as the web UI rounds it.
        seconds: took == null ? null : (took / 1000).round().clamp(1, 1 << 31)));
  }
  final assistants = msgs.where((m) => m.role == 'assistant');
  final last = assistants.isEmpty ? null : assistants.last;
  // The last message that names its model: the others of a turn are
  // the same model's steps between tool calls.
  final writer = assistants.where((m) => m.model.isNotEmpty).lastOrNull;
  return AnswerView(
    text: assistants.map((m) => m.text).where((s) => s.trim().isNotEmpty).join('\n\n'),
    thinking: assistants.map((m) => m.thinking).where((s) => s.isNotEmpty).join('\n\n'),
    tools: rows,
    summary: toolSummary(calls),
    entries: {for (final m in msgs) if (m.entryId.isNotEmpty) m.entryId},
    model: writer?.modelId ?? '',
    modelName: writer?.model ?? '',
    stats: AnswerStats.ofAnswer([for (final m in assistants) ?m.stats]),
    error: last?.stopReason == 'error'
        ? budgetWithReset(last!.errorMessage.isEmpty ? 'The model failed' : last.errorMessage, resetsAt)
        : '',
    stopped: last?.stopReason == 'aborted',
    live: live,
    images: [for (final r in rows) ...r.images],
    files: _distinctFiles(msgs),
  );
}

/// The files the answer's tool results name, in order, each path once.
List<ToolFile> _distinctFiles(List<Msg> msgs) {
  final seen = <String>{};
  return [
    for (final m in msgs.where((m) => m.role == 'toolResult' && !m.isError))
      for (final f in m.files)
        if (seen.add(f.path)) f,
  ];
}

ToolState _state(String id, Map<String, Msg> results, Transcript t) {
  final result = results[id];
  if (result != null) return result.isError ? ToolState.failed : ToolState.done;
  final run = t.tools[id];
  if (run == null) return t.running ? ToolState.running : ToolState.done;
  if (run.failed) return ToolState.failed;
  return run.done ? ToolState.done : ToolState.running;
}
