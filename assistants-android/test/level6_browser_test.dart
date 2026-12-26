/// What API level 6 added (docs/API.md, "Browser and vault"): the
/// browser's question above the message box, the saved logins, the
/// browser's part of the bot form, and all of it off, with the reason,
/// on a server that has none of it.
library;

import 'package:assistants/chat/confirmations.dart';
import 'package:assistants/chat/tool_labels.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/models/vault.dart';
import 'package:assistants/notify/confirm.dart';
import 'package:assistants/platform/screen_privacy.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/commands.dart';
import 'package:assistants/ui/chat/confirm_card.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;
import 'level3_widget_test.dart' show toolResult;
import 'transcript_test.dart' show assistantWithCall;

const secret = 'hunter2-Zebra!';

/// A server of [api] with a browser and a vault, Ada and her chat "c1".
FakeServer server({int api = 6, bool browser = true, bool vault = true}) {
  final fake = FakeServer()..autoAnswer = false;
  fake.info['api'] = api;
  if (api >= 6) fake.info.addAll({'browser': browser, 'vault': vault});
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addBot('bob', 'Bob');
  fake.addChat('ada', 'c1', name: 'Trip');
  return fake;
}

Future<App> openAda(WidgetTester tester, FakeServer fake, {FakeNotes? notes}) async {
  final app = await pumpApp(tester, fake: fake, notes: notes);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// A form that would be sent, as the server asks about it.
Json submit(String id, {String origin = 'https://example.org'}) => {
      'id': id,
      'kind': 'submit',
      'text': 'The page wants to send this to $origin/form (POST):\n- Name: Ada\n',
      'requests': [
        {
          'origin': origin,
          'path': '/form',
          'method': 'POST',
          'fields': [
            {'label': 'Name', 'value': 'Ada'},
            {'label': 'Password', 'value': '••••••', 'masked': true},
          ],
          'files': ['report.pdf'],
          'other_fields': ['csrf', 'newsletter'],
        }
      ],
      'expires_at': '2026-12-19T10:02:00Z',
    };

Json login(String id) => {
      'id': id,
      'kind': 'login',
      'text': 'Sign in to https://gazette.example with the saved login Gazette?',
      'login': {'label': 'Gazette', 'origin': 'https://gazette.example', 'username': 'ada'},
      'expires_at': '2026-12-19T10:02:00Z',
    };

/// A run of "c1" in which the browser asks [questions].
FakeChat asking(App app, List<Json> questions) {
  final chat = app.fake.chat('ada', 'c1')!;
  app.fake.startRun(chat, 'send the form');
  for (final q in questions) {
    app.fake.ask(chat, q);
  }
  return chat;
}

Finder get yes => find.byKey(const ValueKey('confirm-yes'));
Finder get no => find.byKey(const ValueKey('confirm-no'));

Future<String> stored() async {
  final prefs = await SharedPreferences.getInstance();
  // The configured server's own address is not page content; the
  // browser's untrusted text must not appear in any other preference.
  return [for (final k in prefs.getKeys().where((k) => k != 'server')) '$k=${prefs.get(k)}'].join('\n');
}

Future<void> command(WidgetTester tester, String line) async {
  await tester.enterText(find.widgetWithText(TextField, 'Message'), line);
  await tester.pump();
  await tapAndWait(tester, find.byTooltip('Send'));
}

void main() {
  group('what the server says', () {
    test('level 6 has a browser and a vault where it says so, and a reason where not', () {
      final info = ServerInfo.fromJson({'api': 6, 'browser': false, 'browser_reason': 'No browser pod is configured.', 'vault': true});
      expect(info.hasBrowser, isFalse);
      expect(info.noBrowser, 'No browser pod is configured.');
      expect(info.hasVault, isTrue);
      expect(info.noVault, '');
      expect(const ServerInfo(api: 6).noBrowser, 'This server has no browser.');
      expect(const ServerInfo(api: 6).noVault, 'This server keeps no saved logins.');
      expect(const ServerInfo(api: 5, browser: true).noBrowser, contains('needs assistants 0.5.0'));
      expect(const ServerInfo(api: 5, vault: true).noVault, contains('needs assistants 0.5.0'));
    });

    test('a bot carries the four fields, and sends them only to a server that knows them', () {
      final bot = Bot.fromJson({
        'id': 'a', 'name': 'Ada', 'browser': true, 'browser_submit': 'allow-domains',
        'browser_domains': ['example.org'], 'vault': ['v1aaaaaaa'],
      });
      expect([bot.browser, bot.browserSubmit, bot.browserDomains, bot.vault], [true, 'allow-domains', ['example.org'], ['v1aaaaaaa']]);
      expect(Bot.fromJson({'id': 'b', 'name': 'B'}).browserSubmit, 'ask');
      expect(bot.toProfile().containsKey('browser'), isFalse, reason: 'an older server would drop them without a word');
      final sent = bot.toProfile(withBrowser: true);
      expect(sent['browser_submit'], 'allow-domains');
      expect(sent['vault'], ['v1aaaaaaa']);
    });

    test('a typed domain is cut down to its host; what is none is refused', () {
      expect(cleanDomain(' HTTPS://Example.org/path?x=1 '), 'example.org');
      expect(cleanDomain('shop.example.org'), 'shop.example.org');
      expect(cleanDomain('*.example.org'), isNull);
      expect(cleanDomain('two words'), isNull);
      expect(cleanDomain(''), isNull);
    });

    test('the commands say why a server cannot serve them', () {
      String why(String name, ServerInfo info) => commandUnavailable(findAppCommand(name)!, info);
      expect(why('browser', const ServerInfo(api: 5)), contains('needs assistants 0.5.0'));
      expect(why('vault', const ServerInfo(api: 5)), contains('needs assistants 0.5.0'));
      expect(why('browser', const ServerInfo(api: 6, browserReason: 'The browser pod is down.')), 'The browser pod is down.');
      expect(why('vault', const ServerInfo(api: 6)), 'This server keeps no saved logins.');
      expect(why('browser', const ServerInfo(api: 6, browser: true)), '');
      expect(findAppCommand('logins')?.name, 'vault');
    });
  });

  group('a question, read', () {
    test('email approval identifies the recipient and shows the full draft', () {
      final draft = 'Subject: Hello\n\n${'x' * 7900}';
      final c = Confirmation.fromJson({'id': 'q', 'kind': 'mail', 'recipient': 'a@example.org', 'text': draft})!;
      expect(c.title, 'Send this email?');
      expect(c.origin, 'a@example.org');
      expect(c.text, draft);
    });

    test('a submit has where it goes, the typed fields, files and what was not typed', () {
      final c = Confirmation.fromJson(submit('q1'))!;
      expect((c.title, c.yesLabel, c.noLabel), ('Send this form?', 'Send', 'Don\'t send'));
      expect(c.origin, 'https://example.org');
      final r = c.requests.single;
      expect((r.method, r.path), ('POST', '/form'));
      expect(r.fields.last.masked, isTrue);
      expect(r.fields.last.value, '••••••');
      expect(r.files, ['report.pdf']);
      expect(r.otherFields, ['csrf', 'newsletter']);
      expect(Confirmation.fromJson({'kind': 'submit'}), isNull, reason: 'without an id nothing can be answered');
    });

    test('a login names the entry, the site and the user, and has its own words', () {
      final c = Confirmation.fromJson(login('q2'))!;
      expect((c.title, c.yesLabel, c.noLabel), ('Sign in with a saved login?', 'Sign in', 'Don\'t sign in'));
      expect((c.origin, c.loginLabel, c.loginUsername), ('https://gazette.example', 'Gazette', 'ada'));
      expect(c.outcome('yes'), 'You allowed the saved login Gazette.');
      expect(c.outcome('no'), 'Saved login not used: you declined.');
      expect(c.outcome('expired'), 'Saved login not used: nobody answered in time.');
      expect(c.outcome('aborted'), 'Saved login not used: the run was stopped.');
    });

    test('the outcome of a submit is one line', () {
      final c = Confirmation.fromJson(submit('q1'))!;
      expect(c.outcome('yes'), 'You allowed sending to https://example.org.');
      expect(c.outcome('no'), 'Not sent: you declined.');
      expect(c.outcome('expired'), 'Not sent: nobody answered in time.');
      expect(c.outcome('aborted'), 'Not sent: the run was stopped.');
      expect(c.outcome('gone'), 'This question was already answered or has expired.');
    });

    test('a page cannot dress one site up as another: control and bidi characters are dropped', () {
      final j = submit('q1', origin: 'https://evil.test\u202Egro.elpmaxe\u200B\n\x07');
      expect(Confirmation.fromJson(j)!.origin, 'https://evil.testgro.elpmaxe');
      expect(plain('a\n\tb  c'), 'a b c');
      expect(plain('line one\nline two', lines: true), 'line one\nline two');
    });

    test('the countdown runs to 0:00 and not below; the event\'s seconds beat a wrong clock', () {
      final t = DateTime.utc(2026, 12, 19, 10);
      expect(countdown(t.add(const Duration(seconds: 107)), t), '1:47');
      expect(countdown(t.subtract(const Duration(seconds: 5)), t), '0:00');
      expect(countdown(null, t), '');
      final c = Confirmation.fromJson({...submit('q1'), 'expires_in_seconds': 110}, now: () => DateTime.utc(2031))!;
      expect(c.expiresAt, DateTime.utc(2031).add(const Duration(seconds: 110)));
    });

    test('a step of the browser reads at a glance', () {
      String step(Json args) => toolLabel('browser', args).detail;
      expect(step({'action': 'open', 'url': 'https://www.example.org/news?x=1'}), 'open example.org/news');
      expect(step({'action': 'read'}), 'read the page');
      expect(step({'action': 'outline'}), 'list the elements');
      expect(step({'action': 'find', 'text': 'word'}), "find 'word'");
      expect(step({'action': 'click', 'ref': 'Sign in'}), "click 'Sign in'");
      expect(step({'action': 'click', 'ref': 7}), 'click 7');
      expect(step({'action': 'fill', 'fields': {'Name': 'Ada', 'Email': 'a@b.c', 'Copy': true}}), 'fill 3 fields');
      expect(step({'action': 'fill', 'ref': 'Name', 'text': 'Ada'}), "fill 'Name'");
      expect(step({'action': 'back'}), 'go back');
      expect(step({'action': 'screenshot'}), 'take a screenshot');
      expect(step({'action': 'login', 'login': 'Gazette'}), "sign in with the saved login 'Gazette'");
      expect(toolLabel('browser', {'action': 'open'}).verb, 'Browser');
      expect(toolSummary([('browser', {'action': 'read'}), ('browser', {'action': 'back'})]), 'Used the browser 2 times');
    });

    test('the notification names the bot and that it waits; the site only when text may show', () {
      const bot = Bot(id: 'ada', name: 'Ada', role: 'Clerk');
      final c = Confirmation.fromJson(submit('q1'))!;
      final quiet = confirmNoteFor(bot, 'c1', c, showText: false);
      expect((quiet.tag, quiet.bot, quiet.chat, quiet.title, quiet.text), ('confirm:ada', 'ada', 'c1', 'Ada · Clerk: waiting for you', ''));
      expect(confirmNoteFor(bot, 'c1', c, showText: true).text, 'Send this form? https://example.org');
    });
  });

  group('the card above the message box', () {
    testWidgets('shows what would be sent and where, with the time left', (tester) async {
      final app = await openAda(tester, server());
      asking(app, [submit('q1')]);
      await frames(tester);
      expect(find.text('Send this form?'), findsOneWidget);
      expect(tester.widget<Text>(find.byKey(const ValueKey('confirm-origin'))).data, 'https://example.org');
      expect(find.text('POST /form'), findsOneWidget);
      expect(find.textContaining('Name → Ada', findRichText: true), findsOneWidget);
      expect(find.textContaining('Password → ••••••  (hidden)', findRichText: true), findsOneWidget);
      expect(find.text('Files: report.pdf'), findsOneWidget);
      expect(find.text('Also in the request, not typed by the browser: csrf, newsletter'), findsOneWidget);
      expect(tester.widget<Text>(find.byKey(const ValueKey('confirm-countdown'))).data, matches(r'^1:[45]\d$'));
      expect(find.widgetWithText(OutlinedButton, 'Send'), findsOneWidget);
      expect(find.widgetWithText(FilledButton, 'Don\'t send'), findsOneWidget);
      // It stands in the bottom bar, above the message box.
      expect(tester.getBottomLeft(find.byType(ConfirmCard)).dy,
          lessThanOrEqualTo(tester.getTopLeft(find.widgetWithText(TextField, 'Message')).dy));
      await tapAndWait(tester, no);
    });

    testWidgets('no notice lies on it: both buttons take a finger while a SnackBar shows', (tester) async {
      final app = await openAda(tester, server());
      asking(app, [submit('q1'), submit('q2')]);
      await frames(tester);
      ScaffoldMessenger.of(tester.element(find.byType(ConfirmCard)))
          .showSnackBar(const SnackBar(content: Text('Conversation cleared'), duration: Duration(minutes: 1)));
      await frames(tester);
      expect(find.text('Conversation cleared'), findsOneWidget);
      expect(find.text('One more question follows.'), findsOneWidget);
      await tapExposed(tester, no);
      expect(app.fake.confirmAnswers, [('q1', 'no')]);
      // The next one in the row, under the same notice.
      expect(find.text('Conversation cleared'), findsOneWidget);
      await tapExposed(tester, yes);
      expect(app.fake.confirmAnswers, [('q1', 'no'), ('q2', 'yes')]);
      expect(find.byType(ConfirmCard), findsNothing);
      expect(find.text('You allowed sending to https://example.org.'), findsOneWidget);
    });

    testWidgets('Enter never says yes: not on a keyboard, not in the message box', (tester) async {
      final app = await openAda(tester, server());
      asking(app, [submit('q1')]);
      await frames(tester);
      // The safe button has the focus; the other cannot take it.
      expect(tester.widget<FilledButton>(no).focusNode!.hasFocus, isTrue);
      expect(Focus.of(tester.element(find.text('Send'))).canRequestFocus, isFalse);
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await frames(tester);
      expect(app.fake.confirmAnswers.where((a) => a.$2 == 'yes'), isEmpty);
    });

    testWidgets('while typing, the message box keeps its focus and Enter is the message\'s', (tester) async {
      final app = await openAda(tester, server());
      await tester.tap(find.widgetWithText(TextField, 'Message'));
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'wait');
      await tester.pump();
      asking(app, [submit('q1')]);
      await frames(tester);
      expect(find.byType(ConfirmCard), findsOneWidget);
      expect(tester.widget<FilledButton>(no).focusNode!.hasFocus, isFalse, reason: 'the keyboard is not taken away');
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await frames(tester);
      expect(app.fake.confirmAnswers, isEmpty);
      expect(find.byType(ConfirmCard), findsOneWidget);
    });

    testWidgets('a tap on Send says yes, and one line says what happened', (tester) async {
      final app = await openAda(tester, server());
      asking(app, [submit('q1')]);
      await frames(tester);
      await tapExposed(tester, yes);
      expect(app.fake.confirmAnswers, [('q1', 'yes')]);
      expect(find.byType(ConfirmCard), findsNothing);
      expect(find.text('You allowed sending to https://example.org.'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Dismiss'));
      expect(find.byKey(const ValueKey('confirm-note')), findsNothing);
    });

    testWidgets('it closes when the server says so, whoever answered, with the outcome', (tester) async {
      final app = await openAda(tester, server());
      final chat = asking(app, [submit('q1')]);
      await frames(tester);
      app.fake.closeConfirm(chat, 'q1', 'expired');
      await frames(tester);
      expect(find.byType(ConfirmCard), findsNothing);
      expect(find.text('Not sent: nobody answered in time.'), findsOneWidget);
      app.fake.ask(chat, login('q2'));
      await frames(tester);
      expect(find.text('Sign in with a saved login?'), findsOneWidget);
      expect(tester.widget<Text>(find.byKey(const ValueKey('confirm-origin'))).data, 'https://gazette.example');
      expect(find.text('Saved login: Gazette\nUser name: ada'), findsOneWidget);
      app.fake.closeConfirm(chat, 'q2', 'aborted');
      await frames(tester);
      expect(find.text('Saved login not used: the run was stopped.'), findsOneWidget);
    });

    testWidgets('an answer to a question that is gone (404) closes it with a note', (tester) async {
      final app = await openAda(tester, server());
      asking(app, [login('q1')]);
      await frames(tester);
      app.fake.confirms['c1']!.clear(); // answered elsewhere; the event is still on its way
      await tapExposed(tester, find.widgetWithText(OutlinedButton, 'Sign in'));
      expect(find.byType(ConfirmCard), findsNothing);
      expect(find.text('This question was already answered or has expired.'), findsOneWidget);
    });

    testWidgets('an answer that does not reach the server leaves the question standing', (tester) async {
      final app = await openAda(tester, server());
      asking(app, [submit('q1')]);
      await frames(tester);
      app.fake.failNext = 502;
      await tapExposed(tester, no);
      expect(find.byType(ConfirmCard), findsOneWidget);
      expect(find.textContaining('The answer did not reach the server'), findsOneWidget);
      await tapExposed(tester, no);
      expect(app.fake.confirmAnswers, [('q1', 'no')]);
    });

    testWidgets('a chat opened later asks what waits, and the lists mark it', (tester) async {
      final fake = server();
      final chat = fake.chat('ada', 'c1')!..running = true;
      fake.bots.first['running'] = 1;
      // No event to replay: only the list route knows.
      fake.confirms['c1'] = [submit('q1')];
      final app = await pumpApp(tester, fake: fake);
      await tester.drag(find.text('Ada'), const Offset(0, 300)); // pull to refresh
      await frames(tester, 30);
      expect(find.text('waiting for you'), findsOneWidget, reason: 'the bot list');
      await tapAndWait(tester, find.text('Ada'));
      expect(chat.log, isEmpty);
      expect(find.text('Send this form?'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(find.descendant(of: find.byType(Drawer), matching: find.text('waiting for you')), findsOneWidget);
      expect(app.fake.requests.where((r) => r.$2.path.endsWith('/confirmations')), isNotEmpty);
    });

    testWidgets('page text is plain text: nothing in the card is a link or Markdown', (tester) async {
      final app = await openAda(tester, server());
      final q = submit('q1');
      ((q['requests'] as List).first as Json)['fields'] = [
        {'label': '[click](https://evil.test)', 'value': '**bold** https://evil.test'},
      ];
      asking(app, [q]);
      await frames(tester);
      expect(find.textContaining('[click](https://evil.test) → **bold** https://evil.test', findRichText: true), findsOneWidget);
      expect(find.descendant(of: find.byType(ConfirmCard), matching: find.byType(InkWell)), findsNWidgets(2),
          reason: 'the two buttons and nothing else can be tapped');
      await tapAndWait(tester, no);
    });

    testWidgets('behind another app a question raises a notification; back in front it goes', (tester) async {
      final notes = FakeNotes(permitted: true);
      final app = await openAda(tester, server(), notes: notes);
      app.container.read(foregroundProvider.notifier).set(false);
      asking(app, [submit('q1')]);
      await frames(tester);
      final note = notes.shown['confirm:ada']!;
      expect((note.title, note.chat, note.text), ('Ada: waiting for you', 'c1', ''));
      expect(await stored(), isNot(contains('example.org')));
      app.container.read(foregroundProvider.notifier).set(true);
      await frames(tester);
      expect(notes.shown, isEmpty);
      expect(notes.cancels, contains('confirm:ada'));
      expect(find.byType(ConfirmCard), findsOneWidget, reason: 'the card is still there to answer');
      await tapAndWait(tester, no);
    });

    testWidgets('leaving the app while a question waits raises the notification too', (tester) async {
      // Seen live: a fast model asks before the person has left, and
      // the question runs out unseen behind the other app.
      final notes = FakeNotes(permitted: true);
      final app = await openAda(tester, server(), notes: notes);
      asking(app, [submit('q1')]);
      await frames(tester);
      expect(notes.shown, isEmpty, reason: 'in front the card is the notice');
      app.container.read(foregroundProvider.notifier).set(false);
      await frames(tester);
      expect(notes.shown['confirm:ada']?.title, 'Ada: waiting for you');
      app.container.read(foregroundProvider.notifier).set(true);
      await frames(tester);
      expect(notes.shown, isEmpty);
      await tapAndWait(tester, no);
    });

    testWidgets('a temporary chat is never written into a notification', (tester) async {
      final notes = FakeNotes(permitted: true);
      final fake = server()..info['temporary'] = true;
      final app = await openAda(tester, fake, notes: notes);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      await frames(tester);
      final temp = fake.temps['ada']!.last;
      app.container.read(foregroundProvider.notifier).set(false);
      fake.startRun(temp, 'send the form');
      fake.ask(temp, submit('q1'));
      await frames(tester);
      expect(find.byType(ConfirmCard), findsOneWidget, reason: 'the card itself is there');
      expect(notes.shows, isEmpty);
    });

    testWidgets('a server before level 6 is never asked for questions', (tester) async {
      final app = await openAda(tester, server(api: 5));
      await frames(tester);
      expect(app.fake.requests.where((r) => r.$2.path.contains('confirmations')), isEmpty);
      expect(find.byType(ChatScreen), findsOneWidget);
    });
  });

  group('what the browser left', () {
    testWidgets('a screenshot shows as a picture and a download as a file chip, under a readable step', (tester) async {
      final fake = server();
      fake.addFile('bots/ada/browser/screenshots/page.png', tinyPng);
      fake.addFile('bots/ada/browser/downloads/report.pdf', [1, 2, 3]);
      fake.chat('ada', 'c1')!.entries.addAll([
        entry(0, user('get the report')),
        entry(1, assistantWithCall('t1', 'browser', {'action': 'screenshot'})),
        entry(2, toolResult('t1', 'browser', details: {
          'images': [{'path': 'bots/ada/browser/screenshots/page.png', 'name': 'page.png'}],
        })),
        entry(3, assistantWithCall('t2', 'browser', {'action': 'click', 'ref': 'Download'})),
        entry(4, toolResult('t2', 'browser', details: {
          'files': [{'path': 'bots/ada/browser/downloads/report.pdf', 'name': 'report.pdf'}],
        })),
        entry(5, assistant('Here it is.')),
      ]);
      final app = await openAda(tester, fake);
      await frames(tester);
      expect(find.widgetWithText(ActionChip, 'report.pdf'), findsOneWidget);
      expect(app.fake.requests.any((r) => r.$2.queryParameters['path'] == 'bots/ada/browser/screenshots/page.png'), isTrue);
    });
  });

  group('saved logins', () {
    Future<App> openVault(WidgetTester tester, FakeServer fake) async {
      final app = await openAda(tester, fake);
      await command(tester, '/vault');
      return app;
    }

    Finder field(String label) => find.widgetWithText(TextField, label);

    testWidgets('are listed without a password, and the window is hidden while they are open', (tester) async {
      final fake = server();
      fake.vault.add({'id': 'v1aaaaaaa', 'label': 'Gazette', 'origins': ['https://gazette.example'], 'username': 'ada', 'updated': '2026-12-18T09:00:00Z'});
      final app = await openVault(tester, fake);
      expect(find.text('Saved logins'), findsOneWidget);
      expect(find.text('Gazette'), findsOneWidget);
      expect(find.textContaining('https://gazette.example'), findsOneWidget);
      expect(find.textContaining('ada · changed'), findsOneWidget);
      expect(app.container.read(screenPrivacyProvider).hidden, isTrue);
      await tapAndWait(tester, find.byTooltip('Back').last);
      await frames(tester);
      expect(app.container.read(screenPrivacyProvider).hidden, isFalse);
    });

    testWidgets('a new one is sent once and nothing of its password stays on the phone', (tester) async {
      final app = await openVault(tester, server());
      await tapAndWait(tester, find.byTooltip('Add a login'));
      await tester.enterText(field('Label'), 'Gazette');
      await tester.enterText(field('Sites'), 'https://gazette.example\nhttps://login.gazette.example');
      await tester.enterText(field('User name'), 'ada');
      await tester.enterText(field('Password'), secret);
      final box = tester.widget<TextField>(find.byKey(const ValueKey('vault-password')));
      expect((box.obscureText, box.autocorrect, box.enableSuggestions, box.enableIMEPersonalizedLearning), (true, false, false, false));
      expect(box.keyboardType, TextInputType.visiblePassword);
      expect(box.autofillHints, [AutofillHints.password]);
      final typed = box.controller!;
      final seed = find.byKey(const ValueKey('vault-totp-secret'));
      await tester.ensureVisible(seed);
      await tester.enterText(seed, 'ABCDEFGHIJKLMNOP');
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(app.fake.vaultWrites.single, {
        'label': 'Gazette',
        'origins': ['https://gazette.example', 'https://login.gazette.example'],
        'username': 'ada',
        'notes': '',
        'password': secret,
        'totp_secret': 'ABCDEFGHIJKLMNOP',
      });
      await frames(tester);
      expect(find.widgetWithText(ListTile, 'Gazette'), findsOneWidget, reason: 'back on the list, which was read again');
      expect(find.textContaining(secret), findsNothing);
      // Not in the preferences (drafts, the offline queue, the bots'
      // cache live there), not with the server's password.
      expect(await stored(), isNot(contains(secret)));
      expect(await stored(), isNot(contains('ABCDEFGHIJKLMNOP')));
      expect(app.secrets.values.values.join(), isNot(contains(secret)));
      expect(app.container.read(queueProvider).isEmpty, isTrue);
      expect(typed.text, '', reason: 'the box was wiped before the form closed');
    });

    testWidgets('what the server refuses is said in its words, and the password is asked again', (tester) async {
      final fake = server()..vaultRefuses = 'Use https for gazette.example: a password is not sent over http.';
      await openVault(tester, fake);
      await tapAndWait(tester, find.byTooltip('Add a login'));
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(find.text('Give the login a label, like the site\'s name.'), findsOneWidget);
      await tester.enterText(field('Label'), 'Gazette');
      await tester.enterText(field('Sites'), 'gazette');
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(find.textContaining('gazette: A site is an address like https://example.org.'), findsOneWidget);
      expect(fake.vaultWrites, isEmpty);
      await tester.enterText(field('Sites'), 'http://gazette.example');
      await tester.enterText(field('Password'), secret);
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(find.text('Use https for gazette.example: a password is not sent over http.'), findsOneWidget);
      expect(tester.widget<TextField>(find.byKey(const ValueKey('vault-password'))).controller!.text, '');
    });

    testWidgets('an edit keeps the stored password unless "Replace password" is used', (tester) async {
      final fake = server();
      fake.vault.add({'id': 'v1aaaaaaa', 'label': 'Gazette', 'origins': ['https://gazette.example'], 'username': 'ada'});
      await openVault(tester, fake);
      await tapAndWait(tester, find.text('Gazette'));
      expect(find.byKey(const ValueKey('vault-password')), findsNothing);
      expect(find.text('Stored on the server. It cannot be shown, only replaced.'), findsOneWidget);
      await tester.enterText(field('User name'), 'ada.l');
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(fake.vaultWrites.single.containsKey('password'), isFalse);
      expect(fake.vault.single['username'], 'ada.l');
      await frames(tester);
      await tapAndWait(tester, find.widgetWithText(ListTile, 'Gazette'));
      await tapAndWait(tester, find.text('Replace password'));
      await tester.enterText(field('New password'), secret);
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(fake.vaultWrites.last['password'], secret);
      expect(await stored(), isNot(contains(secret)));
    });

    testWidgets('one-time-code setup is write-only and removal is explicit', (tester) async {
      final fake = server();
      fake.vault.add({'id': 'v1aaaaaaa', 'label': 'Gazette', 'origins': ['https://gazette.example'], 'totp': true});
      await openVault(tester, fake);
      expect(find.textContaining('One-time code configured'), findsOneWidget);
      final loginTile = find.widgetWithText(ListTile, 'Gazette');
      await tapAndWait(tester, loginTile);
      final seed = find.byKey(const ValueKey('vault-totp-secret'));
      await tester.ensureVisible(seed);
      expect(tester.widget<TextField>(seed).controller!.text, '');
      expect(tester.widget<TextField>(seed).obscureText, isTrue);
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(fake.vaultWrites.single.containsKey('totp_secret'), isFalse);
      await frames(tester);
      await tapAndWait(tester, loginTile);
      await tester.ensureVisible(seed);
      await tester.enterText(seed, 'ABCDEFGHIJKLMNOP');
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(fake.vaultWrites.last['totp_secret'], 'ABCDEFGHIJKLMNOP');
      expect(fake.vault.single.containsKey('totp_secret'), isFalse);
      expect(await stored(), isNot(contains('ABCDEFGHIJKLMNOP')));
      await frames(tester);
      await tapAndWait(tester, loginTile);
      final remove = find.text('Remove one-time code');
      await tester.ensureVisible(remove);
      await tapAndWait(tester, remove);
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(fake.vaultWrites.last['totp_secret'], '');
      expect(fake.vault.single['totp'], false);
    });

    testWidgets('deleting asks first and names the bots that lose it', (tester) async {
      final fake = server();
      fake.vault.add({'id': 'v1aaaaaaa', 'label': 'Gazette', 'origins': ['https://gazette.example']});
      fake.bots.first['vault'] = ['v1aaaaaaa'];
      await openVault(tester, fake);
      await tapAndWait(tester, find.byTooltip('Login actions'));
      await tapAndWait(tester, find.text('Delete'));
      expect(find.text('Delete the saved login Gazette? These bots lose it: Ada.'), findsOneWidget);
      await tapAndWait(tester, find.widgetWithText(FilledButton, 'Cancel'));
      expect(fake.vault, hasLength(1));
      await tapAndWait(tester, find.byTooltip('Login actions'));
      await tapAndWait(tester, find.text('Delete'));
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Delete'));
      expect(fake.vault, isEmpty);
      expect(find.text('No saved logins yet.'), findsOneWidget);
      const unused = VaultEntry(id: 'x', label: 'Shop');
      expect(vaultDeleteQuestion(unused, const []), 'Delete the saved login Shop? No bot uses it.');
    });

    testWidgets('a server without a vault says why instead of opening the page', (tester) async {
      await openVault(tester, server(vault: false));
      expect(find.text('This server keeps no saved logins.'), findsOneWidget);
      expect(find.byTooltip('Add a login'), findsNothing);
    });

    testWidgets('the settings have the entry, disabled with the reason on an older server', (tester) async {
      await pumpApp(tester, fake: server(api: 5));
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Saved logins'), 300, scrollable: find.byType(Scrollable).first);
      final tile = tester.widget<ListTile>(find.widgetWithText(ListTile, 'Saved logins'));
      expect(tile.enabled, isFalse);
      expect(find.textContaining('needs assistants 0.5.0'), findsOneWidget);
    });

    test('FLAG_SECURE is asked of the activity once for several holders', () async {
      TestWidgetsFlutterBinding.ensureInitialized();
      final calls = <Object?>[];
      const channel = MethodChannel('org.buetow.assistants/platform');
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, (call) async {
        if (call.method == 'secure') calls.add(call.arguments);
        return null;
      });
      final privacy = AndroidScreenPrivacy();
      await privacy.acquire(); // the list
      await privacy.acquire(); // the form over it
      await privacy.release();
      expect(calls, [true]);
      await privacy.release();
      expect(calls, [true, false]);
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(channel, null);
    });
  });

  group('the bot form', () {
    Future<void> openEditor(WidgetTester tester) async {
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Edit bot'));
    }

    Future<void> show(WidgetTester tester, Finder f) async {
      await tester.scrollUntilVisible(f, 200, scrollable: find.byType(Scrollable).first);
      await tester.ensureVisible(f);
      await tester.pump();
    }

    testWidgets('a new bot can browse by default and the owner can switch it off', (tester) async {
      final fake = server();
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('New bot'));
      final browser = find.widgetWithText(SwitchListTile, 'Browser');
      await show(tester, browser);
      expect(tester.widget<SwitchListTile>(browser).value, isTrue);
      expect(find.text('Ask every time'), findsOneWidget);
      await tapAndWait(tester, browser);
      expect(tester.widget<SwitchListTile>(browser).value, isFalse);
    });

    testWidgets('Browser, what may be sent, the domains and the saved logins are saved with the bot', (tester) async {
      final fake = server();
      fake.vault.add({'id': 'v1aaaaaaa', 'label': 'Gazette', 'origins': ['https://gazette.example']});
      fake.library['skills']!.addAll({'browse': 'x', 'vault': 'y'});
      await openAda(tester, fake);
      await openEditor(tester);
      final browser = find.widgetWithText(SwitchListTile, 'Browser');
      await show(tester, browser);
      expect(find.text('Sending forms'), findsNothing, reason: 'only with the browser on');
      await tapAndWait(tester, browser);
      await show(tester, find.text('Sending forms'));
      await tapAndWait(tester, find.text('Ask every time'));
      await tapAndWait(tester, find.text('Allow everything').last);
      expect(tester.widget<Text>(find.byKey(const ValueKey('submit-help'))).data,
          'The bot may send anything it typed to any site without asking.');
      await tapAndWait(tester, find.text('Allow everything'));
      await tapAndWait(tester, find.text('Allow the listed domains').last);
      await show(tester, find.widgetWithText(TextField, 'Add a domain'));
      await tester.enterText(find.widgetWithText(TextField, 'Add a domain'), '*.example.org');
      await tapAndWait(tester, find.byTooltip('Add domain'));
      expect(find.textContaining('A domain is a host name like example.org'), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Add a domain'), 'https://Example.org/form');
      await tapAndWait(tester, find.byTooltip('Add domain'));
      expect(find.widgetWithText(InputChip, 'example.org'), findsOneWidget);
      await show(tester, find.widgetWithText(CheckboxListTile, 'Gazette'));
      await tapAndWait(tester, find.widgetWithText(CheckboxListTile, 'Gazette'));
      // The two skills the switches imply are not offered again.
      expect(find.widgetWithText(CheckboxListTile, 'browse'), findsNothing);
      expect(find.widgetWithText(CheckboxListTile, 'vault'), findsNothing);
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      final ada = fake.bots.first;
      expect([ada['browser'], ada['browser_submit'], ada['browser_domains'], ada['vault']],
          [true, 'allow-domains', ['example.org'], ['v1aaaaaaa']]);
    });

    testWidgets('without a browser the switch is off and says the server\'s reason', (tester) async {
      final fake = server(browser: false)..info['browser_reason'] = 'No browser pod is configured.';
      await openAda(tester, fake);
      await openEditor(tester);
      final browser = find.widgetWithText(SwitchListTile, 'Browser');
      await show(tester, browser);
      expect(tester.widget<SwitchListTile>(browser).onChanged, isNull);
      expect(find.text('No browser pod is configured.'), findsOneWidget);
    });

    testWidgets('an older server: the switch says it is too old, and the fields are not sent', (tester) async {
      final fake = server(api: 5);
      await openAda(tester, fake);
      await openEditor(tester);
      final browser = find.widgetWithText(SwitchListTile, 'Browser');
      await show(tester, browser);
      expect(tester.widget<SwitchListTile>(browser).onChanged, isNull);
      expect(find.textContaining('needs assistants 0.5.0'), findsOneWidget);
      await tapAndWait(tester, find.widgetWithText(TextButton, 'Save'));
      expect(fake.bots.first.containsKey('browser'), isFalse);
      expect(fake.bots.first.containsKey('vault'), isFalse);
    });

    testWidgets('/browser on and off switch it; /browser opens the form at its part', (tester) async {
      final fake = server();
      await openAda(tester, fake);
      await command(tester, '/browser on');
      expect(fake.bots.first['browser'], isTrue);
      expect(find.textContaining('The browser is on for Ada.'), findsOneWidget);
      await command(tester, '/browser off');
      expect(fake.bots.first['browser'], isFalse);
      await command(tester, '/browser maybe');
      expect(find.text('Usage: /browser [on|off]'), findsOneWidget);
      await command(tester, '/browser');
      await frames(tester);
      expect(find.text('Edit Ada'), findsOneWidget);
      expect(find.widgetWithText(SwitchListTile, 'Browser').hitTestable(), findsOneWidget);
    });

    testWidgets('/browser on a server without one says why', (tester) async {
      final fake = server(browser: false)..info['browser_reason'] = 'No browser pod is configured.';
      await openAda(tester, fake);
      await command(tester, '/browser on');
      expect(find.text('No browser pod is configured.'), findsOneWidget);
      expect(fake.bots.first.containsKey('browser'), isFalse);
    });
  });
}
