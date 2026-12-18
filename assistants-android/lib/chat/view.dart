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
  const ToolRow(this.label, this.state, {this.memory = false});
  final String label;
  final ToolState state;

  /// A write to the bot's memory.
  final bool memory;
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
    this.error = '',
    this.stopped = false,
    this.live = false,
  });

  /// Markdown of all the turn's assistant texts.
  final String text;
  final String thinking;
  final List<ToolRow> tools;

  /// The collapsed tool line, e.g. "Searched the web · read 2 pages".
  final String summary;

  /// The provider's error, when the answer ended with one.
  final String error;

  /// Stopped by the user before it finished.
  final bool stopped;

  /// Still streaming.
  final bool live;
}

/// A line between messages: a summary of compacted history, an
/// extension's message, a command the user ran.
class NoteView extends ViewItem {
  const NoteView(this.text);
  final String text;
}

List<ViewItem> buildView(Transcript t) {
  final items = <ViewItem>[];
  var answer = <Msg>[];
  void flush({bool live = false}) {
    if (answer.isNotEmpty) items.add(_answer(answer, t, live: live));
    answer = [];
  }

  for (final m in t.messages) {
    switch (m.role) {
      case 'assistant':
      case 'toolResult':
        answer.add(m);
      case 'user':
        flush();
        items.add(UserView(m));
      case 'bashExecution':
        flush();
        items.add(NoteView('Ran `${m.command}`'));
      default:
        flush();
        if (m.text.isNotEmpty) items.add(NoteView(m.text));
    }
  }
  final live = t.live;
  if (live != null) answer.add(live);
  flush(live: live != null || (t.running && answer.isNotEmpty));
  return items;
}

AnswerView _answer(List<Msg> msgs, Transcript t, {required bool live}) {
  final results = {for (final m in msgs.where((m) => m.role == 'toolResult')) m.toolCallId: m};
  final calls = <(String, Json)>[];
  final rows = <ToolRow>[];
  for (final b in msgs.expand((m) => m.toolCalls)) {
    calls.add((b.toolName, b.args));
    final label = toolLabel(b.toolName, b.args);
    rows.add(ToolRow(label, _state(b.toolCallId, results, t), memory: label.startsWith('Remembered')));
  }
  final assistants = msgs.where((m) => m.role == 'assistant');
  final last = assistants.isEmpty ? null : assistants.last;
  return AnswerView(
    text: assistants.map((m) => m.text).where((s) => s.trim().isNotEmpty).join('\n\n'),
    thinking: assistants.map((m) => m.thinking).where((s) => s.isNotEmpty).join('\n\n'),
    tools: rows,
    summary: toolSummary(calls, failed: rows.where((r) => r.state == ToolState.failed).length),
    error: last?.stopReason == 'error' ? (last!.errorMessage.isEmpty ? 'The model failed' : last.errorMessage) : '',
    stopped: last?.stopReason == 'aborted',
    live: live,
  );
}

ToolState _state(String id, Map<String, Msg> results, Transcript t) {
  final result = results[id];
  if (result != null) return result.isError ? ToolState.failed : ToolState.done;
  final run = t.tools[id];
  if (run == null) return t.running ? ToolState.running : ToolState.done;
  if (run.failed) return ToolState.failed;
  return run.done ? ToolState.done : ToolState.running;
}
