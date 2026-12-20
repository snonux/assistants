/// Temporary chats on screen (API level 4): the entry, the banner, what
/// is not offered in one, its end, and that nothing of it reaches the
/// phone's storage.
library;

import 'dart:async';

import 'package:assistants/models/chat.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/temporary.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, inDrawer, user;
import 'offline_widget_test.dart' show noticeOffline, photo;

/// A server of [api] with Ada and her chat "c1" ("Trip").
FakeServer server({int api = 4, bool temporary = true, FakeServer? backend}) {
  final fake = backend ?? FakeServer();
  fake.info['api'] = api;
  if (api >= 4) fake.info['temporary'] = temporary;
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addChat('ada', 'c1', name: 'Trip');
  return fake;
}

class _DelayedEndServer extends FakeServer {
  final endReply = Completer<void>();

  @override
  Future<HttpReply> request(String method, Uri url,
      {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    final reply = await super.request(method, url, headers: headers, body: body, onProgress: onProgress);
    if (method == 'DELETE' && url.path.endsWith('/t1-ada')) await endReply.future;
    return reply;
  }
}

/// The app in Ada's chat "Trip".
Future<App> openAda(WidgetTester tester, FakeServer fake, {Map<String, Object> prefs = const {}}) async {
  final app = await pumpApp(tester, fake: fake, prefs: prefs);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// From there into a new temporary chat, by the chat's menu.
Future<FakeChat> newTemporary(WidgetTester tester, App app) async {
  await tapAndWait(tester, find.byTooltip('More'));
  await tapAndWait(tester, find.text('New temporary chat'));
  await frames(tester);
  return app.fake.temps['ada']!.last;
}

Future<(App, FakeChat)> openTemporary(WidgetTester tester, {FakeServer? fake, Map<String, Object> prefs = const {}}) async {
  final app = await openAda(tester, fake ?? server(), prefs: prefs);
  return (app, await newTemporary(tester, app));
}

Finder get composerField => find.widgetWithText(TextField, 'Message');

/// Everything the phone has stored, as one text to search.
Future<String> stored() async {
  final prefs = await SharedPreferences.getInstance();
  return [for (final k in prefs.getKeys()) '$k=${prefs.get(k)}'].join('\n');
}

void main() {
  group('the entry', () {
    testWidgets('is in the chat menu and the drawer, next to "New chat"', (tester) async {
      await openAda(tester, server());
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('New temporary chat'), findsOneWidget);
      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(inDrawer('New chat'), findsOneWidget);
      expect(inDrawer('New temporary chat'), findsOneWidget);
    });

    testWidgets('is not there on a level 3 server', (tester) async {
      await openAda(tester, server(api: 3));
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('New temporary chat'), findsNothing);
      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(inDrawer('New temporary chat'), findsNothing);
    });

    testWidgets('is disabled while the server makes none, with the server\'s reason and no round trip', (tester) async {
      final fake = server(temporary: false);
      const why = 'Temporary chats are off while model requests are recorded for debugging.';
      fake.info['temporary_reason'] = why;
      final app = await openAda(tester, fake);
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text(why), findsOneWidget);
      final label = tester.widget<Text>(find.text('New temporary chat'));
      expect(label.style?.color, Theme.of(tester.element(find.text('New temporary chat'))).disabledColor);
      expect(tester.widget<PopupMenuItem<String>>(find.widgetWithText(PopupMenuItem<String>, 'New temporary chat')).enabled,
          isFalse);
      await tester.tap(find.text('New temporary chat'), warnIfMissed: false);
      await frames(tester);
      expect(app.fake.chatCreates, isEmpty, reason: 'the reason is known: nothing is asked');
      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      // The drawer's tile is disabled too, with the sentence under it.
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(inDrawer(why), findsOneWidget);
      expect(tester.widget<ListTile>(find.widgetWithText(ListTile, 'New temporary chat')).enabled, isFalse);
      await tester.tap(inDrawer('New temporary chat'), warnIfMissed: false);
      await frames(tester);
      expect(app.fake.chatCreates, isEmpty);
      expect(find.byType(TempBanner), findsNothing);
    });

    testWidgets('a server that gives no reason: the app\'s own sentence', (tester) async {
      await openAda(tester, server(temporary: false));
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('This server makes no temporary chats right now.'), findsOneWidget);
    });

