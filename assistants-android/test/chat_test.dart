import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:assistants/net/transport.dart';
import 'package:assistants/platform/pickers.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/auth_image.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/user_bubble.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'direct_fakes.dart';
import 'direct_in_chat_test.dart' show finish;
import 'fakes.dart';
import 'harness.dart';
import 'temporary_widget_test.dart' show openTemporary, server;

/// The app with one bot, Ada, opened on a new draft.
Future<App> openDraft(WidgetTester tester, {FakeServer? fake, String model = 'ollama-cloud/vision-model'}) async {
  final server = fake ?? FakeServer();
  server.addBot('ada', 'Ada')['model'] = model;
  final app = await pumpApp(tester, fake: server);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// The app opened on Ada's existing chat "c1".
Future<(App, FakeChat)> openChat(WidgetTester tester, {bool auto = true}) async {
  final fake = FakeServer()..autoAnswer = auto;
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  final chat = fake.addChat('ada', 'c1', name: 'Haiku');
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.text('Ada'));
  return (app, chat);
}

PickedFile textFile(String name) => PickedFile(name, Uint8List.fromList(utf8.encode('hello')), 'text/plain');

PickedFile photo() => PickedFile('meal.jpg', Uint8List.fromList([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3]), 'image/jpeg');

/// Hold the first POST and optionally the second, with different chat
/// ids so that the secondary cannot accept a primary-only chat.
class _SlowPost extends FakeServer {
  _SlowPost(this.path, {this.secondary});
  final String path;
  final Completer<void>? secondary;
  final gate = Completer<void>();
  final hosts = <String>[];
  @override
  Future<HttpReply> request(String method, Uri url,
      {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    if (method == 'POST' && url.path == path) {
      hosts.add(url.host);
      if (hosts.length == 1) {
        await gate.future;
        if (secondary != null) return HttpReply(201, utf8.encode('{"id":"primary-only"}'));
      } else if (hosts.length == 2 && secondary != null) {
        await secondary!.future;
      }
    }
    return super.request(method, url, headers: headers, body: body, onProgress: onProgress);
  }
}

Future<void> sendWhileUploading(WidgetTester tester, App app) async {
  app.picker.next = [textFile('a.txt')];
  await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
  await tapAndWait(tester, find.text('Files'));
  await sendMessage(tester, 'with the file');
}

void main() {
  testWidgets('a first message creates the chat and the answer streams in as Markdown', (tester) async {
    final app = await openDraft(tester);
    expect(find.text('Hi, I\'m Ada.'), findsOneWidget);
    await sendMessage(tester, 'Hi there');
    expect(app.fake.chats['ada'], hasLength(1), reason: 'POST …/chats at the first send');
    expect(find.text('Hi there'), findsOneWidget);
    expect(richText('Hello from the fake.'), findsOneWidget);
    expect(find.text('Stop'), findsNothing, reason: 'the run settled');
  });

  testWidgets('the status line shows the phase and Stop while the answer is pending', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'Write a haiku');
    expect(find.text('Thinking…'), findsOneWidget);
    expect(find.text('Stop'), findsOneWidget);
    app.fake.emit(chat, toolStart('t1', 'web_search', {'query': 'haiku rules'}));
    await frames(tester);
    expect(find.text('Searching the web…'), findsOneWidget);
    await tester.pump(const Duration(seconds: 4));
    expect(find.textContaining('Searching the web… · 4 s'), findsOneWidget);
    app.fake.answer(chat, 'Snow on the pine');
    await frames(tester);
    expect(richText('Snow on the pine'), findsOneWidget);
    expect(find.text('Stop'), findsNothing);
  });

  testWidgets('a message sent during a run is queued; Stop puts its text back', (tester) async {
    final (app, _) = await openChat(tester, auto: false);
    await sendMessage(tester, 'first');
    await sendMessage(tester, 'and then one about rain');
    expect(find.text('Queued: read after the current step'), findsOneWidget);
    await tapAndWait(tester, find.text('Stop'));
    expect(find.text('Queued: read after the current step'), findsNothing);
    final composer = tester.widget<TextField>(find.byType(TextField).last);
    expect(composer.controller!.text, 'and then one about rain');
    expect(app.fake.sockets.last.sent.last['type'], 'abort');
  });

  testWidgets('a lost connection resumes with seq and epoch and keeps the answer', (tester) async {
    final (app, chat) = await openChat(tester, auto: false);
    await sendMessage(tester, 'long question');
    app.fake.answer(chat, 'Part one. ', settle: false);
    await frames(tester);
    await app.fake.sockets.last.drop();
    app.fake.emit(chat, {'type': 'message_start', 'message': {'role': 'assistant', 'content': []}});
    app.fake.emit(chat, {
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': 'Part two.'}
    });
    await frames(tester);
    final resumed = app.fake.sockets.last.url.queryParameters;
    expect(resumed['epoch'], 'e1');
    expect(int.parse(resumed['since']!), greaterThan(0));
    expect(richText('Part one.'), findsOneWidget);
    expect(richText('Part two.'), findsOneWidget);
    expect(find.text('long question'), findsOneWidget, reason: 'not lost, not doubled');
  });

  testWidgets('an attached file uploads with a chip and goes with the message', (tester) async {
    final app = await openDraft(tester);
    app.picker.next = [textFile('notes.txt')];
    await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
    await tapAndWait(tester, find.text('Files'));
    expect(find.text('notes.txt'), findsOneWidget);
    expect(find.text('5 B'), findsOneWidget, reason: 'uploaded: the size replaces the progress');
    await sendMessage(tester, 'Summarise this');
    final prompt = app.fake.prompts.single;
    expect(prompt['attachments'], ['up1']);
    expect(find.byTooltip('Remove notes.txt'), findsNothing, reason: 'the composer is cleared');
  });

  testWidgets('during an upload Send counts once, and what is typed stays in the box', (tester) async {
    final fake = _SlowPost('/api/uploads');
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1');
    final app = await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await sendWhileUploading(tester, app);
    await tapAndWait(tester, find.byTooltip('Send'));
    await tester.enterText(find.widgetWithText(TextField, 'with the file'), 'with the file and the next');
    fake.gate.complete();
    await frames(tester, 12);
    expect(fake.prompts.map((p) => p['text']), ['with the file']);
    expect(fake.prompts.single['attachments'], ['up1']);
    expect(find.widgetWithText(TextField, 'and the next'), findsOneWidget);
  });

  testWidgets('leaving during an upload queues the message and its file once', (tester) async {
    final fake = _SlowPost('/api/uploads');
    final app = await openDraft(tester, fake: fake);
    await sendWhileUploading(tester, app);
    await tester.enterText(find.widgetWithText(TextField, 'with the file'), 'with the file and the next');
    await tester.pageBack();
    await frames(tester, 12);
    expect(find.byType(ChatScreen, skipOffstage: false), findsNothing);
    fake.gate.complete();
    await frames(tester);
    final queue = app.container.read(queueProvider);
    expect(fake.prompts, isEmpty);
    expect(queue.items, hasLength(1));
    final message = queue.items.single;
    expect([message.bot, message.chat, message.text], ['ada', '', 'with the file']);
    expect(message.files.single.uploaded?.id, 'up1');
    expect(message.files.single.path, isEmpty);
    expect(app.container.read(storeProvider).draft('draft:new:ada'), 'and the next');
    await queue.clear();
  });

  testWidgets('leaving after Direct mode interrupts an upload keeps the file for retry', (tester) async {
    final fake = _SlowPost('/api/uploads');
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1');
    final app = await pumpApp(tester, fake: fake, direct: FakeDirect());
    await tapAndWait(tester, find.text('Ada'));
    await sendWhileUploading(tester, app);
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Use Direct mode'));
    await tester.pageBack();
    await frames(tester, 12);
    expect(find.byType(ChatScreen, skipOffstage: false), findsNothing);
    fake.gate.complete();
    await frames(tester);

    final queue = app.container.read(queueProvider);
    final file = queue.items.single.files.single;
    expect(file.path, isNotEmpty);
    expect(file.uploaded, isNull);
    expect(await queue.files.read(file.path), utf8.encode('hello'));
    await app.container.read(queueRunnerProvider).tryNow();
    await frames(tester);
    expect(fake.prompts.single['attachments'], ['up2']);
    expect(latin1.decode(fake.uploads['up2']!), contains('hello'));
    expect(queue.isEmpty, isTrue);
    await finish(tester, app);
  });

  testWidgets('leaving during a temporary upload never queues the message', (tester) async {
    final fake = _SlowPost('/api/uploads');
    final (app, _) = await openTemporary(tester, fake: server(backend: fake));
    await sendWhileUploading(tester, app);
    await tester.pageBack();
    await frames(tester);
    await tapAndWait(tester, find.text('Keep open'));
    await frames(tester);
    fake.gate.complete();
    await frames(tester);
    expect(fake.prompts, isEmpty);
    expect(app.container.read(queueProvider).items, isEmpty);
  });

  const pair = ServerSettings(url: 'https://one.example/', otherUrl: 'https://two.example/', token: 'tok');
  const switched = ServerSettings(url: 'https://two.example/', otherUrl: 'https://one.example/', onSecondary: true, token: 'tok');
  const replaced = ServerSettings(url: 'https://one.example/', otherUrl: 'https://three.example/', token: 'tok');
  for (final (change, next) in [('sign-out', null), ('pair replacement', replaced), ('failover', switched)]) {
    testWidgets('leaving during an upload respects $change', (tester) async {
      final fake = _SlowPost('/api/uploads')..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake, settings: pair);
      await tapAndWait(tester, find.text('Ada'));
      await sendWhileUploading(tester, app);
      await tester.pageBack();
      await frames(tester, 12);
      final server = app.container.read(serverProvider.notifier);
      await (next == null ? server.forget() : server.save(next));
      await frames(tester);
      fake.gate.complete();
      await frames(tester);
      final queue = app.container.read(queueProvider);
      expect(fake.prompts, isEmpty);
      expect(queue.items, hasLength(next == switched ? 1 : 0));
      await queue.clear();
    });

    testWidgets('a late chat creation failure respects $change', (tester) async {
      final fake = _SlowPost('/api/bots/ada/chats')..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake, settings: pair);
      await tapAndWait(tester, find.text('Ada'));
      await sendWhileUploading(tester, app);
      await tester.pageBack();
      await frames(tester, 12);
      final queue = app.container.read(queueProvider);
      final message = queue.items.single;
      expect(message.text, 'with the file');
      expect(message.files.single.uploaded?.id, 'up1');

      fake.offline = true;
      final server = app.container.read(serverProvider.notifier);
      await (next == null ? server.forget() : server.save(next));
      await frames(tester);
      final expected = next == switched ? [message.id] : <String>[];
      expect(queue.items.map((m) => m.id), expected);
      fake.gate.complete();
      await frames(tester);
      expect(queue.items.map((m) => m.id), expected);
      if (next == switched) {
        expect(queue.items.single.files.single.uploaded?.id, 'up1');
      } else {
        expect(queue.unreachable, isFalse);
      }
      await queue.clear();
    });
  }

  testWidgets('a retry during chat creation waits for the same server after disposal', (tester) async {
    final fake = _SlowPost('/api/bots/ada/chats');
    final app = await openDraft(tester, fake: fake);
    await sendMessage(tester, 'first');
    await tester.pageBack();
    await frames(tester, 12);
    final runner = app.container.read(queueRunnerProvider);
    await runner.resumed();
    expect(fake.hosts, hasLength(1));
    fake.gate.complete();
    await frames(tester);
    expect(app.container.read(queueProvider).items.single.text, 'first');
    await runner.tryNow();
    expect(fake.chats['ada'], hasLength(1));
    expect(fake.prompts.single['text'], 'first');
    expect(app.container.read(queueProvider).isEmpty, isTrue);
  });

  for (final fileFirst in [true, false]) {
    testWidgets('a handoff keeps the draft on primary with the upload ${fileFirst ? 'first' : 'last'}', (tester) async {
      final fake = _SlowPost('/api/bots/ada/chats')..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake, settings: pair);
      await tapAndWait(tester, find.text('Ada'));
      if (fileFirst) await sendWhileUploading(tester, app);
      await sendMessage(tester, 'plain text');
      if (!fileFirst) await sendWhileUploading(tester, app);
      await tester.pageBack();
      await frames(tester, 12);
      final queue = app.container.read(queueProvider);
      final ids = queue.items.map((m) => m.id).toList();
      expect(ids, hasLength(2));
      final server = app.container.read(serverProvider.notifier);
      await server.save(switched);
      await frames(tester);
      fake.gate.complete();
      await frames(tester);
      await app.container.read(queueRunnerProvider).tryNow();
      expect(fake.prompts, isEmpty);
      expect(fake.hosts, ['one.example']);
      expect(queue.items.map((m) => m.chat), ['c1-ada', 'c1-ada']);

      await server.save(pair);
      await frames(tester, 12);
      expect(fake.sockets.single.url.host, 'one.example');
      expect(fake.sockets.single.chat.id, 'c1-ada');
      expect(fake.prompts.map((p) => p['client_id']), ids);
      expect(fake.prompts[fileFirst ? 0 : 1]['attachments'], ['up1']);
      expect(queue.isEmpty, isTrue);
    });
  }

  for (final (outcome, switchBack, retry) in [
    ('deliver on secondary', false, false),
    ('retry on secondary', false, true),
    ('switch back to primary', true, false),
  ]) {
    testWidgets('overlapping chat creation, primary finishes first: $outcome', (tester) async {
      final secondary = Completer<void>();
      final fake = _SlowPost('/api/bots/ada/chats', secondary: secondary)..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake, settings: pair);
      await tapAndWait(tester, find.text('Ada'));
      await sendMessage(tester, 'first');
      await tester.pageBack();
      await frames(tester, 12);
      final queue = app.container.read(queueProvider);
      final id = queue.items.single.id;
      final server = app.container.read(serverProvider.notifier);
      await server.save(switched);
      await frames(tester);
      expect(fake.hosts, ['one.example', 'two.example']);
      if (switchBack) {
        await server.save(pair);
        await frames(tester);
        fake.addChat('ada', 'primary-only');
      } else if (!retry) {
        await queue.add(bot: 'ada', text: 'another draft');
      }
      fake.gate.complete();
      await frames(tester);
      fake.offline = retry;
      secondary.complete();
      await frames(tester);
      if (retry) {
        expect(queue.items.single.chat, isEmpty);
        fake.offline = false;
        await app.container.read(queueRunnerProvider).tryNow();
        await frames(tester);
      }
      expect(fake.prompts, hasLength(1), reason: queue.items.map((m) => m.error).join());
      expect(fake.prompts.single['client_id'], id);
      expect(fake.sockets.single.url.host, switchBack ? 'one.example' : 'two.example');
      expect(fake.sockets.single.chat.id, switchBack ? 'primary-only' : 'c1-ada');
      if (switchBack || retry) {
        expect(queue.isEmpty, isTrue);
      } else {
        expect(queue.items.single.text, 'another draft');
        expect(queue.items.single.chat, isEmpty);
        await queue.clear();
      }
    });
  }

  for (final fails in [false, true]) {
    testWidgets('secondary delivers once when primary creation later ${fails ? 'fails' : 'succeeds'}', (tester) async {
      final fake = _SlowPost('/api/bots/ada/chats')..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake, settings: pair);
      await tapAndWait(tester, find.text('Ada'));
      await sendMessage(tester, 'first');
      await tester.pageBack();
      await frames(tester, 12);
      final queue = app.container.read(queueProvider);
      final id = queue.items.single.id;
      await app.container.read(serverProvider.notifier).save(switched);
      await frames(tester);
      expect(fake.hosts, ['one.example', 'two.example']);
      expect(fake.prompts.single['client_id'], id);
      expect(queue.isEmpty, isTrue);
      fake.offline = fails;
      fake.gate.complete();
      await frames(tester);
      expect(queue.isEmpty, isTrue);
      expect(queue.unreachable, isFalse);
      fake.offline = false;
      await app.container.read(queueRunnerProvider).tryNow();
      await frames(tester);
      expect(fake.prompts, hasLength(1));
      expect(queue.isEmpty, isTrue);
    });
  }

  testWidgets('a photo for a blind model warns; one tap switches; Estimate calories sends /nutrition', (tester) async {
    final app = await openDraft(tester, model: 'ollama-cloud/text-model');
    app.picker.next = [photo()];
    await tapAndWait(tester, find.byTooltip('Take a photo'));
    expect(find.text('Text Model cannot see images.'), findsOneWidget);
    await tapAndWait(tester, find.text('Use Vision Model'));
    expect(find.text('Text Model cannot see images.'), findsNothing);
    await tapAndWait(tester, find.text('Estimate calories'));
    final prompt = app.fake.prompts.single;
    expect([prompt['text'], prompt['attachments']], ['/nutrition', ['up1']]);
    // The chat's copy is the template's expansion; the bubble shows what was sent.
    expect(find.text('/nutrition'), findsOneWidget);
    expect(find.textContaining('Estimate the calories of'), findsNothing);
    // And the photo, although the server's copy of a template's message
    // names no files.
    expect(find.descendant(of: find.byType(UserBubble), matching: find.byType(AuthImage)), findsOneWidget);
    expect(app.fake.chats['ada']!.single.model, 'ollama-cloud/vision-model');
  });

  testWidgets('slash commands are suggested; /new starts a draft without sending', (tester) async {
    final (app, _) = await openChat(tester);
    await tester.enterText(find.byType(TextField).last, '/nu');
    await frames(tester);
    expect(find.text('/nutrition [what it is]'), findsOneWidget);
    await tapAndWait(tester, find.text('/nutrition [what it is]'));
    expect(tester.widget<TextField>(find.byType(TextField).last).controller!.text, '/nutrition ');
    await tester.enterText(find.byType(TextField).last, '/new');
    await tester.pump();
    await tester.tap(find.byTooltip('Send'));
    await frames(tester, 20);
    expect(find.text('Hi, I\'m Ada.'), findsOneWidget);
    expect(app.fake.prompts, isEmpty);
  });

  testWidgets('an extension dialog is answered natively', (tester) async {
    final (app, chat) = await openChat(tester);
    app.fake.emit(chat, {'type': 'extension_ui_request', 'id': 'd1', 'method': 'select', 'title': 'Which size?', 'options': ['Small', 'Large']});
    await frames(tester);
    await tapAndWait(tester, find.text('Large'));
    expect(app.fake.sockets.last.sent.last, {'type': 'dialog', 'id': 'd1', 'value': 'Large'});
    app.fake.emit(chat, {'type': 'extension_ui_request', 'id': 'd2', 'method': 'confirm', 'title': 'Sure?'});
    await frames(tester);
    app.fake.emit(chat, {'type': 'dialog_closed', 'id': 'd2'});
    await frames(tester);
    expect(find.text('Sure?'), findsNothing, reason: 'answered on another device');
  });

  testWidgets('chats: delete with Undo, and search opens a hit', (tester) async {
    final (app, chat) = await openChat(tester);
    final other = app.fake.addChat('ada', 'c2', name: 'Groceries');
    other.entries.add({'id': 'x', 'type': 'message', 'message': {'role': 'user', 'content': 'buy oat milk'}});
    await tapAndWait(tester, find.byTooltip('Chats'));
    expect(find.text('Groceries'), findsOneWidget);
    await tapAndWait(tester, find.byTooltip('Chat actions').last);
    await tester.tap(find.text('Delete'));
    await frames(tester, 20); // the open chat was deleted: a draft replaces it
    expect(app.fake.deleted, ['c1']);
    await tapAndWait(tester, find.text('Undo'));
    expect(app.fake.chats['ada']!.map((c) => c.id), contains('c1'));
    // Deleting the open chat started a draft; search from its drawer.
    await tapAndWait(tester, find.byTooltip('Chats'));
    await tester.enterText(find.widgetWithText(TextField, 'Search chats'), 'oat');
    await tester.pump(const Duration(milliseconds: 300));
    await frames(tester);
    await tapAndWait(tester, find.text('Groceries'));
    await frames(tester, 10);
    expect(find.text('buy oat milk'), findsOneWidget);
    expect(chat.id, 'c1');
  });

  testWidgets('a saved message can be selected for deletion and cancelled', (tester) async {
    final fake = FakeServer();
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    final chat = fake.addChat('ada', 'c1', name: 'Haiku');
    chat.entries.add({'type': 'message', 'id': 'e1', 'message': {'role': 'user', 'content': 'sample question'}});
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await tester.longPress(richText('sample question'));
    await frames(tester);
    await tapAndWait(tester, find.text('Delete message'));
    expect(find.text('Delete message?'), findsOneWidget);
    expect(find.textContaining('tool results'), findsOneWidget);
    expect(find.textContaining('both servers'), findsNothing);
    await tapAndWait(tester, find.text('Cancel'));
    expect(chat.entries, hasLength(1));
  });

  testWidgets('long-press offers Copy, Share and Retry', (tester) async {
    final (app, _) = await openChat(tester);
    await sendMessage(tester, 'ping');
    await tester.longPress(richText('Hello from the fake.'));
    await frames(tester);
    expect(find.text('Copy'), findsOneWidget);
    await tapAndWait(tester, find.text('Retry'));
    expect(app.fake.prompts.map((p) => p['text']), ['ping', 'ping']);
  });

  testWidgets('memory: edit a topic file, and emptying one asks first', (tester) async {
    final (app, _) = await openChat(tester);
    app.fake.memory['ada']!['memory/food.md'] = 'Likes oat milk';
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Memory'));
    expect(find.text('What Ada remembers'), findsOneWidget);
    expect(find.text('The index'), findsOneWidget);
    await tapAndWait(tester, find.text('food.md'));
    await tester.enterText(find.byType(TextField), 'Likes oat milk and rye bread');
    await tester.tap(find.text('Save'));
    await frames(tester, 20); // the editor closes
    expect(app.fake.memory['ada']!['memory/food.md'], 'Likes oat milk and rye bread');
    await tapAndWait(tester, find.text('food.md'));
    await tester.enterText(find.byType(TextField), '');
    await tapAndWait(tester, find.text('Save'));
    expect(find.text('Ada forgets what is in it.'), findsOneWidget);
    await tapAndWait(tester, find.text('Delete'));
    expect(app.fake.memory['ada']!.keys, ['MEMORY.md']);
  });

  testWidgets('memory saves name the loaded version; a bot\'s change meanwhile is shown, then saved over', (tester) async {
    final (app, _) = await openChat(tester);
    final files = app.fake.memory['ada']!;
    files['memory/food.md'] = 'Likes oat milk';
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Memory'));
    await tapAndWait(tester, find.text('food.md'));
    files['memory/food.md'] = 'Likes oat milk. Allergic to nuts.'; // the bot writes meanwhile
    await tester.enterText(find.widgetWithText(TextField, 'Your text'), 'Likes rye bread');
    await tapAndWait(tester, find.text('Save'));
    expect(app.fake.memoryPuts.last['if'], FakeServer.memoryVersion('Likes oat milk'));
    expect(files['memory/food.md'], 'Likes oat milk. Allergic to nuts.', reason: 'nothing overwritten');
    expect(find.text('This file changed while you were editing.'), findsOneWidget);
    expect(find.text('Likes oat milk. Allergic to nuts.'), findsOneWidget, reason: 'the bot\'s text is shown');
    await tapAndWait(tester, find.text('Copy my text'));
    expect(find.text('Your text was copied'), findsOneWidget);
    expect(find.text('Likes rye bread'), findsOneWidget, reason: 'the user\'s text is kept');
    await tester.tap(find.text('Save'));
    await frames(tester, 20);
    expect(files['memory/food.md'], 'Likes rye bread');
    expect(app.fake.memoryPuts.last['if'], FakeServer.memoryVersion('Likes oat milk. Allergic to nuts.'));
  });

  testWidgets('a new topic file is created with if "new", and gets its line in the index', (tester) async {
    final (app, _) = await openChat(tester);
    final files = app.fake.memory['ada']!;
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Memory'));
    await tapAndWait(tester, find.byTooltip('New topic file'));
    await tester.enterText(find.widgetWithText(TextField, 'File name'), 'Health.md');
    await tester.enterText(find.widgetWithText(TextField, 'One line for the index'), 'Sport and sleep');
    await tapAndWait(tester, find.text('Create'));
    expect(app.fake.memoryPuts.first, {'name': 'memory/health.md', 'content': '# health\n\n', 'if': 'new'});
    expect(files['MEMORY.md'], '# Memory index\n- [health](memory/health.md): Sport and sleep\n');
    expect(find.text('health.md'), findsOneWidget);
    expect(find.textContaining('Not in the index'), findsNothing);

    // An invalid name is refused, not rewritten, and what was typed stays.
    await tapAndWait(tester, find.byTooltip('New topic file'));
    await tester.enterText(find.widgetWithText(TextField, 'File name'), 'my notes');
    await tapAndWait(tester, find.text('Create'));
    expect(find.text('Use letters, digits and dashes.'), findsOneWidget);
    expect(find.widgetWithText(TextField, 'my notes'), findsOneWidget);
    expect(files.keys, ['MEMORY.md', 'memory/health.md']);
    await tester.enterText(find.widgetWithText(TextField, 'File name'), 'my-notes');
    await tapAndWait(tester, find.text('Create'));
    expect(files.keys, ['MEMORY.md', 'memory/health.md', 'memory/my-notes.md']);
  });

  testWidgets('switching the model mid-chat: Start fresh keeps the old messages above a divider', (tester) async {
    final (app, chat) = await openChat(tester);
    await sendMessage(tester, 'ping');
    await tapAndWait(tester, find.byTooltip('Model: Vision Model'));
    await tapAndWait(tester, find.text('Text Model'));
    expect(find.text('Switch to Text Model?'), findsOneWidget);
    await tester.tap(find.text('Start fresh'));
    await frames(tester, 20);
    expect(find.text('Earlier conversation with Vision Model, not in the context'), findsOneWidget);
    expect(find.text('ping'), findsOneWidget, reason: 'still there to copy');
    expect(find.byTooltip('Model: Text Model'), findsOneWidget);
    expect(chat.model, 'ollama-cloud/vision-model', reason: 'the old chat keeps its model');
    await sendMessage(tester, 'hello');
    await frames(tester);
    final fresh = app.fake.chats['ada']!.last;
    expect([fresh.id == chat.id, fresh.model], [false, 'ollama-cloud/text-model']);
    expect(app.fake.prompts.last['text'], 'hello');
  });

  testWidgets('switching the model mid-chat: Continue switches this chat; a draft just switches', (tester) async {
    final (app, chat) = await openChat(tester);
    await sendMessage(tester, 'ping');
    await tapAndWait(tester, find.byTooltip('Model: Vision Model'));
    await tapAndWait(tester, find.text('Text Model'));
    await tapAndWait(tester, find.text('Continue this conversation'));
    expect(chat.model, 'ollama-cloud/text-model');
    expect(find.textContaining('Earlier conversation'), findsNothing);
    await tapAndWait(tester, find.byTooltip('New chat'));
    await frames(tester, 10);
    // A new draft starts with the bot's model.
    await tapAndWait(tester, find.byTooltip('Model: Vision Model'));
    await tapAndWait(tester, find.text('Text Model'));
    expect(find.textContaining('Switch to'), findsNothing, reason: 'a draft has nothing to continue');
    expect(find.byTooltip('Model: Text Model'), findsOneWidget);
    expect(app.fake.chats['ada'], hasLength(1));
  });

  testWidgets('Clear conversation trashes the chat, opens a draft, and Undo brings it back', (tester) async {
    final (app, chat) = await openChat(tester);
    chat.entries.add({'id': 'x', 'type': 'message', 'message': {'role': 'user', 'content': 'remember the milk'}});
    app.fake.memory['ada']!['memory/food.md'] = 'oat milk';
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Clear conversation'));
    await frames(tester, 20);
    expect(app.fake.deleted, ['c1']);
    expect(find.text('Hi, I\'m Ada.'), findsOneWidget);
    expect(find.text('Conversation cleared'), findsOneWidget);
    expect(app.fake.memory['ada']!['memory/food.md'], 'oat milk', reason: 'memory is untouched');
    await tester.tap(find.text('Undo'));
    await frames(tester, 20);
    expect(app.fake.chats['ada']!.map((c) => c.id), contains('c1'));
    expect(find.text('remember the milk'), findsOneWidget);
  });

  testWidgets('/clear does the same; in a draft it does nothing', (tester) async {
    final (app, _) = await openChat(tester);
    await sendMessage(tester, '/clear');
    await frames(tester, 20);
    expect(app.fake.deleted, ['c1']);
    expect(app.fake.prompts, isEmpty, reason: 'the client\'s command, not a prompt');
    await sendMessage(tester, '/clear');
    await frames(tester, 20);
    expect(app.fake.deleted, ['c1'], reason: 'nothing to clear in a draft');
    expect(app.fake.prompts, isEmpty);
  });

  // The owner's report: after a clear the next message could not be
  // sent. "Conversation cleared · Undo" lay on the composer (a SnackBar
  // covers the bottom of the Scaffold's body), with Undo where Send is,
  // and Flutter never took it away (a SnackBar with an action persists).
  group('after a clear the composer is free', () {
    final box = find.widgetWithText(TextField, 'Message');

    Future<void> sendsNext(WidgetTester tester, App app) async {
      expect(find.text('Conversation cleared'), findsOneWidget);
      expect(find.text('This chat was deleted.'), findsNothing, reason: 'its own deletion is no news to the screen');
      expect(box.hitTestable(), findsOneWidget, reason: 'the notice must not lie on the message box');
      await tester.enterText(box, 'And now?');
      await tester.pump();
      await tapExposed(tester, find.byTooltip('Send'));
      expect(app.fake.prompts.last['text'], 'And now?');
      expect(app.fake.chats['ada']!.map((c) => c.id), isNot(contains('c1')), reason: 'not an Undo by accident');
      expect(find.text('And now?'), findsOneWidget);
    }

    testWidgets('/clear, and the next message at once', (tester) async {
      final (app, _) = await openChat(tester);
      await sendMessage(tester, '/clear');
      await frames(tester, 20);
      await sendsNext(tester, app);
    });

    testWidgets('/clear of a chat that is still answering', (tester) async {
      final (app, _) = await openChat(tester, auto: false);
      await sendMessage(tester, 'Write a haiku');
      expect(find.text('Stop'), findsOneWidget);
      await sendMessage(tester, '/clear');
      await frames(tester, 20);
      expect(app.fake.deleted, ['c1']);
      await sendsNext(tester, app);
    });

    testWidgets('"Clear conversation" of the menu, with text waiting in the new chat\'s box', (tester) async {
      final fake = FakeServer();
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      fake.addChat('ada', 'c1', name: 'Haiku');
      // Typed into a new chat earlier and not sent: the draft comes back.
      final app = await pumpApp(tester, fake: fake, prefs: {'draft:new:ada': 'left over'});
      await tapAndWait(tester, find.text('Ada'));
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Clear conversation'));
      await frames(tester, 20);
      expect(find.text('left over'), findsOneWidget);
      await sendsNext(tester, app);
    });

    testWidgets('the open chat deleted in the drawer', (tester) async {
      final (app, _) = await openChat(tester);
      await tapAndWait(tester, find.byTooltip('Chats'));
      await tapAndWait(tester, find.byTooltip('Chat actions'));
      await tapAndWait(tester, find.text('Delete'));
      await frames(tester, 20);
      expect(app.fake.deleted, ['c1']);
      expect(find.text('Deleted “Haiku”'), findsOneWidget);
      expect(find.text('This chat was deleted.'), findsNothing);
      await tester.enterText(box, 'And now?');
      await tester.pump();
      await tapExposed(tester, find.byTooltip('Send'));
      expect(app.fake.prompts.map((p) => p['text']), ['And now?']);
    });

    testWidgets('the notice leaves by itself, and Undo works until then', (tester) async {
      final (app, _) = await openChat(tester);
      await sendMessage(tester, '/clear');
      await frames(tester, 20);
      await tester.pump(clearUndoWindow - const Duration(seconds: 2));
      expect(find.text('Undo').hitTestable(), findsOneWidget);
      await tester.pump(const Duration(seconds: 2));
      await frames(tester, 20);
      expect(find.text('Conversation cleared'), findsNothing, reason: 'Undo is offered for clearUndoWindow only');
      expect(app.fake.deleted, ['c1']);
    });

    testWidgets('with the keyboard up the composer stands on it and a notice above the composer', (tester) async {
      final (_, _) = await openChat(tester);
      // The on-screen keyboard: 800 of the 2400 pixels.
      tester.view.viewInsets = const FakeViewPadding(bottom: 800);
      addTearDown(tester.view.resetViewInsets);
      await sendMessage(tester, '/clear');
      await frames(tester, 20);
      final keyboardTop = (2400 - 800) / tester.view.devicePixelRatio;
      final composer = tester.getRect(box);
      expect(composer.bottom, lessThanOrEqualTo(keyboardTop));
      expect(composer.bottom, greaterThan(keyboardTop - 40), reason: 'right on the keyboard');
      expect(tester.getRect(find.byType(SnackBar)).bottom, lessThanOrEqualTo(composer.top));
      expect(box.hitTestable(), findsOneWidget);
    });
  });
}

Map<String, dynamic> toolStart(String id, String name, Map<String, dynamic> args) =>
    {'type': 'tool_execution_start', 'toolCallId': id, 'toolName': name, 'args': args};
