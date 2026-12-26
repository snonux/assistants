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

  /// One run at a time: a second call gets the first one's result.
  Future<SendReport>? _running;

  Future<SendReport> run() => _running ??= _run().whenComplete(() => _running = null);

  Future<SendReport> _run() async {
    final report = SendReport();
    // The stored queue is the truth: the background job (another
    // isolate) may have sent some of it since this one last looked.
    await queue.reload();
    for (final chat in queue.byChat) {
      if (current?.call() == false) break;
      // The first that is not waiting blocks its chat, and only that.
      if (chat.first.state != PendingState.waiting) continue;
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
  Future<void> _sendChat(List<PendingMessage> messages, SendReport report) async {
    final first = messages.first;
    if (first.needsOriginal(_host)) return;
    if (!await _guard(first, report, () => _ensureChat(first))) return;
    _Wire? wire;
    try {
      for (final m in messages) {
        if (m.state != PendingState.waiting || m.needsOriginal(_host) || current?.call() == false) return; // blocks the later ones
        if (!await _guard(m, report, () => _upload(m))) return;
        if (wire == null) {
          final opened = await _guardValue(m, report, () => _open(m));
          if (opened == null) return;
          wire = opened;
        }
        if (!await _prompt(wire, m, report)) return;
      }
    } finally {
      wire?.close();
    }
  }

  /// Runs [step]; false when the server refused it (the message is
  /// marked). Throws [_Unreachable] when it could not be reached.
  Future<bool> _guard(PendingMessage m, SendReport report, Future<void> Function() step) async =>
      await _guardValue(m, report, () async {
        await step();
        return true;
      }) ??
      false;

  Future<T?> _guardValue<T>(PendingMessage m, SendReport report, Future<T> Function() step) async {
    try {
      return await step();
    } on ApiException catch (e) {
      if (classify(e) == Failure.unreachable) throw const _Unreachable();
      await _refuse(m, e.message, report);
      return null;
    } on TimeoutException {
      throw const _Unreachable();
    }
  }

  Future<void> _refuse(PendingMessage m, String why, SendReport report) async {
    m.state = PendingState.refused;
    m.error = why;
    report.refused++;
    await queue.save();
  }

  /// A new chat is created with its first message, and gets the model
  /// and thinking level that were picked for it (best effort, as when
  /// sending online).
  Future<void> _ensureChat(PendingMessage m) async {
    if (m.chat.isNotEmpty) return;
    final chat = await api.createChat(m.bot);
    await queue.assignChat(m.bot, chat.id);
    try {
      if (m.model.isNotEmpty) await api.setChatModel(m.bot, chat.id, m.model);
      if (m.thinking.isNotEmpty) await api.setChatThinking(m.bot, chat.id, m.thinking);
    } on ApiException {
      // The chat goes on with the bot's own.
    }
  }

  /// Uploads the files that are still on the phone; each id is stored
  /// as soon as it is known, so an interrupted run uploads no file twice.
  Future<void> _upload(PendingMessage m) async {
    for (var i = 0; i < m.files.length; i++) {
      final f = m.files[i];
      if (f.uploaded != null && (f.uploadHost.isEmpty || f.uploadHost == _host)) continue;
      final Attachment uploaded;
      try {
        uploaded = await api.upload(f.name, await queue.files.read(f.path), f.mime);
      } on FileSystemException catch (e) {
        throw ApiException(ApiFailure.server, 'The file ${f.name} is no longer on the phone (${e.message})', status: 400);
      }
      m.files = [...m.files]..[i] = PendingFile(
        name: f.name, mime: f.mime, path: f.path, uploadHost: _host, uploaded: uploaded,
      );
      await queue.save();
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
    if (current?.call() == false) return false;
    m.awaitingAck = _host;
    await queue.save();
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
      m.awaitingAck = '';
      // The server did not take it, or took it on an earlier attempt and
      // somebody pressed Stop before the assistant read it.
      if (str(answer, 'code') == 'stopped') await queue.renew(m);
      await _refuse(m, str(answer, 'message', 'The server refused the message'), report);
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
