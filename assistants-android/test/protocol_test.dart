import 'dart:convert';

import 'package:assistants/chat/outbox.dart';
import 'package:assistants/chat/phase.dart';
import 'package:assistants/chat/memory.dart';
import 'package:assistants/chat/tool_labels.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/net/multipart.dart';
import 'package:assistants/net/server_check.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/ui/budget_line.dart';
import 'package:assistants/ui/chat/command_suggestions.dart';
import 'package:assistants/models/catalog.dart';
import 'package:assistants/ui/format.dart';
import 'package:assistants/ui/navigation.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';

final endpoint = Endpoint(Uri.parse('https://h.example/bots/'), token: 'tok');

/// The fake server answers at the root, without a proxy prefix.
final root = Endpoint(Uri.parse('https://h.example/'), token: 'tok');

void main() {
  group('endpoint', () {
    test('addresses are normalised and validated', () {
      expect(normalizeBaseUrl('bots.example.org').toString(), 'https://bots.example.org/');
      expect(normalizeBaseUrl('http://10.0.0.1:8080/x').toString(), 'http://10.0.0.1:8080/x/');
      expect(validateServerUrl(''), isNotNull);
      expect(validateServerUrl('ftp://x'), contains('https://'));
      expect(validateServerUrl('bots.example.org'), isNull);
    });

    test('paths resolve under a proxy prefix; the stream uses ws(s)', () {
      expect(endpoint.resolve('/api/info').toString(), 'https://h.example/bots/api/info');
      expect(endpoint.resolve('/api/bots/b/search', {'q': 'a b'}).toString(),
          'https://h.example/bots/api/bots/b/search?q=a+b');
      expect(endpoint.socket('/api/x/stream', {'since': '3'}).toString(), 'wss://h.example/bots/api/x/stream?since=3');
    });

    test('the token has its own header, leaving Authorization to the proxy', () {
      final e = Endpoint(Uri.parse('https://h/'), token: 't', username: 'u', password: 'p');
      expect(e.headers, {'X-Assistants-Token': 't', 'Authorization': 'Basic ${base64Encode(utf8.encode('u:p'))}'});
      expect(Endpoint(Uri.parse('https://h/')).headers, isEmpty);
    });
  });

  group('errors', () {
    test('a proxy\'s 401 and the server\'s 401 are told apart', () {
      final proxy = errorOf(const HttpReply(401, [], {'www-authenticate': 'Basic realm="x"'}));
      expect(proxy.kind, ApiFailure.proxyAuth);
      final server = errorOf(HttpReply(401, utf8.encode('{"error":"authentication required","code":"auth"}'),
          {'content-type': 'application/json'}));
      expect([server.kind, server.code], [ApiFailure.tokenAuth, 'auth']);
      // A proxy with another login scheme: no JSON, no basic challenge.
      final other = errorOf(HttpReply(401, utf8.encode('<html>401</html>'), {'www-authenticate': 'Bearer'}));
      expect([other.kind, other.message], [ApiFailure.proxyAuth, contains('asks for no basic auth')]);
    });

    test('codes map to kinds and keep the server\'s text', () {
      final busy = errorOf(HttpReply(409, utf8.encode('{"error":"a run is in flight","code":"busy"}')));
      expect([busy.kind, busy.message, busy.code], [ApiFailure.busy, 'a run is in flight', 'busy']);
      expect(errorOf(const HttpReply(502, [])).message, 'The server answered HTTP 502');
    });
  });

  group('server check', () {
    test('step 1: the proxy refuses the login', () async {
      final fake = FakeServer()..proxyUser = 'me';
      final r = await checkServer(root, fake);
      expect(r.ok, isFalse);
      expect(r.message, contains('reverse proxy refused'));
    });

    test('step 2: the server refuses the token', () async {
      final r = await checkServer(Endpoint(root.base, token: 'wrong'), FakeServer());
      expect(r.message, contains('Wrong password, or too many wrong tries'));
    });

    test('step 3: the API level is compared', () async {
      final r = await checkServer(root, FakeServer()..info['api'] = appApiLevel);
      expect([r.ok, r.message], [true, 'Connected to assistants 0.1.0.']);
      expect(levelMessage(const ServerInfo(api: appApiLevel + 1, version: '0.9.0')), contains('server is newer'));
      expect(levelMessage(const ServerInfo(api: 1)), contains('server is older'));
      expect(levelMessage(const ServerInfo(api: 1)), contains('is hidden'));
    });

    test('an unreachable server says so', () async {
      final r = await checkServer(root, _Unreachable());
      expect(r.message, 'Cannot reach the server (refused)');
    });
  });

  group('labels', () {
    test('tool rows in words', () {
      String row(String name, Map<String, dynamic> args) {
        final l = toolLabel(name, args);
        return '${l.verb}|${l.detail}|${l.group}';
      }

      expect(row('bash', {'command': 'ls -la'}), 'Ran|ls -la|command');
      expect(row('bash', {'command': 'assistants bots search "oat milk"'}), 'Asked the other bots|search "oat milk"|bots');
      expect(row('edit', {'path': 'notes/todo.md'}), 'Edited|notes/todo.md|file');
      expect(row('write', {'path': '/home/agent/bots/x/MEMORY.md'}), 'Remembered|MEMORY.md|memory');
      expect(row('write', {'file_path': 'memory/family.md'}), 'Remembered|family.md|memory');
      expect(row('read', {'path': 'a.txt'}), 'Read|a.txt|file');
      expect(row('grep', {'pattern': 'oat', 'path': '.'}), 'Looked through files|oat|file');
      expect(row('mystery', {}), 'mystery||other');
      final page = toolLabel('web_fetch', {'url': 'https://www.example.org/a?q=1'});
      expect([page.verb, page.detail, page.host, page.url], ['Read', 'example.org/a', 'example.org', 'https://www.example.org/a?q=1']);
      expect(toolLabel('web_fetch', {'url': 'not an address'}).host, '', reason: 'nothing links to it');
      expect(
          toolSummary([
            ('web_search', {}), ('web_search', {}), ('web_fetch', {}), ('read', {}), ('ls', {}),
            ('bash', {'command': 'assistants bots list'}), ('bash', {'command': 'date'}), ('mystery', {}),
          ]),
          'Searched the web 2 times · read 1 page · asked the other bots · used 2 files · ran 1 command · used 1 tool');
      expect(shortUrl('https://example.org/'), 'example.org');
    });

    test('memory paths', () {
      expect(isMemoryPath('MEMORY.md'), isTrue);
      expect(isMemoryPath('memory/x.md'), isTrue);
      expect(isMemoryPath('/home/agent/bots/b/memory/x.md'), isTrue);
      expect(isMemoryPath('notes/memory.md'), isFalse);
    });

    test('prefill estimates', () {
      expect(prefillSeconds('sim | ctx 1K | prefill ~1.5s'), 2);
      expect(prefillSeconds('sim | prefill ~0.2s'), 1);
      expect(prefillSeconds('sim | TTFT 1.6s | 39 tok/s'), isNull);
    });

    test('relative times and compact numbers', () {
      final now = DateTime(2026, 12, 18, 12);
      expect(relativeTime(now.subtract(const Duration(seconds: 20)), now: now), 'now');
      expect(relativeTime(now.subtract(const Duration(minutes: 5)), now: now), '5 min');
      expect(relativeTime(now.subtract(const Duration(hours: 3)), now: now), '3 h');
      expect(relativeTime(DateTime(2026, 12, 17, 20), now: now), 'yesterday');
      expect(relativeTime(DateTime(2026, 12, 1), now: now), '1 Dec');
      expect(relativeTime(DateTime(2025, 12, 1), now: now), '1 Dec 2025');
      expect([compact(212), compact(4100000), compact(30000000), compact(3000)], ['212', '4.1M', '30M', '3k']);
    });

    test('the budget line turns amber at 80 %', () {
      const low = ServerInfo(requests: 10, requestLimit: 100, tokens: 0, tokenLimit: 0);
      const high = ServerInfo(requests: 80, requestLimit: 100);
      expect(BudgetLine.high(low), isFalse);
      expect(BudgetLine.high(high), isTrue);
      expect(BudgetLine.text(low), 'Today: 10 of 100 requests · 0 tokens');
    });
  });

  group('chat helpers', () {
    test('a tap continues a chat active in the last six hours', () {
      final now = DateTime.utc(2026, 12, 18, 12);
      final recent = Bot(id: 'b', name: 'Ada', lastChat: 'c', lastActive: now.subtract(const Duration(hours: 5)));
      final old = Bot(id: 'b', name: 'Ada', lastChat: 'c', lastActive: now.subtract(const Duration(hours: 7)));
      expect(chatToContinue(recent, now: now), 'c');
      expect(chatToContinue(old, now: now), isNull);
      expect(chatToContinue(const Bot(id: 'b', name: 'Ada'), now: now), isNull);
    });

    test('a tap opens an unread answer, however old', () {
      final now = DateTime.utc(2026, 12, 24, 10);
      Bot bot(int hours, {String unreadChat = ''}) => Bot(
          id: 'b', name: 'Ada', lastChat: 'c', lastActive: now.subtract(Duration(hours: hours)), unread: 1, unreadChat: unreadChat);
      expect(chatToContinue(bot(17, unreadChat: 'u'), now: now), 'u');
      expect(chatToContinue(bot(1, unreadChat: 'u'), now: now), 'u');
      expect(chatToContinue(bot(17), now: now), 'c', reason: 'a server that only counts');
    });

    test('bots sort by activity, newest first', () {
      final a = Bot(id: 'a', name: 'A', lastActive: DateTime.utc(2026, 1, 1));
      final b = Bot(id: 'b', name: 'B', lastActive: DateTime.utc(2026, 6, 1));
      final c = Bot(id: 'c', name: 'C', created: DateTime.utc(2026, 3, 1));
      expect(byActivity([a, b, c]).map((x) => x.id), ['b', 'c', 'a']);
      expect(const Bot(id: 'x', name: ' ada').initial, 'A');
    });

    test('client ids are UUIDs', () {
      expect(newClientId(), matches(RegExp(r'^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$')));
    });

    test('an echoed client_id decides; a foreign one matches nothing', () {
      final a = Outgoing('/nutrition')..state = SendState.sent;
      final b = Outgoing('and rain')..state = SendState.queued;
      expect(matchArrived([a, b], 'Estimate the calories of …', clientId: a.clientId), a);
      expect(matchArrived([a, b], 'and rain', clientId: 'another-client'), isNull,
          reason: 'the same text sent from another device is not ours');
    });

    test('without a client_id the text decides, else the oldest started', () {
      final a = Outgoing('/nutrition')..state = SendState.sent;
      final b = Outgoing('and rain')..state = SendState.queued;
      expect(matchArrived([a, b], 'and rain'), b);
      expect(matchArrived([a, b], 'Estimate the calories of …'), a);
      expect(matchArrived([b], 'something else'), b);
      expect(matchArrived([Outgoing('x')..state = SendState.failed], 'y'), isNull);
    });

    test('slash commands match a bare /word', () {
      const all = [CommandInfo(name: 'new'), CommandInfo(name: 'nutrition'), CommandInfo(name: 'remember')];
      List<String> names(String typed) => [for (final s in suggestionsFor(typed, all, const [])) s.insert.trim()];
      expect(names('/n'), ['/new', '/nutrition']);
      expect(names('/nutrition now'), isEmpty);
      expect(names('n'), isEmpty);
    });

    test('topic file names: the web UI\'s rule, refused when invalid, never rewritten', () {
      expect(typedTopic(' Health.md '), 'health');
      expect(topicName.hasMatch('family-2'), isTrue);
      expect(topicName.hasMatch(typedTopic('My Health')), isFalse);
      expect(topicName.hasMatch('../x'), isFalse);
      expect(topicName.hasMatch('-x'), isFalse);
    });

    test('the index gains and loses a topic\'s line by its exact link target', () {
      final line = indexLine('family.md', '');
      expect(line, '- [family](memory/family.md): family');
      final index = withIndexLine('# Index\n- [extended-family](memory/extended-family.md): cousins\n\n', line);
      expect(index, '# Index\n- [extended-family](memory/extended-family.md): cousins\n$line\n');
      expect(withoutIndexLine(index, 'family.md'), '# Index\n- [extended-family](memory/extended-family.md): cousins\n');
      expect(withIndexLine('', line), '$line\n');
      expect(inIndex(index, 'family.md'), isTrue);
      expect(inIndex('see extended-family.md', 'family.md'), isFalse);
    });

    test('the multipart body carries the file under "file"', () {
      final form = MultipartFile('a "b".txt', utf8.encode('hello'), 'text/plain');
      final body = utf8.decode(form.body);
      expect(body, contains('name="file"; filename="a _b_.txt"'));
      expect(body, contains('Content-Type: text/plain\r\n\r\nhello\r\n--${form.boundary}--'));
    });
  });
}

class _Unreachable implements Transport {
  @override
  Future<WireSocket> connect(Uri url, Map<String, String> headers) => throw UnimplementedError();

  @override
  Future<HttpReply> request(String method, Uri url,
          {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) =>
      throw const TransportException('Cannot reach the server (refused)');
}
