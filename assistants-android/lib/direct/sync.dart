import '../chat/chat_session.dart';
import '../models/json.dart';
import '../net/api.dart';
import '../storage/store.dart';
import 'database.dart';
import 'keys.dart';

String historyId(String bot, String chat) => 'history:$bot:$chat';

/// The `issue` of a thread whose bot the server no longer has. (Threads of
/// earlier versions may say 'conflict' or 'missing': both are settled by
/// the next run without asking, so they are not looked at.)
const botGone = 'bot';

/// Only a person can say where this thread belongs: it was begun without a
/// bot, or its bot was deleted.
bool needsBot(Json thread) => str(thread, 'bot').isEmpty || str(thread, 'issue') == botGone;

class DirectSync {
  DirectSync(this.keys, {this.storage}) : _store = keys.store ?? SettingsStore(keys.prefs, keys.secrets) {
    _generation = _store.cacheGeneration;
    _store.mirrorHistory = _mirrorHistory;
  }
  final SettingsStore _store;
  late final int _generation;
  final Future<DirectDatabase>? storage;
  final DirectKeys keys;
  ApiClient get api => keys.api;
  late final Future<DirectDatabase> database = storage ?? DirectDatabase.open(keys);

  Future<void> _mirrorHistory(String bot, String chat, String? json) async {
    // Keep an existing archive current even while Direct is off, without
    // creating a database on phones where it was never set up.
    if (!keys.selected || !keys.prefs.containsKey('${keys.prefix}enabled')) return;
    final db = await database;
    final id = historyId(bot, chat);
    if (json == null) return db.remove(id);
    await db.save(id, HistoryCache.decode(json));
  }

  bool get _current => keys.selected && _store.cacheCurrent(_generation);

  Future<void> _cacheImport(String bot, String chat, Json thread, Json turn) async {
    // A receipt confirms only this exchange. The thread's earlier context
    // can include deleted messages, even when the import was successful.
    final local = objects(thread, 'entries');
    final reply = local.indexWhere((e) => e['id'] == turn['id']);
    if (reply < 1 || !_current) return;
    await _store.updateImportedHistory(_generation, bot, chat, (raw) {
      final snapshot = HistoryCache.decode(raw);
      final entries = objects(snapshot, 'entries');
      if (entries.any((e) => e['id'] == turn['id'])) return null;
      final confirmed = [...entries, local[reply - 1], local[reply]];
      return HistoryCache.encode(confirmed, snapshot);
    });
  }

  Future<void> _refreshHistory(String bot, String chat) async {
    final before = _store.readHistory(bot, chat);
    final entries = await api.messages(bot, chat);
    if (!_current) return;
    await _store.updateImportedHistory(_generation, bot, chat, (raw) {
      if (raw != before) return null;
      return HistoryCache.encode(entries, HistoryCache.decode(raw));
    });
  }

  Future<void>? _run;
  String status = '';
  List<Json> threads = [];
  Future<void> reload() async {
    final db = await database;
    final list = <Json>[];
    for (final id in await db.pending()) {
      final j = await db.read(id);
      if (j != null && (objects(j, 'turns').isNotEmpty || j['draft'] != null)) {
        list.add(j);
      }
    }
    threads = list;
  }

  /// Imports what waits. A second caller gets the run in flight: when its
  /// future completes, everything that could be imported is.
  Future<void> run({void Function()? loaded}) =>
      _run ??= _sync(loaded).whenComplete(() => _run = null);

  Future<void> _sync(void Function()? loaded) async {
    if (!keys.enabled || !keys.selected) return;
    try {
      await reload();
      loaded?.call();
      final info = await api.getJson('/api/info');
      status = '';
      if (keys.canPair && flag(info, 'device_pairing') && keys.device.isNotEmpty) {
        try {
          await keys.refresh();
        } on Object {
          status = 'Check device pairing';
        }
      }
      if (!flag(info, 'chat_import')) {
        if (threads.isNotEmpty) status = 'Server upgrade needed to sync';
        return;
      }
      for (final thread in threads) {
        try {
          await sendThread(str(thread, 'id'));
        } on ApiException catch (e) {
          status = e.kind == ApiFailure.busy ? 'Waiting for the server chat' : 'Sync pending';
        }
      }
      await reload();
    } on Object {
      status = 'Sync pending';
    }
  }

  // An import without a receipt may already have committed. Claim the
  // turn in the encrypted store so another worker cannot race it on a peer.
  Future<bool> _claim(DirectDatabase db, String id, Json turn) async {
    var claimed = false;
    await db.change(id, (row) {
      final first = objects(row, 'turns').firstOrNull;
      if (first == null || first['id'] != turn['id']) return;
      final host = api.endpoint.base.toString();
      if (first['awaitingAck'] != null && first['awaitingAck'] != host) {
        status = 'Switch back to confirm an earlier import';
        return;
      }
      first['awaitingAck'] = host;
      claimed = true;
    });
    return claimed;
  }

  Future<void> sendThread(String id) async {
    final db = await database;
    while (keys.selected) {
      final j = await db.read(id);
      if (j == null || needsBot(j)) return;
      final turn = objects(j, 'turns').firstOrNull;
      if (turn == null) return;
      if (turn['awaitingAck'] != null && turn['awaitingAck'] != api.endpoint.base.toString()) {
        status = 'Switch back to confirm an earlier import';
        return;
      }
      final files = await uploadFiles(db, id, turn);
      if (!keys.selected || !await _claim(db, id, turn)) return;
      final ack = await _import(db, id, turn, files.values.toList());
      if (ack == null) return;
      await _imported(db, id, turn, ack);
      for (final f in files.keys) {
        await db.remove('file:$f');
      }
    }
  }

