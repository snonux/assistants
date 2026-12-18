import 'dart:convert';
import 'dart:typed_data';

import 'package:assistants/platform/pickers.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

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

void main() {
  testWidgets('a first message creates the chat and the answer streams in as Markdown', (tester) async {
    final app = await openDraft(tester);
    expect(find.text('Ask Ada anything, or show it a photo.'), findsOneWidget);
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
    expect(find.text('Queued'), findsOneWidget);
    await tapAndWait(tester, find.text('Stop'));
    expect(find.text('Queued'), findsNothing);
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

  testWidgets('a photo for a blind model warns; one tap switches; Estimate calories sends /nutrition', (tester) async {
    final app = await openDraft(tester, model: 'ollama-cloud/text-model');
    app.picker.next = [photo()];
    await tapAndWait(tester, find.byTooltip('Take a photo'));
    expect(find.text('Text Model cannot see images.'), findsOneWidget);
    await tapAndWait(tester, find.text('Switch this chat to Vision Model'));
    expect(find.text('Text Model cannot see images.'), findsNothing);
    await tapAndWait(tester, find.text('Estimate calories'));
    final prompt = app.fake.prompts.single;
    expect([prompt['text'], prompt['attachments']], ['/nutrition', ['up1']]);
    // The chat's copy is the template's expansion; the bubble shows what was sent.
    expect(find.text('/nutrition'), findsOneWidget);
    expect(find.textContaining('Estimate the calories of'), findsNothing);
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
    expect(find.text('Ask Ada anything, or show it a photo.'), findsOneWidget);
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
    expect(find.text('MEMORY.md'), findsOneWidget);
    await tapAndWait(tester, find.text('memory/food.md'));
    await tester.enterText(find.byType(TextField), 'Likes oat milk and rye bread');
    await tester.tap(find.text('Save'));
    await frames(tester, 20); // the editor closes
    expect(app.fake.memory['ada']!['memory/food.md'], 'Likes oat milk and rye bread');
    await tapAndWait(tester, find.text('memory/food.md'));
    await tester.enterText(find.byType(TextField), '');
    await tapAndWait(tester, find.text('Save'));
    expect(find.text('An empty topic file is deleted.'), findsOneWidget);
    await tapAndWait(tester, find.text('Delete'));
    expect(app.fake.memory['ada']!.keys, ['MEMORY.md']);
  });
}

Map<String, dynamic> toolStart(String id, String name, Map<String, dynamic> args) =>
    {'type': 'tool_execution_start', 'toolCallId': id, 'toolName': name, 'args': args};