    testWidgets('too many open: the server\'s sentence over the list of them, with a way out', (tester) async {
      final fake = server();
      fake.addBot('bob', 'Bob');
      final app = await openAda(tester, fake);
      // Two that a process that died left open: this app holds no id.
      final api = app.container.read(apiProvider)!;
      await api.createChat('ada', temporary: true);
      await api.createChat('bob', temporary: true);
      const full = 'There are already 2 temporary chats. Close one of them first.';
      fake
        ..tempLimit = 2
        ..tempError = (429, 'temporary_limit', full);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      await frames(tester);
      expect(find.text(full), findsOneWidget);
      expect(find.text('Temporary chats'), findsOneWidget);
      expect(find.text('Ada · Temporary chat'), findsOneWidget);
      expect(find.text('Bob · Temporary chat'), findsOneWidget);
      expect(find.text('Ends in 59 min if nothing is said'), findsNWidgets(2));
      expect(find.text('2 of 2 open, all bots together'), findsOneWidget);
      // One row's "End" ends that chat alone.
      await tapAndWait(tester, find.descendant(of: find.byKey(const ValueKey('temp-t1-bob')), matching: find.text('End')));
      await frames(tester);
      expect(app.fake.deleted, ['t1-bob']);
      expect(find.text('Bob · Temporary chat'), findsNothing);
      await tapAndWait(tester, find.text('End all'));
      await frames(tester);
      expect(app.fake.temps.values.expand((l) => l), isEmpty);
      expect(find.text('No temporary chat is open.'), findsOneWidget);
      expect(app.fake.requests.where((r) => r.$1 == 'DELETE' && r.$2.path == '/api/temporary'), hasLength(1));
    });

    testWidgets('too many open: ending one retries the create and opens the new chat', (tester) async {
      final fake = server();
      fake.addBot('bob', 'Bob');
      final app = await openAda(tester, fake);
      final api = app.container.read(apiProvider)!;
      await api.createChat('ada', temporary: true);
      await api.createChat('bob', temporary: true);
      fake.tempLimit = 2;
      const full = 'There are already 2 temporary chats. Close one of them first.';
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      await frames(tester);
      expect(find.text(full), findsOneWidget);
      final creates = app.fake.chatCreates.length;
      await tapAndWait(tester, find.descendant(of: find.byKey(const ValueKey('temp-t1-bob')), matching: find.text('End')));
      await frames(tester);
      expect(app.fake.deleted, ['t1-bob']);
      expect(app.fake.chatCreates.length, creates + 1, reason: 'the refused create is tried again');
      expect(app.fake.chatCreates.last, {'temporary': true});
      expect(find.byType(TempBanner), findsOneWidget);
      expect(find.text('Temporary chats'), findsNothing);
      expect(app.fake.temps['bob'] ?? const [], isEmpty);
      expect(app.fake.temps['ada'], hasLength(2));
    });

    testWidgets('too many open: closing the sheet without ending does not create', (tester) async {
      final fake = server();
      fake.addBot('bob', 'Bob');
      final app = await openAda(tester, fake);
      final api = app.container.read(apiProvider)!;
      await api.createChat('ada', temporary: true);
      await api.createChat('bob', temporary: true);
      fake.tempLimit = 2;
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      await frames(tester);
      expect(find.text('Temporary chats'), findsOneWidget);
      final creates = app.fake.chatCreates.length;
      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      expect(find.text('Temporary chats'), findsNothing);
      expect(find.byType(TempBanner), findsNothing);
      expect(app.fake.chatCreates.length, creates, reason: 'canceling is not a retry');
      expect(app.fake.deleted, isEmpty);
      expect(app.fake.temps.values.expand((l) => l), hasLength(2));
    });

