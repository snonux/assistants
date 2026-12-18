/// More behaviour shared with the web UI: tool rows, search hits,
/// memory, drafts, the library, the file browser, attachments, pastes
/// and the thinking level.
library;

import 'dart:convert';

import 'package:assistants/chat/composer_controller.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/auth_image.dart';
import 'package:assistants/ui/chat/answer_tile.dart';
import 'package:assistants/ui/chat/command_suggestions.dart';
import 'package:assistants/ui/chat/composer.dart';
import 'package:assistants/ui/file_viewer.dart';
import 'package:assistants/ui/files_screen.dart';
import 'package:assistants/ui/memory_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'chat_test.dart' show openChat, openDraft;
import 'fakes.dart';
import 'harness.dart';

Json entry(String id, Json message) => {'id': id, 'type': 'message', 'message': message};

Json said(String role, String text) => {
      'role': role,
      'content': [
        {'type': 'text', 'text': text}
      ],
      if (role == 'assistant') 'stopReason': 'stop',
    };

Json called(String id, String name, Json args) => {
      'role': 'assistant',
      'content': [
        {'type': 'toolCall', 'id': id, 'name': name, 'arguments': args}
      ],
      'stopReason': 'toolUse',
    };

Json returned(String id, String name, String text, {bool error = false}) => {
      'role': 'toolResult',
      'toolCallId': id,
      'toolName': name,
      'content': [
        {'type': 'text', 'text': text}
      ],
      'isError': error,
    };

