/// The offline queue: messages typed while the server could not be
/// reached, kept on the phone until they can be sent.
///
/// The queue is a list in the preferences (as the drafts are), and the
/// files of its messages are copies in the app's private storage. It
/// survives a restart of the app and of the phone. Messages of one chat
/// keep their order: the first of a chat that cannot go blocks the
/// later ones of that chat, and no other chat.
///
/// No Flutter widgets here: the background worker uses the same classes
/// (lib/offline/background.dart).
library;

import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';
import 'package:shared_preferences_platform_interface/types.dart';

import '../chat/outbox.dart';
import '../models/catalog.dart';
import '../models/json.dart';
import '../net/api.dart';
import '../net/transport.dart' show requestTimeout;
import '../storage/preferences_lock.dart';

/// A held message whose screen has not let go of it for this long has
/// lost its app: far longer than a prompt waits for its ack.
const orphanAge = Duration(minutes: 2);

/// Why a request did not work, as far as the queue cares.
enum Failure {
  /// Nothing answered, or something in between did (no network, DNS,
  /// TLS, a timeout, a gateway's 502/503/504): try again later.
  unreachable,

  /// The server itself said no (401, 403, any other 4xx or 5xx of its
  /// own): trying the same again will not help.
  refused,
}

/// Statuses that mean "not now": gateways without a server behind them,
/// a request that timed out, too many requests.
const retryLater = {408, 429, 502, 503, 504};

Failure classify(Object error) {
  if (error is! ApiException) return Failure.unreachable; // a socket that closed, a timeout
  if (error.kind == ApiFailure.network) return Failure.unreachable;
  return retryLater.contains(error.status) ? Failure.unreachable : Failure.refused;
}

/// A file of a queued message: still on the phone ([path]), or on the
/// server already ([uploaded]).
class PendingFile {
  const PendingFile({required this.name, this.mime = '', this.path = '', this.uploadHost = '', this.uploaded});
  final String name;
  final String mime;

  /// Keep local bytes until ack. Upload ids belong to just one backend.
  final String uploadHost;
  final String path;
  final Attachment? uploaded;

  bool get isImage => uploaded?.isImage ?? mime.startsWith('image/');

  Json toJson() => {
        'name': name,
        'mime': mime,
        if (path.isNotEmpty) 'path': path,
        if (uploadHost.isNotEmpty) 'upload_host': uploadHost,
        if (uploaded != null)
          'uploaded': {'id': uploaded!.id, 'name': uploaded!.name, 'kind': uploaded!.kind, 'mime': uploaded!.mime, 'size': uploaded!.size},
      };

  factory PendingFile.fromJson(Json j) => PendingFile(
        name: str(j, 'name'),
        mime: str(j, 'mime'),
        path: str(j, 'path'),
        uploadHost: str(j, 'upload_host'),
        uploaded: j['uploaded'] is Json ? Attachment.fromJson(obj(j, 'uploaded')) : null,
      );
}

enum PendingState {
  /// Waits for the server.
  waiting,

  /// The server refused it for good; [PendingMessage.error] says why.
  refused,

  /// On its way through an open chat, not acknowledged yet: kept here
  /// only so that it survives the app being killed in that moment. The
  /// chat's screen shows it ("Sending…") and removes it on the ack; the
  /// queue's own views leave it out until it is adopted ([PendingQueue.adopt]).
  sending,
}

class PendingMessage {
  PendingMessage({
    String? id,
    required this.bot,
    this.chat = '',
    required this.text,
    this.followUp = false,
    this.files = const [],
    DateTime? created,
    this.state = PendingState.waiting,
    this.error = '',
    this.awaitingAck = '',
    this.creatingOn = '',
    this.draftHost = '',
    this.model = '',
    this.thinking = '',
  })  : id = id ?? newClientId(),
        created = created ?? DateTime.now();

  /// The prompt's client_id: the same for every attempt, so a server
  /// that already took the message acks a resend without running it.
  /// Only [PendingQueue.refuse] changes it, after a Stop.
  String id;
  final String bot;

  /// Empty for a chat that does not exist on the server yet (a new
  /// chat): it is created when the message is sent.
  String chat;

  /// The server where the chat screen still has a creation POST in flight.
  /// A worker on that server must wait, but a secondary can take over.
  String creatingOn;

  /// A server-only upload or receipt ties the rest of the original draft
  /// to that server even after chat creation. Later sends are independent.
  String draftHost;

  /// A failed creation can still have a server-bound draft, separate
  /// from the next new chat for this bot.
  bool get separateDraft => chat.isEmpty && (creatingOn.isNotEmpty || draftHost.isNotEmpty);

