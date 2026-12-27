/// Sends the offline queue: every chat's messages in order, each one
/// until the server has acknowledged it (not until it is answered).
/// Used by the app in the foreground and by the background worker.
///
/// **Never twice.** A prompt carries its `client_id`, the same for
/// every attempt, and a level 2 server remembers the ids it took for 14
/// days, across restarts (docs/API.md, `prompt`): a repeat is acked
/// again, not run again. So a message whose ack was lost is simply sent
/// again; nothing is looked up in the chat's history, and nothing is
/// left for the person to decide. An `error` with the client_id means
/// the server did not take the prompt. (A level 1 server remembers ids
/// in memory only: there a message can run twice if the server restarts
/// between taking it and its ack reaching the phone. That window is not
/// worth a second code path for a server one release behind.)
library;

import 'dart:async';
import 'dart:convert';
import 'dart:io' show FileSystemException;

import '../models/catalog.dart';
import '../models/json.dart';
import '../net/api.dart';
import '../net/transport.dart';
import 'queue.dart';

/// How long the server gets to open a stream, and to ack a prompt. A
/// chat whose process must be started first may take a while.
const openTimeout = Duration(seconds: 20);
const ackTimeout = Duration(seconds: 45);

/// What one run over the queue did.
class SendReport {
  /// Acknowledged by the server: taken now, or on an earlier attempt
  /// whose ack was lost (the two cannot be told apart, and need not be).
  int sent = 0;
  int refused = 0;

  /// The server could not be reached: the rest waits.
  bool unreachable = false;

  @override
  String toString() => 'sent $sent, refused $refused, unreachable $unreachable';
}

class _Unreachable implements Exception {
  const _Unreachable();
}

class QueueSender {
  QueueSender(this.api, this.queue, {this.current});
  final bool Function()? current;
  final ApiClient api;
  final PendingQueue queue;
  String get _host => api.endpoint.base.toString();
  bool get _current => queue.ownsQueue && current?.call() != false;

  /// One run at a time: a second call gets the first one's result.
  Future<SendReport>? _running;

  Future<SendReport> run() => _running ??= _run().whenComplete(() => _running = null);

  Future<SendReport> _run() async {
    final report = SendReport();
    // The stored queue is the truth: the background job (another
    // isolate) may have sent some of it since this one last looked.
    await queue.reload();
    for (final chat in queue.idsByChat(_host)) {
      if (!_current) break;
      try {
        await _sendChat(chat, report);
      } on _Unreachable {
        // The same server for every chat: the others would fail too.
        report.unreachable = true;
        break;
      }
    }
    queue.setUnreachable(report.unreachable);
    return report;
  }

  /// Throws [_Unreachable]; a refusal marks the message and returns.
  Future<void> _sendChat(List<String> ids, SendReport report) async {
    _Wire? wire;
    try {
      for (final id in ids) {
        final m = queue.byId(id);
        if (m == null) continue;
        if (!_ready(m)) return; // The first that cannot go blocks only its chat.
        try {
          if (m.chat.isEmpty) {
            if (m.creatingOn == _host) return;
            final assigned = await _ensureChat(m, ids);
            if (queue.byId(id) != m) continue;
            if (!assigned || !_ready(m)) return;
          }
          if (m.files.isNotEmpty) {
            await _upload(m);
            if (queue.byId(id) != m) continue;
            if (!_ready(m)) return;
          }
          wire ??= await _open(m);
          if (queue.byId(id) != m) continue;
          if (!_ready(m)) return;
          await queue.update(m, () {
            if (_ready(m)) m.awaitingAck = _host;
          });
          // A resume or an edit can happen even during this last write.
          if (queue.byId(id) != m) continue;
          if (!_ready(m) || m.awaitingAck != _host) return;
          if (!await _prompt(wire, m, report)) return;
        } on ApiException catch (e) {
          if (queue.byId(id) != m) continue;
          if (classify(e) == Failure.unreachable) throw const _Unreachable();
          await queue.refuse(m, e.message);
          report.refused++;
          return;
        } on TimeoutException {
          throw const _Unreachable();
        }
      }
    } finally {
      wire?.close();
    }
  }

  bool _ready(PendingMessage m) =>
      m.state == PendingState.waiting && !m.needsOriginal(_host) && _current;

  /// A new chat is created with its first message, and gets the model
  /// and thinking level that were picked for it (best effort, as when
  /// sending online).
  Future<bool> _ensureChat(PendingMessage m, List<String> ids) async {
    // The screen's POST can finish while we wait, clearing creatingOn.
    final takeover = m.separateDraft ? ids.toSet() : null;
    final chat = await api.createChat(m.bot);
    // The draft can be deleted and replaced even on the same pair.
    final assigned = await queue.assignChat(m.bot, chat.id,
        host: _host,
        takeover: takeover,
        current: () => queue.byId(m.id) == m && m.chat.isEmpty && _ready(m));
    if (!assigned || m.chat != chat.id || !_ready(m)) return false;
    try {
      if (m.model.isNotEmpty) await api.setChatModel(m.bot, chat.id, m.model);
      if (m.thinking.isNotEmpty) await api.setChatThinking(m.bot, chat.id, m.thinking);
    } on ApiException {
      // The chat goes on with the bot's own.
    }
    return true;
  }