  /// Sends one exchange to the thread's chat and returns the receipt; null
  /// when its bot is gone too.
  ///
  /// Nobody is asked when the chat went on at the server meanwhile: a merge
  /// only appends, with a marker, so nothing is lost and the chat stays the
  /// one the user is in. A chat that was deleted gets a new one, for the
  /// same reason.
  Future<Json?> _import(DirectDatabase db, String id, Json turn, List<String> files) async {
    for (var attempt = 0;; attempt++) {
      final j = (await db.read(id))!;
      final bot = str(j, 'bot'), chat = str(j, 'chat');
      try {
        final reply = await api.send('POST', '/api/bots/$bot/chats/import', json: {
          for (final k in ['id', 'sent', 'finished', 'prompt', 'answer', 'model']) k: turn[k],
          'attachments': files,
          for (final k in ['chat', 'base', 'resolution', 'expected']) k: str(j, k),
        });
        final ack = reply.json;
        if (ack == null || ack['revision'] != turn['id'] || str(ack, 'chat').isEmpty) throw const FormatException();
        return ack;
      } on ApiException catch (e) {
        // A 404 without the server's code is a proxy with no server behind
        // it: that says nothing about the chat.
        final gone = e.status == 404 && e.code.isNotEmpty;
        if (gone && chat.isEmpty) {
          await db.change(id, (row) {
            row['issue'] = botGone;
            objects(row, 'turns').firstOrNull?.remove('awaitingAck');
          });
          return null;
        }
        if (gone) {
          await _asNewChat(db, id);
        } else if (e.code == 'conflict' && attempt < 4) {
          // More than one round: another client may write in between.
          await _merge(db, id, bot, chat);
        } else {
          if (e.status >= 400 && e.status < 500 && e.status != 408) {
            await db.change(id, (row) {
              final first = objects(row, 'turns').firstOrNull;
              if (first?['id'] == turn['id']) first?.remove('awaitingAck');
            });
          }
          rethrow;
        }
      }
    }
  }

  Future<void> _merge(DirectDatabase db, String id, String bot, String chat) async {
    final List<Json> now;
    try {
      now = await api.messages(bot, chat);
    } on ApiException catch (e) {
      if (e.status != 404 || e.code.isEmpty) rethrow;
      return _asNewChat(db, id);
    }
    // An empty chat has no entry to continue from; the server refuses it.
    if (now.isEmpty) return _asNewChat(db, id);
    await db.change(id, (row) {
      row['resolution'] = 'merge';
      row['expected'] = now.last['id'];
    });
  }

  Future<void> _asNewChat(DirectDatabase db, String id) => db.change(id, (row) {
    row['chat'] = '';
    row['base'] = '';
    row.remove('resolution');
    row.remove('expected');
  });

  /// The server has [turn]: the thread goes on from its receipt, and once
  /// nothing waits the offline history is the server's again.
  Future<void> _imported(DirectDatabase db, String id, Json turn, Json ack) async {
    final chat = str(ack, 'chat');
    final before = (await db.read(id))!;
    final bot = str(before, 'bot');
    final last = objects(before, 'turns').length == 1;
    if (objects(before, 'turns').firstOrNull?['id'] != turn['id']) return;
    await _cacheImport(bot, chat, before, turn);
    await db.change(id, (current) {
      final turns = objects(current, 'turns');
      if (turns.firstOrNull?['id'] != turn['id']) return;
      current['turns'] = turns.skip(1).toList();
      current['chat'] = chat;
      current['base'] = ack['revision'];
      if (turns.length == 1 && current['draft'] == null) current.remove('entries');
      for (final k in ['resolution', 'expected', 'issue']) {
        current.remove(k);
      }
    });
    if (!last || !_current) return;
    try {
      await _refreshHistory(bot, chat);
    } on ApiException {
      // The receipt already committed. Keep the phone's cached copy.
    }
  }

  Future<Map<String, String>> uploadFiles(DirectDatabase db, String id, Json turn) async {
    final result = <String, String>{};
    for (final f in objects(turn, 'files')) {
      final local = str(f, 'id');
      var remote = str(f, 'remote');
      if (remote.isEmpty || (f['uploadedAt'] ?? keys.home.toString()) != api.endpoint.base.toString()) {
        final data = await db.bytes('file:$local');
        if (data == null) throw const FormatException();
        remote = (await api.upload(str(f, 'name'), data, str(f, 'mime'))).id;
        await db.change(id, (current) {
          for (final t in objects(current, 'turns').where((t) => t['id'] == turn['id'])) {
            for (final item in objects(t, 'files').where((a) => a['id'] == local)) {
              item['remote'] = remote;
                item['uploadedAt'] = api.endpoint.base.toString();
            }
          }
        });
      }
      result[local] = remote;
    }
    return result;
  }

  Future<List<Json>> history(SettingsStore store, String bot, String? chat) async {
    if (chat == null || !store.cacheAllowed(bot, chat)) return [];
    // Older versions could leave an encrypted copy behind after deletion.
    // Only use what the person would see when opening this chat offline.
    return objects(HistoryCache.decode(store.readHistory(bot, chat)), 'entries');
  }
}
