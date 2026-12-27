import 'dart:async';

import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/chat/outbox.dart';
import 'package:assistants/chat/transcript.dart';
import 'package:assistants/models/catalog.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';

final endpoint = Endpoint(Uri.parse('https://h.example/'), token: 'tok');

(FakeServer, FakeChat, ChatSession) open({bool auto = true}) {
  final fake = FakeServer()
    ..addBot('b', 'Ada')
    ..autoAnswer = auto;
  final chat = fake.addChat('b', 'c');
  final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b', chatId: 'c');
  addTearDown(session.dispose);
  session.start();
  return (fake, chat, session);
}

void main() {
  test('opens with the history and keeps seq and epoch', () async {
    final (fake, chat, session) = open();
    chat.seq = 7;
    await settle();
    expect(session.link, LinkState.live);
    expect([session.seq, session.epoch], [7, 'e1']);
    expect(fake.sockets.single.url.queryParameters, isEmpty);
  });

  test('a sent message is acked, streamed and its bubble replaced by the chat\'s', () async {
    final (fake, _, session) = open();
    await settle();
    await session.send('hi');
    await settle();
    expect(session.outbox, isEmpty);
    expect(session.transcript.messages.map((m) => m.text), ['hi', 'Hello from **the fake**.']);
    final prompt = fake.prompts.single;
    expect(prompt['text'], 'hi');
    expect(prompt['client_id'], matches(RegExp(r'^[0-9a-f-]{36}$')));
  });

  test('a message sent during a run is queued; stop puts it back', () async {
    final (fake, chat, session) = open(auto: false);
    final restored = <String>[];
    session.signals.listen((s) {
      if (s is RestoreText) restored.add(s.text);
    });
    await settle();
    await session.send('first');
    await settle();
    expect(session.transcript.running, isTrue);
    await session.send('second');
    await settle();
    expect(session.outbox.single.state, SendState.queued);
    session.abort();
    await settle();
    expect(session.outbox, isEmpty);
    expect(restored, ['second']);
    expect(chat.running, isFalse);
  });

  test('Stop before the first opening restores the draft without sending it', () async {
    final fake = FakeServer()..addBot('b', 'Ada');
    final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b');
    addTearDown(session.dispose);
    final restored = <String>[];
    session.signals.listen((s) {
      if (s is RestoreText) restored.add(s.text);
    });
    final creating = session.send('first');
    session.abort();
    await creating;
    await settle();
    expect(session.isOpen, isTrue);
    expect(fake.sockets.single.sent, isEmpty);
    expect(session.outbox, isEmpty);
    expect(restored, ['first']);
  });

  test('Stop leaves a transmitted prompt pending until the server answers', () async {
    final (fake, _, session) = open();
    fake.silent = true;
    await settle();
    await session.send('already sent');
    session.abort();
    await settle();
    expect(fake.sockets.single.sent.last['type'], 'abort');
    expect(session.outbox.single.clientId, fake.prompts.single['client_id']);
  });

  test('a draft becomes a chat at the first message', () async {
    final fake = FakeServer()..addBot('b', 'Ada');
    final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b');
    addTearDown(session.dispose);
    session.draftModel = 'ollama-cloud/text-model';
    expect(session.link, LinkState.draft);
    await session.send('hello');
    await settle();
    expect(session.chatId, isNotNull);
    expect(fake.chats['b']!.single.model, 'ollama-cloud/text-model');
    expect(session.transcript.messages.last.text, 'Hello from **the fake**.');
  });

  test('a lost link reconnects with since and epoch and resumes the run', () async {
    final (fake, chat, session) = open(auto: false);
    await settle();
    await session.send('long question');
    await settle();
    fake.answer(chat, 'Part one', settle: false);
    await settle();
    final seen = session.seq;
    await fake.sockets.single.drop();
    // Events the client misses while it is away.
    fake.emit(chat, {
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': 'Part two'}
    });
    await settle(); // the first retry waits 0 s
    expect(fake.sockets, hasLength(2));
    expect(fake.sockets.last.url.queryParameters, {'since': '$seen', 'epoch': 'e1'});
    expect(session.link, LinkState.live);
    expect(session.transcript.live!.text, 'Part two');
    expect(session.transcript.messages.last.text, 'Part one');
  });

  test('a template comes back expanded: the echoed client_id matches, the bubble keeps the typed text', () async {
    final (fake, _, session) = open();
    await settle();
    await session.send('/nutrition');
    await settle();
    expect(session.outbox, isEmpty, reason: 'matched by client_id, not by text');
    final user = session.transcript.messages.firstWhere((m) => m.role == 'user');
    expect(user.text, 'Estimate the calories of the meal in the picture.');
    expect(user.shownText, '/nutrition');
    expect(fake.prompts.single['text'], '/nutrition');
  });

  test('a template with a photo: the arrived message keeps the files that were sent', () async {
    final (fake, _, session) = open();
    await settle();
    const photo = Attachment(id: 'up1', name: 'meal.jpg', kind: 'image');
    await session.send('/nutrition', attachments: [photo]);
    await settle();
    expect(session.outbox, isEmpty);
    final user = session.transcript.messages.firstWhere((m) => m.role == 'user');
    expect(user.text, contains('[Attached files: - '), reason: 'the server did not split the note');
    expect(user.shownText, '/nutrition');
    expect(user.attachments, [photo]);
    expect(fake.prompts.single['attachments'], ['up1']);
  });

  test('the server\'s own list of files wins over the sender\'s', () async {
    final (fake, _, session) = open();
    fake.splitsTemplateNotes = true;
    await settle();
    await session.send('/nutrition', attachments: [const Attachment(id: 'up1', name: 'meal.jpg', kind: 'image')]);
    await settle();
    final user = session.transcript.messages.firstWhere((m) => m.role == 'user');
    expect(user.attachments.single.name, 'file');
    expect(user.shownText, '/nutrition');
  });

  test('the same text from another client does not take this client\'s bubble', () async {
    final (fake, chat, session) = open(auto: false);
    await settle();
    fake.startRun(chat, 'other run');
    await settle();
    await session.send('hi');
    await settle();
    expect(session.outbox.single.state, SendState.queued);
    fake.startRun(chat, 'hi', clientId: 'someone-else');
    await settle();
    expect(session.outbox.single.text, 'hi', reason: 'still waiting for its own echo');
  });

  test('a resume takes the model from the opening', () async {
    final (fake, chat, session) = open();
    await settle();
    await session.send('hi'); // events, so the reconnect has a seq to resume from
    await settle();
    await fake.sockets.single.drop();
    chat.model = 'ollama-cloud/text-model'; // changed while away
    await settle();
    expect(fake.sockets.last.url.queryParameters, contains('since'));
    expect(session.transcript.model, 'ollama-cloud/text-model');
  });

  test('a message waits for the connection and goes out with the same client id', () async {
    final (fake, _, session) = open();
    await settle();
    await fake.sockets.single.drop();
    await session.send('while away');
    expect(session.outbox.single.state, SendState.sending);
    await settle();
    final ids = fake.prompts.map((p) => p['client_id']).toSet();
    expect(ids, hasLength(1));
    expect(session.outbox, isEmpty);
  });

  test('reconnect delays back off up to 15 s; silence for a minute counts as lost', () {
    fakeAsync((clock) {
      final fake = FakeServer()..addBot('b', 'Ada');
      fake.addChat('b', 'c');
      fake.offline = true; // every attempt fails
      final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b', chatId: 'c')..start();
      int attempts() => fake.requests.where((r) => r.$1 == 'WS').length;
      clock.flushMicrotasks();
      expect([attempts(), session.link], [1, LinkState.reconnecting]);
      for (final (wait, total) in [(0, 2), (1, 3), (2, 4), (4, 5), (8, 6), (15, 7), (15, 8)]) {
        clock.elapse(Duration(seconds: wait, milliseconds: 1));
        expect(attempts(), total, reason: 'after $wait s');
      }
      fake.offline = false;
      clock.elapse(const Duration(seconds: 15));
      expect(session.link, LinkState.live);
      final before = attempts();
      clock.elapse(heartbeatTimeout + const Duration(seconds: 1));
      expect(attempts(), before + 1, reason: 'a silent link is replaced');
      session.dispose();
    });
  });

  test('a deleted chat stops reconnecting', () async {
    final (fake, _, session) = open();
    await settle();
    fake.sockets.single.push({'type': 'closed', 'reason': 'deleted'});
    await settle();
    expect(session.link, LinkState.gone);
    expect(fake.sockets, hasLength(1));
  });

  test('a command error marks the message failed; retry resends it', () async {
    final (fake, _, session) = open();
    fake.silent = true;
    await settle();
    await session.send('x');
    final id = session.outbox.single.clientId;
    fake.sockets.single.push({'type': 'error', 'client_id': id, 'code': 'spawn_failed', 'message': 'No agent'});
    await settle();
    expect(session.outbox.single.state, SendState.failed);
    expect(session.outbox.single.error, 'No agent');
    session.retry(session.outbox.single);
    await settle();
    expect(fake.prompts.map((p) => p['client_id']), [id, id]);
  });

  test('B-08: a failed model switch on a new chat does not strand its messages', () async {
    final fake = FakeServer()
      ..addBot('b', 'Ada')
      ..modelStatus = 502;
    final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b');
    addTearDown(session.dispose);
    final notices = <String>[];
    session.signals.listen((s) {
      if (s is ShowEffect && s.effect is Notice) notices.add((s.effect as Notice).message);
    });
    session.draftModel = 'ollama-cloud/text-model';
    await session.send('hello');
    await settle();
    expect(fake.prompts.map((p) => p['text']), ['hello'], reason: 'the chat works with the default model');
    expect(session.outbox, isEmpty);
    expect(notices.single, contains('model'));
  });

  test('the 404 of a proxy whose server restarts keeps the chat and tries again', () {
    fakeAsync((async) {
      final (fake, _, session) = open();
      final gone = <String>[];
      session.signals.listen((s) {
        if (s is ChatGone) gone.add(s.message);
      });
      async.flushMicrotasks();
      fake.proxied = true;
      unawaited(fake.sockets.single.drop());
      async.elapse(const Duration(seconds: 5));
      expect([session.link, session.chatId, gone], [LinkState.reconnecting, 'c', isEmpty]);
      fake.proxied = false;
      async.elapse(const Duration(seconds: 30));
      expect(session.link, LinkState.live);
    });
  });

  test('an approved missed run signals the chat it works in', () async {
    final (fake, chat, session) = open();
    final runs = <String>[];
    session.signals.listen((s) {
      if (s is RunStartedIn) runs.add(s.chat);
    });
    await settle();
    fake.emit(chat, {'type': 'run_chat', 'chat': 'c9'});
    await settle();
    expect(runs, ['c9']);
  });

  test('B-09: a chat that does not exist is not retried: the session is gone', () {
    fakeAsync((clock) {
      final fake = FakeServer()..addBot('b', 'Ada');
      final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b', chatId: 'nope')..start();
      final gone = <String>[];
      session.signals.listen((s) {
        if (s is ChatGone) gone.add(s.message);
      });
      clock.elapse(const Duration(minutes: 2));
      expect(fake.requests.where((r) => r.$1 == 'WS'), hasLength(1));
      expect(session.link, LinkState.gone);
      expect(gone.single, 'This chat no longer exists.');
      session.dispose();
    });
  });

  test('B-09: a refused password stops reconnecting and says so', () {
    fakeAsync((clock) {
      final fake = FakeServer()..addBot('b', 'Ada');
      fake.addChat('b', 'c');
      fake.token = 'changed';
      final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b', chatId: 'c')..start();
      clock.elapse(const Duration(minutes: 2));
      expect(fake.requests.where((r) => r.$1 == 'WS'), hasLength(1));
      expect([session.link, session.error], [LinkState.gone, wrongPassword]);
      session.dispose();
    });
  });

  test('B-10: with a run in flight the resume position is not the opening\'s seq', () async {
    final fake = FakeServer()
      ..addBot('b', 'Ada')
      ..autoAnswer = false;
    final chat = fake.addChat('b', 'c')
      ..running = true
      ..seq = 500; // its events are not replayed: the link drops first
    final session = ChatSession(api: ApiClient(endpoint, fake), botId: 'b', chatId: 'c')..start();
    addTearDown(session.dispose);
    await settle();
    expect(session.seq, 0);
    await fake.sockets.single.drop();
    await settle();
    expect(fake.sockets.last.url.queryParameters, {'epoch': 'e1'}, reason: 'no since: the whole replay again');
    expect(chat.running, isTrue);
  });

  test('B-12: Stop pressed while disconnected is sent once the link is back', () async {
    final (fake, chat, session) = open(auto: false);
    await settle();
    await session.send('go');
    await settle();
    expect(chat.running, isTrue);
    fake.offline = true;
    await fake.sockets.single.drop();
    await settle();
    expect(session.link, LinkState.reconnecting);
    session.abort();
    expect(session.stopPending, isTrue);
    fake.offline = false;
    session.reconnectNow();
    await settle();
    expect(chat.running, isFalse, reason: 'the abort went out after the opening');
    expect(session.stopPending, isFalse);
  });

  test('B-13: queue_cleared restores only this client\'s own queued messages, as typed', () async {
    final (fake, chat, session) = open(auto: false);
    final restored = <String>[];
    session.signals.listen((s) {
      if (s is RestoreText) restored.add(s.text);
    });
    await settle();
    await session.send('first');
    await settle();
    // Another client's queued message is cleared: nothing comes back here.
    fake.emit(chat, {'type': 'queue_cleared', 'steering': ['from the browser'], 'followUp': []});
    await settle();
    expect(restored, isEmpty);
    await session.send('/nutrition');
    await settle();
    expect(session.outbox.single.state, SendState.queued);
    fake.emit(chat, {'type': 'queue_cleared', 'steering': ['Estimate the calories of …', 'from the browser'], 'followUp': []});
    await settle();
    expect(restored, ['/nutrition']);
    expect(session.outbox, isEmpty);
  });

  /// Restarts the server (a new epoch) and answers the reconnect with a
  /// history that names the senders, as a current server's does.
  Future<void> restart(FakeServer fake, FakeChat chat, ChatSession session, List<Map<String, Object?>> entries) async {
    fake
      ..epoch = 'e2'
      ..clientIds = true
      ..silent = true;
    chat
      ..running = false
      ..log.clear()
      ..entries.clear()
      ..entries.addAll(entries.cast());
    await fake.sockets.last.drop();
    session.reconnectNow();
    await settle();
  }

  Map<String, Object?> user(String text, [String? id]) => {
        'id': 'e-$text-$id',
        'type': 'message',
        'timestamp': '2026-12-24T10:00:00Z',
        'message': {'role': 'user', 'content': text},
        'client_id': ?id,
      };

  test('after a restart the history says which own messages were read; the others go out again', () async {
    final (fake, chat, session) = open(auto: false);
    await settle();
    await session.send('first');
    await settle();
    await session.send('read');
    await session.send('ok');
    await settle();
    expect(session.outbox.map((o) => o.state), [SendState.queued, SendState.queued]);
    final [read, ok] = [...session.outbox];
    // "ok" was also said before: by the text alone it would be dropped.
    await restart(fake, chat, session, [user('ok'), user('read', read.clientId)]);
    expect(session.outbox, [ok]);
    expect(ok.state, SendState.sending);
    expect(fake.sockets.last.sent.where((m) => m['type'] == 'prompt').map((m) => m['client_id']), [ok.clientId]);
  });

  test('the assistant dies with a queued message: it fails, with Retry', () async {
    final (fake, chat, session) = open(auto: false);
    await settle();
    await session.send('first');
    await settle();
    await session.send('second');
    await settle();
    fake.emit(chat, {'type': 'error', 'fatal': true, 'message': 'The assistant stopped'});
    await settle();
    expect(session.outbox.single.state, SendState.failed);
    expect(session.outbox.single.error, 'The assistant stopped');
  });

  test('a question answered elsewhere is closed after the reconnect', () async {
    final (fake, chat, session) = open(auto: false);
    final closed = <String>[];
    session.signals.listen((s) {
      if (s case ShowEffect(effect: DialogClosed(:final id))) closed.add(id);
    });
    await settle();
    await session.send('first');
    await settle();
    fake.emit(chat, {'type': 'extension_ui_request', 'id': 'q1', 'method': 'confirm', 'title': 'Sure?'});
    await settle();
    await restart(fake, chat, session, const []);
    expect(closed, ['q1']);
  });
}
