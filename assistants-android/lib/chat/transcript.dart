/// The events reducer: one chat's messages and run state, built from the
/// stream's history entries and its live events by the same code, so a
/// chat looks the same whether it was read back or watched as it ran.
///
/// Pure: no sockets, no timers. What the UI must act on (a dialog, a
/// notice, text to put back into the composer) comes back from [apply]
/// as [Effect]s.
library;

import 'package:clock/clock.dart';

import '../models/bot.dart';
import '../models/json.dart';
import 'messages.dart';
import 'phase.dart';

sealed class Effect {
  const Effect();
}

/// A user message reached the chat; the sender's pending bubble can go.
/// [clientId] is the sender's, when it gave one (only its own client can
/// match it; others see it empty or foreign).
class UserArrived extends Effect {
  const UserArrived(this.msg, this.clientId);
  final Msg msg;
  final String clientId;
}

/// Stop removed these queued messages; they go back into the composer.
class QueueCleared extends Effect {
  const QueueCleared(this.texts);
  final List<String> texts;
}

/// The assistant's process died, with what it had not read yet.
class RunDied extends Effect {
  const RunDied(this.message);
  final String message;
}

class Notice extends Effect {
  const Notice(this.message, {this.level = 'info'});
  final String message;
  final String level;
}

/// An extension asks the user something (select, confirm, input, editor).
class DialogRequest extends Effect {
  const DialogRequest({
    required this.id,
    required this.method,
    this.title = '',
    this.message = '',
    this.options = const [],
    this.placeholder = '',
    this.prefill = '',
  });

  final String id;
  final String method;
  final String title;
  final String message;
  final List<String> options;
  final String placeholder;
  final String prefill;
}

/// Another client answered this dialog.
class DialogClosed extends Effect {
  const DialogClosed(this.id);
  final String id;
}

class RunSettled extends Effect {
  const RunSettled();
}

/// A tool call while and after it runs.
class ToolRun {
  ToolRun(this.name, this.args, {this.started});
  final String name;
  final Json args;
  bool done = false;
  bool failed = false;

  /// When it started and ended, as this client watched it; a call read
  /// back from the history has neither.
  final DateTime? started;
  DateTime? ended;
}

/// The status key of the bots' own tools.
const toolStatusKey = 'assistants';

class Transcript {
  /// [now] defaults to package:clock, which widget tests move.
  Transcript({DateTime Function()? now}) : _now = now ?? clock.now;

  final DateTime Function() _now;

  /// Settled messages, oldest first.
  final messages = <Msg>[];

  /// The assistant message streaming in, if any.
  Msg? live;

  /// Tool calls of the live run by id; settled ones are known from their
  /// toolResult messages.
  final tools = <String, ToolRun>{};

  bool running = false;

  /// The chat's context size in tokens: what the newest answer that
  /// says so reports. Null when no answer does (an older server, a new
  /// chat). From the history too, so it is right after reopening.
  int? get contextTokens {
    for (final m in messages.reversed) {
      final tokens = m.stats?.contextTokens;
      if (m.role == 'assistant' && tokens != null) return tokens;
    }
    return null;
  }
  DateTime? runStarted;
  Phase phase = Phase.idle;
  DateTime phaseSince = DateTime.fromMillisecondsSinceEpoch(0);

  /// The model that answers the next message ("provider/id").
  String model = '';

  /// The chat's thinking level when it has one of its own (/thinking,
  /// the chat's menu); empty: the bot's.
  String thinking = '';
  String name = '';

  /// Why the last run died (a fatal error); cleared by the next run.
  String? fatal;

  /// Extension status lines by key (setStatus).
  final statuses = <String, String>{};

  /// What the bots' own tools report while they work (the status key
  /// `assistants`, docs/API.md): "Making a picture…", "Reading source
  /// 7 of 25: example.org". Empty when nothing is reported, and
  /// between tool calls: the server leaves the last line standing until
  /// the next tool or the end of the run, and "Reading source 2 of 25"
  /// would be wrong while the model thinks about what it read.
  /// Nor is it about the next call while the model still writes that.
  String get toolStatus => phase.kind == PhaseKind.tool && phase.written == null ? statuses[toolStatusKey] ?? '' : '';

  /// Whether the newest answer shows the server's daily cap: then
  /// pi's automatic retry is not a provider being busy. An older one
  /// does not hide the retry of a later, different failure.
  bool get hasBudgetError {
    for (final m in messages.reversed) {
      if (m.role == 'user') return false;
      if (m.role == 'assistant') return isBudgetError(m.errorMessage);
    }
    return false;
  }

  void _phase(Phase p) {
    if (p.kind != phase.kind || p.tool != phase.tool || p.seconds != phase.seconds || p.attempt != phase.attempt) {
      phaseSince = _now();
    }
    phase = p;
  }

