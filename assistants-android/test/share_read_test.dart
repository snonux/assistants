/// Reading aloud and sharing, in the app on the fake server.
library;

import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/share_link.dart';
import 'package:assistants/ui/setup_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show openTrip;

const prefsAuto = <String, Object>{'read_aloud': true};

void main() {
  group('read aloud', () {
    testWidgets('no engine on the phone: no speaker button, no sheet entry, no setting', (tester) async {
      await openTrip(tester);
      expect(find.byTooltip('Read aloud'), findsNothing);
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      expect(find.text('Read aloud'), findsNothing);
      await tester.tapAt(const Offset(20, 20));
      await frames(tester);
      await tester.pageBack();
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('Settings'));
      expect(find.text('Read answers aloud'), findsNothing);
    });

    testWidgets('the speaker under an answer reads it; a second tap stops', (tester) async {
      final tts = FakeTts()..hold = true;
      final (app, _) = await openTrip(tester, tts: tts);
      expect(find.byTooltip('Read aloud'), findsNWidgets(2), reason: 'one per answer');
      // The list is built from its end: the last finder is the first answer.
      await tapAndWait(tester, find.byTooltip('Read aloud').last);
      expect(app.tts.spoken, ['To Sofia.']);
      expect(find.byTooltip('Stop reading'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Stop reading'));
      expect(find.byTooltip('Stop reading'), findsNothing);
      expect(app.tts.stops, greaterThan(0));
    });

    testWidgets('Esc on a hardware keyboard stops the reading', (tester) async {
      final tts = FakeTts()..hold = true;
      await openTrip(tester, tts: tts);
      await tapAndWait(tester, find.byTooltip('Read aloud').last);
      expect(find.byTooltip('Stop reading'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await frames(tester);
      expect(find.byTooltip('Stop reading'), findsNothing);
    });

    testWidgets('leaving the chat stops the reading', (tester) async {
      final tts = FakeTts()..hold = true;
      final (app, _) = await openTrip(tester, tts: tts);
      await tapAndWait(tester, find.byTooltip('Read aloud').first);
      await tester.pageBack();
      await frames(tester, 20);
      expect(app.container.read(readerProvider).speaking, isNull);
    });

    testWidgets('with the setting on, a live answer is spoken sentence by sentence', (tester) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      final chat = fake.addChat('ada', 'c1', name: 'Talk');
      final app = await pumpApp(tester, fake: fake, tts: FakeTts(), prefs: prefsAuto);
      await tapAndWait(tester, find.text('Ada'));
      await sendMessage(tester, 'hi');
      void delta(String text) => fake.emit(chat, {
            'type': 'message_update',
            'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': text},
          });
      delta('Hello there. How');
      await frames(tester);
      expect(app.tts.spoken, ['Hello there.']);
      delta(' are you? I am');
      await frames(tester);
      expect(app.tts.spoken, ['Hello there.', 'How are you?']);
      fake.emit(chat, {
        'type': 'message_end',
        'message': {
          'role': 'assistant',
          'content': [
            {'type': 'text', 'text': 'Hello there. How are you? I am fine'}
          ],
          'stopReason': 'stop',
        },
      });
      fake.settleRun(chat);
      await frames(tester);
      expect(app.tts.spoken, ['Hello there.', 'How are you?', 'I am fine']);
    });

    testWidgets('sending and Stop silence the live reading', (tester) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      final chat = fake.addChat('ada', 'c1', name: 'Talk');
      final tts = FakeTts()..hold = true;
      final app = await pumpApp(tester, fake: fake, tts: tts, prefs: prefsAuto);
      await tapAndWait(tester, find.text('Ada'));
      await sendMessage(tester, 'hi');
      fake.emit(chat, {
        'type': 'message_update',
        'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': 'One. Two. Three. Fo'},
      });
      await frames(tester);
      expect(app.tts.spoken, ['One.']);
      await tapAndWait(tester, find.text('Stop'));
      expect(app.container.read(readerProvider).speaking, isNull);
      expect(app.tts.spoken, ['One.'], reason: 'the queued sentences are dropped');
    });

    testWidgets('without the setting a live answer is not spoken', (tester) async {
      final (app, chat) = await openTrip(tester, auto: false, tts: FakeTts());
      await sendMessage(tester, 'hi');
      app.fake.answer(chat, 'Quiet. Please.');
      await frames(tester);
      expect(app.tts.spoken, isEmpty);
    });

    testWidgets('settings: the switch, the voice and the rate are stored on the phone', (tester) async {
      final fake = FakeServer()..addBot('ada', 'Ada');
      final app = await pumpApp(tester, fake: fake, tts: FakeTts());
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Read answers aloud'), 200, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.text('Read answers aloud'));
      expect(app.container.read(readSettingsProvider).auto, isTrue);
      await tester.scrollUntilVisible(find.text('Voice'), 200, scrollable: find.byType(Scrollable).first);
      expect(find.text('Automatic'), findsOneWidget);
      await tapAndWait(tester, find.text('Voice'));
      await tapAndWait(tester, find.text('de-DE'));
      expect(app.container.read(readSettingsProvider).voice, 'de-DE|de-de-x-nfh');
      expect(app.container.read(storeProvider).readSettings().voice, 'de-DE|de-de-x-nfh');
    });
  });

  group('share', () {
    testWidgets('Share on an answer shares its Markdown with the chat name as subject', (tester) async {
      final (app, _) = await openTrip(tester);
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      await tapAndWait(tester, find.text('Share'));
      expect([app.share.sharedOut, app.share.subjects], [['To Sofia.'], ['Trip']]);
      await tester.longPress(find.text('And then?'));
      await frames(tester);
      await tapAndWait(tester, find.text('Share'));
      expect(app.share.sharedOut.last, 'And then?');
    });

    testWidgets('an answer with an SVG offers to share the picture as PNG', (tester) async {
      final (app, chat) = await openTrip(tester, auto: false);
      await sendMessage(tester, 'draw');
      app.fake.answer(chat, 'Look:\n\n```svg\n<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4 4"><rect width="4" height="4"/></svg>\n```');
      await frames(tester);
      await tester.longPress(richText('Look:'));
      await frames(tester);
      await tapAndWait(tester, find.text('Share picture'));
      expect(app.share.files.keys, ['picture.png']);
      // An answer without one does not offer it.
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      expect(find.text('Share picture'), findsNothing);
    });

    testWidgets('Share as link: the answer with its question, 7 days, no photos, then the share sheet', (tester) async {
      final (app, _) = await openTrip(tester);
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      await tapAndWait(tester, find.text('Share as link…'));
      expect(find.text(shareWarning), findsOneWidget);
      await tapAndWait(tester, find.text('Create'));
      expect(app.fake.shareRequests.single,
          {'bot': 'ada', 'chat': 'c1', 'entries': ['e0', 'e1'], 'title': 'Trip', 'expires_days': 7, 'photos': false});
      // No public address known to the server: the app's own, plus the path.
      expect(app.share.sharedOut, ['https://bots.example.org/s/s1x']);
      expect(find.text('https://bots.example.org/s/s1x'), findsOneWidget);
      await tapAndWait(tester, find.text('Copy'));
      expect(find.text('Link copied'), findsOneWidget);
    });

    testWidgets('a live message gets its entry ids from the history first', (tester) async {
      final (app, _) = await openTrip(tester);
      await sendMessage(tester, 'What about Varna?');
      await tester.longPress(richText('Hello from the fake.'));
      await frames(tester);
      await tapAndWait(tester, find.text('Share as link…'));
      await tapAndWait(tester, find.text('Create'));
      expect(app.fake.shareRequests.single['entries'], ['e4', 'e5']);
    });

    testWidgets('Share chat as link: title, expiry and photos as chosen; the server\'s url wins', (tester) async {
      final (app, _) = await openTrip(tester);
      app.fake.publicUrl = 'https://public.example.org';
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Share chat as link…'));
      await tester.enterText(find.widgetWithText(TextField, 'Title'), 'Our trip');
      await tapAndWait(tester, find.text('Never'));
      await tapAndWait(tester, find.text('Include photos'));
      await tapAndWait(tester, find.text('Create'));
      expect(app.fake.shareRequests.single, {'bot': 'ada', 'chat': 'c1', 'title': 'Our trip', 'expires_days': 0, 'photos': true});
      expect(app.share.sharedOut, ['https://public.example.org/s/s1x']);
      expect(app.share.subjects, ['Our trip']);
    });

    testWidgets('409 while the chat answers is said in the sheet', (tester) async {
      final (_, chat) = await openTrip(tester, auto: false);
      chat.running = true;
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Share chat as link…'));
      await tapAndWait(tester, find.text('Create'));
      expect(find.textContaining('The chat is answering'), findsOneWidget);
    });

    testWidgets('Settings → Shared links: open, share again, revoke', (tester) async {
      final fake = FakeServer()..addBot('ada', 'Ada');
      fake.shares.add({'id': 'abc', 'path': '/s/abc', 'title': 'Trip', 'created': '2026-12-18T08:00:00Z', 'expires': '2026-12-25T08:00:00Z', 'messages': 2, 'photos': false});
      final app = await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('Settings'));
      final settingsScroll = find.descendant(
        of: find.byType(SetupScreen),
        matching: find.byWidgetPredicate((widget) => widget is Scrollable && widget.axisDirection == AxisDirection.down),
      );
      final sharedLinks = find.text('Shared links').hitTestable();
      await tester.scrollUntilVisible(sharedLinks, 200, scrollable: settingsScroll);
      await tapAndWait(tester, sharedLinks);
      await frames(tester);
      expect(find.text('Trip'), findsOneWidget);
      expect(find.textContaining('expires 25 Dec 2026'), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Link actions'));
      await tapAndWait(tester, find.text('Share again'));
      expect(app.share.sharedOut, ['https://bots.example.org/s/abc']);
      await tapAndWait(tester, find.byTooltip('Link actions'));
      await tapAndWait(tester, find.text('Revoke'));
      await tapAndWait(tester, find.widgetWithText(FilledButton, 'Revoke'));
      expect(fake.shares, isEmpty);
      expect(find.text('Trip'), findsNothing);
    });

    testWidgets('a server without shares shows none of it', (tester) async {
      final fake = FakeServer()..autoAnswer = true;
      fake.info['shares'] = false;
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      fake.addChat('ada', 'c1', name: 'Trip');
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.text('Ada'));
      await sendMessage(tester, 'hi');
      await tester.longPress(richText('Hello from the fake.'));
      await frames(tester);
      expect(find.text('Share as link…'), findsNothing);
      expect(find.text('Share'), findsOneWidget, reason: 'the text needs no server');
      await tester.tapAt(const Offset(20, 20));
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('Share chat as link…'), findsNothing);
    });
  });
}
