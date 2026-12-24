/// What API level 2 added, on the fake server: edit and branch, export,
/// unread marks, cost, pictures made by tools, share links; and that an
/// older server hides them.
library;

import 'dart:async';
import 'dart:convert';

import 'package:assistants/chat/branch.dart';
import 'package:assistants/chat/messages.dart';
import 'package:assistants/chat/transcript.dart';
import 'package:assistants/chat/unread.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/ui/auth_image.dart';
import 'package:assistants/ui/bot_tile.dart';
import 'package:assistants/ui/budget_line.dart';
import 'package:assistants/ui/chat/answer_tile.dart';
import 'package:assistants/ui/chat/markdown_view.dart';
import 'package:assistants/ui/format.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';
import 'transcript_test.dart' show assistantWithCall;

Json entry(int n, Json message) => {'id': 'e$n', 'type': 'message', 'timestamp': '2026-12-18T10:00:0${n}Z', 'message': message};
Json user(String text, {List<Json>? attachments}) => {
      'role': 'user',
      'content': [
        {'type': 'text', 'text': text}
      ],
      'attachments': ?attachments,
    };
Json assistant(String text) => {
      'role': 'assistant',
      'content': [
        {'type': 'text', 'text': text}
      ],
      'stopReason': 'stop',
    };

/// Ada's chat "Trip" with two questions and answers in its history.
Future<(App, FakeChat)> openTrip(WidgetTester tester, {int api = 2, bool auto = true, FakeTts? tts, FakeServer? fake}) async {
  fake ??= FakeServer();
  fake.autoAnswer = auto;
  fake.info['api'] = api;
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  final chat = fake.addChat('ada', 'c1', name: 'Trip');
  chat.entries.addAll([
    entry(0, user('Where to?', attachments: [{'id': 'up9', 'name': 'map.png', 'kind': 'image'}])),
    entry(1, assistant('To Sofia.')),
    entry(2, user('And then?')),
    entry(3, assistant('To Plovdiv.')),
  ]);
  final app = await pumpApp(tester, fake: fake, tts: tts);
  await tapAndWait(tester, find.text('Ada'));
  return (app, chat);
}

TextField composerOf(WidgetTester tester) => tester.widget<TextField>(find.widgetWithText(TextField, 'Message'));

class _DelayedExportServer extends FakeServer {
  final exportResponse = Completer<HttpReply?>();

