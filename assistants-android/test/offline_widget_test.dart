// The offline queue in the app: the fake server is switched off and on
// again under it.
import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:assistants/direct/controller.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/platform/pickers.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/queue_banner.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';

PickedFile photo() => PickedFile('meal.jpg', Uint8List.fromList([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3]), 'image/jpeg');

class _SlowStream extends FakeServer {
  final ready = Completer<void>();

  @override
  Future<WireSocket> connect(Uri url, Map<String, String> headers) async {
    if (!url.path.endsWith('/api/events')) await ready.future;
    return super.connect(url, headers);
  }
}

class _SlowCreate extends FakeServer {
  final ready = Completer<void>();

  @override
  Future<HttpReply> request(String method, Uri url,
      {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    if (method == 'POST' && url.path.endsWith('/chats')) await ready.future;
    return super.request(method, url, headers: headers, body: body, onProgress: onProgress);
  }
}

/// The worker assumes the app died while the chat still waits for its POST.
Future<(App, _SlowCreate, PendingQueue)> _adoptDraft(WidgetTester tester) async {
  final fake = _SlowCreate()..addBot('ada', 'Ada');
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.text('Ada'));
  await sendMessage(tester, 'first');
  final queue = app.container.read(queueProvider);
  final worker = PendingQueue(PrefsQueueStore(await SharedPreferences.getInstance(), worker: true), queue.files);
  addTearDown(worker.dispose);
  await worker.adopt(olderThan: orphanAge, now: DateTime.now().add(orphanAge).add(const Duration(seconds: 1)));
  expect(worker.items.single.text, 'first');
  expect(queue.held, 1);
  return (app, fake, worker);
}

/// The app on Ada's new chat (a draft: nothing on the server yet).
Future<App> openDraft(WidgetTester tester, {Map<String, Object> prefs = const {}}) async {
  final fake = FakeServer()..addBot('ada', 'Ada');
  final app = await pumpApp(tester, fake: fake, prefs: prefs);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// The app on Ada's chat "c1".
Future<App> openExisting(WidgetTester tester) async {
  final fake = FakeServer();
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addChat('ada', 'c1', name: 'Haiku');
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// What the phone has stored: a queue from an earlier run of the app.
Map<String, Object> stored(List<PendingMessage> messages) =>
    {PrefsQueueStore.key: jsonEncode([for (final m in messages) m.toJson()])};

List<String> users(FakeServer fake, String chat) => [
      for (final e in fake.chat('ada', chat)!.entries)
        if ((e['message'] as Map)['role'] == 'user') (((e['message'] as Map)['content'] as List).first as Map)['text'] as String,
    ];

/// Lets the session notice the dead link (its second failed reconnect).
Future<void> noticeOffline(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 1));
  await frames(tester);
  await tester.pump(const Duration(seconds: 2));
  await frames(tester);
}

/// Ends a test that leaves messages waiting: the retry clock runs as
/// long as they do, which a test only notices as a pending timer.
Future<void> finish(App app) => app.container.read(queueProvider).clear();