  /// As typed, with its command in front ("/nutrition …").
  final String text;
  final bool followUp;
  List<PendingFile> files;
  final DateTime created;
  PendingState state;
  String error;

  // Receipt tables are local to each backend. Only the server that
  // received a prompt can safely acknowledge a repeat after a lost ack.
  String awaitingAck;

  Iterable<String> get _requiredHosts sync* {
    if (draftHost.isNotEmpty) yield draftHost;
    if (awaitingAck.isNotEmpty) yield awaitingAck;
    for (final f in files) {
      if (f.path.isEmpty && f.uploadHost.isNotEmpty) yield f.uploadHost;
    }
  }

  bool needsOriginal(String active) => _requiredHosts.any((host) => host != active);

  // A resume can reload the queue while the sender is awaiting a reply.
  // Keep the object it will update, taking the stored mutable fields.
  void _refresh(PendingMessage stored) {
    chat = stored.chat;
    files = stored.files;
    state = stored.state;
    error = stored.error;
    awaitingAck = stored.awaitingAck;
    creatingOn = stored.creatingOn;
    draftHost = stored.draftHost;
  }

  /// A new chat's model and thinking level, picked before it existed.
  final String model;
  final String thinking;

  /// What groups and orders messages: the chat, or the bot's new chat.
  String get chatKey => chat.isNotEmpty ? chat : 'new:$bot';

  Json toJson() => {
        'id': id,
        'bot': bot,
        'chat': chat,
        'text': text,
        'follow_up': followUp,
        'files': [for (final f in files) f.toJson()],
        'created': created.toUtc().toIso8601String(),
        'state': state.name,
        'error': error,
        if (awaitingAck.isNotEmpty) 'awaiting_ack': awaitingAck,
        if (creatingOn.isNotEmpty) 'creating_on': creatingOn,
        if (draftHost.isNotEmpty) 'draft_host': draftHost,
        'model': model,
        'thinking': thinking,
      };

  factory PendingMessage.fromJson(Json j) => PendingMessage(
        id: str(j, 'id'),
        bot: str(j, 'bot'),
        chat: str(j, 'chat'),
        text: str(j, 'text'),
        followUp: flag(j, 'follow_up'),
        files: objects(j, 'files').map(PendingFile.fromJson).toList(),
        created: time(j, 'created'),
        state: PendingState.values.where((s) => s.name == str(j, 'state')).firstOrNull ?? PendingState.waiting,
        error: str(j, 'error'),
        awaitingAck: str(j, 'awaiting_ack'),
        creatingOn: str(j, 'creating_on'),
        draftHost: str(j, 'draft_host'),
        model: str(j, 'model'),
        thinking: str(j, 'thinking'),
      );
}

/// Where the queue's list is kept. An interface so tests need no
/// preferences plugin.
abstract class QueueStore {
  String read();
  Future<void> write(String json);

  /// Reads what another isolate wrote (the background worker, or the
  /// app while the worker was not looking).
  Future<void> reload();
}

class PrefsQueueStore implements QueueStore {
  PrefsQueueStore(this._prefs, {this.worker = false}) : _value = _prefs.getString(key) ?? '';
  final SharedPreferences _prefs;
  final bool worker;
  static const key = 'offline_queue';
  String _value;

  @override
  String read() => _value;

  @override
  Future<void> write(String json) {
    _value = json;
    return _prefs.setString(key, json);
  }

  @override
  Future<void> reload() async {
    // The worker has its own cache. Its server check and the queue must
    // see the same snapshot, even if the app signed out since adoption.
    if (worker) {
      await _prefs.reload();
      _value = _prefs.getString(key) ?? '';
      return;
    }
    // In the app, replacing the whole cache can lose settings changed
    // while we wait. Read only the queue under its legacy prefix.
    const prefix = 'flutter.';
    const storedKey = '$prefix$key';
    final values = await SharedPreferencesStorePlatform.instance.getAllWithParameters(
      GetAllParameters(filter: PreferencesFilter(prefix: prefix, allowList: {storedKey})),
    );
    _value = values[storedKey] as String? ?? '';
  }
}

class MemoryQueueStore implements QueueStore {
  String value = '';

  @override
  String read() => value;

  @override
  Future<void> write(String json) async => value = json;

  @override
  Future<void> reload() async {}
}

/// The copies of files that wait for an upload.
abstract class QueueFiles {
  /// Keeps [bytes] for the message [id]; returns where.
  Future<String> put(String id, String name, Uint8List bytes);
  Future<Uint8List> read(String path);

