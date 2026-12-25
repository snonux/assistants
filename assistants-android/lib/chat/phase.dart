/// What a chat is doing while an answer is on its way, for the status
/// line under it.
library;

import '../models/json.dart';

enum PhaseKind { idle, sending, waking, reading, thinking, tool, streaming, compacting, retrying }

class Phase {
  const Phase(this.kind, {this.tool = '', this.args = const {}, this.written, this.seconds = 0, this.attempt = 1, this.attempts = 3});

  static const idle = Phase(PhaseKind.idle);

  final PhaseKind kind;

  /// tool: the tool that runs, and its arguments.
  final String tool;
  final Json args;

  /// tool: how many characters of a call's arguments the model has
  /// written, while it is still writing them; null once the tool runs.
  final int? written;

  /// reading: the simulated prefill's estimate; retrying: the wait.
  final int seconds;

  /// retrying: which try comes next, of how many.
  final int attempt;
  final int attempts;

  /// The status line's text, worded as in the web UI (web/src/stream.ts);
  /// [bot] is not named in any of them today. Empty while the answer streams in, since
  /// the text itself shows progress then.
  String label(String bot) => switch (kind) {
        PhaseKind.idle || PhaseKind.streaming => '',
        PhaseKind.sending => 'Sending…',
        PhaseKind.waking => 'Waking up…',
        PhaseKind.reading => 'Reading the conversation, about $seconds s…',
        PhaseKind.thinking => 'Thinking…',
        PhaseKind.tool => draftPhase(tool, args, written ?? 0),
        PhaseKind.compacting => 'Summarising earlier messages…',
        PhaseKind.retrying => 'The provider is busy. Retry $attempt of $attempts in $seconds s…',
      };
}

/// The status line while a tool runs.
String toolPhase(String name, Json args) {
  switch (name) {
    case 'local_read':
    case 'local_write':
    case 'local_edit':
    case 'local_list':
    case 'local_search':
      return 'Working on laptop files…';
    case 'web_search':
      return 'Searching the web…';
    case 'web_fetch':
      return 'Reading a page…';
    case 'generate_image':
      return 'Making a picture…';
    case 'research_note':
      return 'Taking a note…';
    case 'bash':
      return 'Running a command…';
    case 'read':
    case 'grep':
    case 'find':
    case 'ls':
      return 'Reading files…';
    case 'write':
    case 'edit':
      return isMemoryPath(str(args, 'path')) ? 'Remembering…' : 'Writing…';
  }
  return 'Working…';
}

/// The status line while the model still writes the arguments of a call,
/// [written] characters so far. Those of a report are thousands of
/// characters and take minutes with a slow model, and nothing else is
/// heard from it in that time. The size of a short one is not worth
/// saying; the count goes by the hundred, to be read and not to flicker.
String draftPhase(String name, Json args, int written) =>
    written < 300 ? toolPhase(name, args) : '${toolPhase(name, args)} ${written ~/ 100 * 100} characters';

/// Whether [path] is the bot's memory: MEMORY.md or a file under memory/,
/// relative to the bot's directory or absolute.
bool isMemoryPath(String path) {
  final p = path.replaceAll('\\', '/');
  return p == 'MEMORY.md' ||
      p.endsWith('/MEMORY.md') ||
      p.startsWith('memory/') ||
      p.startsWith('./memory/') ||
      p.contains('/memory/');
}

/// The simulated models report their pacing as a status line, e.g.
/// "sim M5 Max 64GB | ctx 1K | cached 0 | prefill ~24s". The estimate in
/// seconds, or null when the text has none (it changes to a speed report
/// once tokens flow).
int? prefillSeconds(String statusText) {
  final m = RegExp(r'prefill ~\s*([0-9]+(?:\.[0-9]+)?)\s*s').firstMatch(statusText);
  if (m == null) return null;
  final s = double.parse(m.group(1)!).round();
  return s < 1 ? 1 : s;
}