  @override
  Future<HttpReply> request(String method, Uri url,
      {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    final reply = await super.request(method, url, headers: headers, body: body, onProgress: onProgress);
    if (method == 'GET' && url.path.endsWith('/export')) return await exportResponse.future ?? reply;
    return reply;
  }
}

Finder inDrawer(String text) => find.descendant(of: find.byType(Drawer), matching: find.text(text));

void main() {
  group('edit and branch', () {
    testWidgets('Edit takes a message into the box, and only sending it makes the branch', (tester) async {
      final (app, _) = await openTrip(tester);
      await tester.longPress(find.text('Where to?'));
      await frames(tester);
      await tapAndWait(tester, find.text('Edit'));
      expect(composerOf(tester).controller!.text, 'Where to?');
      expect(find.text('Editing a sent message'), findsOneWidget);
      expect(find.text('map.png'), findsWidgets, reason: 'attached by id, nothing uploaded');
      expect(find.ancestor(of: richText('To Sofia.'), matching: find.byType(Opacity)), findsWidgets,
          reason: 'what the branch will not have is dimmed');
      expect(app.fake.forks, isEmpty, reason: 'nothing is made before it is sent');

      await sendMessage(tester, 'Where to in spring?');
      await frames(tester, 12);
      expect(app.fake.forks, [('c1', 'e0')]);
      expect(app.fake.uploads, isEmpty);
      final prompt = app.fake.prompts.single;
      expect([prompt['text'], prompt['attachments']], ['Where to in spring?', ['up9']]);
      expect(app.fake.sockets.last.chat.id, 'c1-b1');
      expect(find.text('To Sofia.'), findsNothing, reason: 'the branch holds the history before the message');
      expect(find.text('Editing a sent message'), findsNothing);
      expect(composerOf(tester).controller!.text, isEmpty);

      // The quiet line names the old chat and opens it.
      await tapAndWait(tester, richText('Branched from Trip'));
      await frames(tester, 12);
      expect(find.text('And then?'), findsOneWidget);
    });

    testWidgets('a message that arrived live gets its entry id from the history first', (tester) async {
      final (app, _) = await openTrip(tester);
      await sendMessage(tester, 'What about Varna?');
      await tester.longPress(find.text('What about Varna?'));
      await frames(tester);
      await tapAndWait(tester, find.text('Edit'));
      await frames(tester);
      expect(app.fake.requests.any((r) => r.$1 == 'GET' && r.$2.path.endsWith('/c1/messages')), isTrue);
      await sendMessage(tester, 'What about Burgas?');
      await frames(tester, 12);
      expect(app.fake.forks, [('c1', 'e4')]);
      expect(app.fake.prompts.last['text'], 'What about Burgas?');
    });

    testWidgets('409 while the chat answers is the usual notice, and the edit is kept', (tester) async {
      final (app, chat) = await openTrip(tester, auto: false);
      chat.running = true;
      await tapAndWait(tester, find.byTooltip('Edit this message').first);
      await sendMessage(tester, 'And after that?');
      expect(find.textContaining('The chat is answering'), findsOneWidget);
      expect(app.fake.forks, isEmpty);
      expect(app.fake.prompts, isEmpty);
      expect(composerOf(tester).controller!.text, 'And after that?');
      expect(find.text('Editing a sent message'), findsOneWidget);
    });

    testWidgets('the arrows of the bar go through the messages, cancel gives the draft back', (tester) async {
      final (app, _) = await openTrip(tester);
      final box = composerOf(tester).controller!;
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'half a thought');
      // (The list is laid out from its end: the newest message comes first.)
      await tapAndWait(tester, find.byTooltip('Edit this message').first);
      expect(box.text, 'And then?');
      await tapAndWait(tester, find.byTooltip('Earlier message'));
      expect(box.text, 'Where to?');
      await tapAndWait(tester, find.byTooltip('Later message'));
      expect(box.text, 'And then?');
      // Changed words are not walked away from.
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'And then what?');
      await frames(tester);
      expect(find.byTooltip('Earlier message'), findsNothing);
      await tapAndWait(tester, find.byTooltip('Cancel edit'));
      expect(box.text, 'half a thought');
      expect(find.text('Editing a sent message'), findsNothing);
      expect(app.fake.forks, isEmpty);
    });

    testWidgets('back leaves the edit first, then the chat', (tester) async {
      await openTrip(tester);
      await tapAndWait(tester, find.byTooltip('Edit this message').first);
      await tester.binding.handlePopRoute();
      await frames(tester);
      expect(find.text('Editing a sent message'), findsNothing);
      expect(find.text('And then?'), findsOneWidget, reason: 'still in the chat');
      await tester.binding.handlePopRoute();
      await frames(tester, 12);
      expect(find.text('And then?'), findsNothing);
    });

    testWidgets('an edit that is left with changes waits as the draft of its chat', (tester) async {
      await openTrip(tester);
      await tapAndWait(tester, find.byTooltip('Edit this message').first);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'And in autumn?');
      Navigator.of(tester.element(find.widgetWithText(TextField, 'Message'))).pop();
      await frames(tester, 12);
      await tapAndWait(tester, find.text('Ada'));
      await frames(tester);
      expect(composerOf(tester).controller!.text, 'And in autumn?');
      expect(find.text('Editing a sent message'), findsNothing);
    });