  /// Replaces everything with the stream's "history" opening.
  void loadHistory(List<Json> entries,
      {bool running = false, String model = '', String thinking = '', String name = '', DateTime? runStarted}) {
    messages
      ..clear()
      ..addAll(entries.map(entryMessage).whereType<Msg>());
    live = null;
    tools.clear();
    statuses.clear();
    fatal = null;
    this.running = running;
    this.runStarted = running ? (runStarted ?? _now()) : null;
    if (model.isNotEmpty) this.model = model;
    if (thinking.isNotEmpty) this.thinking = thinking;
    if (name.isNotEmpty) this.name = name;
    _phase(running ? const Phase(PhaseKind.thinking) : Phase.idle);
  }

  /// Applies one pi or server event (the "event" of a seq record).
  List<Effect> apply(Json ev) {
    switch (str(ev, 'type')) {
      case 'agent_start':
        _start();
      case 'starting':
        _phase(const Phase(PhaseKind.waking));
      case 'message_start':
        _messageStart(obj(ev, 'message'));
      case 'message_update':
        _update(ev);
      case 'message_end':
        return _messageEnd(obj(ev, 'message'), str(ev, 'client_id'));
      case 'tool_execution_start':
        _toolStart(ev);
      case 'tool_execution_end':
        _toolEnd(ev);
      case 'agent_settled':
        return _settle();
      case 'error':
        return _error(ev);
      default:
        return _other(ev);
    }
    return const [];
  }

  /// Events that only change a label or ask the UI for something.
  List<Effect> _other(Json ev) {
    switch (str(ev, 'type')) {
      case 'model_changed':
        model = str(ev, 'model', model);
      case 'user_shell':
        // A command someone ran in a terminal; in the history it is a
        // message of this same shape.
        messages.add(Msg.fromJson(obj(ev, 'message')));
        if (!running) _phase(Phase.idle); // pi may have been started for this alone
      case 'thinking_changed':
        // Every device of the chat gets this, so the note is written
        // here and not where the level was picked.
        final level = str(ev, 'thinking');
        if (level.isEmpty) break;
        thinking = level;
        messages.add(Msg.note('note', thinkingNote(level)));
      case 'session_info_changed':
        name = str(ev, 'name', name);
      case 'queue_cleared':
        return [QueueCleared([...strings(ev, 'steering'), ...strings(ev, 'followUp')])];
      case 'dialog_closed':
        return [DialogClosed(str(ev, 'id'))];
      case 'extension_ui_request':
        return _ui(ev);
      case 'compaction_start':
        _phase(const Phase(PhaseKind.compacting));
      case 'compaction_end':
        messages.add(Msg.note('compaction', 'Earlier messages were summarised to make room.'));
        if (running) _phase(const Phase(PhaseKind.thinking));
      case 'auto_retry_start':
        if (hasBudgetError) {
          _phase(Phase.idle);
          break;
        }
        _phase(Phase(PhaseKind.retrying,
            seconds: (integer(ev, 'delayMs') / 1000).round(),
            attempt: integer(ev, 'attempt', 1),
            attempts: integer(ev, 'maxAttempts', 3)));
      case 'auto_retry_end':
        _phase(hasBudgetError ? Phase.idle : const Phase(PhaseKind.thinking));
    }
    return const [];
  }

  void _start() {
    if (!running) runStarted = _now();
    running = true;
    fatal = null;
    // Keeps "Waking…" or a prefill estimate that came first; anything
    // else is replaced by the generic phase until output arrives.
    if (phase.kind != PhaseKind.waking && phase.kind != PhaseKind.reading) {
      _phase(const Phase(PhaseKind.thinking));
    }
  }

  void _messageStart(Json m) {
    if (str(m, 'role') == 'assistant') live = Msg.fromJson(m);
  }

  List<Effect> _messageEnd(Json m, String clientId) {
    if (m.isEmpty) return const [];
    final msg = Msg.fromJson(m);
    if (msg.role == 'assistant') {
      live = null;
      if (isBudgetError(msg.errorMessage)) _phase(Phase.idle);
      // pi retries a refused request; the same sentence is not a new
      // answer. The last error is what the answer view shows.
      if (msg.stopReason == 'error' && isBudgetError(msg.errorMessage)) {
        for (final old in messages.reversed) {
          if (old.role == 'user') break;
          if (old.role == 'assistant') {
            if (isBudgetError(old.errorMessage)) return const [];
            break;
          }
        }
      }
    }
    messages.add(msg);
    if (msg.role == 'toolResult') _toolResult(msg);
    return msg.role == 'user' ? [UserArrived(msg, clientId)] : const [];
  }

  void _toolResult(Msg msg) {
    final run = tools[msg.toolCallId];
    if (run == null) return;
    run.done = true;
    run.failed = msg.isError;
  }

  /// A delta of the streaming assistant message. When the event carries
  /// the whole partial message, that wins over the deltas.
  void _update(Json ev) {
    final whole = obj(ev, 'message');
    if (str(whole, 'role') == 'assistant') live = Msg.fromJson(whole);
    final msg = live ??= Msg(role: 'assistant', stopReason: 'pending');
    final d = obj(ev, 'assistantMessageEvent');
    final index = integer(d, 'contentIndex');
    final type = str(d, 'type');
    if (type.startsWith('text_')) {
      _textDelta(msg, index, BlockKind.text, d, whole.isEmpty);
      _phase(const Phase(PhaseKind.streaming));
    } else if (type.startsWith('thinking_')) {
      _textDelta(msg, index, BlockKind.thinking, d, whole.isEmpty);
      if (phase.kind != PhaseKind.streaming) _phase(const Phase(PhaseKind.thinking));
    } else if (type.startsWith('toolcall_') && whole.isEmpty) {
      _toolCallDelta(msg, index, d);
    }
  }

