/// Direct mode without SQLite and without OpenRouter, for widget tests.
library;

import 'dart:async';
import 'dart:convert';

import 'package:assistants/direct/database.dart';
import 'package:assistants/direct/keys.dart';
import 'package:assistants/direct/provider.dart';
import 'package:assistants/models/json.dart' show objects;
import 'package:assistants/net/api.dart';
import 'package:assistants/storage/store.dart';

import 'fakes.dart';

/// The encrypted store's records, kept as text so that a test cannot
/// share a map with the code by accident.
class MemoryDirect implements DirectDatabase {
  final records = <String, String>{};
  final files = <String, List<int>>{};
  Completer<void>? holdDraft;

  @override
  Future<Json?> read(String id, {Object? tx}) async =>
      records[id] == null ? null : jsonDecode(records[id]!) as Json;
  @override
  Future<void> save(String id, Json data, {Object? tx}) async {
    if (data['draft'] != null && holdDraft != null) await holdDraft!.future;
    records[id] = jsonEncode(data);
  }
  @override
  Future<Json> change(String id, void Function(Json) edit) async {
    final j = await read(id) ?? <String, dynamic>{};
    edit(j);
    await save(id, j);
    return j;
  }

  @override
  Future<List<String>> pending() async => [
        for (final e in records.entries)
          if (e.key.startsWith('thread:'))
            if (jsonDecode(e.value) as Json case final j when j['draft'] != null || objects(j, 'turns').isNotEmpty) e.key,
      ];
  @override
  Future<void> putBytes(String id, List<int> data, {bool pending = false, Object? tx}) async => files[id] = data;
  @override
  Future<List<int>?> bytes(String id, {Object? tx}) async => files[id];
  @override
  Future<void> remove(String id) async {
    records.remove(id);
    files.remove(id);
  }

  @override
  Future<(int, int)> usage() async => (0, 0);
  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);

  Json get thread => jsonDecode(records.entries.singleWhere((e) => e.key.startsWith('thread:')).value) as Json;
}

/// One request to OpenRouter as the app made it.
typedef Asked = ({String model, List<Json> messages, List<Json> tools});

class FakeRouter extends OpenRouter {
  FakeRouter(this.parts);
  final FakeDirect parts;
  final _closed = Completer<void>();

  @override
  Stream<String> complete(String key, String model, List<Json> messages, {List<Json> tools = const []}) async* {
    parts.asked.add((model: model, messages: messages, tools: tools));
    if (parts.refuse case final status? when tools.isNotEmpty) throw RouterRefused(status);
    yield parts.first;
    if (parts.hold case final hold?) await Future.any([hold.future, _closed.future]);
    if (_closed.isCompleted) throw const FormatException('Interrupted answer');
    if (parts.breaks) throw const FormatException('Interrupted answer');
    yield parts.rest;
  }

  @override
  void close() {
    if (!_closed.isCompleted) _closed.complete();
    super.close();
  }
}

class FakeDirect {
  FakeDirect({this.enabled = true});
  final bool enabled;
  final db = MemoryDirect();
  final asked = <Asked>[];
  String first = 'Direct ', rest = 'answer.';

  /// Refuses requests that offer tools, with this status.
  int? refuse;

  /// The connection ends in the middle of the answer.
  bool breaks = false;

  /// The answer stops after [first] until this completes.
  Completer<void>? hold;

  OpenRouter router() => FakeRouter(this);

  /// What was asked, without the system text and what came before.
  List<String> get prompts => [
        for (final a in asked)
          [for (final p in a.messages.last['content'] as List) (p as Json)['text'] ?? p['type']].join('|'),
      ];

  /// The phone as someone left it who set Direct mode up.
  Future<void> setUp(SettingsStore store, ServerSettings settings, FakeServer server) async {
    server.info['chat_import'] = true;
    final keys = DirectKeys(ApiClient(settings.endpoint, server), store.prefs, store.secrets);
    await keys.manual('fixture-key');
    await store.prefs.setBool('${keys.prefix}enabled', enabled);
  }
}
