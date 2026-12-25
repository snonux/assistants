/// What the run through every screen on an emulator found (December
/// 2026): editors that lost what was typed on Back, a message box
/// without the keyboard, and small things beside them.
library;

import 'dart:io';

import 'package:assistants/chat/composer_controller.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/platform/pickers.dart';
import 'package:assistants/platform/share_intake.dart';
import 'package:assistants/ui/bot_editor.dart';
import 'package:assistants/ui/chat/transcript_list.dart';
import 'package:assistants/ui/format.dart';
import 'package:assistants/ui/library_screen.dart';
import 'package:assistants/ui/memory_screen.dart';
import 'package:assistants/ui/persona_editor.dart';
import 'package:assistants/ui/schedule_editor.dart';
import 'package:assistants/ui/vault_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';

import 'chat_test.dart' show openChat, openDraft;
import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;

final _asked = find.text('Discard your changes?');

/// Back asks, "Keep editing" keeps [typed], "Discard" leaves [editor].
Future<void> leaves(WidgetTester tester, Type editor, String typed) async {
  await tester.binding.handlePopRoute();
  await frames(tester);
  expect(_asked, findsOneWidget);
  await tapAndWait(tester, find.text('Keep editing'));
  expect(find.byType(editor), findsOneWidget);
  expect(find.text(typed), findsWidgets);
  await tester.binding.handlePopRoute();
  await frames(tester);
  await tapAndWait(tester, find.text('Discard'));
  await frames(tester, 20);
  expect(find.byType(editor), findsNothing);
}

/// Back out of an untouched [editor] asks nothing.
Future<void> leavesQuietly(WidgetTester tester, Type editor) async {
  expect(find.byType(editor), findsOneWidget);
  await tester.binding.handlePopRoute();
  await frames(tester, 20);
  expect(_asked, findsNothing);
  expect(find.byType(editor), findsNothing);
}

TextField _box(WidgetTester tester) => tester.widget<TextField>(find.widgetWithText(TextField, 'Message'));