  void _textDelta(Msg msg, int index, BlockKind kind, Json d, bool useDeltas) {
    if (!useDeltas) return;
    final block = _blockAt(msg, index, kind);
    final type = str(d, 'type');
    if (type.endsWith('_delta')) block.text += str(d, 'delta');
    if (type.endsWith('_end') && d['content'] is String) block.text = d['content'] as String;
  }

  void _toolCallDelta(Msg msg, int index, Json d) {
    final block = _blockAt(msg, index, BlockKind.toolCall);
    if (str(d, 'type') == 'toolcall_start') _drafted = 0;
    _drafted += str(d, 'delta').length;
    final call = obj(d, 'toolCall');
    block.toolCallId = str(d, 'id', str(call, 'id', block.toolCallId));
    block.toolName = str(d, 'toolName', str(call, 'name', block.toolName));
    if (call.isNotEmpty) block.args = obj(call, 'arguments');
    _phase(Phase(PhaseKind.tool, tool: block.toolName, args: block.args, written: _drafted));
  }

  /// Characters of the tool call that the model is writing now.
  int _drafted = 0;

  /// The block at [index], created (and earlier gaps filled) as needed.
  Block _blockAt(Msg msg, int index, BlockKind kind) {
    while (msg.blocks.length <= index) {
      msg.blocks.add(Block(kind));
    }
    if (msg.blocks[index].kind != kind) msg.blocks[index] = Block(kind);
    return msg.blocks[index];
  }

  void _toolStart(Json ev) {
    final name = str(ev, 'toolName');
    final args = obj(ev, 'args');
    tools[str(ev, 'toolCallId')] = ToolRun(name, args, started: _now());
    _phase(Phase(PhaseKind.tool, tool: name, args: args));
  }

  void _toolEnd(Json ev) {
    final run = tools[str(ev, 'toolCallId')];
    if (run != null) {
      run.done = true;
      run.failed = flag(ev, 'isError');
      run.ended ??= _now();
    }
    _phase(const Phase(PhaseKind.thinking));
  }

  List<Effect> _settle() {
    _endRun();
    return const [RunSettled()];
  }

  /// A fatal error ends the run; the answer in flight is lost. Errors of
  /// a single command come as notices without seq and never reach here.
  List<Effect> _error(Json ev) {
    if (!flag(ev, 'fatal')) return [Notice(_text(ev, 'The assistant reported an error'), level: 'error')];
    _endRun();
    fatal = _text(ev, 'The assistant stopped unexpectedly');
    return [RunDied(fatal!)];
  }

  String _text(Json ev, String fallback) {
    final m = ev['message'];
    return m is String && m.isNotEmpty ? m : fallback;
  }

  /// Keeps a partial answer (stopped, or its process died) as it stands.
  void _endRun() {
    final partial = live;
    if (partial != null && partial.blocks.isNotEmpty) {
      if (partial.stopReason == 'pending' || partial.stopReason.isEmpty) partial.stopReason = 'aborted';
      messages.add(partial);
    }
    live = null;
    for (final t in tools.values) {
      t.done = true;
    }
    running = false;
    runStarted = null;
    statuses.clear();
    _phase(Phase.idle);
  }

  /// The link to a run is given up while it goes on at the server: what was
  /// written so far stays, not marked as stopped by the user.
  void detach() {
    if (live?.stopReason == 'pending' || live?.stopReason == '') live!.stopReason = 'detached';
    _endRun();
  }

  List<Effect> _ui(Json ev) {
    final method = str(ev, 'method');
    switch (method) {
      case 'setStatus':
        _status(str(ev, 'statusKey'), str(ev, 'statusText'));
        return const [];
      case 'notify':
        return [Notice(_text(ev, ''), level: str(ev, 'notifyType', 'info'))];
      case 'select':
      case 'confirm':
      case 'input':
      case 'editor':
        return [_dialog(ev, method)];
    }
    return const [];
  }

  DialogRequest _dialog(Json ev, String method) => DialogRequest(
        id: str(ev, 'id'),
        method: method,
        title: str(ev, 'title'),
        message: _text(ev, ''),
        options: strings(ev, 'options'),
        placeholder: str(ev, 'placeholder'),
        prefill: str(ev, 'prefill'),
      );

  /// The simulated models' pacing becomes "Reading the conversation…",
  /// unless the answer already streams.
  void _status(String key, String text) {
    if (text.isEmpty) {
      statuses.remove(key);
      return;
    }
    statuses[key] = text;
    final seconds = prefillSeconds(text);
    if (seconds != null && phase.kind != PhaseKind.streaming && phase.kind != PhaseKind.tool) {
      _phase(Phase(PhaseKind.reading, seconds: seconds));
    }
  }
}
