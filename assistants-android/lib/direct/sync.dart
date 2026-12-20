import 'dart:convert';

import '../models/json.dart';
import '../net/api.dart';
import '../storage/store.dart';
import 'database.dart';
import 'keys.dart';

String historyId(String bot, String chat) => 'history:$bot:$chat';

class DirectSync {
  DirectSync(this.keys, {this.storage});
  final Future<DirectDatabase>? storage;
  final DirectKeys keys;
  ApiClient get api => keys.api;
  late final Future<DirectDatabase> database = storage ?? DirectDatabase.open(keys);
  bool _running = false;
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

  Future<void> run({void Function()? loaded}) async {
    if (!keys.enabled || _running) return;
    _running = true;
    try {
      await reload();
      loaded?.call();
      final info = await api.getJson('/api/info');
      status = '';
      if (flag(info, 'device_pairing') && keys.device.isNotEmpty) {
        try {
          await keys.refresh();
        } on Object {
          status = 'Check device pairing';
        }
      }
      if (!flag(info, 'chat_import')) {
        status = 'Server upgrade needed to sync';
        return;
      }
      for (final thread in threads) {
        try {
          await sendThread(str(thread, 'id'));
        } on ApiException catch (e) {
          if (e.code == 'conflict' || e.status == 404) {
            await (await database).change(
              str(thread, 'id'),
              (j) => j['issue'] = e.status == 404 ? 'missing' : 'conflict',
            );
          } else {
            status = e.kind == ApiFailure.busy ? 'Waiting for the server chat' : 'Sync pending';
          }
        }
      }
      await reload();
    } on Object {
      status = 'Sync pending';
    } finally {
      _running = false;
    }
  }

  Future<void> sendThread(String id) async {
    final db = await database;
    while (true) {
      final j = await db.read(id);
      if (j == null || str(j, 'issue').isNotEmpty) return;
      final turn = objects(j, 'turns').firstOrNull;
      if (turn == null) return;
      final bot = str(j, 'bot');
      final files = await uploadFiles(db, id, turn);
      final reply = await api.send(
        'POST',
        '/api/bots/$bot/chats/import',
        json: {
          for (final k in ['id', 'sent', 'finished', 'prompt', 'answer', 'model']) k: turn[k],
          'attachments': files.values.toList(),
          for (final k in ['chat', 'base', 'resolution', 'expected']) k: str(j, k),
        },
      );
      final ack = reply.json;
      if (ack == null || ack['revision'] != turn['id'] || str(ack, 'chat').isEmpty) {
        throw const FormatException();
      }
      final chat = str(ack, 'chat');
      final local = objects(j, 'entries');
      if (objects(j, 'turns').length == 1 && local.isNotEmpty) {
        await db.save(historyId(bot, chat), {'entries': local});
      }
      await db.change(id, (current) {
        final turns = objects(current, 'turns');
        if (turns.firstOrNull?['id'] != turn['id']) return;
        current['turns'] = turns.skip(1).toList();
        current['chat'] = ack['chat'];
        current['base'] = ack['revision'];
        if (turns.length == 1 && current['draft'] == null) {
          current.remove('entries');
        }
        current.remove('resolution');
        current.remove('expected');
      });
      for (final f in files.keys) {
        await db.remove('file:$f');
      }
      if (objects(j, 'turns').length == 1) {
        try {
          final entries = await api.messages(bot, chat);
          await db.save(historyId(bot, chat), {'entries': entries});
        } on ApiException {
          // The receipt already committed. Keep the phone's cached copy.
        }
      }
    }
  }

  Future<Map<String, String>> uploadFiles(DirectDatabase db, String id, Json turn) async {
    final result = <String, String>{};
    for (final f in objects(turn, 'files')) {
      final local = str(f, 'id');
      var remote = str(f, 'remote');
      if (remote.isEmpty) {
        final data = await db.bytes('file:$local');
        if (data == null) throw const FormatException();
        remote = (await api.upload(str(f, 'name'), data, str(f, 'mime'))).id;
        await db.change(id, (current) {
          for (final t in objects(current, 'turns').where((t) => t['id'] == turn['id'])) {
            for (final item in objects(t, 'files').where((a) => a['id'] == local)) {
              item['remote'] = remote;
            }
          }
        });
      }
      result[local] = remote;
    }
    return result;
  }

  Future<List<Json>> history(SettingsStore store, String bot, String? chat) async {
    if (chat == null) return [];
    final cached = await (await database).read(historyId(bot, chat));
    final raw = store.readHistory(bot, chat);
    return objects(cached ?? (raw.isEmpty ? <String, dynamic>{} : jsonDecode(raw) as Json), 'entries');
  }
}
