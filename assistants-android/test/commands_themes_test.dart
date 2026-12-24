// What the three clients share and this one must hold to: the slash
// commands (testdata/commands.json), the themes (testdata/themes.json),
// a bot's role beside its name, and where a model is hosted.
import 'dart:convert';
import 'dart:io';
import 'dart:math' as math;

import 'package:assistants/chat/help_search.dart';
import 'package:assistants/chat/unread.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/models/catalog.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/notify/answers.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/bot_editor.dart';
import 'package:assistants/ui/chat/chat_commands.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/commands.dart';
import 'package:assistants/ui/model_picker.dart';
import 'package:assistants/ui/setup_screen.dart';
import 'package:assistants/ui/theme_table.dart';
import 'package:assistants/ui/themes.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;

Map<String, dynamic> fixture(String name) =>
    jsonDecode(File('../testdata/$name').readAsStringSync()) as Map<String, dynamic>;

String hex(Color c) => '#${(c.toARGB32() & 0xFFFFFF).toRadixString(16).padLeft(6, '0')}';

/// WCAG contrast of two colours.
double contrast(Color a, Color b) {
  final la = a.computeLuminance(), lb = b.computeLuminance();
  return (math.max(la, lb) + 0.05) / (math.min(la, lb) + 0.05);
}

/// A level 5 server with two bots, the first with a role, in Ada's chat.
Future<App> start(WidgetTester tester, {int api = 5, void Function(FakeServer)? setup}) async {
  final fake = FakeServer()..autoAnswer = false;
  fake.info['api'] = api;
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1')['role'] = 'Nutritionist';
  fake.addBot('bob', 'Bob');
  fake.addChat('ada', 'c1', name: 'Trip').entries.addAll([entry(0, user('Hi')), entry(1, assistant('Hello.'))]);
  setup?.call(fake);
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.textContaining('Ada', findRichText: true).first);
  return app;
}

