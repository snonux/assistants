/// Behaviour shared with the web UI (../web/src is the reference for
/// what happens and how it is worded).
library;

import 'package:assistants/chat/phase.dart';
import 'package:assistants/chat/transcript.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/models/catalog.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/command_suggestions.dart';
import 'package:assistants/ui/chat/commands.dart';
import 'package:assistants/ui/setup_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'chat_test.dart' show openChat, openDraft, photo, textFile;
import 'fakes.dart';
import 'harness.dart';

void main() {
  group('settings', () {
    testWidgets('Sign out forgets the server and its password and shows the setup', (tester) async {
      final fake = FakeServer()..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake);
      await app.container.read(serverProvider.notifier).save(testServer);
      expect(app.secrets.values['token'], 'tok');
      await tapAndWait(tester, find.byTooltip('Settings'));
      // Far down the settings by now: the list builds it when scrolled to.
      await tester.scrollUntilVisible(find.text('Sign out'), 300, scrollable: find.byType(Scrollable).first);
      // Wholly on screen, not just its first pixels: the tap goes to its middle.
      await tester.ensureVisible(find.text('Sign out'));
      await tester.pump();
      await tapAndWait(tester, find.text('Sign out'));
      expect(find.text('Sign out?'), findsOneWidget);
      await tapAndWait(tester, find.widgetWithText(FilledButton, 'Sign out'));
      await frames(tester, 12);
      expect(find.text('Connect the app to your assistants server.'), findsOneWidget);
      expect(find.byType(SetupScreen), findsOneWidget);
      expect(app.secrets.values['token'], '');
      expect((await SharedPreferences.getInstance()).getString('server'), isNull);
      expect(app.container.read(apiProvider), isNull);
    });
  });

  group('bot editor', () {
    test('the tool presets are the web UI\'s; another set is custom', () {
      expect(presetOf([])?.label, 'Everything');
      expect(presetOf(['bash'])?.label, 'No shell');
      expect(presetOf(['ls', 'find', 'grep', 'edit', 'write', 'read', 'bash'])?.label, 'Chat only');
      expect(presetOf(['read']), isNull);
      expect(accentChoices.first, newBot.accent);
      expect(thinkingLevels.map(thinkingLabel), ['Off (fastest)', 'minimal', 'low', 'medium', 'high']);
    });

    testWidgets('Tools: a preset is saved as disabled_tools; a custom set stays unless changed', (tester) async {
      final fake = FakeServer();
      fake.addBot('b', 'Ada')['disabled_tools'] = ['read'];
      await pumpApp(tester, fake: fake);
      await tester.longPress(find.text('Ada'));
      await frames(tester);
      expect(find.textContaining('Applies to new chats; open chats keep their model'), findsOneWidget);
      expect(find.textContaining('Sees images.'), findsOneWidget);
      await tester.ensureVisible(find.text('Custom'));
      expect(find.textContaining('A set of tools chosen through the API.'), findsOneWidget);
      await tapAndWait(tester, find.text('Save'));
      expect(fake.bots.single['disabled_tools'], ['read']);
      await frames(tester, 12); // the editor's way out

      await tester.longPress(find.text('Ada'));
      await frames(tester);
      await tester.ensureVisible(find.text('Custom'));
      await tapAndWait(tester, find.text('Custom'));
      await tapAndWait(tester, find.text('No shell').last);
      expect(find.textContaining('runs no commands'), findsOneWidget);
      await tapAndWait(tester, find.text('Save'));
      expect(fake.bots.single['disabled_tools'], ['bash']);
    });
  });

  group('composer', () {
    const commands = [
      CommandInfo(name: 'compact'),
      CommandInfo(name: 'nutrition', argumentHint: '[what]', description: 'Calories'),
      CommandInfo(name: 'new'),
      CommandInfo(name: 'memory'),
      CommandInfo(name: 'remember'),
      CommandInfo(name: 'model'),
    ];
    const models = [
      ModelInfo(id: 'ollama-cloud/vision-model', name: 'Vision Model'),
      ModelInfo(id: 'ollama-cloud/text-model', name: 'Text Model'),
      ModelInfo(id: 'openrouter/x', name: 'Router X', available: false),
    ];
    List<String> inserts(String typed) => [for (final s in suggestionsFor(typed, withLocal(commands), models)) s.insert];

    test('slash commands match anywhere in the name, prefix matches first, memory commands before equals', () {
      // The names that start with what was typed first, the bot's memory
      // commands leading; then the names that only contain it.
      expect(inserts('/m').take(3), ['/memory ', '/model ', '/mem']);
      expect(inserts('/m').indexOf('/remember '), lessThan(inserts('/m').indexOf('/compact ')));
      expect(inserts('/n').take(3), ['/new', '/newbot ', '/nutrition '], reason: 'equals keep the list\'s order');
      // No cap: every command of the app, and the bot's that are not also the app's.
      expect(inserts('/'), hasLength(appCommands.length + 4));
      expect(inserts('/').take(2), ['/memory ', '/remember ']);
      expect(inserts('/nutrition now'), isEmpty);
      expect(suggestionsFor('/nu', commands, models).single.label, '/nutrition [what]');
      // A command that takes nothing stands without a space: sending it runs it.
      expect(suggestionsFor('/cl', withLocal(const []), models).single.insert, '/clear');
      // Found by its other name too, and the exact name comes first.
      expect(inserts('/del').first, '/clear');
      expect(inserts('/theme').first, '/theme ');
    });

    test('/model completes the ids of the models that can answer', () {
      expect(inserts('/model '), ['/model ollama-cloud/vision-model', '/model ollama-cloud/text-model']);
      expect(inserts('/model text'), ['/model ollama-cloud/text-model']);
      expect(inserts('/model VISION'), ['/model ollama-cloud/vision-model']);
      expect(inserts('/model x y'), isEmpty);
    });

    testWidgets('the list is offered while typing; a tap completes it', (tester) async {
      await openDraft(tester);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), '/model te');
      await frames(tester);
      await tapAndWait(tester, find.text('Text Model'));
      final field = tester.widget<TextField>(find.byType(TextField));
      expect(field.controller!.text, '/model ollama-cloud/text-model');
      expect(find.text('Text Model'), findsNothing, reason: 'nothing left to complete');
    });

    testWidgets('a long press on Send offers "Send after this answer"', (tester) async {
      final (app, chat) = await openChat(tester, auto: false);
      await sendMessage(tester, 'first');
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'and then this');
      await tester.pump();
      await tester.longPress(find.byTooltip('Send'));
      await frames(tester);
      await tapAndWait(tester, find.text('Send after this answer'));
      final prompts = app.fake.prompts;
      expect([for (final p in prompts) p['follow_up']], [false, true]);
      expect(prompts.last['text'], 'and then this');
      expect(find.text('Queued: read after the current step'), findsOneWidget);
      app.fake.settleRun(chat);
    });

    testWidgets('a document without text says so on its chip', (tester) async {
      final fake = FakeServer()..extracted = false;
      final app = await openDraft(tester, fake: fake);
      app.picker.next = [textFile('scan.pdf')];
      await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
      await tapAndWait(tester, find.text('Files'));
      expect(find.textContaining('(no text found)'), findsOneWidget);
    });

    testWidgets('the vision offer never picks a simulated model', (tester) async {
      final fake = FakeServer();
      fake.models = [
        {'id': 'mac-studio-sim/slow', 'name': 'Slow Sim', 'vision': true, 'simulated': true, 'available': true},
        {'id': 'ollama-cloud/text-model', 'name': 'Text Model', 'vision': false, 'available': true},
        {'id': 'ollama-cloud/vision-model', 'name': 'Vision Model', 'vision': true, 'available': true},
      ];
      final app = await openDraft(tester, fake: fake, model: 'ollama-cloud/text-model');
      app.picker.next = [photo()];
      await tapAndWait(tester, find.byTooltip('Take a photo'));
      expect(find.text('Text Model cannot see images.'), findsOneWidget);
      expect(find.text('Use Vision Model'), findsOneWidget);
      expect(find.text('Use Slow Sim'), findsNothing);
    });
  });

  group('an empty chat', () {
    testWidgets('offers the web UI\'s four starters and the camera', (tester) async {
      final app = await openDraft(tester);
      expect(find.text('Ask me something, send me a photo or a file, or tell me what to remember.'), findsOneWidget);
      for (final label in ['What can you do?', 'Remember something', 'Research a question', 'Calories of a meal']) {
        expect(find.widgetWithText(ActionChip, label), findsOneWidget);
      }
      expect(find.text('Take a photo'), findsOneWidget);
      await tapAndWait(tester, find.text('Remember something'));
      expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, '/remember ');
      expect(app.fake.prompts, isEmpty, reason: 'a starter is only put into the composer');
    });

    testWidgets('"Calories of a meal" opens the camera too', (tester) async {
      final app = await openDraft(tester);
      app.picker.next = [photo()];
      await tapAndWait(tester, find.text('Calories of a meal'));
      expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, '/nutrition ');
      expect(find.byTooltip('Remove meal.jpg'), findsOneWidget);
    });
  });

  group('status texts as in the web UI', () {
    test('waking, retrying and compaction', () {
      final t = Transcript();
      t.apply({'type': 'starting'});
      expect(t.phase.label('Ada'), 'Waking up…');
      t.apply({'type': 'agent_start'});
      t.apply({'type': 'auto_retry_start', 'attempt': 2, 'maxAttempts': 5, 'delayMs': 4200});
      expect(t.phase.label('Ada'), 'The provider is busy. Retry 2 of 5 in 4 s…');
      t.apply({'type': 'auto_retry_start', 'delayMs': 1000});
      expect(t.phase.label('Ada'), 'The provider is busy. Retry 1 of 3 in 1 s…');
      t.apply({'type': 'compaction_start'});
      expect(t.phase.label('Ada'), 'Summarising earlier messages…');
      expect(const Phase(PhaseKind.reading, seconds: 24).label('Ada'), 'Reading the conversation, about 24 s…');
    });
  });
}