  /// Removes everything kept for the message [id].
  Future<void> drop(String id);
}

/// In the app's private storage: `<root>/<message id>/<n>-<name>`.
class DiskQueueFiles implements QueueFiles {
  DiskQueueFiles(this.root);
  final Directory root;

  @override
  Future<String> put(String id, String name, Uint8List bytes) async {
    final dir = Directory('${root.path}/$id');
    await dir.create(recursive: true);
    final safe = name.replaceAll(RegExp(r'[^A-Za-z0-9._ -]'), '_');
    final file = File('${dir.path}/${dir.listSync().length}-$safe');
    await file.writeAsBytes(bytes, flush: true);
    return file.path;
  }

  @override
  Future<Uint8List> read(String path) => File(path).readAsBytes();

  @override
  Future<void> drop(String id) async {
    final dir = Directory('${root.path}/$id');
    if (dir.existsSync()) await dir.delete(recursive: true);
  }
}

class MemoryQueueFiles implements QueueFiles {
  final files = <String, Uint8List>{};

  @override
  Future<String> put(String id, String name, Uint8List bytes) async {
    final path = '$id/${files.length}-$name';
    files[path] = bytes;
    return path;
  }

  @override
  Future<Uint8List> read(String path) async => files[path] ?? (throw FileSystemException('gone', path));

  @override
  Future<void> drop(String id) async => files.removeWhere((path, _) => path.startsWith('$id/'));
}

/// A file as it is handed to the queue: bytes still to upload, or what
/// the server already has.
class QueuedFile {
  const QueuedFile.local(this.name, this.mime, Uint8List this.bytes) : uploaded = null;
  QueuedFile.uploaded(Attachment a)
      : name = a.name,
        mime = a.mime,
        bytes = null,
        uploaded = a;
  final String name;
  final String mime;
  final Uint8List? bytes;
  final Attachment? uploaded;
}

class PendingQueue extends ChangeNotifier {
  PendingQueue(this.store, this.files, {this._ownsQueue, this._activeHost}) {
    _read();
  }

  final QueueStore store;
  final QueueFiles files;
  final bool Function()? _ownsQueue;
  final String? Function()? _activeHost;
  bool get ownsQueue => _ownsQueue?.call() ?? true;
  var _items = <PendingMessage>[];

  /// A clear (sign-out or a new server pair) also abandons uploads and
  /// file copies still on their way into this queue.
  int _generation = 0;
  int get generation => _generation;

  /// The last try to send found no server. Not stored: a fresh start
  /// finds out for itself.
  bool unreachable = false;

  /// A new chat of this bot was created for its queued messages: (bot,
  /// chat). The screen showing that draft opens the chat.
  final created = StreamController<(String, String)>.broadcast();

  /// What the queue shows and sends: everything but the messages a
  /// chat's screen still has on their way ([PendingState.sending]).
  Iterable<PendingMessage> get _queued => _items.where((m) => m.state != PendingState.sending);

  /// Oldest first.
  List<PendingMessage> get items => List.unmodifiable(_queued);
  bool get isEmpty => _queued.isEmpty;
  int get length => _queued.length;

  /// How many are held for a chat's screen; not part of the queue yet.
  int get held => _items.length - length;

  /// Those that a retry would send.
  int get waiting => _items.where((m) => m.state == PendingState.waiting).length;

  List<PendingMessage> forChat(String bot, String chat) {
    final key = chat.isNotEmpty ? chat : 'new:$bot';
    return [for (final m in _queued) if (m.bot == bot && m.chatKey == key) m];
  }

  bool hasBot(String bot) => _queued.any((m) => m.bot == bot);
  bool hasChat(String chat) => _queued.any((m) => m.chat == chat);

  PendingMessage? byId(String id) => _queued.where((m) => m.id == id).firstOrNull;

  Iterable<List<PendingMessage>> _byChat(Iterable<PendingMessage> messages) {
    final chats = <(String, String, String, String), List<PendingMessage>>{};
    for (final m in messages) {
      final key = (m.bot, m.chatKey, m.creatingOn, m.chat.isEmpty ? m.draftHost : '');
      chats.putIfAbsent(key, () => []).add(m);
    }
    return chats.values;
  }

  /// Snapshot the order only. Delete and Edit can take messages out
  /// while the sender waits for an earlier ack.
  List<List<String>> idsByChat(String host) {
    // Before creation even the first text must wait for a later upload.
    return [
      for (final group in _byChat(_queued))
        if (group.first.chat.isNotEmpty || !group.any((m) => m.needsOriginal(host))) [for (final m in group) m.id],
    ];
  }

