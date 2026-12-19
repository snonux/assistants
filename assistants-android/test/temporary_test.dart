/// Temporary chats (API level 4; docs/API.md, "Temporary chats"),
/// without widgets: the models, the routes and the session.
library;

import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/chat/outbox.dart';
import 'package:assistants/chat/temporary.dart';
import 'package:assistants/models/chat.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/ui/chat/temporary.dart';
import 'package:assistants/ui/chat/temporary_sheet.dart';
import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'session_test.dart' show endpoint;

/// A level 4 server with Ada, its API, and a temporary chat's session.
Future<(FakeServer, FakeChat, ChatSession)> openTemp({bool auto = true}) async {
  final fake = FakeServer()
    ..addBot('b', 'Ada')
    ..autoAnswer = auto;
  fake.info['api'] = 4;
  final api = ApiClient(endpoint, fake);
  final info = await api.createChat('b', temporary: true);
  final session = ChatSession(api: api, botId: 'b', chatId: info.id, temporary: true, expires: info.expires);
  addTearDown(session.dispose);
  session.start();
  await settle();
  return (fake, fake.temps['b']!.single, session);
}

void main() {
  group('what the server says', () {
    test('/api/info: level 4 and whether one can be made now', () {
      final now = ServerInfo.fromJson({'api': 4, 'temporary': true});
      expect([now.level4, now.temporary], [true, true]);
      final off = ServerInfo.fromJson({'api': 4, 'temporary': false});
      expect([off.level4, off.temporary], [true, false]);
      final old = ServerInfo.fromJson({'api': 3});
      expect([old.level4, old.temporary], [false, false]);
      // Why not, in the sentence a create would answer.
      final why = ServerInfo.fromJson({'api': 4, 'temporary': false, 'temporary_reason': 'No scratch space.'});
      expect([why.temporaryReason, off.temporaryReason, now.temporaryReason], ['No scratch space.', '', '']);
    });

    test('GET /api/temporary lists the open ones of all bots; DELETE ends them all', () async {
      final fake = FakeServer()
        ..addBot('a', 'Ada')
        ..addBot('b', 'Bob');
      final api = ApiClient(endpoint, fake);
      expect((await api.temporaryChats()).chats, isEmpty);
      final one = await api.createChat('a', temporary: true);
      await api.createChat('b', temporary: true);
      fake.temps['b']!.single.running = true;
      final list = await api.temporaryChats();
      expect(list.limit, 5);
      expect([for (final c in list.chats) (c.bot, c.botName, c.name, c.running)],
          [('a', 'Ada', 'Temporary chat', false), ('b', 'Bob', 'Temporary chat', true)]);
      expect(list.chats.first.id, one.id);
      expect(list.chats.first.expires, one.expires);
      expect(tempRowEnds(list.chats.last), 'Answering');
      expect(tempRowEnds(list.chats.first, now: one.expires!.subtract(const Duration(minutes: 7))),
          'Ends in 7 min if nothing is said');
      expect([temporaryOpenLabel(1), temporaryOpenLabel(3)], ['1 temporary chat open', '3 temporary chats open']);
      expect(await api.endTemporaryChats(), 2);
      expect((await api.temporaryChats()).chats, isEmpty);
    });

    test('an ended one answers 404 temporary_ended; an unknown id stays not_found', () async {
      final fake = FakeServer()..addBot('b', 'Ada');
      final api = ApiClient(endpoint, fake);
      final temp = await api.createChat('b', temporary: true);
      await fake.endTemp(fake.temps['b']!.single, 'deleted');
      await expectLater(
          api.chatInfo('b', temp.id),
          throwsA(isA<ApiException>()
              .having((e) => e.kind, 'kind', ApiFailure.notFound)
              .having((e) => e.temporaryEnded, 'temporaryEnded', isTrue)
              .having((e) => e.message, 'message', 'This temporary chat has ended.')));
      await expectLater(api.chatInfo('b', 'nope'),
          throwsA(isA<ApiException>().having((e) => e.temporaryEnded, 'temporaryEnded', isFalse)));
    });

    test('a session that did not know the chat was temporary shows its end on temporary_ended', () async {
      final fake = FakeServer()..addBot('b', 'Ada');
      final api = ApiClient(endpoint, fake);
      final temp = await api.createChat('b', temporary: true);
      await fake.endTemp(fake.temps['b']!.single, 'expired');
      final session = ChatSession(api: api, botId: 'b', chatId: temp.id);
      addTearDown(session.dispose);
      final gone = <String>[];
      session.signals.listen((s) {
        if (s is ChatGone) gone.add(s.message);
      });
      session.start();
      await settle();
      expect([session.temporary, session.ended], [true, 'This temporary chat has ended.']);
      expect(gone, isEmpty, reason: 'not "This chat no longer exists."');
    });

    test('a chat: temporary, expires and scheduled_title', () {
      final c = ChatInfo.fromJson({'id': 't1', 'temporary': true, 'expires': '2026-12-19T11:42:07Z'});
      expect(c.temporary, isTrue);
      expect(c.expires, DateTime.utc(2026, 12, 19, 11, 42, 7));
      final kept = ChatInfo.fromJson({'id': 'c1', 'scheduled_by': 's1', 'scheduled_title': 'Morning news'});
      expect([kept.temporary, kept.expires, kept.scheduledTitle], [false, null, 'Morning news']);
    });

    test('a create sends {"temporary":true}; an ordinary one sends no body', () async {
      final fake = FakeServer()..addBot('b', 'Ada');
      final api = ApiClient(endpoint, fake);
      final temp = await api.createChat('b', temporary: true);
      expect(temp.temporary, isTrue);
      expect(temp.expires, isNotNull);
      await api.createChat('b');
      expect(fake.chatCreates, [
        {'temporary': true},
        <String, dynamic>{},
      ]);
      // In no list.
      expect((await api.chats('b')).map((c) => c.id), isNot(contains(temp.id)));
    });

    test('a refused create carries the server\'s code and sentence', () async {
      final fake = FakeServer()..addBot('b', 'Ada');
      final api = ApiClient(endpoint, fake);
      fake.tempError = (429, 'temporary_limit', 'There are already 5 temporary chats. Close one of them first.');
      await expectLater(
          api.createChat('b', temporary: true),
          throwsA(isA<ApiException>()
              .having((e) => e.code, 'code', 'temporary_limit')
              .having((e) => e.message, 'message', 'There are already 5 temporary chats. Close one of them first.')));
    });

    test('an upload for it goes with ?chat=, any other without', () async {
      final fake = FakeServer()..addBot('b', 'Ada');
      final api = ApiClient(endpoint, fake);
      final temp = await api.createChat('b', temporary: true);
      await api.upload('a.txt', [1, 2], 'text/plain', chat: temp.id);
      await api.upload('b.txt', [1, 2], 'text/plain');
      final urls = [for (final r in fake.requests) if (r.$2.path == '/api/uploads') r.$2];
      expect(urls.first.queryParameters, {'chat': temp.id});
      expect(urls.last.hasQuery, isFalse);
      await expectLater(api.upload('c.txt', [1], 'text/plain', chat: 'gone'),
          throwsA(isA<ApiException>().having((e) => e.kind, 'kind', ApiFailure.notFound)));
    });
  });

  group('the session of a temporary chat', () {
    test('takes expires from the opening and from every expires event', () async {
      final (fake, chat, session) = await openTemp();
      expect(session.temporary, isTrue);
      expect(session.expires, chat.expires);
      fake.clock = () => DateTime.utc(2030);
      await session.send('hi');
      await settle();
      expect(session.expires, DateTime.utc(2030, 1, 1, 1));
      expect(session.transcript.messages.map((m) => m.text), ['hi', 'Hello from **the fake**.']);
    });

    for (final reason in ['deleted', 'expired', 'lost']) {
      test('closed "$reason": shows the message and does not reconnect', () async {
        final (fake, chat, session) = await openTemp();
        final gone = <String>[];
        session.signals.listen((s) {
          if (s is ChatGone) gone.add(s.message);
        });
        await fake.endTemp(chat, reason, 'This temporary chat has ended: $reason.');
        await settle();
        expect(session.ended, 'This temporary chat has ended: $reason.');
        expect(session.link, LinkState.gone);
        expect(gone, isEmpty, reason: 'the screen shows the end itself');
        await Future<void>.delayed(const Duration(milliseconds: 100));
        expect(fake.sockets, hasLength(1), reason: 'no reconnect');
      });
    }

    test('a stream that answers 404 is its end, in the server\'s words', () async {
      final fake = FakeServer()..addBot('b', 'Ada');
      fake.tempsEnded.add('t9');
      final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b', chatId: 't9', temporary: true);
      addTearDown(session.dispose);
      session.start();
      await settle();
      expect(session.ended, FakeServer.tempEnded);
      expect(session.link, LinkState.gone);
    });

    test('a 404 of another route ends it too', () async {
      final (_, _, session) = await openTemp();
      session.end('This temporary chat has ended.');
      expect(session.ended, 'This temporary chat has ended.');
      expect(session.isOpen, isFalse);
    });

    test('no server: a message on its way fails in place and is never stranded', () {
      fakeAsync((async) {
        late FakeServer fake;
        late ChatSession session;
        openTemp(auto: false).then((r) => (fake, _, session) = r);
        async.elapse(const Duration(milliseconds: 100));
        final stranded = <Outgoing>[];
        session.onStranded = stranded.addAll;
        fake.silent = true;
        session.send('in flight');
        async.flushMicrotasks();
        expect(session.outbox.single.state, SendState.sending);
        fake.setOffline(true);
        async.elapse(const Duration(seconds: 4));
        expect(session.outbox.single.state, SendState.failed);
        expect(session.outbox.single.error, ChatSession.notQueued);
        expect(stranded, isEmpty, reason: 'nothing for the offline queue');

        // Typed while the link is down: fails at once.
        session.send('typed offline');
        async.flushMicrotasks();
        expect(session.outbox.last.state, SendState.failed);

        // Delete drops one; Retry sends the other once the server is back.
        session.discard(session.outbox.last);
        fake
          ..offline = false
          ..silent = false
          ..autoAnswer = true;
        async.elapse(const Duration(seconds: 20));
        expect(session.isOpen, isTrue);
        session.retry(session.outbox.single);
        async.elapse(const Duration(milliseconds: 100));
        expect(session.outbox, isEmpty);
        expect(session.transcript.messages.first.text, 'in flight');
      });
    });
  });

  group('the list of open temporary chats', () {
    test('keeps, updates and forgets, per bot, and tells its listeners', () {
      final open = TempChats();
      var told = 0;
      open.addListener(() => told++);
      open.keep('ada', 't1', DateTime.utc(2026, 12, 19, 10));
      open.keep('bob', 't2', null);
      open.keep('ada', 't1', DateTime.utc(2026, 12, 19, 11));
      open.keep('ada', 't1', DateTime.utc(2026, 12, 19, 11)); // nothing new
      expect(told, 3);
      expect(open.of('ada').single.expires, DateTime.utc(2026, 12, 19, 11));
      expect([open.has('t2'), open.has('t3')], [true, false]);
      open.forget('t1');
      expect(open.of('ada'), isEmpty);
      open.clear();
      expect(open.has('t2'), isFalse);
    });
  });

  test('the banner\'s time: minutes, hours, the last minute', () {
    final now = DateTime.utc(2026, 12, 19, 10);
    String at(Duration d) => endsIn(now.add(d), now: now);
    expect(at(const Duration(minutes: 59, seconds: 40)), 'in 59 min');
    expect(at(const Duration(minutes: 60)), 'in 1 h');
    expect(at(const Duration(minutes: 125)), 'in 2 h 5 min');
    expect(at(const Duration(seconds: 30)), 'in less than a minute');
    expect(at(const Duration(seconds: -5)), 'in less than a minute');
  });
}
