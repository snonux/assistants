import 'package:assistants/net/endpoint.dart';
import 'package:assistants/state/providers.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

Future<void> fillSetup(WidgetTester tester, {String token = 'tok', String user = '', String password = ''}) async {
  await tester.enterText(find.widgetWithText(TextFormField, 'Primary server'), 'bots.example.org');
  await tester.enterText(find.widgetWithText(TextFormField, 'Password'), token);
  if (find.widgetWithText(TextFormField, 'Proxy user name').evaluate().isEmpty) {
    await tester.tap(find.text('Reverse proxy login (only if your server has one)'));
    await frames(tester);
  }
  await tester.enterText(find.widgetWithText(TextFormField, 'Proxy user name'), user);
  await tester.enterText(find.widgetWithText(TextFormField, 'Proxy password'), password);
  await tester.pump();
}

void main() {
  group('server setup', () {
    testWidgets('an http:// address warns in the words of the form: "password", never "token"', (tester) async {
      await pumpApp(tester, configured: false);
      await tester.enterText(find.widgetWithText(TextFormField, 'Primary server'), 'http://bots.example.org');
      await frames(tester);
      expect(find.text('http:// sends your password and messages unencrypted.'), findsOneWidget);
      expect(find.textContaining('token'), findsNothing);
    });

    testWidgets('Test tells the proxy login, the token and the API level apart', (tester) async {
      final fake = FakeServer()..proxyUser = 'me';
      fake.proxyPassword = 'pw';
      final app = await pumpApp(tester, fake: fake, configured: false);
      expect(find.text('Connect the app to your assistants server.'), findsOneWidget);

      await fillSetup(tester, user: 'me', password: 'wrong');
      await tapAndWait(tester, find.text('Test'));
      expect(find.textContaining('reverse proxy refused the user name or password'), findsOneWidget);

      await fillSetup(tester, token: 'bad', user: 'me', password: 'pw');
      await tapAndWait(tester, find.text('Test'));
      expect(find.textContaining('Wrong password, or too many wrong tries'), findsOneWidget);

      app.fake.info['api'] = appApiLevel + 1;
      await fillSetup(tester, user: 'me', password: 'pw');
      await tapAndWait(tester, find.text('Test'));
      expect(find.textContaining('The server is newer (API level ${appApiLevel + 1}'), findsOneWidget);

      // The proxy's basic auth and the token travel in separate headers.
      final headers = fake.requests.last.$3;
      expect(headers['X-Assistants-Token'], 'tok');
      expect(headers['Authorization'], startsWith('Basic '));
    });

    testWidgets('Save stores the secrets in the keystore and shows the bots', (tester) async {
      final fake = FakeServer()..addBot('b1', 'Ada');
      final app = await pumpApp(tester, fake: fake, configured: false);
      await fillSetup(tester, user: 'me', password: 'pw');
      await tapAndWait(tester, find.text('Save'));
      expect(app.secrets.values.values, containsAll(['tok', 'pw']));
      expect(app.container.read(serverProvider)!.username, 'me');
      expect(find.text('Ada'), findsOneWidget);
    });
  });

  group('home', () {
    testWidgets('bots are listed by last activity with preview, time and answering state', (tester) async {
      final now = DateTime.now();
      final fake = FakeServer()
        ..addBot('old', 'Bob', lastActive: now.subtract(const Duration(days: 3)), preview: 'See you')
        ..addBot('new', 'Ada', lastActive: now.subtract(const Duration(minutes: 5)), preview: 'Sunny today')
        ..addBot('busy', 'Cy', lastActive: now.subtract(const Duration(hours: 1)), running: 1);
      await pumpApp(tester, fake: fake);
      final ys = [for (final n in ['Ada', 'Cy', 'Bob']) tester.getTopLeft(find.text(n)).dy];
      expect(ys, orderedEquals([...ys]..sort()));
      expect(find.text('Sunny today'), findsOneWidget);
      expect(find.text('5 min'), findsOneWidget);
      expect(find.text('answering…'), findsOneWidget);
      expect(find.text('Today: 212 of 3k requests · 4.1M of 30M tokens'), findsOneWidget);
      // Avatarless bots show their initial.
      expect(find.text('A'), findsOneWidget);
    });

    testWidgets('a fresh server is waited for; no provider shows a card', (tester) async {
      final fake = FakeServer()..addBot('b', 'Ada');
      fake.info['ready'] = false;
      fake.info['providers'] = {'ollama': false, 'openrouter': false};
      await pumpApp(tester, fake: fake);
      expect(find.text('Setting up your first assistant…'), findsOneWidget);
      fake.info['ready'] = true;
      await tester.pump(const Duration(seconds: 2));
      await frames(tester);
      expect(find.text('Ada'), findsOneWidget);
      expect(find.text('No LLM API key on the server'), findsOneWidget);
    });

    testWidgets('no bots: one sentence and one action', (tester) async {
      await pumpApp(tester);
      expect(find.text('No bots yet.'), findsOneWidget);
      await tapAndWait(tester, find.text('Create a bot'));
      expect(find.text('New bot'), findsOneWidget);
    });

    testWidgets('the list follows the server every 10 s', (tester) async {
      final fake = FakeServer()..addBot('b', 'Ada');
      await pumpApp(tester, fake: fake);
      fake.addBot('c', 'Bea');
      await tester.pump(const Duration(seconds: 10));
      await frames(tester);
      expect(find.text('Bea'), findsOneWidget);
    });

    testWidgets('a tap continues a recent chat; an old one starts a draft', (tester) async {
      final now = DateTime.now();
      final fake = FakeServer()
        ..addBot('a', 'Ada', lastActive: now.subtract(const Duration(hours: 1)), lastChat: 'c1')
        ..addBot('b', 'Bob', lastActive: now.subtract(const Duration(hours: 8)), lastChat: 'c2');
      final chat = fake.addChat('a', 'c1', name: 'Trip planning');
      chat.entries.add({
        'id': '1',
        'type': 'message',
        'message': {
          'role': 'user',
          'content': [
            {'type': 'text', 'text': 'Where to in May?'}
          ]
        }
      });
      fake.addChat('b', 'c2');
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.text('Ada'));
      expect(find.text('Where to in May?'), findsOneWidget);
      expect(find.text('Trip planning'), findsOneWidget);
      expect(find.text('No answer (interrupted)'), findsOneWidget);
      await tester.pageBack();
      await frames(tester, 20); // the pop animation, then the list again
      await tapAndWait(tester, find.text('Bob'));
      expect(find.text('Hi, I\'m Bob.'), findsOneWidget);
    });
  });

  // Reported 2026-12-24: the server was off overnight, the bots showed
  // unread answers of the day before, and a tap opened an empty chat.
  testWidgets('a tap on a bot with an unread answer of yesterday shows it', (tester) async {
    final now = DateTime.now();
    final fake = FakeServer()..addBot('a', 'Ada', lastActive: now.subtract(const Duration(hours: 17)), lastChat: 'c2');
    final trip = fake.addChat('a', 'c1', name: 'Trip planning')..unread = true;
    trip.entries.add({
      'id': '1',
      'type': 'message',
      'message': {
        'role': 'assistant',
        'content': [
          {'type': 'text', 'text': 'Go to Lisbon.'}
        ]
      }
    });
    fake.addChat('a', 'c2');
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    expect(find.text('Trip planning'), findsOneWidget);
    expect(find.textContaining('Go to Lisbon.'), findsOneWidget);
  });

  group('bot editor', () {
    testWidgets('creates a bot with persona, model and skills', (tester) async {
      final app = await pumpApp(tester);
      await tapAndWait(tester, find.byTooltip('New bot'));
      await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Nutri');
      await tapAndWait(tester, find.text('Not set'));
      await tester.enterText(find.byType(TextField).last, 'You count calories.');
      await tester.pump();
      expect(find.text('19/8000'), findsOneWidget);
      await tester.tap(find.text('Done'));
      await frames(tester, 20);
      // A new bot starts with the first model that can answer and is not
      // simulated, as in the web UI.
      await tapAndWait(tester, find.text('Vision Model'));
      expect(find.text('slow on purpose'), findsOneWidget);
      expect(find.text('text only'), findsWidgets);
      expect(find.textContaining('no OpenRouter key'), findsOneWidget);
      await tapAndWait(tester, find.text('Vision Model').last);
      expect(find.text('Thinking'), findsOneWidget, reason: 'the model has reasoning');
      await tester.ensureVisible(find.text('nutrition'));
      await tapAndWait(tester, find.text('nutrition'));
      await tapAndWait(tester, find.text('Create'));
      final bot = app.fake.bots.single;
      expect([bot['name'], bot['persona'], bot['model'], bot['skills']],
          ['Nutri', 'You count calories.', 'ollama-cloud/vision-model', ['bots', 'nutrition']]);
      expect([bot['web'], bot['disabled_tools'], bot['accent']], [true, <String>[], '#4f6bed'],
          reason: 'the web UI\'s defaults for a new bot');
    });

    testWidgets('delete asks for the bot\'s name', (tester) async {
      final fake = FakeServer()..addBot('b', 'Ada');
      await pumpApp(tester, fake: fake);
      await tester.longPress(find.text('Ada'));
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('Delete'));
      expect(find.textContaining('chats and memory go to the trash'), findsOneWidget);
      final delete = find.widgetWithText(FilledButton, 'Delete');
      expect(tester.widget<FilledButton>(delete).onPressed, isNull);
      await tester.enterText(find.descendant(of: find.byType(AlertDialog), matching: find.byType(TextField)), 'Ada');
      await tester.pump();
      await tapAndWait(tester, delete);
      expect(fake.bots, isEmpty);
    });
  });
}