  /// Uploads the files that are still on the phone; each id is stored
  /// as soon as it is known, so an interrupted run uploads no file twice.
  Future<void> _upload(PendingMessage m) async {
    for (var i = 0; i < m.files.length; i++) {
      final f = m.files[i];
      if (f.uploaded != null && (f.uploadHost.isEmpty || f.uploadHost == _host)) continue;
      final Attachment uploaded;
      try {
        final bytes = await queue.files.read(f.path);
        if (queue.byId(m.id) != m || !_ready(m)) return;
        uploaded = await api.upload(f.name, bytes, f.mime);
      } on FileSystemException catch (e) {
        throw ApiException(ApiFailure.server, 'The file ${f.name} is no longer on the phone (${e.message})', status: 400);
      }
      if (queue.byId(m.id) != m) return;
      await queue.update(m, () {
        m.files = [...m.files]..[i] = PendingFile(
          name: f.name, mime: f.mime, path: f.path, uploadHost: _host, uploaded: uploaded,
        );
      });
      if (queue.byId(m.id) != m || !_ready(m)) return;
    }
  }

  /// Opens the chat's stream and waits for its history. A stream that
  /// cannot be opened says nothing of why: the chat's info does.
  Future<_Wire> _open(PendingMessage m) async {
    final WireSocket socket;
    try {
      socket = await api.openStream(m.bot, m.chat).timeout(openTimeout);
    } on ApiException {
      await api.chatInfo(m.bot, m.chat); // throws the real reason: gone, refused
      rethrow;
    }
    final wire = _Wire(socket);
    final opening = await wire.next((r) => r['type'] == 'history' || r['type'] == 'resumed', openTimeout);
    if (opening == null) {
      wire.close();
      throw const _Unreachable();
    }
    return wire;
  }

  /// Writes the prompt and waits for its ack; true when the server took
  /// it. Throws [_Unreachable] when no answer comes.
  /// The message stays queued until then: an attempt without an ack is
  /// repeated with the same client_id, which the server takes only once.
  Future<bool> _prompt(_Wire wire, PendingMessage m, SendReport report) async {
    wire.socket.send(jsonEncode({
      'type': 'prompt',
      'client_id': m.id,
      'text': m.text,
      'attachments': [for (final f in m.files) f.uploaded!.id],
      'follow_up': m.followUp,
    }));
    final answer = await wire.next(
        (r) => (r['type'] == 'ack' || r['type'] == 'error') && r['client_id'] == m.id, ackTimeout);
    if (answer == null) throw const _Unreachable();
    if (answer['type'] == 'error') {
      await queue.refuse(m, str(answer, 'message', 'The server refused the message'),
          answered: true, stopped: str(answer, 'code') == 'stopped');
      report.refused++;
      return false;
    }
    report.sent++;
    await queue.remove(m.id);
    return true;
  }
}

/// A stream's records, kept from the first one, so that nothing is
/// missed between connecting and asking.
class _Wire {
  _Wire(this.socket) {
    _sub = socket.messages.listen(_record, onDone: _end, onError: (Object _) => _end());
  }

  final WireSocket socket;
  late final StreamSubscription<String> _sub;
  final _records = <Json>[];
  final _news = StreamController<void>.broadcast();
  bool _closed = false;

  void _record(String text) {
    try {
      final decoded = jsonDecode(text);
      if (decoded is Json) _records.add(decoded);
    } on FormatException {
      return;
    }
    _news.add(null);
  }

  void _end() {
    _closed = true;
    if (!_news.isClosed) _news.add(null);
  }

  /// The first record that fits, from those received and those to
  /// come; null when the stream ends or [timeout] passes first.
  Future<Json?> next(bool Function(Json) fits, Duration timeout) async {
    final deadline = Completer<void>();
    final timer = Timer(timeout, deadline.complete);
    var from = 0;
    try {
      while (true) {
        for (; from < _records.length; from++) {
          if (fits(_records[from])) return _records[from];
        }
        if (_closed || deadline.isCompleted) return null;
        await Future.any([_news.stream.first, deadline.future]);
      }
    } finally {
      timer.cancel();
    }
  }

  /// Nothing here is waited for: the next chat need not wait for a
  /// socket's goodbye, and a cancelled subscription's future does not
  /// complete under the tests' fake clock.
  void close() {
    unawaited(_sub.cancel());
    unawaited(_news.close());
    unawaited(socket.close());
  }
}