    testWidgets('too many open: a delayed End reply after dismissal does not create', (tester) async {
      final backend = _DelayedEndServer();
      final fake = server(backend: backend);
      final app = await openAda(tester, fake);
      final chat = await app.container.read(apiProvider)!.createChat('ada', temporary: true);
      final tracked = app.container.read(tempChatsProvider)..keep('ada', chat.id, chat.expires);
      fake.tempLimit = 1;
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      final creates = fake.chatCreates.length;
      await tapAndWait(tester, find.text('End'));
      expect(fake.deleted, [chat.id]);
      expect(tracked.has(chat.id), isTrue);

      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      expect(find.text('Temporary chats'), findsNothing);
      backend.endReply.complete();
      await frames(tester);

      expect(tester.takeException(), isNull);
      expect(tracked.has(chat.id), isFalse);
      expect(fake.chatCreates, hasLength(creates));
      expect(find.byType(ChatScreen), findsOneWidget);
      expect(find.byType(TempBanner), findsNothing);
    });

    testWidgets('too many open: a failed End keeps the sheet open and does not create', (tester) async {
      final fake = server();
      final app = await openAda(tester, fake);
      final chat = await app.container.read(apiProvider)!.createChat('ada', temporary: true);
      fake.tempLimit = 1;
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      final creates = fake.chatCreates.length;
      fake.failNext = 500;
      await tapAndWait(tester, find.text('End'));

      expect(fake.requests.where((r) => r.$1 == 'DELETE' && r.$2.path.endsWith('/${chat.id}')), hasLength(1));
      expect(fake.chatCreates, hasLength(creates));
      expect(fake.deleted, isEmpty);
      expect(find.text('Temporary chats'), findsOneWidget);
      expect(find.text('End'), findsOneWidget);
    });

    testWidgets('too many open: a retry that is refused again shows the list, and does not loop', (tester) async {
      final fake = server();
      fake.addBot('bob', 'Bob');
      final app = await openAda(tester, fake);
      final api = app.container.read(apiProvider)!;
      await api.createChat('ada', temporary: true);
      await api.createChat('bob', temporary: true);
      const full = 'There are already 2 temporary chats. Close one of them first.';
      fake
        ..tempLimit = 2
        ..tempError = (429, 'temporary_limit', full);
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      await frames(tester);
      final creates = app.fake.chatCreates.length;
      await tapAndWait(tester, find.descendant(of: find.byKey(const ValueKey('temp-t1-bob')), matching: find.text('End')));
      await frames(tester);
      expect(app.fake.deleted, ['t1-bob']);
      expect(app.fake.chatCreates.length, creates + 1);
      expect(find.text(full), findsOneWidget);
      expect(find.text('Temporary chats'), findsOneWidget);
      expect(find.byType(TempBanner), findsNothing);
      expect(app.fake.chatCreates.length, creates + 1, reason: 'one retry, then wait for the person');
    });