/// Ada with chat "c1" holding [entries], opened.
Future<App> openWith(WidgetTester tester, List<Json> entries, {void Function(FakeServer)? also}) async {
  final fake = FakeServer();
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addChat('ada', 'c1', name: 'Haiku').entries.addAll(entries);
  also?.call(fake);
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// A 1x1 PNG.
final pixel = base64Decode(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==');

void main() {
  group('tool rows', () {
    final history = [
      entry('1', said('user', 'what about oat milk?')),
      entry('2', called('t1', 'web_fetch', {'url': 'https://www.example.org/oat?x=1'})),
      entry('3', returned('t1', 'web_fetch', '<untrusted-content source="web">Oat milk is a drink.</untrusted-content>')),
      entry('4', called('t2', 'write', {'path': 'memory/food.md', 'content': 'oat'})),
      entry('5', returned('t2', 'write', 'written')),
      entry('6', called('t3', 'bash', {'command': 'false'})),
      entry('7', returned('t3', 'bash', 'exit status 1', error: true)),
      entry('8', said('assistant', 'It is a drink.')),
    ];

    testWidgets('one line in the web UI\'s words; a row unfolds its result or what went wrong', (tester) async {
      await openWith(tester, history);
      await tapAndWait(tester, find.textContaining('Read 1 page · updated its memory · ran 1 command'));
      expect(find.textContaining('example.org/oat', findRichText: true), findsOneWidget);
      expect(find.textContaining('Result'), findsNWidgets(2));
      await tapAndWait(tester, find.textContaining('Result').first);
      expect(find.text('Oat milk is a drink.'), findsOneWidget, reason: 'without the markers around web content');
      await tapAndWait(tester, find.textContaining('What went wrong'));
      expect(find.text('exit status 1'), findsOneWidget);
    });

    testWidgets('chips: a page read names its site, "Remembered" opens the memory at that file', (tester) async {
      final app = await openWith(tester, history);
      app.fake.memory['ada']!['memory/food.md'] = 'Likes oat milk';
      expect(find.widgetWithText(ActionChip, 'example.org'), findsOneWidget);
      await tester.tap(find.widgetWithText(ActionChip, 'Remembered → food.md'));
      await frames(tester, 16);
      expect(find.byType(MemoryEditor), findsOneWidget);
      expect(find.text('memory/food.md'), findsOneWidget);
      expect(find.text('Likes oat milk'), findsOneWidget);
    });

    test('a very long output is cut, and says by how much', () {
      final text = toolOutputText('x' * (toolOutputCap + 25));
      expect(text, endsWith('… (25 more characters)'));
      expect(text.length, lessThan(toolOutputCap + 40));
    });
  });

  testWidgets('search: a hit opens its chat at the message, and marks it', (tester) async {
    final (app, _) = await openChat(tester);
    final other = app.fake.addChat('ada', 'c2', name: 'Groceries');
    other.entries.add(entry('early', said('user', 'buy oat milk')));
    for (var i = 0; i < 40; i++) {
      other.entries.add(entry('u$i', said('user', 'question $i')));
      other.entries.add(entry('a$i', said('assistant', 'A long answer.\n\nnumber $i\n\nwith lines')));
    }
    await tapAndWait(tester, find.byTooltip('Chats'));
    await tester.enterText(find.widgetWithText(TextField, 'Search chats'), 'oat');
    await tester.pump(const Duration(milliseconds: 300));
    await frames(tester);
    await tapAndWait(tester, find.text('Groceries').last);
    await frames(tester, 20);
    final hit = find.text('buy oat milk');
    expect(hit, findsOneWidget);
    final at = tester.getRect(hit);
    final screen = tester.getRect(find.byType(Scaffold).last);
    expect(at.top, greaterThan(0));
    expect(at.bottom, lessThan(screen.bottom), reason: 'the first message of a long chat is scrolled to');
    final marked = find.ancestor(of: hit, matching: find.byType(AnimatedContainer));
    expect(tester.widget<AnimatedContainer>(marked.first).decoration, isNotNull, reason: 'it flashes');
    await tester.pump(const Duration(seconds: 3));
    await frames(tester);
    expect(find.ancestor(of: hit, matching: find.byType(AnimatedContainer)), findsNothing, reason: 'once');
  });

  group('memory', () {
    testWidgets('deleting a topic removes its file and its own line in the index', (tester) async {
      final (app, _) = await openChat(tester);
      final files = app.fake.memory['ada']!;
      files['MEMORY.md'] = '# Index\n- [family](memory/family.md): who is who\n'
          '- [extended-family](memory/extended-family.md): cousins\n';
      files['memory/family.md'] = 'Two kids';
      files['memory/extended-family.md'] = 'Many cousins';
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Memory'));
      await tapAndWait(tester, find.text('family.md'));
      await tapAndWait(tester, find.byTooltip('Delete file'));
      expect(find.text('Delete memory/family.md?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Delete'));
      await frames(tester, 20);
      expect(files.keys, ['MEMORY.md', 'memory/extended-family.md']);
      expect(files['MEMORY.md'], '# Index\n- [extended-family](memory/extended-family.md): cousins\n');
      expect(app.fake.memoryPuts.last['if'], isNot('new'), reason: 'the index write names the version it read');
    });

    testWidgets('the index shows how full it is; a file it does not name is flagged', (tester) async {
      final (app, _) = await openChat(tester);
      final files = app.fake.memory['ada']!;
      files['MEMORY.md'] = '- [food](memory/food.md): food\n${'x' * 17 * 1024}';
      files['memory/food.md'] = 'Likes oat milk';
      files['memory/lost.md'] = 'Nobody links here';
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Memory'));
      expect(find.text('17.0 of 16 KB. Too long: the end is cut off before the bot sees it.'), findsOneWidget);
      expect(find.text('Not in the index: Ada will not find this file. Add a line for it to the index.'), findsOneWidget);
    });
  });

  group('the unsent text of a chat', () {
    testWidgets('survives leaving the chat, and goes when it is sent', (tester) async {
      await openChat(tester);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'half a thought');
      await tester.pump();
      await tester.pageBack();
      await frames(tester, 12);
      await tapAndWait(tester, find.text('Ada'));
      expect(find.text('half a thought'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Send'));
      await tester.pageBack();
      await frames(tester, 12);
      await tapAndWait(tester, find.text('Ada'));
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Message')).controller!.text, '');
    });

    testWidgets('survives a restart of the app, per chat and for a chat not created yet', (tester) async {
      final fake = FakeServer();
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      fake.addChat('ada', 'c1', name: 'Haiku');
      await pumpApp(tester, fake: fake, prefs: {'draft:c1': 'from yesterday', 'draft:new:ada': 'a new idea'});
      await tapAndWait(tester, find.text('Ada'));
      expect(find.text('from yesterday'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('New chat'));
      await frames(tester, 12);
      expect(find.text('a new idea'), findsOneWidget);
    });
  });

  group('library', () {
    Future<App> open(WidgetTester tester) async {
      final app = await pumpApp(tester, fake: FakeServer()..addBot('ada', 'Ada'));
      await tapAndWait(tester, find.byTooltip('Skills and prompts'));
      await frames(tester);
      return app;
    }

    testWidgets('lists skills and prompts; one is edited and saved', (tester) async {
      final app = await open(tester);
      expect(find.text('nutrition'), findsOneWidget);
      await tapAndWait(tester, find.text('/remember'));
      await tester.enterText(find.byType(TextField), '---\ndescription: Keep it\n---\nKeep: \$@');
      await tester.tap(find.text('Save'));
      await frames(tester, 16);
      expect(app.fake.library['prompts']!['remember'], '---\ndescription: Keep it\n---\nKeep: \$@');
      expect(find.text('Saved'), findsOneWidget);
      expect(find.text('Keep it'), findsOneWidget, reason: 'the list was read again');
    });

    testWidgets('a new skill starts from the template; an invalid name is refused; delete asks first', (tester) async {
      final app = await open(tester);
      await tapAndWait(tester, find.text('New skill'));
      await tester.enterText(find.byType(TextField), 'My Skill');
      await tapAndWait(tester, find.text('Create'));
      expect(find.text('Use letters, digits and dashes.'), findsOneWidget);
      expect(app.fake.library['skills']!.keys, ['nutrition']);

      await tapAndWait(tester, find.text('New skill'));
      await tester.enterText(find.byType(TextField), 'Travel');
      await tapAndWait(tester, find.text('Create'));
      await frames(tester, 12);
      await tester.tap(find.text('Save'));
      await frames(tester, 16);
      expect(app.fake.library['skills']!['travel'],
          '---\nname: travel\ndescription: When to use this skill.\n---\n\n# travel\n\n');

      await tapAndWait(tester, find.text('travel'));
      await tapAndWait(tester, find.byTooltip('Delete'));
      expect(find.text('Bots that use it lose it.'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Delete'));
      await frames(tester, 16);
      expect(app.fake.library['skills']!.keys, ['nutrition']);
      expect(find.text('travel'), findsNothing);
    });
  });

  testWidgets('files: the bot\'s folders open, text is shown, anything else is saved', (tester) async {
    final (app, _) = await openChat(tester);
    app.fake.addFile('bots/ada/notes/todo.md', utf8.encode('buy milk'));
    app.fake.addFile('bots/ada/data.bin', [0, 1, 2]);
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Edit bot'));
    await tapAndWait(tester, find.byTooltip('Files'));
    await frames(tester);
    expect(find.text('Ada\'s files'), findsOneWidget);
    final names = tester.widgetList<ListTile>(find.byType(ListTile)).map((t) => (t.title! as Text).data).toList();
    expect(names, ['notes', 'data.bin'], reason: 'folders first');
    expect(find.text('1 KB'), findsOneWidget);

    await tapAndWait(tester, find.text('data.bin'));
    expect(app.saver.saved['data.bin'], [0, 1, 2]);
    expect(find.text('Saved data.bin'), findsOneWidget);

    await tapAndWait(tester, find.text('notes'));
    expect(find.text('..'), findsOneWidget);
    await tapAndWait(tester, find.text('todo.md'));
    await frames(tester, 12);
    expect(find.byType(FileView), findsOneWidget);
    expect(find.text('buy milk'), findsOneWidget);
    await tapAndWait(tester, find.byTooltip('Save'));
    expect(utf8.decode(app.saver.saved['todo.md']!), 'buy milk');
    await tester.pageBack();
    await frames(tester, 12);
    await tapAndWait(tester, find.text('..'));
    expect(find.text('data.bin'), findsOneWidget);
    expect(find.byType(FilesScreen), findsOneWidget);
  });

  testWidgets('sent attachments open: a picture full screen, a file as text', (tester) async {
    final message = said('user', 'look')
      ..['attachments'] = [
        {'id': 'up1', 'name': 'meal.png', 'kind': 'image', 'mime': 'image/png'},
        {'id': 'up2', 'name': 'notes.txt', 'kind': 'text', 'mime': 'text/plain'},
      ];
    await openWith(tester, [entry('1', message)], also: (fake) {
      fake.uploads['up1'] = pixel;
      fake.uploads['up2'] = utf8.encode('remember the milk');
    });
    await tapAndWait(tester, find.widgetWithText(ActionChip, 'notes.txt'));
    await frames(tester, 12);
    expect(find.text('remember the milk'), findsOneWidget);
    await tester.pageBack();
    await frames(tester, 12);
    await tapAndWait(tester, find.byType(AuthImage));
    await frames(tester, 12);
    final view = tester.widget<FileView>(find.byType(FileView));
    expect([view.name, view.text, view.bytes], ['meal.png', null, pixel]);
    expect(find.byType(InteractiveViewer), findsOneWidget);
  });

  group('pasting', () {
    testWidgets('a very long paste becomes the file pasted.txt', (tester) async {
      final app = await openDraft(tester);
      final field = find.widgetWithText(TextField, 'Message');
      await tester.enterText(field, 'see: ');
      await tester.enterText(field, 'see: ${'x' * (longPaste + 1)}');
      await frames(tester);
      expect(find.text(longPasteNotice), findsOneWidget);
      expect(find.text('pasted.txt'), findsOneWidget, reason: 'its chip');
      expect(tester.widget<TextField>(field).controller!.text, 'see: ', reason: 'the text stays as it was');
      expect(app.fake.uploads, hasLength(1));

      await tester.enterText(field, 'see: ${'y' * longPaste}');
      await frames(tester);
      expect(app.fake.uploads, hasLength(1), reason: 'at the threshold it is still text');
    });

    testWidgets('a picture from the clipboard or the keyboard is attached', (tester) async {
      await openDraft(tester);
      final field = tester.widget<TextField>(find.widgetWithText(TextField, 'Message'));
      final insertion = field.contentInsertionConfiguration!;
      expect(insertion.allowedMimeTypes, contains('image/png'));
      insertion.onContentInserted(
          KeyboardInsertedContent(mimeType: 'image/png', uri: 'content://clip/1', data: Uint8List.fromList(pixel)));
      await frames(tester);
      final composer = tester.widget<Composer>(find.byType(Composer)).controller;
      expect(composer.attachments.single.file.name, 'pasted.png');
      expect(composer.hasImage, isTrue);
    });

    test('what was pasted is what is new between the two texts', () {
      expect(insertedText('ab', 'aXYb'), 'XY');
      expect(insertedText('', 'XY'), 'XY');
      expect(insertedText('aa', 'aaaa'), 'aa');
    });
  });

  group('thinking level', () {
    test('the levels complete after /thinking and /effort', () {
      List<String> inserts(String text) => suggestionsFor(text, const [], const []).map((s) => s.insert).toList();
      expect(inserts('/thinking '),
          ['/thinking off', '/thinking minimal', '/thinking low', '/thinking medium', '/thinking high']);
      expect(inserts('/effort m'), ['/effort minimal', '/effort medium']);
      expect(suggestionsFor('/thinking o', const [], const []).single.hint, 'Off (fastest)');
      expect(inserts('/thinking x'), isEmpty);
    });

    testWidgets('a change is a quiet note, whoever made it', (tester) async {
      final (app, chat) = await openChat(tester);
      app.fake.emit(chat, {'type': 'thinking_changed', 'thinking': 'high'});
      await frames(tester);
      expect(find.text('Thinking: high'), findsOneWidget);
      app.fake.emit(chat, {'type': 'thinking_changed', 'thinking': 'off'});
      await frames(tester);
      expect(find.text('Thinking: Off (fastest)'), findsOneWidget);
    });

    testWidgets('the menu\'s picker starts at the bot\'s level and sets the chat\'s', (tester) async {
      final (app, chat) = await openChat(tester);
      app.fake.bots.single['thinking'] = 'low';
      await app.container.read(botsProvider.notifier).refresh();
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Thinking level'));
      expect(find.descendant(of: find.widgetWithText(ListTile, 'low'), matching: find.byIcon(Icons.check)),
          findsOneWidget);
      await tapAndWait(tester, find.widgetWithText(ListTile, 'high'));
      expect(chat.thinking, 'high');
      expect(find.text('Thinking: high'), findsOneWidget, reason: 'the server\'s notice writes the note');

      chat.running = true;
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Thinking level'));
      expect(find.descendant(of: find.widgetWithText(ListTile, 'high'), matching: find.byIcon(Icons.check)),
          findsOneWidget);
      await tapAndWait(tester, find.widgetWithText(ListTile, 'medium'));
      expect(chat.thinking, 'high');
      expect(find.text('The chat is answering. Change the thinking level when it is done.'), findsOneWidget);
    });

    testWidgets('a level picked in a draft goes to the chat the first message creates', (tester) async {
      final app = await openDraft(tester);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Thinking level'));
      await tapAndWait(tester, find.widgetWithText(ListTile, 'minimal'));
      expect(app.fake.chats['ada'] ?? const [], isEmpty);
      await sendMessage(tester, 'hello');
      expect(app.fake.chats['ada']!.single.thinking, 'minimal');
    });

    testWidgets('a reopened chat knows its level', (tester) async {
      final fake = FakeServer();
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      fake.addChat('ada', 'c1', name: 'Haiku').thinking = 'medium';
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.text('Ada'));
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Thinking level'));
      expect(find.descendant(of: find.widgetWithText(ListTile, 'medium'), matching: find.byIcon(Icons.check)),
          findsOneWidget);
    });
  });
}