void main() {
  group('the shared command list', () {
    test('the app\'s table is its part of testdata/commands.json', () {
      final want = [
        for (final c in (fixture('commands.json')['commands'] as List).cast<Map<String, dynamic>>())
          if ((c['clients'] as List).contains('android'))
            [c['name'], c['aliases'], c['args'], c['group'], c['does'], c['level'], c['feature']],
      ];
      final have = [
        for (final c in appCommands) [c.name, c.aliases, c.args, c.group, c.does, c.level, c.feature],
      ];
      expect(have, want);
      expect(appCommands.map((c) => c.group).toSet(), commandGroups.keys.toSet());
    });

    test('a typed line is a command by its name or another name of it', () {
      expect(parseAppCommand('/theme  cyber ')?.command.name, 'theme');
      expect(parseAppCommand('/theme  cyber ')?.arg, 'cyber');
      expect(parseAppCommand('/DELETE')?.command.name, 'clear');
      expect(parseAppCommand('/thinking high')?.command.name, 'effort');
      expect(parseAppCommand('/cron all')?.command.name, 'tasks');
      expect(parseAppCommand('/remember this'), isNull, reason: 'the bot\'s');
      expect(parseAppCommand('theme'), isNull);
      expect(parseAppCommand('/tasksfoo'), isNull);
    });

    test('a command the server cannot serve says why', () {
      String why(String name, ServerInfo info) => commandUnavailable(findAppCommand(name)!, info);
      expect(why('temp', const ServerInfo(api: 3)), contains('needs assistants 0.4.2'));
      expect(why('share', const ServerInfo(api: 5)), 'Public links are switched off on this server.');
      expect(why('share', const ServerInfo(api: 5, shares: true)), '');
      expect(why('temp', const ServerInfo(api: 5, temporaryReason: 'The disk is full.')), 'The disk is full.');
      expect(why('theme', const ServerInfo(api: 1)), '');
      expect(commandUnavailable(findAppCommand('temps')!, null), '', reason: 'nothing known: nothing held against it');
    });

    test('/help lists every command, filtered by a word, the unavailable ones with the reason', () {
      expect(helpEntries('', null), hasLength(appCommands.length));
      expect(helpEntries('public link', null).map((e) => e.command.name), ['share', 'shares']);
      expect(helpEntries('/cron', null).single.command.name, 'tasks');
      final old = helpEntries('temps', const ServerInfo(api: 2)).first;
      expect(old.command.name, 'temps');
      expect(old.unavailable, startsWith('The server is too old'));
    });

    test('the search of the help: the cases shared with the other clients', () {
      final file = fixture('help_search.json');
      final topics = (file['topics'] as List).cast<Map<String, dynamic>>();
      for (final c in (file['cases'] as List).cast<Map<String, dynamic>>()) {
        final found = searchHelp(topics, c['query'] as String, (t) => (t['strong'] as String, t['weak'] as String));
        expect([for (final t in found) t['id']], c['want'], reason: '${c['why']}: "${c['query']}"');
      }
    });

    test('/bot finds a bot by its name or its role, and only when one fits', () {
      const bots = [
        Bot(id: 'a', name: 'Dr. Lagos', role: 'Nutritionist'),
        Bot(id: 'b', name: 'Ada'),
        Bot(id: 'c', name: 'Adam'),
      ];
      expect(findBot(bots, 'ada')?.id, 'b', reason: 'the exact name wins over a longer one');
      expect(findBot(bots, 'nutri')?.id, 'a');
      expect(findBot(bots, 'lagos')?.id, 'a');
      expect(findBot(bots, 'ad'), isNull, reason: 'two fit');
      expect(findBot(bots, 'zed'), isNull);
    });
  });

  group('commands in a chat', () {
    testWidgets('typing / lists the app\'s commands, and an unavailable one with its reason', (tester) async {
      await start(tester, api: 3);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), '/te');
      await frames(tester);
      expect(find.text('/temp'), findsOneWidget);
      expect(find.textContaining('Unavailable: The server is too old for this (it needs assistants 0.4.2'), findsWidgets);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), '/the');
      await frames(tester);
      expect(find.text('/theme [name]'), findsOneWidget);
      expect(find.text('The colours of this app; without a name, the list with a preview'), findsOneWidget);
    });

    testWidgets('/help shows all of them under their headings; a tap puts one into the box', (tester) async {
      final app = await start(tester);
      await sendMessage(tester, '/help');
      expect(find.byType(HelpSheet), findsOneWidget);
      expect(find.text('This chat'), findsOneWidget); // the first heading (the list is long: the others are below)
      await tester.enterText(find.widgetWithText(TextField, 'Search the help'), 'thmee');
      await frames(tester);
      expect(find.text('/rename [name]'), findsNothing);
      await tapAndWait(tester, find.text('/theme [name]'));
      expect(find.byType(HelpSheet), findsNothing);
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Message')).controller!.text, '/theme ');
      expect(app.fake.prompts, isEmpty, reason: 'a command of the app is never sent to the bot');
    });

    testWidgets('/settings, /newbot, /server and /about run in the app', (tester) async {
      final app = await start(tester);
      await sendMessage(tester, '/settings');
      expect(find.byType(BotEditorScreen), findsOneWidget);
      expect(find.text('Edit Ada'), findsOneWidget);
      tester.state<NavigatorState>(find.byType(Navigator)).pop();
      await frames(tester, 20);
      await sendMessage(tester, '/newbot Dr. Lagos');
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Name')).controller!.text, 'Dr. Lagos');
      tester.state<NavigatorState>(find.byType(Navigator)).pop();
      await frames(tester, 20);
      await sendMessage(tester, '/server');
      expect(find.byType(SetupScreen), findsOneWidget);
      tester.state<NavigatorState>(find.byType(Navigator)).pop();
      await frames(tester, 20);
      final pubspec = File('pubspec.yaml').readAsStringSync();
      final installedVersion = RegExp(r'^version: ([\d.]+)\+', multiLine: true).firstMatch(pubspec)!.group(1);
      const channel = MethodChannel('org.buetow.assistants/platform');
      final messenger = tester.binding.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(channel, (call) async {
        expect(call.method, 'appVersion');
        return installedVersion;
      });
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      await sendMessage(tester, '/about');
      expect(find.text('Assistants $installedVersion for Android · server 0.1.0, API level 5'), findsOneWidget);
      messenger.setMockMethodCallHandler(channel, (_) async => throw PlatformException(code: 'no_version'));
      await sendMessage(tester, '/about');
      expect(find.text('Assistants for Android · server 0.1.0, API level 5'), findsOneWidget);
      expect(app.fake.prompts, isEmpty);
    });

    testWidgets('/bot switches by name, and lists the bots with their roles without one', (tester) async {
      await start(tester);
      await sendMessage(tester, '/bot bob');
      await frames(tester, 20);
      expect(tester.widget<ChatScreen>(find.byType(ChatScreen)).botId, 'bob');
      await sendMessage(tester, '/bot');
      expect(find.textContaining('Ada · Nutritionist', findRichText: true), findsOneWidget);
      await tapAndWait(tester, find.textContaining('Ada · Nutritionist', findRichText: true));
      await frames(tester, 20);
      expect(tester.widget<ChatScreen>(find.byType(ChatScreen)).botId, 'ada');
    });

    testWidgets('/rename names the chat and /keys sets the editor keys', (tester) async {
      final app = await start(tester);
      await sendMessage(tester, '/rename Coffee notes');
      expect(app.fake.chats['ada']!.single.name, 'Coffee notes');
      await sendMessage(tester, '/keys vi');
      expect(app.fake.settings!['editor_keys'], 'vi');
      await sendMessage(tester, '/keys');
      expect(find.text('Editor keys'), findsOneWidget);
      await tapAndWait(tester, find.text('Helix'));
      expect(app.fake.settings!['editor_keys'], 'helix');
    });
  });

  group('themes', () {
    test('the app\'s table is testdata/themes.json', () {
      final f = fixture('themes.json');
      final themes = (f['themes'] as List).cast<Map<String, dynamic>>();
      expect(appThemes.map((t) => t.name), themes.map((t) => t['name']));
      for (final (i, want) in themes.indexed) {
        final t = appThemes[i], c = t.colors, w = want['colors'] as Map<String, dynamic>;
        expect([t.label, t.dark], [want['label'], want['base'] == 'dark']);
        expect({
          'background': hex(c.background), 'surface': hex(c.surface), 'raised': hex(c.raised), 'text': hex(c.text),
          'muted': hex(c.muted), 'border': hex(c.border), 'accent': hex(c.accent), 'accent_text': hex(c.accentText),
          'user_bubble': hex(c.userBubble), 'bot_bubble': hex(c.botBubble), 'code': hex(c.code), 'link': hex(c.link),
          'success': hex(c.success), 'warning': hex(c.warning), 'danger': hex(c.danger), 'selection': hex(c.selection),
        }, w, reason: t.name);
      }
    });

    test('every theme can be read: text on its surfaces passes WCAG AA', () {
      for (final t in appThemes) {
        final c = t.colors;
        for (final bg in [c.background, c.surface, c.raised, c.userBubble, c.botBubble, c.code]) {
          expect(contrast(c.text, bg), greaterThanOrEqualTo(4.5), reason: '${t.name}: text on ${hex(bg)}');
        }
        expect(contrast(c.muted, c.background), greaterThanOrEqualTo(4.5), reason: '${t.name}: muted');
        expect(contrast(c.accentText, c.accent), greaterThanOrEqualTo(4.5), reason: '${t.name}: accent text');
        expect(contrast(c.link, c.background), greaterThanOrEqualTo(4.5), reason: '${t.name}: link');
        // And the Material colours made from them say the same.
        final s = schemeOf(t);
        expect(contrast(s.onSurface, s.surface), greaterThanOrEqualTo(4.5), reason: t.name);
        expect(contrast(s.onPrimary, s.primary), greaterThanOrEqualTo(4.5), reason: t.name);
        expect(contrast(s.onError, s.error), greaterThanOrEqualTo(3), reason: '${t.name}: on error');
      }
    });

    test('Light and Dark are what they were; a named theme is made of its roles', () {
      final light = themeData(findTheme('light')!), dark = themeData(findTheme('dark')!);
      expect(light.colorScheme, ColorScheme.fromSeed(seedColor: brandColor));
      expect(dark.colorScheme, ColorScheme.fromSeed(seedColor: brandColor, brightness: Brightness.dark));
      final cyber = findTheme('cyber')!, data = themeData(cyber);
      expect(data.brightness, Brightness.dark);
      expect(data.scaffoldBackgroundColor, cyber.colors.background);
      expect(data.colorScheme.primary, cyber.colors.accent);
      final bars = systemBars(data);
      expect(bars.systemNavigationBarColor, cyber.colors.background);
      expect(bars.statusBarIconBrightness, Brightness.light, reason: 'light icons on a dark theme');
      expect(systemBars(themeData(findTheme('paper')!)).systemNavigationBarIconBrightness, Brightness.dark);
    });

    test('System wears the theme chosen for light and the one for dark', () {
      const c = ThemeChoice(light: 'paper', dark: 'midnight');
      expect(c.resolve(Brightness.light).name, 'paper');
      expect(c.resolve(Brightness.dark).name, 'midnight');
      expect(c.label, 'System (Paper / Midnight)');
      expect(const ThemeChoice(theme: 'cyber').resolve(Brightness.light).name, 'cyber');
      // What this app does not know (a newer client's theme, a dark theme for light) is the default.
      expect(ThemeChoice.from('neon', 'midnight', 'paper'), const ThemeChoice());
      expect(ThemeChoice.from(null, null, null), const ThemeChoice());
    });

    test('/theme reads a name, a label, or system with its two themes', () {
      const now = ThemeChoice();
      expect(parseThemeChoice('cyber', now)?.theme, 'cyber');
      expect(parseThemeChoice('Retro Future', now)?.theme, 'retro-future');
      expect(parseThemeChoice('system paper midnight', const ThemeChoice(theme: 'cyber')),
          const ThemeChoice(light: 'paper', dark: 'midnight'));
      expect(parseThemeChoice('system', const ThemeChoice(theme: 'cyber', dark: 'ember'))?.dark, 'ember');
      expect(parseThemeChoice('neon', now), isNull);
      expect(parseThemeChoice('system neon', now), isNull);
    });

    testWidgets('/theme <name> wears it, keeps it on the phone and sends it to the server', (tester) async {
      final app = await start(tester);
      await sendMessage(tester, '/theme cyber');
      await frames(tester);
      final context = tester.element(find.byType(ChatScreen));
      expect(Theme.of(context).scaffoldBackgroundColor, findTheme('cyber')!.colors.background);
      expect(app.fake.settings!['theme'], 'cyber');
      expect(app.container.read(storeProvider).themeNames().first, 'cyber');
      expect(find.text('Theme: Cyber'), findsOneWidget);
      await sendMessage(tester, '/theme neon');
      await frames(tester, 20);
      expect(find.textContaining('There is no theme "neon"'), findsOneWidget);
    });

    testWidgets('the list previews a theme on a tap; Cancel puts back the one before, Use keeps it', (tester) async {
      final app = await start(tester);
      await sendMessage(tester, '/theme');
      expect(find.text('System'), findsOneWidget);
      await tapAndWait(tester, find.text('Solarized Dark'));
      expect(app.container.read(themeProvider).theme, 'solarized-dark');
      expect(Theme.of(tester.element(find.byType(ChatScreen))).scaffoldBackgroundColor,
          findTheme('solarized-dark')!.colors.background);
      expect(app.fake.settings!.containsKey('theme'), isFalse, reason: 'a preview is not kept');
      await tapAndWait(tester, find.text('Cancel'));
      expect(app.container.read(themeProvider), const ThemeChoice());
      await sendMessage(tester, '/theme');
      await tapAndWait(tester, find.text('Solarized Dark'));
      await tapAndWait(tester, find.text('Use'));
      expect(app.fake.settings!['theme'], 'solarized-dark');
    });

    testWidgets('the server\'s theme is worn at the start; an older server leaves the phone\'s', (tester) async {
      final fake = FakeServer()..settings = {'editor_keys': 'standard', 'theme': 'system', 'theme_light': 'paper', 'theme_dark': 'ember'};
      final app = await pumpApp(tester, fake: fake);
      expect(app.container.read(themeProvider), const ThemeChoice(light: 'paper', dark: 'ember'));
      expect(Theme.of(tester.element(find.byType(Scaffold).first)).scaffoldBackgroundColor,
          findTheme('paper')!.colors.background);
    });

    testWidgets('a server before 0.5.0 knows no named theme: the phone\'s choice stays', (tester) async {
      final fake = FakeServer()..settings = {'editor_keys': 'standard', 'theme': 'dark'};
      final app = await pumpApp(tester, fake: fake, prefs: {'theme': 'cyber', 'theme_light': 'light', 'theme_dark': 'dark'});
      expect(app.container.read(themeProvider).theme, 'cyber');
    });
  });

  group('a bot\'s role', () {
    test('name first, role second; a bot without a role is its name', () {
      expect(botLabel('Dr. Lagos', 'Nutritionist'), 'Dr. Lagos · Nutritionist');
      expect(botLabel('Dr. Lagos'), 'Dr. Lagos');
      expect(botLabel('Dr. Lagos', '  '), 'Dr. Lagos');
      final bot = Bot.fromJson({'id': 'b', 'name': 'Dr. Lagos', 'role': 'Nutritionist'});
      expect(bot.label, 'Dr. Lagos · Nutritionist');
      expect(Bot.fromJson({'id': 'b', 'name': 'Ada'}).role, '', reason: 'an older server sends none');
      // Sent only to a server that keeps it.
      expect(bot.toProfile().containsKey('role'), isFalse);
      expect(bot.toProfile(withRole: true)['role'], 'Nutritionist');
    });

    test('a notification names the bot with its role', () {
      final note = noteFor(
          [const UnreadChat(bot: 'b', chat: 'c', botName: 'Dr. Lagos', botRole: 'Nutritionist', lastPreview: 'Eat.')],
          showText: true);
      expect(note.title, 'Dr. Lagos · Nutritionist: 1 new answer');
      expect(noteFor([const UnreadChat(bot: 'b', chat: 'c', botName: 'Ada')], showText: false).title, 'Ada: 1 new answer');
    });

    testWidgets('the list and the chat\'s bar show name and role', (tester) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.info['api'] = 5;
      fake.addBot('ada', 'Dr. Lagos')['role'] = 'Nutritionist';
      fake.addBot('bob', 'Bob');
      await pumpApp(tester, fake: fake);
      expect(find.textContaining('Dr. Lagos · Nutritionist', findRichText: true), findsOneWidget);
      expect(find.text('Bob'), findsOneWidget);
      await tapAndWait(tester, find.textContaining('Dr. Lagos', findRichText: true));
      // The bar has little room beside its buttons: the name has the
      // first line to itself, the role leads the second.
      expect(find.descendant(of: find.byType(AppBar), matching: find.text('Dr. Lagos')), findsOneWidget);
      expect(find.descendant(of: find.byType(AppBar), matching: find.textContaining('Nutritionist · ')), findsOneWidget);
      expect(find.text('Hi, I\'m Dr. Lagos, your Nutritionist.'), findsOneWidget);
    });

    testWidgets('the form has Name and Role (optional); the role is created, changed and cleared', (tester) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.info['api'] = 5;
      final app = await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('New bot'));
      expect(find.text('Role (optional)'), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Dr. Lagos');
      await tester.enterText(find.widgetWithText(TextField, 'Role (optional)'), 'Nutritionist');
      await tester.pump();
      await tapAndWait(tester, find.text('Create'));
      await frames(tester, 20);
      expect(app.fake.bots.single['role'], 'Nutritionist');
      expect(find.textContaining('Dr. Lagos · Nutritionist', findRichText: true), findsWidgets);
    });

    testWidgets('a server before level 5 keeps no role: the field is off and says so, and none is sent', (tester) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.info['api'] = 4;
      final app = await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('New bot'));
      expect(find.text('This server is too old for roles: update it.'), findsOneWidget);
      expect(tester.widget<TextField>(find.widgetWithText(TextField, 'Role (optional)')).enabled, isFalse);
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Ada');
      await tester.pump();
      await tapAndWait(tester, find.text('Create'));
      await frames(tester, 20);
      expect(app.fake.bots.single.containsKey('role'), isFalse);
    });
  });

  group('where a model is hosted', () {
    test('the server\'s words, or the provider\'s for an older server', () {
      final mac = ModelInfo.fromJson({
        'id': 'mac/q', 'name': 'Q', 'provider': 'mac', 'hosted': 'Local Mac', 'hosted_short': 'Mac',
        'host': {'id': 'mac', 'label': 'Local Mac', 'short': 'Mac', 'kind': 'local'},
      });
      expect([mac.where, mac.whereShort, mac.hostKind, mac.labelWithHost], ['Local Mac', 'Mac', 'local', 'Q · Mac']);
      const old = ModelInfo(id: 'o/g', name: 'Gemma', provider: 'ollama');
      expect([old.where, old.whereShort, old.labelWithHost], ['Ollama API', 'Ollama', 'Gemma · Ollama']);
      const sim = ModelInfo(id: 's/q', name: 'Q (sim)', provider: 'openrouter', simulated: true);
      expect(sim.where, 'OpenRouter API, paced like a Mac Studio');
      expect(sim.whereShort, 'OpenRouter · simulated Mac');
      expect(const ModelInfo(id: 'a/b').labelWithHost, 'a/b', reason: 'nothing known: the name alone');
      expect(const ModelInfo(id: 'g/x', name: 'X', provider: 'garage').where, 'garage');
    });

    testWidgets('every row of the model list says it, and so does the chosen model', (tester) async {
      await start(tester, setup: (f) {
        f.models = [
          {'id': 'ollama-cloud/vision-model', 'name': 'Vision Model', 'vision': true, 'available': true, 'provider': 'ollama',
            'hosted': 'Ollama API', 'hosted_short': 'Ollama', 'host': {'id': 'ollama', 'label': 'Ollama API', 'short': 'Ollama', 'kind': 'cloud'}},
          {'id': 'mac/q', 'name': 'Q', 'available': true, 'provider': 'mac',
            'hosted': 'Local Mac', 'hosted_short': 'Mac', 'host': {'id': 'mac', 'label': 'Local Mac', 'short': 'Mac', 'kind': 'local'}},
          {'id': 'openrouter/x', 'name': 'Router X', 'available': false, 'reason': 'no OpenRouter key', 'provider': 'openrouter'},
        ];
      });
      await sendMessage(tester, '/model');
      expect(find.byType(ModelTile), findsNWidgets(3));
      expect(find.text('Ollama API'), findsOneWidget);
      expect(find.text('Local Mac'), findsOneWidget);
      expect(find.text('OpenRouter API'), findsOneWidget, reason: 'made from the provider: this row has no host');
      expect(find.textContaining('no OpenRouter key'), findsOneWidget, reason: 'the reason stays');
      await tapAndWait(tester, find.text('Q'));
      await tapAndWait(tester, find.text('Continue this conversation'));
      await frames(tester, 20);
      expect(find.byTooltip('Model: Q · Mac'), findsOneWidget);
    });
  });
}
