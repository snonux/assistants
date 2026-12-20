import 'dart:convert';
import 'dart:typed_data';
import 'dart:math' show min;

import 'package:cryptography/cryptography.dart';
import 'package:sqflite/sqflite.dart';

import '../models/json.dart';
import 'keys.dart';

// Keep conversation bodies, attachment names and bytes encrypted even in
// SQLite's journal. Only random ids and the record kind are indexed.
class DirectDatabase {
  DirectDatabase(this.db, this.key);
  final Database db;
  final SecretKey key;
  static final cipher = AesGcm.with256bits();
  static Future<DirectDatabase> open(DirectKeys keys, {DatabaseFactory? factory}) async {
    factory ??= databaseFactory;
    final name = '${keys.prefix}database';
    var encoded = await keys.secrets.read(name);
    if (encoded.isEmpty) {
      final key = await cipher.newSecretKey();
      encoded = base64Encode(await key.extractBytes());
      await keys.secrets.write(name, encoded);
    }
    final db = await factory.openDatabase(
      '${await factory.getDatabasesPath()}/${keys.scope}.db',
      options: OpenDatabaseOptions(
        version: 1,
        onCreate: (db, _) => db.execute(
          'CREATE TABLE records (id TEXT, part INTEGER, pending INTEGER, body BLOB NOT NULL, PRIMARY KEY(id,part))',
        ),
      ),
    );
    return DirectDatabase(db, SecretKey(base64Decode(encoded)));
  }

  Future<void> putBytes(String id, List<int> data, {bool pending = false, DatabaseExecutor? tx}) async {
    final box = await cipher.encrypt(data, secretKey: key, aad: utf8.encode(id));
    // Keep individual rows smaller than Android's cursor window.
    final payload = box.concatenation();
    Future<void> write(DatabaseExecutor t) async {
      await t.delete('records', where: 'id=?', whereArgs: [id]);
      const size = 256 * 1024;
      for (var i = 0; i < payload.length; i += size) {
        await t.insert('records', {
          'id': id,
          'part': i,
          'pending': pending ? 1 : 0,
          'body': Uint8List.sublistView(payload, i, min(i + size, payload.length)),
        });
      }
    }

    if (tx != null) {
      await write(tx);
    } else {
      await db.transaction(write);
    }
  }

  Future<List<int>?> bytes(String id, {DatabaseExecutor? tx}) async {
    final rows = await (tx ?? db).query('records', where: 'id=?', whereArgs: [id], orderBy: 'part');
    if (rows.isEmpty) return null;
    final box = SecretBox.fromConcatenation(
      [for (final row in rows) ...(row['body'] as Uint8List)],
      nonceLength: 12,
      macLength: 16,
    );
    return cipher.decrypt(box, secretKey: key, aad: utf8.encode(id));
  }

  Future<Json?> read(String id, {DatabaseExecutor? tx}) async {
    final data = await bytes(id, tx: tx);
    return data == null ? null : jsonDecode(utf8.decode(data)) as Json;
  }

  Future<void> save(String id, Json data, {DatabaseExecutor? tx}) => putBytes(
    id,
    utf8.encode(jsonEncode(data)),
    tx: tx,
    pending: data['draft'] != null || objects(data, 'turns').isNotEmpty,
  );
  Future<(int, int)> usage() async {
    final row = (await db.rawQuery(
      "SELECT SUM(length(body)) AS bytes, COUNT(DISTINCT CASE WHEN id LIKE 'history:%' THEN id END) AS chats FROM records",
    )).single;
    return (row['chats'] as int, row['bytes'] as int? ?? 0);
  }

  Future<List<String>> pending() async => [
    for (final row in await db.query('records', columns: ['id'], where: "part=0 AND pending=1 AND id LIKE 'thread:%'"))
      row['id'] as String,
  ];
  // The app may finish another answer while WorkManager is uploading one.
  Future<Json> change(String id, void Function(Json) edit) => db.transaction((tx) async {
    final j = await read(id, tx: tx) ?? <String, dynamic>{};
    edit(j);
    await save(id, j, tx: tx);
    return j;
  });
  Future<void> remove(String id) => db.delete('records', where: 'id=?', whereArgs: [id]);
}
