// Direct mode inside the normal chat: the fake server goes away and comes
// back under an open screen, and a scripted OpenRouter answers meanwhile.
import 'dart:async';
import 'dart:convert';

import 'package:assistants/direct/banner.dart';
import 'package:assistants/direct/controller.dart';
import 'package:assistants/direct/in_chat.dart';
import 'package:assistants/direct/provider.dart';
import 'package:assistants/models/json.dart' show objects;
import 'package:assistants/net/transport.dart' show TransportException;
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'direct_fakes.dart';
import 'fakes.dart';
import 'harness.dart';
import 'offline_widget_test.dart' show photo;

Json entry(String id, String role, String text) => {
      'id': id,
      'type': 'message',
      'message': {'role': role, 'content': [{'type': 'text', 'text': text}], if (role == 'assistant') 'stopReason': 'stop'},
    };

/// The app on Ada's chat "c1", which has one exchange.
Future<App> openChat(WidgetTester tester, FakeDirect direct, {bool web = true}) async {
  final fake = FakeServer();
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1')['web'] = web;
  fake.addChat('ada', 'c1', name: 'Haiku').entries.addAll([entry('e1', 'user', 'before'), entry('e2', 'assistant', 'old answer')]);
  final app = await pumpApp(tester, fake: fake, direct: direct);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// Longer than a blip.
Future<void> outage(WidgetTester tester, App app) async {
  await app.fake.setOffline(true);
  for (var i = 0; i < 7; i++) {
    await tester.pump(const Duration(seconds: 1));
  }
  await frames(tester);
}

/// The server is back, and the next look for it finds it.
Future<void> back(WidgetTester tester, App app) async {
  await app.fake.setOffline(false);
  await tester.pump(directProbe);
  await frames(tester, 20);
}

/// Takes the screen away, so that no timer outlives the test.
Future<void> finish(WidgetTester tester, App app) async {
  await app.container.read(queueProvider).clear();
  await tester.pumpWidget(const SizedBox());
  app.container.dispose();
  await tester.pump(const Duration(seconds: 1));
}

/// Back to the bot list, its animation included.
Future<void> leave(WidgetTester tester) async {
  await tester.pageBack();
  await frames(tester, 30);
}

final mark = find.byType(DirectMark);
final line = find.textContaining('Direct mode · the server does not answer.');
String typed(WidgetTester tester) => tester.widget<TextField>(find.byType(TextField)).controller!.text;
List<String> texts(FakeChat c) =>
    [for (final e in c.entries) (((e['message'] as Map)['content'] as List).first as Map)['text'] as String];

void main() {
  testWidgets('an outage turns it on: a line, one mark, the same chat; the exchange is saved there afterwards',
      (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    expect(mark, findsNothing);
    await outage(tester, app);
    expect(line, findsOneWidget);
    expect(mark, findsOneWidget);
    expect(find.textContaining('Reconnecting'), findsNothing, reason: 'one sign, not two');
    expect(richText('old answer'), findsOneWidget);

    await sendMessage(tester, 'what now');
    expect(richText('what now'), findsOneWidget);
    expect(richText('Direct answer.'), findsOneWidget);
    expect(typed(tester), isEmpty);
    expect(direct.asked.single.tools, webTools);
    expect(jsonEncode(direct.asked.single.messages), contains('old answer'), reason: 'the model knows the chat');
    expect(app.container.read(queueProvider).isEmpty, isTrue);

    await back(tester, app);
    expect(texts(app.fake.chat('ada', 'c1')!), ['before', 'old answer', 'what now', 'Direct answer.']);
    expect(app.fake.imports.single['base'], 'e2');
    expect(find.text(directSaved), findsOneWidget);
    expect(mark, findsNothing);
    expect(line, findsNothing);
    expect(richText('Direct answer.'), findsOneWidget);
    await tester.pump(const Duration(seconds: 5));
    await sendMessage(tester, 'and on');
    expect(app.fake.prompts.single['text'], 'and on');
    await finish(tester, app);
  });

  testWidgets('a blip does not turn it on', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await app.fake.setOffline(true);
    await tester.pump(const Duration(seconds: 3));
    await app.fake.setOffline(false);
    for (var i = 0; i < 12; i++) {
      await tester.pump(const Duration(seconds: 1));
    }
    expect(mark, findsNothing);
    expect(line, findsNothing);
    await finish(tester, app);
  });

  testWidgets('a message typed in the first seconds is answered once, by Direct mode', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await app.fake.setOffline(true);
    await tester.pump(const Duration(seconds: 2));
    await sendMessage(tester, 'too early');
    expect(direct.asked, isEmpty);
    await outage(tester, app);
    expect(direct.prompts, ['too early']);
    await back(tester, app);
    expect(app.fake.prompts, isEmpty);
    expect(texts(app.fake.chat('ada', 'c1')!).where((t) => t == 'too early'), hasLength(1));
    await finish(tester, app);
  });

  testWidgets('a message the server may have is not answered here as well', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    app.fake.silent = true; // it arrives, but no acknowledgement comes back
    await sendMessage(tester, 'did it arrive');
    expect(app.fake.prompts, hasLength(1));
    await outage(tester, app);
    expect(mark, findsOneWidget);
    expect(direct.asked, isEmpty);
    expect(app.container.read(queueProvider).items.single.text, 'did it arrive');
    await sendMessage(tester, 'another');
    expect(direct.prompts, ['another']);
    await finish(tester, app);
  });

  testWidgets('a new chat without a connection starts in Direct mode and becomes the chat of the receipt', (tester) async {
    final direct = FakeDirect();
    final fake = FakeServer()..addBot('ada', 'Ada');
    final app = await pumpApp(tester, fake: fake, direct: direct);
    await tapAndWait(tester, find.text('Ada'));
    await fake.setOffline(true);
    await sendMessage(tester, 'first words');
    await frames(tester);
    expect(mark, findsOneWidget);
    expect(direct.prompts, ['first words']);
    expect(richText('Direct answer.'), findsOneWidget);
    await back(tester, app);
    expect(texts(fake.chats['ada']!.single), ['first words', 'Direct answer.']);
    expect(find.text(directSaved), findsOneWidget);
    await tester.pump(const Duration(seconds: 5));
    await sendMessage(tester, 'second words');
    expect(fake.chats['ada'], hasLength(1));
    expect(texts(fake.chats['ada']!.single), contains('second words'));
    await finish(tester, app);
  });

  testWidgets('a Direct draft follows the chat created by the queue', (tester) async {
    final direct = FakeDirect();
    final fake = FakeServer()..addBot('ada', 'Ada');
    final app = await pumpApp(tester, fake: fake, direct: direct);
    await tapAndWait(tester, find.text('Ada'));
    await fake.setOffline(true);
    await sendMessage(tester, 'on the phone');
    expect(direct.prompts, ['on the phone']);

    fake.addChat('ada', 'created', name: 'Queued').entries.add(entry('e1', 'user', 'queued'));
    await app.container.read(queueProvider).assignChat('ada', 'created');
    await frames(tester);
    await back(tester, app);
    expect(fake.chats['ada'], hasLength(1));
    expect(texts(fake.chat('ada', 'created')!), ['queued', 'on the phone', 'Direct answer.']);
    await finish(tester, app);
  });

  testWidgets('the chat went on at the server: merged without a question, also when it changes once more', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'on the phone');
    final chat = app.fake.chat('ada', 'c1')!;
    chat.entries.add(entry('e3', 'user', 'from the laptop'));
    app.fake.beforeImport = () {
      if (app.fake.imports.length == 1) chat.entries.add(entry('e4', 'assistant', 'for the laptop'));
    };
    await back(tester, app);
    expect(texts(chat), ['before', 'old answer', 'from the laptop', 'for the laptop', 'on the phone', 'Direct answer.']);
    expect(app.fake.imports.last['resolution'], 'merge');
    expect(app.fake.imports.last['expected'], 'e4');
    expect(mark, findsNothing);
    await finish(tester, app);
  });

  testWidgets('the chat was deleted meanwhile: a new one takes the exchange, and the screen says so', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'keep me');
    app.fake.chats['ada']!.clear();
    await back(tester, app);
    expect(texts(app.fake.chats['ada']!.single), ['keep me', 'Direct answer.']);
    expect(find.text(directSavedNew), findsOneWidget);
    expect(find.byType(ChatScreen), findsOneWidget);
    expect(mark, findsNothing);
    await finish(tester, app);
  });

  testWidgets('a model without tools is asked again without the web; a bot without the web never has it', (tester) async {
    final direct = FakeDirect()..refuse = 404;
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'hello');
    expect(direct.asked.map((a) => a.tools.length), [2, 0]);
    expect(direct.asked.last.messages.first['content'], contains('no web access'));
    expect(richText('Direct answer.'), findsOneWidget);
    await finish(tester, app);
  });

  testWidgets('web off for the bot is web off here', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct, web: false);
    await outage(tester, app);
    expect(find.textContaining('without the web'), findsOneWidget);
    await sendMessage(tester, 'hello');
    expect(direct.asked.single.tools, isEmpty);
    await finish(tester, app);
  });

  testWidgets('Stop keeps what was written; the server is not looked for during an answer', (tester) async {
    final direct = FakeDirect()..hold = Completer<void>();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'long story');
    expect(richText('Direct'), findsWidgets);
    await back(tester, app);
    expect(app.fake.imports, isEmpty);
    expect(mark, findsOneWidget);
    await tapAndWait(tester, find.text('Stop'));
    await frames(tester, 20);
    expect(app.fake.imports.single['answer'], 'Direct ');
    await finish(tester, app);
  });

  testWidgets('a broken answer puts the message back into the box and saves nothing', (tester) async {
    final direct = FakeDirect()..breaks = true;
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'try this');
    expect(typed(tester), 'try this');
    expect(await direct.db.pending(), isEmpty);
    await back(tester, app);
    expect(app.fake.imports, isEmpty);
    expect(typed(tester), 'try this');
    await finish(tester, app);
  });

  testWidgets('leaving in the middle of an answer keeps the question for the next time, not the half answer', (tester) async {
    final direct = FakeDirect()..hold = Completer<void>();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'left alone');
    await leave(tester);
    expect(direct.db.thread['draft'], isNotNull);
    expect(objects(direct.db.thread, 'turns'), isEmpty);
    await tapAndWait(tester, find.text('Ada'));
    await frames(tester);
    expect(typed(tester), 'left alone');
    expect(direct.asked, hasLength(1), reason: 'not asked again by itself');
    await finish(tester, app);
  });

  testWidgets('leaving before a Direct draft is saved releases the queued copy once saved', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    final queue = app.container.read(queueProvider);
    final saving = direct.db.holdDraft = Completer<void>();
    await app.fake.setOffline(true);
    await tester.pump(const Duration(seconds: 2));
    await sendMessage(tester, 'still saving');
    await outage(tester, app);
    await leave(tester);
    expect(queue.items.single.text, 'still saving');
    saving.complete();
    await frames(tester);
    expect((direct.db.thread['draft'] as Map)['prompt'], 'still saving');
    expect(queue.items, isEmpty);
    await finish(tester, app);
  });

  testWidgets('leaving during the first of two answers keeps the second message', (tester) async {
    final direct = FakeDirect()..hold = Completer<void>();
    final app = await openChat(tester, direct);
    await app.fake.setOffline(true);
    await tester.pump(const Duration(seconds: 2));
    await sendMessage(tester, 'first of two');
    await sendMessage(tester, 'second of two');
    await outage(tester, app);
    expect(direct.prompts, ['first of two']);
    await leave(tester);
    expect(app.container.read(queueProvider).items.map((m) => m.text), ['second of two']);
    expect((direct.db.thread['draft'] as Map)['prompt'], 'first of two', reason: 'and only there');
    await finish(tester, app);
  });

  testWidgets('a chat emptied at the server is empty offline and for the model too', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    app.fake.chat('ada', 'c1')!.entries.clear();
    await app.fake.restart(); // the next opening brings the empty history
    for (var i = 0; i < 4; i++) {
      await tester.pump(const Duration(seconds: 1));
    }
    await outage(tester, app);
    await sendMessage(tester, 'what now');
    expect(direct.prompts, ['what now']);
    expect(jsonEncode(direct.asked.single.messages), isNot(contains('old answer')));
    expect(app.container.read(storeProvider).readHistory('ada', 'c1'), isNot(contains('old answer')));
    await finish(tester, app);
  });

  testWidgets('what the server does not have yet is shown again when the chat is opened again', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'remember me');
    await leave(tester);
    expect(find.textContaining('1 Direct mode conversation'), findsOneWidget);
    expect(find.text('New direct chat'), findsNothing);
    await tapAndWait(tester, find.text('Ada'));
    await frames(tester);
    expect(mark, findsOneWidget);
    expect(richText('remember me'), findsOneWidget);
    expect(richText('Direct answer.'), findsOneWidget);
    await back(tester, app);
    expect(texts(app.fake.chat('ada', 'c1')!).last, 'Direct answer.');
    await finish(tester, app);
  });

  testWidgets('by hand it stays although the server answers, until it is turned off', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('Use Direct mode'));
    await frames(tester);
    expect(mark, findsOneWidget);
    await sendMessage(tester, 'by hand');
    await tester.pump(directProbe);
    await frames(tester);
    expect(mark, findsOneWidget);
    // The regular sync may save it early; the next one goes on from there.
    await sendMessage(tester, 'once more');
    expect(jsonEncode(direct.asked.last.messages), contains('by hand'));
    await tapAndWait(tester, mark);
    await tapAndWait(tester, find.text('Turn Direct mode off'));
    await frames(tester, 20);
    expect(mark, findsNothing);
    expect(texts(app.fake.chat('ada', 'c1')!),
        ['before', 'old answer', 'by hand', 'Direct answer.', 'once more', 'Direct answer.']);
    expect(app.fake.imports.map((j) => j['resolution']), everyElement(''), reason: 'no conflict with itself');
    await finish(tester, app);
  });

  testWidgets('turned off during the outage it stays off, and the chat gets the exchange with its link', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    await sendMessage(tester, 'said here');
    await tapAndWait(tester, mark);
    await tapAndWait(tester, find.text('Turn Direct mode off'));
    await outage(tester, app);
    expect(mark, findsNothing);
    // The first stream after reconnecting cannot have seen this message.
    app.fake.beforeImport = () {
      if (!app.fake.sockets.last.isOpen) throw const TransportException('still offline');
      app.fake.beforeImport = null;
      app.fake.chat('ada', 'c1')!.entries.add(entry('e3', 'user', 'from elsewhere'));
    };
    await app.fake.setOffline(false);
    for (var i = 0; i < 20; i++) {
      await tester.pump(const Duration(seconds: 1));
    }
    expect(texts(app.fake.chat('ada', 'c1')!).last, 'Direct answer.');
    expect(richText('from elsewhere'), findsOneWidget);
    expect(richText('said here'), findsOneWidget);
    await finish(tester, app);
  });

  testWidgets('switched off in Settings, an outage only offers to set it up', (tester) async {
    final direct = FakeDirect(enabled: false);
    final app = await openChat(tester, direct);
    await outage(tester, app);
    expect(mark, findsNothing);
    expect(find.text('Set up Direct mode'), findsOneWidget);
    await sendMessage(tester, 'waits');
    expect(direct.asked, isEmpty);
    expect(app.container.read(queueProvider).items.single.text, 'waits');
    expect(app.container.read(directProvider)!.keys.enabled, isFalse);
    await finish(tester, app);
  });

  testWidgets('a picture goes along from the phone, unless the model is known to be blind', (tester) async {
    final direct = FakeDirect();
    final app = await openChat(tester, direct);
    await outage(tester, app);
    app.picker.next = [photo()];
    await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
    await tapAndWait(tester, find.text('Pictures'));
    final uploads = app.fake.uploads.length;
    await sendMessage(tester, 'what is it');
    expect(direct.prompts, ['what is it|image_url']);
    expect(find.textContaining('meal.jpg'), findsOneWidget);
    expect(app.fake.uploads, hasLength(uploads));
    await back(tester, app);
    expect(app.fake.imports.single['attachments'], hasLength(1), reason: 'the server gets the file with the import');
    await finish(tester, app);
  });

  testWidgets('a blind model gets no picture; the message stays in the box', (tester) async {
    final direct = FakeDirect();
    final fake = FakeServer()..models.add({'id': 'openrouter/blind/model', 'name': 'Blind', 'vision': false, 'available': true});
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1');
    final app = await pumpApp(tester, fake: fake, direct: direct);
    final keys = app.container.read(directProvider)!.keys;
    await keys.prefs.setString('${keys.prefix}model', 'blind/model');
    await tapAndWait(tester, find.text('Ada'));
    await outage(tester, app);
    app.picker.next = [photo()];
    await tapAndWait(tester, find.byTooltip('Attach a file or picture'));
    await tapAndWait(tester, find.text('Pictures'));
    await sendMessage(tester, 'what is it');
    expect(direct.asked, isEmpty);
    expect(find.textContaining('Choose a vision model'), findsOneWidget);
    expect(typed(tester), 'what is it');
    await finish(tester, app);
  });

  testWidgets('a temporary chat never uses it: nothing of it may be kept', (tester) async {
    final direct = FakeDirect();
    final fake = FakeServer();
    fake.info
      ..['api'] = 4
      ..['temporary'] = true;
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1');
    final app = await pumpApp(tester, fake: fake, direct: direct);
    await tapAndWait(tester, find.text('Ada'));
    await tapAndWait(tester, find.byTooltip('More'));
    await tapAndWait(tester, find.text('New temporary chat'));
    await frames(tester, 30);
    await outage(tester, app);
    expect(mark, findsNothing);
    await sendMessage(tester, 'secret');
    expect(direct.asked, isEmpty);
    expect(direct.db.records.keys.where((k) => k.startsWith('thread:')), isEmpty);
    await tapAndWait(tester, find.byTooltip('More'));
    expect(find.text('Use Direct mode'), findsNothing);
    await finish(tester, app);
  });

  testWidgets('a waiting conversation of an earlier version that asked for a choice is saved without one', (tester) async {
    final direct = FakeDirect();
    Json old(String id, String issue, String chat) => {
          'id': 'thread:$id', 'bot': 'ada', 'name': 'Ada', 'chat': chat, 'base': 'gone', 'issue': issue,
          'entries': <Json>[],
          'turns': [{'id': id, 'prompt': 'old $id', 'answer': 'kept', 'files': <Json>[]}],
        };
    await direct.db.save('thread:a', old('a', 'conflict', 'c1'));
    await direct.db.save('thread:b', old('b', 'missing', 'deleted-chat'));
    final app = await openChat(tester, direct);
    await frames(tester, 20);
    expect(await direct.db.pending(), isEmpty);
    expect(texts(app.fake.chat('ada', 'c1')!), containsAll(['old a', 'kept']));
    expect(app.fake.chats['ada'], hasLength(2));
    await finish(tester, app);
  });
}
