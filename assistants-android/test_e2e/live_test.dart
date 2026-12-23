/// End-to-end test against a running assistants server, over real sockets.
///
///   ASSISTANTS_URL=http://127.0.0.1:18480 ASSISTANTS_TOKEN=(password) flutter test test_e2e
///
/// ASSISTANTS_BASIC_AUTH=user:password adds a reverse proxy's login. The
/// test creates a bot of its own and deletes it again. It asks no model
/// anything (/name is run by the server), so it costs no tokens, unless
/// ASSISTANTS_E2E_MODEL=1 also runs one short prompt (the echoed
/// client_id of a real run).
library;

import 'dart:convert';
import 'dart:io';
import 'dart:math';

import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/changes.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/net/server_check.dart';
import 'package:assistants/net/transport.dart';
import 'package:flutter_test/flutter_test.dart';

Endpoint endpointFromEnv() {
  final env = Platform.environment;
  final url = env['ASSISTANTS_URL'];
  if (url == null) fail('Set ASSISTANTS_URL (and ASSISTANTS_TOKEN) to the server to test against');
  final auth = env['ASSISTANTS_BASIC_AUTH'] ?? '';
  final colon = auth.indexOf(':');
  return Endpoint(
    normalizeBaseUrl(url),
    token: env['ASSISTANTS_TOKEN'] ?? '',
    username: colon < 0 ? '' : auth.substring(0, colon),
    password: colon < 0 ? '' : auth.substring(colon + 1),
  );
}

/// Waits until [condition] holds; fails with [what] after [seconds].
Future<void> until(bool Function() condition, String what, {int seconds = 20}) async {
  final deadline = DateTime.now().add(Duration(seconds: seconds));
  while (!condition()) {
    if (DateTime.now().isAfter(deadline)) fail('Timed out waiting for $what');
    await Future<void>.delayed(const Duration(milliseconds: 100));
  }
}

void main() {
  final endpoint = endpointFromEnv();
  final transport = IoTransport();
  final api = ApiClient(endpoint, transport);

  test('the server check passes', () async {
    final result = await checkServer(endpoint, transport);
    expect(result.ok, isTrue, reason: result.message);
    expect(result.info!.api, greaterThanOrEqualTo(appApiLevel));
  });

  test('a wrong password is told apart from the proxy login', () async {
    final wrong = Endpoint(endpoint.base, token: 'wrong', username: endpoint.username, password: endpoint.password);
    final result = await checkServer(wrong, transport);
    expect(result.message, contains('password is missing or wrong'));
  });

  test('the server says at once that a list has changed', () async {
    final feed = ChangeFeed(api);
    addTearDown(feed.close);
    final seen = <Changes>[];
    feed.stream.listen(seen.add);
    await until(() => seen.isNotEmpty, 'the connection', seconds: 5);
    expect([seen.single.lists, seen.single.group], [true, true]);
    final bot = await api.createBot({'name': 'e2e-changes'});
    addTearDown(() => api.deleteBot(bot.id));
    await until(() => seen.length > 1, 'the new bot', seconds: 3);
    expect(seen[1].lists, isTrue);
  });

  test('bot, upload, memory and a chat over the stream', () async {
    final name = 'e2e-${Random().nextInt(1 << 32).toRadixString(16)}';
    final bot = await api.createBot({'name': name});
    addTearDown(() => api.deleteBot(bot.id));
    expect((await api.bots()).map((b) => b.id), contains(bot.id));

    final upload = await api.upload('note.txt', utf8.encode('hello from the e2e test'), 'text/plain');
    expect([upload.name, upload.kind], ['note.txt', 'text']);

    final v1 = await api.putMemory(bot.id, 'memory/e2e.md', 'remembered', ifVersion: 'new');
    // A server from before memory versions answers without one.
    if (v1.isNotEmpty) {
      await expectLater(
        api.putMemory(bot.id, 'memory/e2e.md', 'again', ifVersion: 'new'),
        throwsA(isA<ApiException>().having(isConflict, 'conflict', isTrue)),
      );
    }
    expect((await api.memory(bot.id)).map((f) => f.name), contains('memory/e2e.md'));
    await api.putMemory(bot.id, 'memory/e2e.md', '');
    expect((await api.memory(bot.id)).map((f) => f.name), isNot(contains('memory/e2e.md')));

    final session = ChatSession(api: api, botId: bot.id);
    addTearDown(session.dispose);
    await session.send('/name e2e check'); // builtin: no model runs
    await until(() => session.link == LinkState.live, 'the stream');
    await until(() => session.outbox.isEmpty, 'the ack');
    await until(() => session.transcript.name == 'e2e check', 'the new name');
    expect(session.epoch, isNotEmpty);
  });

  test('a prompt runs; its user message echoes the client_id', () async {
    final tap = TappedTransport(transport);
    final api = ApiClient(endpoint, tap);
    final bot = await api.createBot({'name': 'e2e-run'});
    addTearDown(() => api.deleteBot(bot.id));
    final session = ChatSession(api: api, botId: bot.id);
    addTearDown(session.dispose);
    await session.send('Answer with the single word: ok');
    final id = session.outbox.single.clientId;
    await until(() => session.outbox.isEmpty, 'the user message', seconds: 60);
    expect(tap.echoed, contains(id));
    await until(() => !session.transcript.running && session.transcript.messages.length >= 2, 'the answer',
        seconds: 120);
  }, skip: Platform.environment['ASSISTANTS_E2E_MODEL'] == '1' ? false : 'set ASSISTANTS_E2E_MODEL=1 to ask a model',
      timeout: const Timeout(Duration(minutes: 3)));
}

/// The real transport, noting the client_ids echoed on user messages:
/// the session's fallback (matching by text) would hide a missing echo.
class TappedTransport implements Transport {
  TappedTransport(this.inner);
  final Transport inner;
  final echoed = <String>[];

  @override
  Future<HttpReply> request(String method, Uri url,
          {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) =>
      inner.request(method, url, headers: headers, body: body, onProgress: onProgress);

  @override
  Future<WireSocket> connect(Uri url, Map<String, String> headers) async =>
      _Tapped(await inner.connect(url, headers), echoed);
}

class _Tapped implements WireSocket {
  _Tapped(this.inner, this.echoed);
  final WireSocket inner;
  final List<String> echoed;

  @override
  Stream<String> get messages => inner.messages.map((text) {
        final rec = jsonDecode(text);
        final ev = rec is Map ? rec['event'] : null;
        if (ev is Map && ev['type'] == 'message_end' && ev['client_id'] is String) {
          echoed.add(ev['client_id'] as String);
        }
        return text;
      });

  @override
  void send(String text) => inner.send(text);

  @override
  Future<void> close() => inner.close();
}