void main() {
  group('Back out of an editor with changes asks first', () {
    testWidgets('a bot and its persona', (tester) async {
      await openChat(tester);
      Future<void> open() async {
        await tapAndWait(tester, find.byTooltip('More'));
        await tapAndWait(tester, find.text('Edit bot'));
      }

      await open();
      await leavesQuietly(tester, BotEditorScreen);
      await open();
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Eve');
      await tester.pump();
      await leaves(tester, BotEditorScreen, 'Eve');

      await open();
      await tapAndWait(tester, find.byIcon(Icons.edit_outlined));
      await tester.enterText(find.byType(TextField).last, 'You are Eve.');
      await tester.pump();
      await leaves(tester, PersonaEditor, 'You are Eve.');
      // A persona taken over with Done is a change of the bot.
      await tapAndWait(tester, find.byIcon(Icons.edit_outlined));
      await tester.enterText(find.byType(TextField).last, 'You are Eve.');
      await tapAndWait(tester, find.text('Done'));
      expect(_asked, findsNothing);
      await leaves(tester, BotEditorScreen, 'You are Eve.');
    });

    testWidgets('a memory file, but not once it is saved', (tester) async {
      final (app, _) = await openChat(tester);
      app.fake.memory['ada']!['memory/food.md'] = 'Likes tea';
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Memory'));
      await tapAndWait(tester, find.text('food.md'));
      await tester.enterText(find.byType(TextField), 'Likes coffee');
      await tester.pump();
      await leaves(tester, MemoryEditor, 'Likes coffee');
      await tapAndWait(tester, find.text('food.md'));
      await tester.enterText(find.byType(TextField), 'Likes coffee');
      await tapAndWait(tester, find.text('Save'));
      expect(_asked, findsNothing);
      expect(app.fake.memory['ada']!['memory/food.md'], 'Likes coffee');
    });

    testWidgets('a prompt', (tester) async {
      await pumpApp(tester);
      await tapAndWait(tester, find.byTooltip('Skills and prompts'));
      await tapAndWait(tester, find.text('/remember'));
      await tester.enterText(find.byType(TextField), 'Other');
      await tester.pump();
      await leaves(tester, ResourceEditor, 'Other');
    });

    testWidgets('a scheduled task; the sentence about a missing prompt goes when it is typed', (tester) async {
      final fake = FakeServer();
      fake.info['api'] = 3;
      fake.addBot('ada', 'Ada');
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.text('Ada'));
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Scheduled tasks'));
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('Write what the bot should be asked.'), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'News?');
      await tester.pump();
      expect(find.text('Write what the bot should be asked.'), findsNothing);
      await leaves(tester, ScheduleEditorScreen, 'News?');
    });

    testWidgets('a saved login', (tester) async {
      await pumpApp(tester);
      tester
          .state<NavigatorState>(find.byType(Navigator).first)
          .push(MaterialPageRoute<void>(builder: (_) => const VaultEditorScreen()));
      await frames(tester, 20);
      await tester.enterText(find.widgetWithText(TextField, 'Label'), 'Gazette');
      await tester.pump();
      await leaves(tester, VaultEditorScreen, 'Gazette');
    });
  });

  testWidgets('a picker does not bring the keyboard back to a form', (tester) async {
    await openChat(tester);
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Edit bot'));
    await tester.showKeyboard(find.widgetWithText(TextField, 'Name'));
    expect(tester.testTextInput.isVisible, isTrue);
    await tapAndWait(tester, find.text('Vision Model'));
    await tester.binding.handlePopRoute();
    await frames(tester, 20);
    expect(find.byType(BotEditorScreen), findsOneWidget);
    expect(tester.testTextInput.isVisible, isFalse);
  });

  testWidgets('editing a sent message and a starter put the cursor into the box', (tester) async {
    final fake = FakeServer();
    fake.info['api'] = 2;
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Trip').entries.addAll([entry(0, user('Hi')), entry(1, assistant('Hello.'))]);
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    expect(_box(tester).focusNode!.hasFocus, isFalse);
    await tapAndWait(tester, find.byTooltip('Edit this message'));
    expect(_box(tester).controller!.text, 'Hi');
    expect(_box(tester).focusNode!.hasFocus, isTrue);
  });

  testWidgets('a starter to complete opens the keyboard', (tester) async {
    await openDraft(tester);
    await tapAndWait(tester, find.text('Research a question'));
    expect(_box(tester).controller!.text, '/research ');
    expect(_box(tester).focusNode!.hasFocus, isTrue);
  });

  testWidgets('/prompts opens the library at the prompts', (tester) async {
    final fake = FakeServer();
    for (var i = 0; i < 30; i++) {
      fake.library['skills']!['skill-$i'] = '---\ndescription: Number $i\n---\n';
    }
    await openDraft(tester, fake: fake);
    await sendMessage(tester, '/skills');
    await frames(tester, 20);
    final prompts = find.text('Prompts');
    final height = tester.view.physicalSize.height / tester.view.devicePixelRatio;
    expect(tester.getTopLeft(prompts).dy, greaterThan(height));
    await tester.pageBack();
    await frames(tester, 20);
    await sendMessage(tester, '/prompts');
    await frames(tester, 20);
    expect(tester.getTopLeft(prompts).dy, lessThan(height));
  });

  testWidgets('the chat\'s bar keeps the colour of the page while the chat is scrolled under it', (tester) async {
    final fake = FakeServer();
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Long').entries.addAll([
      for (var i = 0; i < 20; i++) ...[
        entry(2 * i, user('Hi $i')),
        entry(2 * i + 1, assistant(List.filled(10, 'A line.').join('\n\n'))),
      ],
    ]);
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await frames(tester, 20);
    Color bar() => tester
        .widget<Material>(find.descendant(of: find.byType(AppBar), matching: find.byType(Material)).first)
        .color!;
    final page = Theme.of(tester.element(find.byType(AppBar))).colorScheme.surface;
    await tester.drag(find.byType(TranscriptList), const Offset(0, 900));
    await frames(tester);
    expect(bar(), page);
  });

  testWidgets('the context line has room for its text at the largest text size', (tester) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    final fake = FakeServer()
      ..models[0]['context_window'] = 128000
      ..answerFields = {
        'provider': 'ollama-cloud',
        'model': 'vision-model',
        'stats': {'context_tokens': 12300},
      };
    await openDraft(tester, fake: fake);
    await sendMessage(tester, 'Hi there');
    final text = find.text('Context 12.3k / 128k (10%)');
    final paragraph = tester.renderObject<RenderParagraph>(find.descendant(of: text, matching: find.byType(RichText)));
    expect(paragraph.size.height, greaterThanOrEqualTo(paragraph.getMaxIntrinsicHeight(double.infinity)));
  });

  testWidgets('a shared text goes behind the unsent draft; a very long one is a file', (tester) async {
    final share = FakeShare();
    final fake = FakeServer()..addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Trip');
    await pumpApp(tester, fake: fake, share: share);
    Future<String> shared(String text) async {
      share.controller.add(SharedContent(text: text));
      await frames(tester);
      await tapAndWait(tester, find.text('Continue last'));
      await frames(tester, 20);
      return tester.widget<TextField>(find.byType(TextField).last).controller!.text;
    }

    await tapAndWait(tester, find.text('Ada'));
    await tester.enterText(find.byType(TextField).last, 'Look at this:');
    await tapAndWait(tester, find.byTooltip('Back'));
    await frames(tester, 12);
    expect(await shared('https://example.org/a'), 'Look at this:\n\nhttps://example.org/a');
    await tapAndWait(tester, find.byTooltip('Back'));
    await frames(tester, 12);
    expect(await shared('x' * (longPaste + 1)), 'Look at this:\n\nhttps://example.org/a');
    expect(find.text('pasted.txt'), findsOneWidget);
  });

  test('a picked picture has a name for people', () {
    expect(pickedName('scaled_1000000020.png'), '1000000020.png');
    expect(pickedName('scaled_d97e5009-1f80-4f9c-a575-5fefd382123b288693121996193817.jpg'), 'photo.jpg');
    expect(pickedName('Invoice 12.pdf'), 'Invoice 12.pdf');
  });

  test('the notice of a lost connection names no address', () {
    expect(describeIoError(HttpException('Connection closed', uri: Uri.parse('https://bots.example.org/x'))),
        'The server closed the connection');
  });

  test('a figure keeps its unit on its line', () {
    expect(keepUnits('gemma4 31B · 1.9k tok/s · first token 0.8 s'),
        'gemma4 31B · 1.9k\u00a0tok/\u2060s · first token 0.8\u00a0s');
  });
}