  void _read() {
    final text = store.read();
    try {
      final list = text.isEmpty ? const <Object?>[] : jsonDecode(text) as List;
      final previous = {for (final m in _items) m.id: m};
      _items = list.whereType<Json>().map((j) {
        final stored = PendingMessage.fromJson(j);
        final existing = previous[stored.id];
        if (existing == null) return stored;
        existing._refresh(stored);
        return existing;
      }).toList();
    } on Object {
      _items = []; // unreadable: nothing can be sent from it
    }
  }

  final _lock = PreferencesLock('assistants.offline_queue.write');

  // Keep file and network waits outside the lock. Only the preferences
  // read, synchronous edit and write need to be serialized.
  Future<bool> _change([bool Function()? edit]) async {
    final changed = await _lock.update(store.reload, (_) async {
      _read();
      // The worker reloads the configured pair along with the queue.
      if (!ownsQueue || edit?.call() != true) return false;
      await store.write(jsonEncode([for (final m in _items) m.toJson()]));
      return true;
    });
    _changed();
    return changed;
  }

  /// Takes what another isolate did to the queue meanwhile.
  Future<void> reload() => _change();

  /// Apply a sender's result only if its message is still queued.
  Future<bool> update(PendingMessage m, void Function() edit) => _change(() {
    if (byId(m.id) != m) return false;
    edit();
    return true;
  });

  /// Queues a message; its local files are copied into the app's storage
  /// first, so they are still there when the picker's are long gone.
  Future<PendingMessage> add({
    String? id,
    required String bot,
    String chat = '',
    required String text,
    bool followUp = false,
    List<QueuedFile> attachments = const [],
    String source = '',
    bool transmitted = false,
    String model = '',
    String thinking = '',
  }) async {
    final started = generation;
    var m = PendingMessage(
        awaitingAck: transmitted ? source : '',
        id: id, bot: bot, chat: chat, text: text, followUp: followUp, model: model, thinking: thinking);
    m.files = [
      for (final f in attachments)
        f.uploaded != null
            ? PendingFile(name: f.name, mime: f.mime, uploadHost: source, uploaded: f.uploaded)
            : PendingFile(name: f.name, mime: f.mime, path: await files.put(m.id, f.name, f.bytes!)),
    ];
    if (started != generation) {
      await files.drop(m.id);
      return m;
    }
    await _change(() {
      // The chat may already be holding this same client_id.
      final known = _items.where((item) => item.id == m.id).firstOrNull;
      if (known == null) {
        _items.add(m);
      } else {
        m = known;
        if (transmitted) m.awaitingAck = source;
        if (m.state == PendingState.sending) m.state = PendingState.waiting;
      }
      return true;
    });
    return m;
  }

  /// Keeps a message that an open chat is sending right now, until its
  /// ack ([release]). Its files are on the server already. Nothing is
  /// shown for it and no retry sends it, unless the app dies first: the
  /// next start (or the background job, after [orphanAge]) adopts it.
  ///
  /// Called again for a message that waited for the link and is written
  /// now ([transmitted]): from here on only [source] may be asked about it.
  Future<void> hold({
    required String id,
    required String bot,
    String chat = '',
    required String text,
    bool followUp = false,
    List<QueuedFile> attachments = const [],
    String source = '',
    bool transmitted = false,
    String model = '',
    String thinking = '',
  }) => _change(() {
    final known = _items.where((m) => m.id == id).firstOrNull;
    if (known != null) {
      if (!transmitted || known.awaitingAck.isNotEmpty) return false;
      known.awaitingAck = source;
      return true;
    }
    _items.add(PendingMessage(
      id: id,
      bot: bot,
      chat: chat,
      creatingOn: chat.isEmpty ? source : '',
      text: text,
      followUp: followUp,
      model: model,
      thinking: thinking,
      awaitingAck: transmitted ? source : '',
      state: PendingState.sending,
      files: [for (final f in attachments) PendingFile(name: f.name, mime: f.mime, uploadHost: source, uploaded: f.uploaded)],
    ));
    return true;
  });

  /// An acknowledgement or refusal releases only the chat's own copy.
  /// Stop also cancels an adopted copy unless the worker already sent it.
  Future<void> release(String id, {bool cancelled = false}) => _change(() {
    final before = _items.length;
    _items.removeWhere((m) => m.id == id && (cancelled ? m.awaitingAck.isEmpty : m.state == PendingState.sending));
    return _items.length != before;
  });