    testWidgets('Ask again on an older answer forks at its question and sends it at once', (tester) async {
      final (app, _) = await openTrip(tester);
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      expect(find.text('Retry'), findsNothing);
      await tapAndWait(tester, find.text('Ask again'));
      await frames(tester, 12);
      expect(app.fake.forks, [('c1', 'e0')]);
      final prompt = app.fake.prompts.single;
      expect([prompt['text'], prompt['attachments']], ['Where to?', ['up9']]);
      expect(app.fake.sockets.last.chat.id, 'c1-b1');
      expect(composerOf(tester).controller!.text, isEmpty);
    });

    testWidgets('the newest answer keeps Retry in the same chat', (tester) async {
      final (app, _) = await openTrip(tester);
      await tester.longPress(richText('To Plovdiv.'));
      await frames(tester);
      expect(find.text('Ask again'), findsNothing);
      await tapAndWait(tester, find.text('Retry'));
      expect(app.fake.forks, isEmpty);
      expect(app.fake.prompts.single['text'], 'And then?');
    });

    testWidgets('a branch whose origin is gone says so without a link', (tester) async {
      final fake = FakeServer();
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c2');
      fake.addChat('ada', 'c2', name: 'Orphan').forkedFrom = 'gone';
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.text('Ada'));
      await frames(tester);
      expect(richText('Branched from a chat that no longer exists'), findsOneWidget);
    });

    testWidgets('the arrow keys pick a message, Enter edits it, Escape leaves', (tester) async {
      final (app, _) = await openTrip(tester);
      final box = composerOf(tester).controller!;
      Future<void> key(LogicalKeyboardKey k) async {
        await tester.sendKeyEvent(k);
        await frames(tester);
      }

      await tester.tap(find.widgetWithText(TextField, 'Message'));
      await tester.pump();
      await key(LogicalKeyboardKey.arrowUp);
      expect(find.text('Edit your message 2 of 2?'), findsOneWidget);
      await key(LogicalKeyboardKey.arrowUp);
      await key(LogicalKeyboardKey.arrowUp);
      expect(find.text('Edit your message 1 of 2?'), findsOneWidget);
      expect(box.text, isEmpty);
      await key(LogicalKeyboardKey.escape);
      expect(find.textContaining('Edit your message'), findsNothing);
      await key(LogicalKeyboardKey.arrowUp);
      await key(LogicalKeyboardKey.enter);
      expect(box.text, 'And then?');
      await key(LogicalKeyboardKey.escape);
      expect(box.text, isEmpty);
      expect(app.fake.forks, isEmpty);
      expect(app.fake.prompts, isEmpty);
    });

    test('locate finds the question by count and text, and its answer', () {
      final history = [entry(0, user('a')), entry(1, assistant('A')), entry(2, user('b')), entry(3, assistant('B'))];
      final shown = Transcript()..loadHistory(history.sublist(0, 2));
      final live = Msg.fromJson(user('b'));
      shown.messages.addAll([live, Msg.fromJson(assistant('B'))]);
      final found = locate(shown.messages, live, history)!;
      expect([found.question, found.answer], ['e2', ['e3']]);
      expect(locateShown(shown.messages, live), isNull, reason: 'it has no id on screen');
      expect(locateShown(shown.messages, shown.messages.first)!.answer, ['e1']);
      final other = [entry(0, user('a')), entry(1, assistant('A')), entry(2, user('something else'))];
      expect(locate(shown.messages, live, other), isNull, reason: 'the chat changed elsewhere');
    });
  });

  group('export', () {
    testWidgets('Export as Markdown saves the server\'s file, with tool details when asked', (tester) async {
      final (app, _) = await openTrip(tester);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Export as Markdown'));
      await tapAndWait(tester, find.text('With tool details'));
      await tapAndWait(tester, find.text('Save to…'));
      expect(app.fake.exports.single, {'format': 'md', 'tools': '1'});
      expect(utf8.decode(app.saver.saved['Trip.md']!), contains('with tools'));
      expect(find.text('Saved Trip.md'), findsOneWidget);
    });

    testWidgets('Share hands the file to the share sheet', (tester) async {
      final (app, _) = await openTrip(tester);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Export as Markdown'));
      await tapAndWait(tester, find.text('Share'));
      expect(app.fake.exports.single, {'format': 'md'});
      expect(app.share.files.keys, ['Trip.md']);
    });

    testWidgets('API 7 without HTML capability offers Markdown only', (tester) async {
      await openTrip(tester, api: 7);
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('Export as Markdown'), findsOneWidget);
      expect(find.text('Export as HTML'), findsNothing);
    });

    testWidgets('Export as HTML saves the standalone transcript', (tester) async {
      final fake = FakeServer();
      fake.info['html_export'] = true;
      final (app, _) = await openTrip(tester, api: 7, fake: fake);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Export as HTML'));
      await tapAndWait(tester, find.text('Save to…'));
      expect(app.fake.exports.single, {'format': 'html'});
      expect(utf8.decode(app.saver.saved['Trip.html']!), startsWith('<!doctype html>'));
    });

    for (final (action, error, waitForDismissal) in [
      ('Save to…', false, true),
      ('Share', false, false),
      ('Save to…', true, true),
    ]) {
      testWidgets('dismissing the export ignores the pending ${error ? 'error' : action}', (tester) async {
        final fake = _DelayedExportServer();
        final (app, _) = await openTrip(tester, fake: fake);
        final navigator = tester.state<NavigatorState>(find.byType(Navigator));
        await tapAndWait(tester, find.byTooltip('More'));
        await tapAndWait(tester, find.text('Export as Markdown'));
        await tapAndWait(tester, find.text(action));
        expect(fake.exports, hasLength(1));
        expect(app.saver.saved, isEmpty);
        expect(app.share.files, isEmpty);

        await tester.binding.handlePopRoute();
        if (waitForDismissal) await frames(tester);
        fake.exportResponse.complete(error ? HttpReply(500, utf8.encode('{"error":"Export failed"}')) : null);
        await frames(tester);
        expect(find.text('Export failed'), findsNothing);
        expect(app.saver.saved, isEmpty);
        expect(app.share.files, isEmpty);
        expect(tester.state<NavigatorState>(find.byType(Navigator)), same(navigator));
        await tapExposed(tester, find.byTooltip('More'));
        expect(find.text('Export as Markdown'), findsOneWidget);
      });
    }

    testWidgets('the active export sheet reports a server error', (tester) async {
      final fake = _DelayedExportServer();
      final (app, _) = await openTrip(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Export as Markdown'));
      await tapAndWait(tester, find.text('Save to…'));
      fake.exportResponse.complete(HttpReply(500, utf8.encode('{"error":"Export failed"}')));
      await frames(tester);
      expect(find.text('Export failed'), findsOneWidget);
      expect(app.saver.saved, isEmpty);
      expect(app.share.files, isEmpty);
    });

    test('the file name comes from Content-Disposition, without directories', () {
      expect(dispositionName('attachment; filename="Trip to Sofia.md"'), 'Trip to Sofia.md');
      expect(dispositionName("attachment; filename=x.md; filename*=UTF-8''Gr%C3%BC%C3%9Fe.md"), 'Grüße.md');
      expect(dispositionName('attachment; filename="../../etc/passwd"'), 'passwd');
      expect(dispositionName('attachment'), isNull);
    });
  });

  group('unread', () {
    testWidgets('the bot list counts unread chats; opening one marks it read', (tester) async {
      final fake = FakeServer();
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      fake.addChat('ada', 'c1', name: 'One').unread = true;
      fake.addChat('ada', 'c2', name: 'Two').unread = true;
      final app = await pumpApp(tester, fake: fake);
      expect(find.byType(UnreadCount), findsOneWidget);
      expect(find.text('2'), findsOneWidget);

      await tapAndWait(tester, find.text('Ada'));
      expect(app.fake.reads, ['ada/c1']);

      // The chat list: the other chat is bold with a dot, this one is not.
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(find.byType(UnreadDot), findsOneWidget);
      expect(tester.widget<Text>(inDrawer('Two')).style?.fontWeight, FontWeight.bold);
      expect(tester.widget<Text>(inDrawer('One')).style?.fontWeight, isNull);
    });

    testWidgets('an answer that arrives while the chat is on screen is marked read', (tester) async {
      final (app, chat) = await openTrip(tester, auto: false);
      expect(app.fake.reads, hasLength(1));
      await sendMessage(tester, 'more');
      app.fake.answer(chat, 'Here.');
      await frames(tester);
      expect(app.fake.reads, hasLength(2));
      expect(chat.unread, isFalse);
      await frames(tester);
      expect(app.fake.reads, hasLength(2), reason: 'once per answer, not per redraw');
    });

    test('GET /api/unread is read apart from any screen', () async {
      final fake = FakeServer();
      fake.addBot('ada', 'Ada');
      fake.addChat('ada', 'c1', name: 'One')
        ..unread = true
        ..lastAnswer = DateTime.utc(2026, 12, 19, 9);
      fake.addChat('ada', 'c2', name: 'Two');
      final api = ApiClient(Endpoint(Uri.parse('https://bots.example.org/'), token: 'tok'), fake);
      final unread = await fetchUnread(api);
      expect(unread.map((u) => [u.bot, u.botName, u.chat, u.name]), [
        ['ada', 'Ada', 'c1', 'One']
      ]);
      expect(unread.single.lastAnswer, DateTime.utc(2026, 12, 19, 9));
      final marker = ReadMarker(api, 'ada');
      expect(await marker.seen('c1', 1), isTrue);
      expect(await marker.seen('c1', 1), isFalse);
      expect(await fetchUnread(api), isEmpty);
    });
  });

  group('usage', () {
    test('the budget line shows cost where the server counts it', () {
      const info = ServerInfo(requests: 212, requestLimit: 3000, tokens: 4100000, tokenLimit: 30000000, costUsd: 0.41, costLimit: 5);
      expect(BudgetLine.text(info), r'Today: 212 of 3k requests · 4.1M of 30M tokens · $0.41 of $5');
      expect(BudgetLine.text(const ServerInfo(costUsd: 0.004)), endsWith(r'· $0.004'));
      expect(BudgetLine.text(const ServerInfo(requests: 1)), 'Today: 1 requests · 0 tokens', reason: 'an older server');
      expect(BudgetLine.high(const ServerInfo(costUsd: 4.2, costLimit: 5)), isTrue);
      expect(BudgetLine.high(const ServerInfo(costUsd: 4.2)), isFalse, reason: 'no cap');
      expect([usd(12.3), usd(5), usd(0)], [r'$12.30', r'$5', r'$0']);
    });

    testWidgets('the home screen reads cost_usd of /api/info', (tester) async {
      final fake = FakeServer();
      (fake.info['usage'] as Json)['cost_usd'] = 0.41;
      (fake.info['limits'] as Json)['cost_usd'] = 5;
      await pumpApp(tester, fake: fake);
      expect(find.textContaining(r'$0.41 of $5'), findsOneWidget);
    });
  });

  group('pictures made by tools', () {
    final png = [0x89, 0x50, 0x4e, 0x47, 1, 2, 3];
    Future<(App, FakeChat)> withPicture(WidgetTester tester, {int api = 2}) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.info['api'] = api;
      fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
      fake.addFile('bots/ada/out/cat.png', png);
      final chat = fake.addChat('ada', 'c1', name: 'Art');
      chat.entries.addAll([
        entry(0, user('Draw a cat')),
        entry(1, assistantWithCall('t1', 'bash', {'command': 'draw cat'})),
        entry(2, {
          'role': 'toolResult',
          'toolCallId': 't1',
          'toolName': 'bash',
          'content': [
            {'type': 'text', 'text': 'saved'}
          ],
          'details': {
            'images': [
              {'path': 'bots/ada/out/cat.png', 'name': 'cat.png'}
            ]
          },
        }),
        entry(3, assistant('Here is your cat.')),
      ]);
      final app = await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.text('Ada'));
      return (app, chat);
    }

    testWidgets('are shown under the tool line, loaded inline with the app\'s login', (tester) async {
      final (app, _) = await withPicture(tester);
      await frames(tester);
      expect(find.byType(ToolPictures), findsOneWidget);
      final loads = app.fake.requests.where((r) => r.$2.path == '/api/files').toList();
      expect(loads.single.$2.queryParameters, {'path': 'bots/ada/out/cat.png', 'inline': 'image'});
      expect(loads.single.$3['X-Assistants-Token'], 'tok');

      // Full screen on tap, with Share and Save.
      await tapAndWait(tester, find.descendant(of: find.byType(ToolPictures), matching: find.byType(AuthImage)));
      await frames(tester);
      expect(find.byType(InteractiveViewer), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Save'));
      expect(app.saver.saved['cat.png'], png);
      await tapAndWait(tester, find.byTooltip('Share'));
      expect(app.share.files['cat.png'], png);
    });

    testWidgets('an older server shows none', (tester) async {
      await withPicture(tester, api: 1);
      await frames(tester);
      expect(find.byType(ToolPictures), findsNothing);
      expect(richText('Here is your cat.'), findsOneWidget);
    });

    test('the pictures of a tool result are read leniently', () {
      expect(ToolImage.of({'details': {'images': [{'path': 'a/b.png'}, {'name': 'no path'}, 'junk']}}).map((i) => '${i.path} ${i.name}'),
          ['a/b.png b.png']);
      expect(ToolImage.of({'details': 'text'}), isEmpty);
      expect(ToolImage.of({}), isEmpty);
    });
  });

  group('numbered lists', () {
    test('the widest number a list can show', () {
      expect(widestListNumber('1. a\n2. b'), 2);
      expect(widestListNumber('397. a\n398. b'), 398);
      expect(widestListNumber(List.filled(120, '1. x').join('\n')), 120, reason: 'the renderer counts on');
      expect(widestListNumber('no list. 2020 was a year'), 0);
    });

    testWidgets('past 99 the marker column is wide enough for the number on one line', (tester) async {
      const style = TextStyle(fontSize: 14);
      expect(listIndentFor('1. a\n2. b', style, 24), 24);
      final wide = listIndentFor('398. a\n399. b', style, 24);
      expect(wide, greaterThan(24));
      final painter = TextPainter(text: const TextSpan(text: '399.', style: style), textDirection: TextDirection.ltr)..layout();
      expect(wide, greaterThanOrEqualTo(painter.width));

      await tester.pumpWidget(MaterialApp(
          home: Scaffold(body: SingleChildScrollView(child: MarkdownView([for (var i = 396; i < 400; i++) '$i. item'].join('\n'))))));
      final marker = tester.getSize(find.text('398.'));
      final normal = tester.getSize(find.text('item').first);
      expect(marker.height, normal.height, reason: 'the number is one line high');
    });
  });

  group('an older server (API level 1)', () {
    testWidgets('hides Edit, Ask again, Export and the unread calls', (tester) async {
      final (app, _) = await openTrip(tester, api: 1);
      expect(app.fake.reads, isEmpty);
      await tester.longPress(find.text('Where to?'));
      await frames(tester);
      expect(find.text('Edit'), findsNothing);
      expect(find.text('Retry'), findsOneWidget);
      await tester.tapAt(const Offset(20, 20));
      await frames(tester);
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      expect(find.text('Ask again'), findsNothing);
      await tapAndWait(tester, find.text('Retry'));
      expect(app.fake.prompts.single['text'], 'Where to?', reason: 'as before: asked again at the end');
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('Export as Markdown'), findsNothing);
    });
  });
}
