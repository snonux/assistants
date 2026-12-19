// The "New bot" screen is the bot editor: what can be changed on a bot
// can be set before it exists, its picture included (from a prompt
// with API level 5), and one tap on Create makes the bot with all of it.
import 'package:assistants/ui/avatar_generate.dart';
import 'package:assistants/ui/bot_editor.dart';
import 'package:assistants/ui/bot_editor_fields.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

/// A server of [api] that makes pictures, with one bot, Ada.
FakeServer server({int api = 5, bool pictures = true}) {
  final fake = FakeServer()..autoAnswer = false;
  fake.info['api'] = api;
  fake.info['images'] = {'enabled': pictures, 'model': pictures ? 'image-model' : '', 'used': 3, 'limit': 20};
  fake.addBot('ada', 'Ada');
  return fake;
}

Future<App> newBot(WidgetTester tester, FakeServer fake) async {
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.byTooltip('New bot'));
  return app;
}

/// The widget types the editor is made of, in order: what the two
/// screens are compared by.
List<Type> settings(WidgetTester tester) => [
      for (final w in tester.widgetList(find.descendant(
          of: find.byType(BotEditorScreen),
          matching: find.byWidgetPredicate((w) =>
              w is ThinkingPicker || w is PicturesSwitch || w is ToolsPicker || w is SkillsList || w is AccentPicker))))
        w.runtimeType
    ];

Future<void> generate(WidgetTester tester, {String? prompt}) async {
  await tapAndWait(tester, find.text('Generate picture…'));
  await frames(tester);
  if (prompt != null) {
    await tester.enterText(
        find.descendant(of: find.byType(AvatarGenerateSheet), matching: find.byType(TextField)), prompt);
  }
  await tapAndWait(tester, find.text('Generate'));
}

void main() {
  testWidgets('the new bot screen has every setting the editor has', (tester) async {
    final app = await newBot(tester, server());
    expect(find.text('New bot'), findsOneWidget);
    final created = settings(tester);
    for (final label in ['Name', 'Persona', 'Model', 'Web access', 'Generate picture…']) {
      expect(find.text(label), findsWidgets, reason: label);
    }
    expect(find.bySemanticsLabel('Change avatar'), findsOneWidget);
    await tester.pageBack();
    await frames(tester, 20);
    await tester.longPress(find.text('Ada'));
    await frames(tester, 20);
    expect(find.text('Edit Ada'), findsOneWidget);
    expect(created, settings(tester));
    expect(created, containsAll([PicturesSwitch, ToolsPicker, SkillsList, AccentPicker]));
    expect(app.fake.bots, hasLength(1), reason: 'looking creates nothing');
  });

  testWidgets('a picture is generated before the bot exists, and Create sends the bot and then the picture',
      (tester) async {
    final app = await newBot(tester, server());
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Fox');
    await tester.pump();
    await tapAndWait(tester, find.text('Generate picture…'));
    await frames(tester);
    // The suggestion is made from what was typed, not from a stored bot.
    expect(app.fake.draftPromptAsks.single['name'], 'Fox');
    final field = find.descendant(of: find.byType(AvatarGenerateSheet), matching: find.byType(TextField));
    expect(tester.widget<TextField>(field).controller!.text, contains('"Fox"'));
    expect(app.fake.avatarPrompts, isEmpty, reason: 'nothing is made before Generate');
    await tester.enterText(field, 'A red fox');
    await tapAndWait(tester, find.text('Generate'));
    await tapAndWait(tester, find.text('Try again'));
    expect(app.fake.avatarPrompts, ['A red fox', 'A red fox']);
    await tapAndWait(tester, find.text('Use'));
    expect(find.byType(AvatarGenerateSheet), findsNothing);
    // Nothing is stored yet: there is no bot.
    expect(app.fake.avatarUsed, isEmpty);
    expect(app.fake.avatarPuts, isEmpty);
    expect(app.fake.bots, hasLength(1));

    // Settings that are not the defaults, in the same go.
    final web = find.widgetWithText(SwitchListTile, 'Web access');
    await tester.scrollUntilVisible(web, 200, scrollable: find.byType(Scrollable).first);
    await tapAndWait(tester, web);
    final pictures = find.byType(PicturesSwitch);
    await tester.scrollUntilVisible(pictures, 200, scrollable: find.byType(Scrollable).first);
    await tapAndWait(tester, find.descendant(of: pictures, matching: find.byType(Switch)));
    final colour = find.bySemanticsLabel('Colour #0e9f8e');
    await tester.scrollUntilVisible(colour, 200, scrollable: find.byType(Scrollable).first);
    await tapAndWait(tester, colour);

    await tapAndWait(tester, find.text('Create'));
    await frames(tester, 20); // the editor's way out
    final bot = app.fake.bots.last;
    expect([bot['name'], bot['web'], bot['images'], bot['accent']], ['Fox', false, true, '#0e9f8e']);
    expect(app.fake.avatarPuts.single.$1, bot['id']);
    expect(app.fake.avatarPuts.single.$2, tinyPng, reason: 'the preview that was shown is what is stored');
    expect(bot['avatar_version'], 1);
    expect(find.byType(BotEditorScreen), findsNothing);
  });

  testWidgets('a picture that cannot be stored leaves the bot created, once, and says so', (tester) async {
    final app = await newBot(tester, server());
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Fox');
    await generate(tester, prompt: 'A red fox');
    await tapAndWait(tester, find.text('Use'));
    app.fake.avatarPutError = (400, 'The avatar is not a picture.');
    await tapAndWait(tester, find.text('Create'));
    await frames(tester, 20);
    expect(app.fake.bots.map((b) => b['name']), ['Ada', 'Fox']);
    expect(app.fake.bots.last['avatar_version'], 0);
    expect(find.textContaining('Fox was created, but its picture was not saved: The avatar is not a picture.'),
        findsOneWidget);
    // The editor is closed: a second tap on Create cannot make a second Fox.
    expect(find.byType(BotEditorScreen), findsNothing);
  });

  testWidgets('a bot that cannot be created keeps the form and its picture', (tester) async {
    final app = await newBot(tester, server());
    await generate(tester, prompt: 'A red fox');
    await tapAndWait(tester, find.text('Use'));
    await tapAndWait(tester, find.text('Create')); // no name yet
    expect(find.text('Give the bot a name'), findsOneWidget);
    expect(find.byType(BotEditorScreen), findsOneWidget);
    expect(app.fake.bots, hasLength(1));
    expect(app.fake.avatarPuts, isEmpty);
  });

  testWidgets('the day\'s cap is said in the sheet, and nothing is kept', (tester) async {
    final app = await newBot(tester, server());
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Fox');
    app.fake.avatarError = (429, 'image_limit', 'The daily limit of 20 pictures is used up.');
    await generate(tester, prompt: 'A red fox');
    expect(find.text('The daily limit of 20 pictures is used up.'), findsOneWidget);
    expect(find.text('Use'), findsNothing);
  });

  testWidgets('a level 4 server: the picture from a prompt waits for the bot, and says so', (tester) async {
    final app = await newBot(tester, server(api: 4));
    final button = find.widgetWithText(TextButton, 'Generate picture…');
    expect(tester.widget<TextButton>(button).onPressed, isNull);
    expect(find.textContaining('Create the bot first'), findsOneWidget);
    expect(app.fake.draftPromptAsks, isEmpty);
  });

  testWidgets('a server without an image model offers no generated picture', (tester) async {
    await newBot(tester, server(pictures: false));
    expect(find.text('Generate picture…'), findsNothing);
    expect(find.bySemanticsLabel('Change avatar'), findsOneWidget);
  });
}
