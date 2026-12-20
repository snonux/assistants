/// A delayed answer belongs to the chat and server that asked for it:
/// it must not write a history or list after sign-out or deletion.
library;

import 'dart:async';
import 'dart:convert';

import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/storage/store.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';

class _SlowMessages extends FakeServer {
  final gate = Completer<void>();
  @override
  Future<HttpReply> request(String method, Uri url, {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    final reply = await super.request(method, url, headers: headers, body: body, onProgress: onProgress);
    if (url.path.endsWith('/messages') || url.path.endsWith('/chats') || url.path == '/api/bots') await gate.future;
    return reply;
  }
}

void main() {
  for (final (label, token, proxy, missing) in [
    ('token refusal', 'invalid', null, false),
    ('proxy refusal', 'tok', 'proxy-user', false),
    ('missing chat', 'tok', null, true),
  ]) {
    test('$label ends the link and evicts history only for a missing chat', () async {
      SharedPreferences.setMockInitialValues({});
      final store = SettingsStore(await SharedPreferences.getInstance(), MemorySecrets());
      const history = '{"entries":[{"id":"e","type":"message","message":{"role":"assistant","content":"Kept"}}]}';
      const chats = '[{"id":"c","name":"Trip","model":"m"}]';
      await store.writeHistory('b', 'c', history);
      await store.setChatListCache('b', chats);
      final fake = FakeServer()..addBot('b', 'Ada');
      if (!missing) fake.addChat('b', 'c');
      fake.proxyUser = proxy;
      final session = ChatSession(
        api: ApiClient(Endpoint(Uri.parse('https://h.example/'), token: token), fake),
        botId: 'b', chatId: 'c', cache: store,
      );
      addTearDown(session.dispose);
      session.start();
      await Future<void>.delayed(Duration.zero);
      expect(session.link, LinkState.gone);
      expect(session.error, isNotEmpty);
      expect(fake.sockets, isEmpty);
      expect(store.readHistory('b', 'c'), missing ? isEmpty : history);
      expect(store.chatListCache('b'), missing ? '[]' : chats);
    });
  }

  test('a disposed session cannot write a delayed history', () async {
    SharedPreferences.setMockInitialValues({});
    final store = SettingsStore(await SharedPreferences.getInstance(), MemorySecrets());
    final fake = _SlowMessages()..addBot('b', 'Ada');
    final chat = fake.addChat('b', 'c');
    chat.entries.add({'id': 'e1', 'type': 'message', 'message': {'role': 'assistant', 'content': 'old'}});
    final session = ChatSession(
      api: ApiClient(Endpoint(Uri.parse('https://h.example/'), token: 'tok'), fake),
      botId: 'b', chatId: 'c', cache: store,
    );
    session.start();
    // The stream's history already wrote once. The next idle cache
    // refresh is the one whose answer is held here.
    await Future<void>.delayed(Duration.zero);
    expect(store.readHistory('b', 'c'), isNotEmpty);
    await store.dropHistory('b', 'c');
    session.send('again');
    await Future<void>.delayed(const Duration(milliseconds: 600));
    expect(fake.requests.where((r) => r.$2.path.endsWith('/messages')), isNotEmpty);
    session.dispose();
    fake.gate.complete();
    await Future<void>.delayed(Duration.zero);
    expect(store.readHistory('b', 'c'), isEmpty);
  });

  test('a deleted chat cannot be restored by a late history response', () async {
    SharedPreferences.setMockInitialValues({});
    final store = SettingsStore(await SharedPreferences.getInstance(), MemorySecrets());
    final fake = _SlowMessages()..addBot('b', 'Ada');
    final chat = fake.addChat('b', 'c');
    chat.entries.add({'id': 'e1', 'type': 'message', 'message': {'role': 'assistant', 'content': 'old'}});
    final session = ChatSession(
      api: ApiClient(Endpoint(Uri.parse('https://h.example/'), token: 'tok'), fake),
      botId: 'b', chatId: 'c', cache: store,
    );
    session.start();
    await Future<void>.delayed(Duration.zero);
    await store.dropHistory('b', 'c');
    session.send('again');
    await Future<void>.delayed(const Duration(milliseconds: 600));
    await store.forgetChat('b', 'c');
    fake.gate.complete();
    await Future<void>.delayed(Duration.zero);
    expect(store.readHistory('b', 'c'), isEmpty);
    session.dispose();
  });

  test('a deleted chat cannot return in a delayed chat list', () async {
    SharedPreferences.setMockInitialValues({});
    final store = SettingsStore(await SharedPreferences.getInstance(), MemorySecrets());
    final raw = jsonEncode([
      {'id': 'c', 'name': 'Trip', 'model': 'm'},
    ]);
    final pending = store.setChatListCache('b', raw);
    await store.dropCachedChat('b', 'c');
    await pending;
    expect(store.chatListCache('b'), isNot(contains('Trip')));
    await store.setChatListCache('b', raw);
    expect(store.chatListCache('b'), isNot(contains('Trip')));
    // Undo allows the same chat to be cached again.
    store.restoreChat('b', 'c');
    await store.setChatListCache('b', raw);
    expect(store.chatListCache('b'), contains('Trip'));
  });

  test('a deleted bot cannot return in a delayed bot list', () async {
    SharedPreferences.setMockInitialValues({});
    final store = SettingsStore(await SharedPreferences.getInstance(), MemorySecrets());
    final raw = jsonEncode([
      {'id': 'b', 'name': 'Old bot', 'persona': '', 'model': 'm'},
    ]);
    await store.forgetBot('b');
    await store.setBotsCache(raw);
    expect(store.botsCache(), isNot(contains('Old bot')));
  });
}
