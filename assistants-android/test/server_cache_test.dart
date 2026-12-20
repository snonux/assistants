/// Offline caches belong to one server: changing the address must not
/// show the previous server's bots and chats, online or cold offline.
library;

import 'dart:async';
import 'dart:convert';

import 'package:assistants/net/transport.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';


void main() {
  for (final signOut in [false, true]) {
    testWidgets('push cleanup uses the old server when ${signOut ? 'signing out' : 'switching servers'}', (tester) async {
      final old = const ServerSettings(url: 'https://old.example.org/', token: 'old-token');
      final next = const ServerSettings(url: 'https://new.example.org/', token: 'new-token');
      var enabled = true;
      final fake = _PushServer(failDelete: signOut);
      final app = await pumpApp(tester, fake: fake, settings: old, approvalPush: (call) async {
        if (call.method == 'disable') {
          enabled = false;
          return null;
        }
        expect(call.method, 'state');
        return enabled ? {
          'scope': old.endpoint.base.toString(),
          'id': 'old-device',
          'endpoint': 'https://push.example.org/old',
          'p256dh': 'key',
          'auth': 'auth',
        } : <String, Object>{};
      });
      final push = app.container.read(approvalPushProvider);
      expect(push.registered, isTrue);
      final registration = old.endpoint.resolve('/api/confirmation-push/old-device');
      expect(fake.pushCalls, [('PUT', registration, old.token)]);
      final server = app.container.read(serverProvider.notifier);
      if (signOut) {
        await server.forget();
      } else {
        await server.save(next);
      }
      await frames(tester);
      expect(fake.pushCalls.skip(1), [('DELETE', registration, old.token)]);
      expect(enabled, isFalse);
      expect(push.registered, isFalse);
      expect(app.container.read(serverProvider)?.url, signOut ? null : next.url);
    });
  }

  testWidgets('a changed server does not expose the old cached bots and chats', (tester) async {
    SharedPreferences.setMockInitialValues({});
    final prefs = await SharedPreferences.getInstance();
    final secrets = MemorySecrets();
    final store = SettingsStore(prefs, secrets);
    await store.save(const ServerSettings(url: 'https://a.example.org/', token: 'a'));
    await store.setBotsCache(jsonEncode([
      {'id': 'old', 'name': 'Old bot', 'persona': '', 'model': 'm', 'skills': <String>[]},
    ]));
    await store.setChatListCache('old', jsonEncode([
      {'id': 'old-chat', 'name': 'Old chat', 'model': 'm'},
    ]));
    await store.writeHistory('old', 'old-chat', jsonEncode([
      {'id': 'e1', 'type': 'message', 'message': {'role': 'assistant', 'content': 'old words'}},
    ]));
    // Saving Settings for another server is not a sign-out, but its
    // data must not be shown through the caches of the first one.
    await store.save(const ServerSettings(url: 'https://b.example.org/', token: 'b'));
    expect(store.botsCache(), isEmpty);
    expect(store.chatListCache('old'), isEmpty);
    expect(store.readHistory('old', 'old-chat'), isEmpty);

    // The same server, spelled differently or with a new password:
    // its offline data is still its own.
    await store.save(const ServerSettings(url: 'https://b.example.org/', token: 'b'));
    await store.setBotsCache('cached');
    await store.setChatListCache('b', 'chats');
    await store.writeHistory('b', 'c', 'history');
    await store.save(const ServerSettings(url: 'https://b.example.org', token: 'new'));
    expect(store.botsCache(), 'cached');
    expect(store.chatListCache('b'), 'chats');
    expect(store.readHistory('b', 'c'), 'history');
  });

  testWidgets('an in-flight old bot list cannot refill the new server cache', (tester) async {
    final slow = _SlowBots()..addBot('ada', 'Ada');
    final app = await pumpApp(tester, fake: slow);
    // The home screen's request is now held before it returns.
    final inFlight = app.container.read(botsProvider.notifier).refresh();
    await tester.pump();
    final before = app.container.read(storeProvider).cacheGeneration;
    expect(app.container.read(storeProvider).botsCache(), isEmpty);
    await app.container.read(serverProvider.notifier).save(const ServerSettings(url: 'https://b.example.org/', token: 'b'));
    expect(app.container.read(storeProvider).cacheGeneration, greaterThan(before), reason: 'the save must see a changed server');
    slow.gate.complete();
    await inFlight;
    await frames(tester, 10);
    expect(app.container.read(storeProvider).cacheGeneration, greaterThan(before));
    expect(app.container.read(storeProvider).botsCache(), isEmpty);
  });

  testWidgets('a malformed record also drops the old queue', (tester) async {
    final app = await pumpApp(tester, configured: false);
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString('server', '{"url":null}');
    await app.container.read(queueProvider).add(bot: 'old', chat: 'old', text: 'old words', id: 'old');
    await app.container.read(serverProvider.notifier).save(const ServerSettings(url: 'https://b.example.org/', token: 'b'));
    expect(app.container.read(queueProvider).isEmpty, isTrue);
  });

  test('a malformed saved server is also a change', () async {
    SharedPreferences.setMockInitialValues({'server': '{"url":null}'});
    final prefs = await SharedPreferences.getInstance();
    final store = SettingsStore(prefs, MemorySecrets());
    await store.setBotsCache('old');
    expect(serverChanged(prefs.getString('server'), 'https://b.example.org'), isTrue);
    await store.save(const ServerSettings(url: 'https://b.example.org/', token: 'b'));
    expect(store.botsCache(), isEmpty);
  });

  test('a failed keystore write does not erase the current server cache', () async {
    SharedPreferences.setMockInitialValues({});
    final prefs = await SharedPreferences.getInstance();
    final store = SettingsStore(prefs, MemorySecrets());
    await store.save(const ServerSettings(url: 'https://a.example.org/', token: 'a'));
    await store.setBotsCache('mine');
    final broken = _BrokenSecrets();
    final failing = SettingsStore(prefs, broken);
    expect(failing.save(const ServerSettings(url: 'https://b.example.org/', token: 'b')), throwsException);
    await Future<void>.delayed(Duration.zero);
    expect(store.botsCache(), 'mine');
  });
}

class _PushServer extends FakeServer {
  _PushServer({required this.failDelete});

  final bool failDelete;
  final pushCalls = <(String, Uri, String?)>[];

  @override
  Future<HttpReply> request(String method, Uri url, {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    if (url.path.startsWith('/api/confirmation-push/')) {
      pushCalls.add((method, url, headers['X-Assistants-Token']));
      return HttpReply(method == 'DELETE' && failDelete ? 500 : 204, []);
    }
    return super.request(method, url, headers: headers, body: body, onProgress: onProgress);
  }
}

class _SlowBots extends FakeServer {
  final gate = Completer<void>();
  @override
  Future<HttpReply> request(String method, Uri url, {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    final reply = await super.request(method, url, headers: headers, body: body, onProgress: onProgress);
    if (url.path == '/api/bots') await gate.future;
    return reply;
  }
}
class _BrokenSecrets extends MemorySecrets {
  @override
  Future<String> read(String key) async => '';
  @override
  Future<void> write(String key, String value) async => throw Exception('keystore is locked');
}