    testWidgets('"Open" in that list goes into the chat, with its history', (tester) async {
      final fake = server();
      final app = await openAda(tester, fake);
      final lost = ChatInfo.fromJson(const {'id': 't1-ada'});
      await app.container.read(apiProvider)!.createChat('ada', temporary: true);
      fake.temps['ada']!.single.entries.add(entry(1, user('left behind')));
      fake.tempError = (429, 'temporary_limit', 'There are already 5 temporary chats. Close one of them first.');
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('New temporary chat'));
      await frames(tester);
      await tapAndWait(tester, find.text('Open'));
      await frames(tester);
      expect(find.byType(TempBanner), findsOneWidget);
      expect(find.text('left behind'), findsOneWidget);
      expect(app.fake.sockets.last.chat.id, lost.id);
      expect(await stored(), isNot(contains(lost.id)));
    });
  });

  group('a temporary chat', () {
    testWidgets('is made on the server at once and says what it is, with its end', (tester) async {
      final (app, chat) = await openTemporary(tester);
      expect(app.fake.chatCreates.single, {'temporary': true});
      expect(app.fake.sockets.last.chat, chat);
      expect(find.text('Temporary chat'), findsOneWidget);
      expect(find.text('Not saved on this server. Still sent to the model provider.'), findsOneWidget);
      expect(find.text('Ends in 59 min if nothing is said.'), findsOneWidget);
      expect(find.text('End now'), findsOneWidget);
      expect(find.bySemanticsLabel('Temporary chat'), findsOneWidget, reason: 'the app bar\'s mark');
    });

    testWidgets('the end moves with the stream\'s expires event, and the banner counts down', (tester) async {
      final (app, chat) = await openTemporary(tester);
      app.fake.tempTtl = const Duration(minutes: 30);
      app.fake.touchTemp(chat);
      await frames(tester);
      expect(find.text('Ends in 29 min if nothing is said.'), findsOneWidget);
    });

    testWidgets('leaves nothing on the phone: no draft, no held message, no read mark, no list entry', (tester) async {
      final (app, chat) = await openTemporary(tester);
      await sendMessage(tester, 'codeword zebra');
      await frames(tester);
      expect(richText('Hello from'), findsOneWidget);
      // A message on its way, and a text typed and not sent.
      app.fake.silent = true;
      await sendMessage(tester, 'codeword heron');
      await tester.enterText(composerField, 'codeword otter');
      await frames(tester);
      final queue = app.container.read(queueProvider);
      expect([queue.held, queue.items.length], [0, 0]);
      final disk = await stored();
      expect(disk, isNot(contains('codeword')));
      expect(disk, isNot(contains(chat.id)));
      expect(app.fake.reads, isNot(contains('ada/${chat.id}')));
      // Not in the drawer's list, only as the row of what is open.
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(inDrawer('Trip'), findsOneWidget);
      expect(inDrawer('1 temporary chat open'), findsOneWidget);
    });

    testWidgets('offers no share link, no edit and no ask again; share and export stay', (tester) async {
      final (app, chat) = await openTemporary(tester);
      // As after a reload: the history has entry ids, as branching needs.
      chat.entries.addAll([
        entry(0, user('Where to?')),
        entry(1, assistant('To Sofia.')),
        entry(2, user('And then?')),
        entry(3, assistant('To Plovdiv.')),
      ]);
      await app.fake.sockets.last.drop();
      await frames(tester, 12);
      await tester.longPress(find.text('Where to?'));
      await frames(tester);
      expect(find.text('Copy'), findsOneWidget);
      expect(find.text('Edit'), findsNothing);
      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      await tester.longPress(richText('To Sofia.'));
      await frames(tester);
      expect(find.text('Share'), findsOneWidget);
      expect(find.text('Ask again'), findsNothing);
      expect(find.text('Share as link…'), findsNothing);
      await tester.tapAt(const Offset(5, 5));
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('Share chat as link…'), findsNothing);
      await tapAndWait(tester, find.text('Export as Markdown'));
      await tapAndWait(tester, find.text('Save to…'));
      expect(app.fake.exports, hasLength(1));
      expect(app.fake.forks, isEmpty);
      expect(app.fake.shareRequests, isEmpty);
    });

    testWidgets('uploads its files with ?chat=', (tester) async {
      final (app, chat) = await openTemporary(tester);
      app.picker.next = [photo()];
      await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
      await tapAndWait(tester, find.text('Pictures'));
      expect(app.fake.uploadChats, [chat.id]);
      await sendMessage(tester, 'what is this');
      await frames(tester);
      expect(app.fake.prompts.single['attachments'], ['up1']);
      expect(await stored(), isNot(contains('meal.jpg')));
    });

    testWidgets('no room for another file: the server\'s sentence on the chip', (tester) async {
      final (app, _) = await openTemporary(tester);
      const full = 'this temporary chat has no room for another file (25 MB together)';
      app.fake.uploadError = (413, 'too_large', full);
      app.picker.next = [photo()];
      await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
      await tapAndWait(tester, find.text('Pictures'));
      expect(find.textContaining(full), findsOneWidget);
      expect(composerField, findsOneWidget, reason: 'the chat lives on');
    });

    testWidgets('an upload that answers 404 is the chat\'s end', (tester) async {
      final (app, chat) = await openTemporary(tester);
      // Ended without a word on the stream (the notice was lost).
      app.fake.temps['ada']!.remove(chat);
      app.fake.tempsEnded.add(chat.id);
      app.picker.next = [photo()];
      await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
      await tapAndWait(tester, find.text('Pictures'));
      expect(find.text(FakeServer.tempEnded), findsOneWidget);
      expect(composerField, findsNothing);
    });

    testWidgets('/clear deletes it and opens a new one, with no Undo', (tester) async {
      final (app, chat) = await openTemporary(tester);
      await sendMessage(tester, 'hello');
      await frames(tester);
      await sendMessage(tester, '/clear');
      await frames(tester, 12);
      expect(app.fake.deleted, [chat.id]);
      final next = app.fake.temps['ada']!.single;
      expect(next.id, isNot(chat.id));
      expect(app.fake.sockets.last.chat, next);
      expect(find.text('Undo'), findsNothing);
      expect(find.text('Conversation cleared'), findsNothing);
      expect(find.byType(TempBanner), findsOneWidget);
      expect(find.text('hello'), findsNothing);
    });
  });

  group('without a server', () {
    testWidgets('a message typed then fails in place and is not queued', (tester) async {
      final (app, _) = await openTemporary(tester);
      await app.fake.setOffline(true);
      await noticeOffline(tester);
      await sendMessage(tester, 'codeword zebra');
      expect(find.text('Not sent: the server is not reachable. Temporary chats are not queued.'), findsOneWidget);
      expect(find.text('Retry'), findsOneWidget);
      expect(find.text('Delete'), findsOneWidget);
      expect(find.textContaining('waiting'), findsNothing);
      final queue = app.container.read(queueProvider);
      expect([queue.held, queue.items.length], [0, 0]);
      expect((await SharedPreferences.getInstance()).getString(PrefsQueueStore.key) ?? '', isNot(contains('codeword')));
      expect(await stored(), isNot(contains('codeword')));

      await tapAndWait(tester, find.text('Delete'));
      expect(find.text('codeword zebra'), findsNothing);
    });

    testWidgets('a message on its way fails the same way, and Retry sends it when the server is back', (tester) async {
      final (app, chat) = await openTemporary(tester);
      app.fake.silent = true;
      await sendMessage(tester, 'in flight');
      expect(find.text('Sending…'), findsWidgets);
      expect(app.container.read(queueProvider).held, 0, reason: 'not kept for the next start either');
      await app.fake.setOffline(true);
      await noticeOffline(tester);
      expect(find.text('Not sent: the server is not reachable. Temporary chats are not queued.'), findsOneWidget);
      expect(await stored(), isNot(contains('in flight')));

      app.fake
        ..offline = false
        ..silent = false;
      await tester.pump(const Duration(seconds: 16));
      await frames(tester);
      await tapAndWait(tester, find.text('Retry'));
      await frames(tester);
      expect(chat.entries, hasLength(2));
      expect(find.textContaining('Not sent'), findsNothing);
    });
  });

  group('its end', () {
    testWidgets('"End now" asks, deletes it, and leaves its end where the composer was', (tester) async {
      final (app, chat) = await openTemporary(tester);
      await sendMessage(tester, 'stays readable');
      await frames(tester);
      await tapAndWait(tester, find.text('End now'));
      expect(app.fake.deleted, isEmpty, reason: 'asked first');
      await tapAndWait(tester, find.text('End'));
      await frames(tester);
      expect(app.fake.deleted, [chat.id]);
      expect(find.text(FakeServer.tempEnded), findsOneWidget);
      expect(composerField, findsNothing);
      expect(find.byType(TempBanner), findsNothing);
      expect(find.text('stays readable'), findsOneWidget);
      expect(find.widgetWithText(FilledButton, 'New temporary chat'), findsOneWidget);
      expect(find.text('Back'), findsOneWidget);
      final sockets = app.fake.sockets.length;
      await tester.pump(const Duration(seconds: 20));
      expect(app.fake.sockets, hasLength(sockets), reason: 'no reconnect');
      expect(app.container.read(tempChatsProvider).of('ada'), isEmpty);

      await tapAndWait(tester, find.widgetWithText(FilledButton, 'New temporary chat'));
      await frames(tester);
      expect(find.byType(TempBanner), findsOneWidget);
      expect(app.fake.temps['ada'], hasLength(1));
    });

    testWidgets('expired: the server\'s message, and Back leaves without a question', (tester) async {
      final (app, chat) = await openTemporary(tester);
      const text = 'This temporary chat has ended: nothing was said in it for 60 minutes.';
      await app.fake.endTemp(chat, 'expired', text);
      await frames(tester);
      expect(find.text(text), findsOneWidget);
      expect(composerField, findsNothing);
      await tapAndWait(tester, find.text('Back'));
      expect(find.text('End the temporary chat?'), findsNothing);
      expect(find.text('Assistants'), findsOneWidget);
    });

    testWidgets('a 409 temporary is shown as the server wrote it', (tester) async {
      final (app, chat) = await openTemporary(tester);
      // The restore the server refuses, through the same door the app's
      // errors take.
      final api = app.container.read(apiProvider)!;
      String? said;
      try {
        await api.restoreChat('ada', chat.id);
      } on Exception catch (e) {
        said = e.toString();
      }
      expect(said, 'A temporary chat cannot be restored.');
    });
  });

  group('leaving', () {
    testWidgets('back asks; "Keep open" leaves it reachable from the bot\'s drawer, in memory only', (tester) async {
      final (app, chat) = await openTemporary(tester);
      await sendMessage(tester, 'remember me');
      await frames(tester);
      await tester.pageBack();
      await frames(tester);
      expect(find.text('End the temporary chat?'), findsOneWidget);
      await tapAndWait(tester, find.text('Keep open'));
      await frames(tester);
      expect(app.fake.deleted, isEmpty);
      expect(find.byType(TempBanner), findsNothing);
      expect(find.text('Assistants'), findsOneWidget, reason: 'back at the bots');
      expect(await stored(), isNot(contains(chat.id)));

      // In Ada's chat "Trip" the drawer has the row, and it opens the chat again.
      await tapAndWait(tester, find.text('Ada'));
      await tapAndWait(tester, find.byTooltip('Chats'));
      await tapAndWait(tester, inDrawer('1 temporary chat open'));
      await frames(tester);
      expect(find.text('Ada · Temporary chat'), findsOneWidget);
      await tapAndWait(tester, find.text('Open'));
      await frames(tester);
      expect(find.byType(TempBanner), findsOneWidget);
      expect(find.text('remember me'), findsOneWidget);
    });

    testWidgets('"End" deletes it and its row is gone', (tester) async {
      final (app, chat) = await openTemporary(tester);
      await tester.pageBack();
      await frames(tester);
      await tapAndWait(tester, find.text('End'));
      await frames(tester);
      expect(app.fake.deleted, [chat.id]);
      await tapAndWait(tester, find.text('Ada'));
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(find.textContaining('temporary chat open'), findsNothing);
    });

    testWidgets('one that ended while it was kept open loses its row', (tester) async {
      final (app, chat) = await openTemporary(tester);
      await tester.pageBack();
      await frames(tester);
      await tapAndWait(tester, find.text('Keep open'));
      await frames(tester);
      await app.fake.endTemp(chat, 'expired');
      await tapAndWait(tester, find.text('Ada'));
      await tapAndWait(tester, find.byTooltip('Chats'));
      await frames(tester);
      expect(find.textContaining('temporary chat open'), findsNothing);
    });

    testWidgets('chats a process that died left open are in the drawer\'s row, of all bots', (tester) async {
      final fake = server();
      fake.addBot('bob', 'Bob');
      final app = await openAda(tester, fake);
      final api = app.container.read(apiProvider)!;
      await api.createChat('ada', temporary: true);
      await api.createChat('bob', temporary: true);
      await tapAndWait(tester, find.byTooltip('Chats'));
      await frames(tester);
      await tapAndWait(tester, inDrawer('2 temporary chats open'));
      await frames(tester);
      expect(find.text('Bob · Temporary chat'), findsOneWidget);
      await tapAndWait(tester, find.text('End all'));
      await frames(tester);
      await tester.tapAt(const Offset(5, 5)); // the sheet closes
      await frames(tester);
      expect(find.textContaining('temporary chats open'), findsNothing);
      expect(await stored(), isNot(contains('t1-')));
    });

    testWidgets('reopened by its id after it ended: the end, not "This chat no longer exists"', (tester) async {
      final fake = server();
      final app = await openAda(tester, fake);
      final info = await app.container.read(apiProvider)!.createChat('ada', temporary: true);
      await fake.endTemp(fake.temps['ada']!.single, 'expired');
      // As a screen that does not know the chat was a temporary one.
      unawaited(Navigator.of(tester.element(find.byTooltip('More')))
          .push(MaterialPageRoute<void>(builder: (_) => ChatScreen(botId: 'ada', chatId: info.id))));
      await frames(tester);
      await frames(tester);
      expect(find.byType(TempEnded), findsOneWidget);
      expect(find.text('This temporary chat has ended.'), findsOneWidget);
      expect(find.text('This chat no longer exists.'), findsNothing);
      expect(composerField, findsNothing);
    });
  });

  group('screenshots and the app switcher', () {
    testWidgets('are shut out while a temporary chat is on screen', (tester) async {
      final (app, _) = await openTemporary(tester);
      final privacy = app.container.read(screenPrivacyProvider);
      expect(privacy.hidden, isTrue);
      await tester.pageBack();
      await frames(tester);
      await tapAndWait(tester, find.text('Keep open'));
      await frames(tester);
      expect(privacy.hidden, isFalse);
    });

    testWidgets('unless the setting is off; an ordinary chat never is', (tester) async {
      final app = await openAda(tester, server(), prefs: {'temp_secure': false});
      final privacy = app.container.read(screenPrivacyProvider);
      expect(privacy.hidden, isFalse);
      await newTemporary(tester, app);
      expect(privacy.hidden, isFalse);
    });

    testWidgets('the setting is in Settings, on by default', (tester) async {
      final app = await pumpApp(tester, fake: server());
      await tapAndWait(tester, find.byTooltip('Settings'));
      final title = find.text('Hide temporary chats from screenshots and the app switcher');
      await tester.scrollUntilVisible(title, 300, scrollable: find.byType(Scrollable).first);
      final tile = find.ancestor(of: title, matching: find.byType(SwitchListTile));
      expect(tester.widget<SwitchListTile>(tile).value, isTrue);
      await tapAndWait(tester, title);
      expect(app.container.read(hideTemporaryProvider), isFalse);
      expect((await SharedPreferences.getInstance()).getBool('temp_secure'), isFalse);
    });
  });

  testWidgets('a scheduled chat\'s line uses scheduled_title, without asking for the schedules', (tester) async {
    final fake = server(api: 3);
    fake.chat('ada', 'c1')!
      ..scheduledBy = 'gone'
      ..scheduledTitle = 'Morning news';
    await openAda(tester, fake);
    expect(richText('From the scheduled task Morning news'), findsOneWidget);
    expect(fake.requests.where((r) => r.$2.path.endsWith('/schedules')), isEmpty);
  });
}