void main() {
  testWidgets('leaving during chat creation sends the adopted message to the one new chat', (tester) async {
    final fake = _SlowCreate()..addBot('ada', 'Ada');
    final app = await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await sendMessage(tester, 'first');
    final queue = app.container.read(queueProvider);
    expect(queue.held, 1);
    await tester.pageBack();
    await frames(tester, 12);
    expect(find.text('Assistants'), findsOneWidget);
    fake.ready.complete();
    await frames(tester);
    await app.container.read(queueRunnerProvider).resumed();
    await frames(tester);
    expect(fake.chats['ada'], hasLength(1));
    expect(users(fake, 'c1-ada'), ['first']);
    expect(queue.isEmpty, isTrue);
  });

  testWidgets('chat creation leaves other drafts of the same bot alone', (tester) async {
    final (app, fake, worker) = await _adoptDraft(tester);
    final original = worker.items.single.id;
    await tester.pageBack();
    await frames(tester, 12);
    await worker.hold(id: 'other', bot: 'ada', text: 'another screen');
    final queued = await worker.add(bot: 'ada', text: 'waiting');
    fake.ready.complete();
    await frames(tester);
    await worker.adopt();
    expect(worker.byId('other')!.chat, isEmpty);
    expect(worker.byId(queued.id)!.chat, isEmpty);
    expect(worker.byId(original)!.chat, 'c1-ada');
    await finish(app);
  });

  testWidgets('Stop during chat creation cancels an adopted prompt across reload and retry', (tester) async {
    final (app, fake, worker) = await _adoptDraft(tester);
    await tapAndWait(tester, find.text('Stop'));
    await worker.reload();
    expect(worker.items, isEmpty);
    expect(app.container.read(storeProvider).draft('draft:new:ada'), 'first');
    fake.ready.complete();
    await frames(tester);
    await app.container.read(queueRunnerProvider).resumed();
    await frames(tester);
    expect(fake.prompts, isEmpty);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, 'first');
  });

  testWidgets('Stop preserves a worker transmission awaiting ack and an unrelated queued photo', (tester) async {
    final (app, fake, worker) = await _adoptDraft(tester);
    final sent = worker.items.single;
    await worker.update(sent, () => sent.awaitingAck = 'original');
    final other = await worker.add(bot: 'bob', text: 'other', attachments: [
      QueuedFile.local('meal.jpg', 'image/jpeg', Uint8List.fromList([1, 2, 3])),
    ]);
    await tapAndWait(tester, find.text('Stop'));
    await worker.reload();
    expect(worker.byId(sent.id)?.awaitingAck, 'original');
    expect(await worker.files.read(worker.byId(other.id)!.files.single.path), [1, 2, 3]);
    await finish(app);
    fake.ready.complete();
    await frames(tester);
  });

  testWidgets('Stop before opening releases the held copy and restores the message with its photo', (tester) async {
    final fake = _SlowStream()..addBot('ada', 'Ada');
    final app = await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    app.picker.next = [photo()];
    await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
    await tapAndWait(tester, find.text('Pictures'));
    await sendMessage(tester, 'first');
    final queue = app.container.read(queueProvider);
    expect(queue.held, 1);
    await tapAndWait(tester, find.text('Stop'));
    expect(queue.held, 0);
    expect((await SharedPreferences.getInstance()).getString(PrefsQueueStore.key), '[]');
    fake.ready.complete();
    await frames(tester);
    expect(fake.prompts, isEmpty);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, 'first');
    await tapAndWait(tester, find.byTooltip('Send'));
    expect(fake.prompts.single['attachments'], ['up1']);
  });

  testWidgets('stream retries offer Direct mode setup when disabled', (tester) async {
    final app = await openExisting(tester);
    await app.fake.setOffline(true);
    await noticeOffline(tester);
    await tapAndWait(tester, find.text('Set up Direct mode'));
    expect(find.text('Enable Direct mode'), findsOneWidget);
    expect(app.container.read(directProvider)!.keys.enabled, isFalse);
    await finish(app);
  });

  testWidgets('no server at the first message: it waits, with the next one and its photo, and both arrive once in order',
      (tester) async {
    final app = await openDraft(tester);
    app.fake.offline = true;
    await sendMessage(tester, 'first');
    expect(find.text('first'), findsOneWidget);
    expect(find.text('Waiting for the server'), findsOneWidget);
    expect(find.text('Server not reachable · 1 message waiting'), findsOneWidget);
    expect(find.textContaining('Not sent'), findsNothing, reason: 'no error: it is queued');

    app.picker.next = [photo()];
    await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
    await tapAndWait(tester, find.text('Pictures'));
    expect(find.text('Uploads when the server is back'), findsOneWidget, reason: 'not an error of the file');
    await sendMessage(tester, 'second, with a picture');
    expect(find.text('Server not reachable · 2 messages waiting'), findsOneWidget);
    expect(find.text('Waiting for the server'), findsNWidgets(2));
    expect(find.text('meal.jpg'), findsOneWidget, reason: 'the file waits with its message');
    expect(app.fake.chats['ada'], isEmpty);
    final queue = app.container.read(queueProvider);
    expect(queue.items.last.files.single.path, isNotEmpty, reason: 'copied, not yet uploaded');

    app.fake.offline = false;
    await tapAndWait(tester, find.text('Try all again'));
    await frames(tester, 20);
    final chat = app.fake.chats['ada']!.single;
    expect(users(app.fake, chat.id), ['first', 'second, with a picture']);
    expect(app.fake.prompts.map((p) => p['text']), ['first', 'second, with a picture']);
    expect(app.fake.prompts.last['attachments'], ['up1']);
    expect(queue.isEmpty, isTrue);
    expect(find.byType(QueueBanner), findsOneWidget);
    expect(find.textContaining('waiting'), findsNothing);
    expect(find.text('Waiting for the server'), findsNothing);
    // The screen is the new chat now, with both messages from the server.
    expect(find.text('first'), findsOneWidget);
    expect(find.text('second, with a picture'), findsOneWidget);
  });

  testWidgets('the link of an open chat breaks: a message waits; Edit puts it back, Delete drops it', (tester) async {
    final app = await openExisting(tester);
    await app.fake.setOffline(true);
    await noticeOffline(tester);
    await sendMessage(tester, 'typed offline');
    expect(find.text('Waiting for the server'), findsOneWidget);
    expect(app.fake.prompts, isEmpty);
    expect(find.text('Server not reachable · 1 message waiting'), findsOneWidget);

    await tapAndWait(tester, find.text('Edit'));
    expect(find.text('Waiting for the server'), findsNothing);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, 'typed offline');
    expect(app.container.read(queueProvider).isEmpty, isTrue);

    await tapAndWait(tester, find.byTooltip('Send'));
    expect(find.text('Waiting for the server'), findsOneWidget);
    await tapAndWait(tester, find.text('Delete'));
    expect(find.text('Waiting for the server'), findsNothing);
    expect(find.text('typed offline'), findsNothing);
    expect(app.container.read(queueProvider).isEmpty, isTrue);
  });

  testWidgets('a message on its way when the link broke is queued, and sent by itself when the server is back', (tester) async {
    final app = await openExisting(tester);
    app.fake.silent = true; // the prompt goes out, nothing comes back
    await sendMessage(tester, 'in flight');
    await app.fake.setOffline(true);
    await noticeOffline(tester);
    final queue = app.container.read(queueProvider);
    expect(queue.items.single.text, 'in flight', reason: 'it may have arrived: it is resent under its client_id');
    expect(find.text('Waiting for the server'), findsOneWidget);

    app.fake
      ..silent = false
      ..offline = false;
    // The chat's own reconnect finds the server; the queue follows.
    await tester.pump(const Duration(seconds: 16));
    await frames(tester, 20);
    expect(queue.isEmpty, isTrue);
    expect(users(app.fake, 'c1'), ['in flight']);
    expect(find.text('Waiting for the server'), findsNothing);
    expect(find.text('in flight'), findsOneWidget);
  });

  testWidgets('after a restart the queue is still there: banner and clock on the bot list, Try all again sends it',
      (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addBot('bob', 'Bob');
    fake.addChat('ada', 'c1', name: 'Haiku');
    final bots = jsonEncode(fake.bots);
    fake.offline = true;
    final app = await pumpApp(tester, fake: fake, prefs: stored([
      PendingMessage(bot: 'ada', chat: 'c1', text: 'kept one'),
      PendingMessage(bot: 'ada', chat: 'c1', text: 'kept two'),
    ])
      ..['bots_cache'] = bots);
    await frames(tester);
    expect(find.text('Server not reachable · 2 messages waiting'), findsOneWidget);
    expect(find.byType(WaitingClock), findsOneWidget, reason: 'Ada has them, Bob has not');
    fake.offline = false;
    await tapAndWait(tester, find.text('Try all again'));
    await frames(tester, 12);
    expect(users(app.fake, 'c1'), ['kept one', 'kept two']);
    expect(find.textContaining('waiting'), findsNothing);
    expect(find.byType(WaitingClock), findsNothing);
    expect((await SharedPreferences.getInstance()).getString(PrefsQueueStore.key), '[]');
  });

  testWidgets('the app starts without a server: the bots of last time, and the queue', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    final bots = jsonEncode(fake.bots);
    fake.offline = true;
    final app = await pumpApp(tester, fake: fake, prefs: {
      'bots_cache': bots,
      ...stored([PendingMessage(bot: 'ada', text: 'kept')]),
    });
    expect(find.text('Ada'), findsOneWidget, reason: 'not a blank screen');
    await tapAndWait(tester, find.text('Try all again'));
    expect(find.text('Server not reachable · 1 message waiting'), findsOneWidget);
    // The draft shows what waits for it.
    await tapAndWait(tester, find.text('Ada'));
    expect(find.text('kept'), findsOneWidget);
    expect(find.text('Waiting for the server'), findsOneWidget);
    await finish(app);
  });

  testWidgets('clearing a chat drops its offline list row and history', (tester) async {
    final fake = FakeServer();
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Haiku');
    final app = await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await sendMessage(tester, 'before the tunnel');
    await tapAndWait(tester, find.byTooltip('Chats'));
    await tester.tapAt(const Offset(80, 400));
    await frames(tester);
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Clear conversation'));
    final store = app.container.read(storeProvider);
    expect(store.chatListCache('ada'), isNot(contains('c1')));
    expect(store.readHistory('ada', 'c1'), isEmpty);
    await finish(app);
  });

  testWidgets('Delete all asks first', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final app = await pumpApp(tester, fake: fake, prefs: stored([PendingMessage(bot: 'ada', text: 'kept')]));
    await tapAndWait(tester, find.byTooltip('More about waiting messages'));
    await tapAndWait(tester, find.text('Delete all'));
    expect(find.text('Delete all waiting messages?'), findsOneWidget);
    await tapAndWait(tester, find.widgetWithText(FilledButton, 'Delete all'));
    expect(app.container.read(queueProvider).isEmpty, isTrue);
    expect(find.textContaining('waiting'), findsNothing);
    expect(app.fake.prompts, isEmpty);
  });

  testWidgets('a message the server refuses stays, says why, and does not hold up another chat', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Haiku');
    fake.addChat('ada', 'c2', name: 'Other');
    fake.refuses = 'bad';
    final app = await pumpApp(tester, fake: fake, prefs: stored([
      PendingMessage(bot: 'ada', chat: 'c1', text: 'bad'),
      PendingMessage(bot: 'ada', chat: 'c2', text: 'good'),
    ]));
    await frames(tester, 12); // sent at the start of the app
    expect(users(app.fake, 'c2'), ['good']);
    expect(find.text('1 message waiting'), findsOneWidget, reason: 'the server answers: not "unreachable"');
    await tapAndWait(tester, find.text('Ada'));
    expect(find.text('Could not be sent: The bot has no model'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.text('Edit'), findsOneWidget);
    expect(find.text('Delete'), findsOneWidget);
    fake.refuses = null;
    await tapAndWait(tester, find.text('Try again'));
    await frames(tester, 12);
    expect(users(app.fake, 'c1'), ['bad']);
    expect(find.textContaining('Could not be sent'), findsNothing);
  });

  testWidgets('Settings: retry in the background is hourly, and the choice is kept', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.byTooltip('Settings'));
    await tester.scrollUntilVisible(find.text('Retry queued messages in the background'), 300,
        scrollable: find.byType(Scrollable).first);
    expect(find.text('Retry queued messages in the background'), findsOneWidget);
    // The notification check above it has the same choices.
    Finder chip(String label) =>
        find.descendant(of: find.byType(BackgroundRetrySetting), matching: find.widgetWithText(ChoiceChip, label));
    expect(tester.widget<ChoiceChip>(chip('Hourly')).selected, isTrue);
    expect(find.textContaining('so a retry can come later'), findsOneWidget);
    // Built by the lazy list, but possibly still below the screen.
    await tester.ensureVisible(chip('Off'));
    await frames(tester);
    await tapAndWait(tester, chip('Off'));
    expect(tester.widget<ChoiceChip>(chip('Off')).selected, isTrue);
    expect((await SharedPreferences.getInstance()).getString('queue_background'), 'off');
  });

  testWidgets('a cold start offline opens the cached chat, shows its messages and queues a new one', (tester) async {
    final fake = FakeServer();
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Haiku');
    final app = await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await sendMessage(tester, 'before the tunnel');
    expect(find.text('Hello from the fake.'), findsOneWidget);
    // The chat list and the history are now on the phone.
    await tapAndWait(tester, find.byTooltip('Chats'));
    expect(find.text('Haiku'), findsWidgets);
    await tester.tapAt(const Offset(80, 400));
    await frames(tester);
    final prefs = await SharedPreferences.getInstance();
    final saved = <String, Object>{for (final k in prefs.getKeys()) if (prefs.get(k) != null) k: prefs.get(k)!};
    await finish(app);

    // The phone is offline, and this is a new start of the app.
    fake.offline = true;
    await tester.pumpWidget(const SizedBox.shrink());
    final offline = await pumpApp(tester, fake: fake, prefs: saved);
    await tapAndWait(tester, find.text('Ada'));
    await tapAndWait(tester, find.byTooltip('Chats'));
    expect(find.descendant(of: find.byType(Drawer), matching: find.text('Haiku')), findsOneWidget,
        reason: 'the chat list came from the phone');
    await tapAndWait(tester, find.descendant(of: find.byType(Drawer), matching: find.text('Haiku')));
    expect(find.text('before the tunnel'), findsOneWidget, reason: 'the cached history is on screen');
    expect(find.text('Hello from the fake.'), findsOneWidget);
    await sendMessage(tester, 'from the tunnel');
    expect(find.text('Waiting for the server'), findsOneWidget);
    expect(offline.container.read(queueProvider).items.single.text, 'from the tunnel');
    expect(offline.container.read(queueProvider).items.single.chat, 'c1');

    fake.offline = false;
    await tapAndWait(tester, find.text('Try all again'));
    await frames(tester, 16);
    expect(offline.container.read(queueProvider).isEmpty, isTrue);
    expect(users(fake, 'c1'), ['before the tunnel', 'from the tunnel'], reason: 'sent exactly once');
    await finish(offline);
  });

}
