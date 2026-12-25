/// Level 3 on screen, apart from scheduled tasks and notifications:
/// pictures a bot makes, a profile picture from a prompt, deep
/// research, and the small things 0.4.1 put right.
library;

import 'dart:convert';

import 'package:assistants/chat/tool_labels.dart';
import 'package:assistants/chat/view.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/auth_image.dart';
import 'package:assistants/ui/avatar_generate.dart';
import 'package:assistants/ui/bot_editor_fields.dart';
import 'package:assistants/ui/chat/answer_tile.dart';
import 'package:assistants/ui/chat/chat_list_drawer.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/markdown_view.dart';
import 'package:assistants/ui/file_viewer.dart';
import 'package:assistants/ui/queue_banner.dart';
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;
import 'offline_widget_test.dart' show finish, noticeOffline, stored, users;
import 'transcript_test.dart' show assistantWithCall;

Json toolResult(String id, String tool, {Json details = const {}}) => {
      'role': 'toolResult',
      'toolCallId': id,
      'toolName': tool,
      'content': [
        {'type': 'text', 'text': 'done'}
      ],
      'details': details,
    };

/// A level 3 server that makes pictures, with Ada and her chat "c1".
FakeServer level3({bool pictures = true, int api = 3}) {
  final fake = FakeServer()..autoAnswer = false;
  fake.info['api'] = api;
  fake.info['images'] = {'enabled': pictures, 'model': pictures ? 'image-model' : '', 'used': 3, 'limit': 20};
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addChat('ada', 'c1', name: 'Trip');
  return fake;
}