  void _bindDraft(Iterable<PendingMessage> draft, String? chat) {
    final host = draft.expand((m) => m._requiredHosts).firstOrNull ?? '';
    for (final m in draft) {
      m.creatingOn = '';
      m.draftHost = host;
      if (chat != null) m.chat = chat;
    }
  }

  /// Only this screen's ids belong to the new chat, even after adoption.
  /// A secondary may still be creating its own chat or need a retry.
  Future<void> bindHeld(Set<String> ids, String? chat) => _change(() {
    final active = _activeHost?.call();
    final draft = _items.where((m) => ids.contains(m.id) && m.chat.isEmpty).toList();
    if (draft.isEmpty) return false;
    final switched = active != null && draft.first.creatingOn != active && !draft.any((m) => m.needsOriginal(active));
    _bindDraft(draft, switched ? null : chat);
    return true;
  });

  /// Held messages become the queue's own: those named by [ids], or
  /// all (the app just started: no screen holds anything), or those
  /// older than [olderThan] (the background job, which cannot know
  /// whether a screen is alive). True when any was adopted.
  Future<bool> adopt({Set<String>? ids, Duration? olderThan, DateTime? now}) {
    final at = now ?? DateTime.now();
    final limit = olderThan == null ? null : at.subtract(olderThan);
    bool takeHeld() {
      var any = false;
      for (final group in _byChat(_items)) {
        if (ids == null && group.first.creatingOn.isNotEmpty) {
          // A younger upload can tie even the oldest text to its server.
          // Adopt the draft together and allow the full HTTP timeout
          // before releasing its creation, unless the app restarted.
          if (limit != null && group.any((m) => m.created.isAfter(limit))) continue;
          if (limit == null || group.every((m) => !at.isBefore(m.created.add(requestTimeout)))) {
            _bindDraft(group, null);
            any = true;
          }
        }
        for (final m in group) {
          if (ids != null && !ids.contains(m.id)) continue;
          if (limit != null && m.created.isAfter(limit)) continue;
          if (m.state != PendingState.sending) continue;
          m.state = PendingState.waiting;
          any = true;
        }
      }
      return any;
    }

    // At startup the runner checks for waiting messages synchronously.
    // Show them now, then apply the same rule to the fresh list.
    if (ids == null && olderThan == null) takeHeld();
    return _change(takeHeld);
  }

  Future<void> remove(String id) async {
    // Hide immediately from a sender whose listener requested deletion.
    _items.removeWhere((m) => m.id == id);
    final removed = await _change(() {
      _items.removeWhere((m) => m.id == id);
      return true;
    });
    if (removed) await files.drop(id);
  }

  Future<void> clear() async {
    _generation++;
    List<PendingMessage> removed = [];
    await _change(() {
      removed = _items;
      _items = [];
      return true;
    });
    for (final m in removed) {
      await files.drop(m.id);
    }
  }

  /// The server remembers a stopped id. Renew it in the same
  /// write as the refusal so that no reload can see it waiting.
  Future<void> refuse(PendingMessage m, String why, {bool answered = false, bool stopped = false}) async {
    final old = m.id;
    final changed = await update(m, () {
      if (answered) m.awaitingAck = '';
      if (stopped) m.id = newClientId();
      m.state = PendingState.refused;
      m.error = why;
    });
    if (changed && stopped) await files.drop(old);
  }

  /// "Try again": a refused message waits again.
  Future<void> retry(String id) => _change(() {
    for (final m in _items.where((m) => m.id == id)) {
      _again(m);
    }
    return true;
  });

  Future<void> retryAll() => _change(() {
    _queued.forEach(_again);
    return true;
  });

  void _again(PendingMessage m) {
    m.state = PendingState.waiting;
    m.error = '';
  }

  /// A secondary takes over only the draft it started creating, even
  /// when the original POST has finished and cleared creatingOn.
  Future<bool> assignChat(String bot, String chat, {String? host, Set<String>? takeover, bool Function()? current}) async {
    bool belongs(PendingMessage m) =>
        m.bot == bot && m.chat.isEmpty && (takeover?.contains(m.id) ?? !m.separateDraft);

    final assigned = await _change(() {
      // A replacement server can have a new draft for the same bot.
      if (current?.call() == false) return false;
      final draft = _queued.where(belongs);
      if (host != null && draft.any((m) => m.needsOriginal(host))) return false;
      _bindDraft(draft, chat);
      return true;
    });
    if (assigned && !created.isClosed) created.add((bot, chat));
    return assigned;
  }

  void setUnreachable(bool value) {
    if (unreachable == value) return;
    unreachable = value;
    _changed();
  }

  bool _disposed = false;
  void _changed() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    unawaited(created.close());
    super.dispose();
  }
}