Future<App> openAda(WidgetTester tester, FakeServer fake, {Size size = const Size(1080, 2400)}) async {
  final app = await pumpApp(tester, fake: fake, size: size);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

Future<void> openEditor(WidgetTester tester) async {
  await tapAndWait(tester, find.byTooltip('More'));
  await tapAndWait(tester, find.text('Edit bot'));
}

void main() {
  group('pictures a bot makes', () {
    testWidgets('"May generate pictures" is a switch of the bot editor and is saved', (tester) async {
      final app = await openAda(tester, level3());
      await openEditor(tester);
      final tile = find.byType(PicturesSwitch);
      await tester.scrollUntilVisible(tile, 200, scrollable: find.byType(Scrollable).first);
      expect(tester.widget<PicturesSwitch>(tile).value, isFalse);
      await tapAndWait(tester, find.descendant(of: tile, matching: find.byType(Switch)));
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.bots.first['images'], isTrue);
    });

    testWidgets('a server without an image model: the switch is off limits and says why', (tester) async {
      await openAda(tester, level3(pictures: false));
      await openEditor(tester);
      final tile = find.byType(PicturesSwitch);
      await tester.scrollUntilVisible(tile, 200, scrollable: find.byType(Scrollable).first);
      expect(tester.widget<SwitchListTile>(find.descendant(of: tile, matching: find.byType(SwitchListTile))).onChanged, isNull);
      expect(find.textContaining('This server makes no pictures'), findsOneWidget);
      // And nothing offers to generate a profile picture.
      expect(find.text('Generate picture…'), findsNothing);
    });

    testWidgets('a level 2 server has no such switch, and is not sent the field', (tester) async {
      final app = await openAda(tester, level3(api: 2));
      await openEditor(tester);
      expect(find.byType(PicturesSwitch), findsNothing);
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Ada L');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.bots.first['name'], 'Ada L');
      expect(app.fake.bots.first.containsKey('images'), isFalse);
    });

    testWidgets('the tool row reads "Made a picture" and shows the JPEG; a tap opens it full screen', (tester) async {
      final fake = level3();
      // A JPEG's first bytes: the server's picture models answer with one.
      fake.addFile('bots/ada/pictures/fox.jpg', [0xff, 0xd8, 0xff, 0xe0, 1, 2, 3]);
      fake.chat('ada', 'c1')!.entries.addAll([
        entry(0, user('Draw a fox')),
        entry(1, assistantWithCall('t1', 'generate_image', {'prompt': 'a red fox'})),
        entry(2, toolResult('t1', 'generate_image', details: {
          'images': [
            {'path': 'bots/ada/pictures/fox.jpg', 'name': 'fox.jpg'}
          ]
        })),
        entry(3, assistant('Here is your fox.')),
      ]);
      await openAda(tester, fake);
      // Folded, as every tool line: the label and the mark to unfold it.
      expect(find.text('Made a picture ▸'), findsOneWidget);
      expect(find.byType(ToolPictures), findsOneWidget);
      await tapAndWait(tester, find.descendant(of: find.byType(ToolPictures), matching: find.byType(AuthImage)));
      await frames(tester);
      expect(find.byType(InteractiveViewer), findsOneWidget);
      expect(find.byTooltip('Save'), findsOneWidget);
      expect(find.byTooltip('Share'), findsOneWidget);
    });

    testWidgets('the worklog stands open while the answer is written, and folds after it', (tester) async {
      const label = ToolLabel('Took a note', 'High water at noon.', 'note');
      Future<void> show(bool live) => tester.pumpWidget(MaterialApp(
          home: Material(child: ToolLine('Took 1 note', const [ToolRow(label, ToolState.done)], live: live))));
      final row = find.textContaining('High water at noon.', findRichText: true);
      await show(true);
      expect(row, findsOneWidget);
      await show(false);
      expect(row, findsNothing);
      // What was closed by hand stays closed while the work goes on.
      await show(true);
      await tester.tap(find.text('Took 1 note ▾'));
      await show(true);
      expect(row, findsNothing);
    });

    testWidgets('the usage line counts the day\'s pictures', (tester) async {
      await pumpApp(tester, fake: level3());
      expect(find.textContaining('3 of 20 pictures'), findsOneWidget);
    });
  });

  group('a profile picture from a prompt', () {
    Future<App> sheet(WidgetTester tester) async {
      final app = await openAda(tester, level3());
      await openEditor(tester);
      await tapAndWait(tester, find.text('Generate picture…'));
      await frames(tester);
      return app;
    }

    testWidgets('the prompt is the server\'s; Generate shows a preview, Try again another, Use takes it', (tester) async {
      final app = await sheet(tester);
      final field = find.descendant(of: find.byType(AvatarGenerateSheet), matching: find.byType(TextField));
      expect(tester.widget<TextField>(field).controller!.text, 'A profile picture for a personal assistant called "Ada".');
      expect(find.text('Use'), findsNothing);
      await tester.enterText(field, 'A paper crane');
      await tapAndWait(tester, find.text('Generate'));
      expect(app.fake.avatarPrompts, ['A paper crane']);
      final preview = find.descendant(of: find.byType(AvatarGenerateSheet), matching: find.byType(CircleAvatar));
      expect(preview, findsOneWidget);
      await tapAndWait(tester, find.text('Try again'));
      expect(app.fake.avatarPrompts, hasLength(2));
      await tapAndWait(tester, find.text('Use'));
      // The second preview, not the first.
      expect(app.fake.avatarUsed, ['p2']);
      expect(find.byType(AvatarGenerateSheet), findsNothing);
      expect(app.fake.bots.first['avatar_version'], 1);
    });

    testWidgets('what the server refuses is shown in its words', (tester) async {
      final app = await sheet(tester);
      app.fake.avatarError = (429, 'images_exhausted', 'The pictures of today are used up (20 of 20).');
      await tapAndWait(tester, find.text('Generate'));
      expect(find.text('The pictures of today are used up (20 of 20).'), findsOneWidget);
      expect(find.text('Use'), findsNothing);
      // The prompt is still there to try again.
      app.fake.avatarError = null;
      await tapAndWait(tester, find.text('Generate'));
      expect(find.text('Use'), findsOneWidget);
    });
  });

  group('deep research', () {
    testWidgets('"Research in depth" puts /deepresearch into the composer', (tester) async {
      final fake = level3()..bots.first['last_chat'] = '';
      fake.chats.clear();
      await openAda(tester, fake);
      await tapAndWait(tester, find.text('Research in depth'));
      final field = tester.widget<TextField>(find.byType(TextField).last);
      expect(field.controller!.text, '/deepresearch ');
      expect(fake.prompts, isEmpty, reason: 'the question is still to be typed');
    });

    testWidgets('not offered by a level 2 server or for a bot without web access', (tester) async {
      final fake = level3(api: 2)..bots.first['last_chat'] = '';
      fake.chats.clear();
      await openAda(tester, fake);
      expect(find.text('Research a question'), findsOneWidget);
      expect(find.text('Research in depth'), findsNothing);
    });

    FakeServer withReport({int api = 3}) {
      final fake = level3(api: api);
      const path = 'bots/ada/research/heat-pumps/report.md';
      fake.addFile(path, utf8.encode('# Heat pumps\n\nThey move heat.\n'));
      Json wrote(String id) => toolResult(id, 'write', details: {
            'files': [
              {'path': path, 'name': 'report.md'}
            ]
          });
      fake.chat('ada', 'c1')!.entries.addAll([
        entry(0, user('/deepresearch heat pumps')),
        entry(1, assistantWithCall('t1', 'write', {'path': 'research/heat-pumps/report.md'})),
        entry(2, wrote('t1')),
        // Written twice in one answer: still one chip.
        entry(3, assistantWithCall('t2', 'write', {'path': 'research/heat-pumps/report.md'})),
        entry(4, wrote('t2')),
        entry(5, assistant('The report is ready.')),
      ]);
      return fake;
    }

    testWidgets('a file an answer wrote is one chip under it, opening the Markdown rendered', (tester) async {
      final app = await openAda(tester, withReport());
      final chip = find.widgetWithText(ActionChip, 'report.md');
      expect(chip, findsOneWidget);
      await tapAndWait(tester, chip);
      await frames(tester);
      expect(find.descendant(of: find.byType(FileView), matching: find.byType(MarkdownView)), findsOneWidget);
      expect(richText('Heat pumps'), findsOneWidget);
      // The source is a tap away, and so are share and save.
      await tapAndWait(tester, find.byTooltip('Show source'));
      expect(find.textContaining('# Heat pumps'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Save'));
      expect(utf8.decode(app.saver.saved['report.md']!), startsWith('# Heat pumps'));
      await tapAndWait(tester, find.byTooltip('Share'));
      expect(app.share.files.keys.single, 'report.md');
    });

    testWidgets('a level 2 server shows no file chips', (tester) async {
      await openAda(tester, withReport(api: 2));
      expect(find.widgetWithText(ActionChip, 'report.md'), findsNothing);
    });

    testWidgets('the tools\' own status is the status line while it runs', (tester) async {
      final app = await openAda(tester, level3());
      final chat = app.fake.chat('ada', 'c1')!;
      app.fake.startRun(chat, '/deepresearch heat pumps');
      app.fake.emit(chat, {
        'type': 'tool_execution_start',
        'toolCallId': 't1',
        'toolName': 'web_fetch',
        'args': {'url': 'https://example.org/heat'},
      });
      app.fake.emit(chat, {
        'type': 'extension_ui_request',
        'method': 'setStatus',
        'statusKey': 'assistants',
        'statusText': 'Reading source 7 of 25: example.org',
      });
      await frames(tester);
      expect(find.textContaining('Reading source 7 of 25: example.org'), findsOneWidget);
      // The tool is done and the status still stands on the server:
      // the line says what happens now.
      app.fake.emit(chat, {'type': 'tool_execution_end', 'toolCallId': 't1', 'toolName': 'web_fetch', 'result': {}});
      await frames(tester);
      expect(find.textContaining('Reading source'), findsNothing);
      expect(find.textContaining('Thinking'), findsOneWidget);
      app.fake.answer(chat, 'Done.');
      await frames(tester);
      expect(find.textContaining('Reading source'), findsNothing);
    });
  });

  group('a message on its way', () {
    testWidgets('is kept in the offline queue until its ack, unseen', (tester) async {
      final app = await openAda(tester, level3());
      final queue = app.container.read(queueProvider);
      app.fake.silent = true; // sent, and no ack comes
      await sendMessage(tester, 'do not lose me');
      expect(queue.held, 1);
      // On the phone's storage, which is what survives the app.
      final kept = (jsonDecode((await SharedPreferences.getInstance()).getString(PrefsQueueStore.key)!) as List).single as Map;
      expect([kept['text'], kept['chat'], kept['state']], ['do not lose me', 'c1', 'sending']);
      // Nothing waits as far as anyone can see.
      expect(queue.items, isEmpty);
      expect(queue.waiting, 0);
      expect(find.textContaining('waiting'), findsNothing);
      await finish(app);
    });

    testWidgets('and let go when the server has it', (tester) async {
      final app = await openAda(tester, level3()..autoAnswer = true);
      await sendMessage(tester, 'arrives');
      await frames(tester, 8);
      final queue = app.container.read(queueProvider);
      expect(queue.held, 0);
      expect(queue.items, isEmpty);
      expect(users(app.fake, 'c1'), ['arrives']);
    });

    testWidgets('the app died with one on its way: the next start sends it, under its client_id', (tester) async {
      final fake = level3()..autoAnswer = true;
      final left = PendingMessage(bot: 'ada', chat: 'c1', text: 'from before', state: PendingState.sending);
      final app = await pumpApp(tester, fake: fake, prefs: stored([left]));
      await frames(tester, 12);
      expect(users(fake, 'c1'), ['from before']);
      expect(fake.prompts.single['client_id'], left.id);
      expect(app.container.read(queueProvider).isEmpty, isTrue);
    });

    testWidgets('the link broke meanwhile: it waits like any queued message', (tester) async {
      final app = await openAda(tester, level3());
      app.fake.silent = true;
      await sendMessage(tester, 'in flight');
      await app.fake.setOffline(true);
      await noticeOffline(tester);
      final queue = app.container.read(queueProvider);
      expect(queue.items.single.text, 'in flight');
      expect(queue.held, 0);
      await finish(app);
    });
  });

  group('small things', () {
    testWidgets('Shared links say which bot a link belongs to', (tester) async {
      final fake = level3();
      fake.chat('ada', 'c1')!.entries.addAll([entry(0, user('Hi')), entry(1, assistant('Hello.'))]);
      fake.shares.add({
        'id': 's1',
        'bot': 'ada',
        'bot_name': 'Ada',
        'chat': 'c1',
        'title': 'Trip',
        'created': '2026-12-18T10:00:00Z',
        'url': 'https://bots.example.org/s/s1',
        'views': 0,
      });
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Shared links'), 300, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.text('Shared links'));
      expect(find.textContaining('Ada · '), findsOneWidget);
    });

    testWidgets('a long branch title is cut in front of "(branch 2)", which stays whole', (tester) async {
      await tester.pumpWidget(const MaterialApp(
          home: Scaffold(
              body: SizedBox(
                  width: 220,
                  child: ChatTitle('Planning the long walk across the Rhodope mountains in May (branch 2)')))));
      final mark = find.text(' (branch 2)');
      expect(mark, findsOneWidget);
      // All of the mark is inside the 220 px, on the title's one line.
      expect(tester.getTopRight(mark).dx, lessThanOrEqualTo(220));
      expect(tester.getSize(mark).height, tester.getSize(find.textContaining('Planning')).height);
      // A title without the mark is one plain text.
      await tester.pumpWidget(const MaterialApp(home: Scaffold(body: ChatTitle('Trip (to the branch office)'))));
      expect(find.text('Trip (to the branch office)'), findsOneWidget);
    });

    testWidgets('at 308 dp the chat bar keeps the bot\'s name and moves actions into the menu', (tester) async {
      // 308 dp wide at the harness's pixel ratio.
      final fake = level3();
      fake.chat('ada', 'c1')!.entries.addAll([entry(0, user('Hi')), entry(1, assistant('Hello.'))]);
      final app = await pumpApp(tester, fake: fake, size: const Size(308 * 2.625, 2400));
      await tapAndWait(tester, find.text('Ada'));
      expect(MediaQuery.sizeOf(tester.element(find.byType(ChatScreen))).width, lessThan(narrowChatBar));
      final name = find.descendant(of: find.byType(ChatScreen), matching: find.text('Ada')).first;
      final painted = tester.renderObject<RenderParagraph>(name);
      expect(painted.didExceedMaxLines, isFalse, reason: 'the name is not cut');
      expect(find.byTooltip('New chat'), findsNothing);
      expect(find.byTooltip('Chats'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('New chat'), findsOneWidget);
      expect(find.textContaining('Model'), findsOneWidget);
      await tapAndWait(tester, find.text('New chat'));
      expect(app.fake.chats.length, 1, reason: 'a draft: nothing made on the server yet');
      expect(find.textContaining('Hi, I\'m Ada.'), findsOneWidget);
    });

    testWidgets('at a usual width the actions stay in the bar', (tester) async {
      await openAda(tester, level3());
      expect(find.byTooltip('New chat'), findsOneWidget);
    });

    testWidgets('the queue banner\'s text keeps clear of its edges', (tester) async {
      final fake = level3();
      final bots = jsonEncode(fake.bots);
      fake.offline = true;
      final app = await pumpApp(tester,
          fake: fake, prefs: stored([PendingMessage(bot: 'ada', chat: 'c1', text: 'kept')])..['bots_cache'] = bots);
      await frames(tester);
      final banner = tester.getRect(find.byType(QueueBanner));
      final text = tester.getRect(find.textContaining('message waiting'));
      expect(text.top - banner.top, greaterThanOrEqualTo(8));
      expect(banner.bottom - text.bottom, greaterThanOrEqualTo(8));
      await finish(app);
    });
  });
}
