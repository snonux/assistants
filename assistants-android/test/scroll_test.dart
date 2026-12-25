/// Reading while an answer streams: at the bottom the list follows the
/// growing answer; scrolled away from it, the text on the screen stays
/// where it is, whatever arrives below.
library;

import 'package:assistants/ui/chat/reading_scroll.dart';
import 'package:assistants/ui/chat/transcript_list.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'chat_test.dart' show openChat;
import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;
import 'transcript_test.dart' show toolStart;

String sentence(int i) => 'Sentence $i of the long answer.';

/// Paragraphs [from] to [to] of the answer, as one chunk.
String sentences(int from, int to) => [for (var i = from; i <= to; i++) '${sentence(i)}\n\n'].join();

void chunk(App app, FakeChat chat, String text) => app.fake.emit(chat, {
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': text},
    });

/// A chat whose answer is on its way and already longer than the screen.
Future<(App, FakeChat)> streaming(WidgetTester tester) async {
  final (app, chat) = await openChat(tester, auto: false);
  await sendMessage(tester, 'Tell me a lot');
  app.fake.emit(chat, {
    'type': 'message_start',
    'message': {'role': 'assistant', 'content': [], 'stopReason': 'pending'},
  });
  chunk(app, chat, sentences(1, 60));
  await frames(tester);
  return (app, chat);
}

final list = find.byType(TranscriptList);
final button = find.byType(JumpToNewest);

ScrollPosition position(WidgetTester tester) =>
    tester.state<ScrollableState>(find.descendant(of: list, matching: find.byType(Scrollable)).first).position;

bool onScreen(WidgetTester tester, Finder text) {
  if (text.evaluate().isEmpty) return false;
  final view = tester.getRect(list);
  final at = tester.getRect(text);
  return at.top >= view.top && at.bottom <= view.bottom;
}

/// A sentence in the upper part of the list, and where it is.
(Finder, double) landmark(WidgetTester tester) {
  for (var i = 1; i <= 60; i++) {
    final text = richText(sentence(i));
    if (onScreen(tester, text)) return (text, tester.getTopLeft(text).dy);
  }
  fail('no sentence of the answer is on the screen');
}

/// A finger moving down the screen: the list scrolls towards the top.
Future<void> scrollUp(WidgetTester tester, [double by = 400]) async {
  await tester.drag(list, Offset(0, by));
  await frames(tester, 3);
}

void main() {
  testWidgets('at the bottom the newest text stays visible as the answer grows', (tester) async {
    final (app, chat) = await streaming(tester);
    expect(onScreen(tester, richText(sentence(60))), isTrue);
    for (var i = 61; i <= 70; i++) {
      chunk(app, chat, sentences(i, i));
      await frames(tester, 2);
      expect(onScreen(tester, richText(sentence(i))), isTrue, reason: 'sentence $i');
    }
    expect(position(tester).pixels, 0);
    expect(button, findsNothing);
  });

  testWidgets('scrolled up, the text read stays in place while the answer grows; the button appears', (tester) async {
    final (app, chat) = await streaming(tester);
    await scrollUp(tester);
    final (text, y) = landmark(tester);
    expect(button, findsOneWidget);
    for (var i = 61; i <= 70; i++) {
      chunk(app, chat, sentences(i, i));
      await frames(tester, 2);
      expect(tester.getTopLeft(text).dy, y, reason: 'after sentence $i');
    }
    expect(onScreen(tester, richText(sentence(70))), isFalse, reason: 'the list no longer follows');
    expect(find.bySemanticsLabel('Jump to the newest message'), findsOneWidget);
    expect(tester.widget<JumpToNewest>(button).unseen, isTrue, reason: 'text arrived meanwhile');
  });

  testWidgets('big steps do not move it either: a code block, a table, the status line, the end of the run',
      (tester) async {
    final (app, chat) = await streaming(tester);
    await scrollUp(tester);
    final (text, y) = landmark(tester);
    chunk(app, chat, '```dart\n${[for (var i = 0; i < 30; i++) 'print($i);\n'].join()}```\n\n');
    await frames(tester, 3);
    expect(tester.getTopLeft(text).dy, y, reason: 'after a code block');
    chunk(app, chat, '| Tea | Origin |\n|---|---|\n${[for (var i = 0; i < 20; i++) '| Tea $i | Place $i |\n'].join()}\n');
    await frames(tester, 3);
    expect(tester.getTopLeft(text).dy, y, reason: 'after a table');
    app.fake.emit(chat, toolStart('t1', 'web_search', {'query': 'tea'}));
    await frames(tester, 3);
    expect(find.text('Searching the web…'), findsOneWidget);
    expect(tester.getTopLeft(text).dy, y, reason: 'after the status line changed');
    await tester.pump(const Duration(seconds: 4));
    expect(tester.getTopLeft(text).dy, y, reason: 'after the status line started to count');
    app.fake.settleRun(chat);
    await frames(tester, 3);
    expect(find.text('Stop'), findsNothing);
    expect(tester.getTopLeft(text).dy, y, reason: 'after the status line went away');
  });

  testWidgets('the button returns to the bottom and following resumes', (tester) async {
    final (app, chat) = await streaming(tester);
    await scrollUp(tester);
    chunk(app, chat, sentences(61, 65));
    await frames(tester, 3);
    expect(onScreen(tester, richText(sentence(65))), isFalse);
    await tester.tap(button);
    await frames(tester);
    expect(position(tester).pixels, 0);
    expect(onScreen(tester, richText(sentence(65))), isTrue);
    expect(button, findsNothing);
    chunk(app, chat, sentences(66, 70));
    await frames(tester, 3);
    expect(onScreen(tester, richText(sentence(70))), isTrue);
  });

  testWidgets('a finger held on the list is not fought: the drag ends where the finger put it', (tester) async {
    final (app, chat) = await streaming(tester);
    final gesture = await tester.startGesture(tester.getCenter(list));
    await gesture.moveBy(const Offset(0, 30));
    await gesture.moveBy(const Offset(0, 270));
    await tester.pump();
    final (text, y) = landmark(tester);
    chunk(app, chat, sentences(61, 65));
    await frames(tester, 3);
    expect(tester.getTopLeft(text).dy, y, reason: 'held still while text arrives');
    await gesture.moveBy(const Offset(0, 50));
    chunk(app, chat, sentences(66, 70));
    await tester.pump();
    expect(tester.getTopLeft(text).dy, y + 50, reason: 'a chunk in the same frame as a move');
    chunk(app, chat, sentences(71, 75));
    await frames(tester, 3);
    await gesture.up();
    await frames(tester);
    expect(tester.getTopLeft(text).dy, y + 50);
    expect(button, findsOneWidget);
  });

  testWidgets('scrolling back down by hand follows again; so does sending a message', (tester) async {
    final (app, chat) = await streaming(tester);
    await scrollUp(tester);
    expect(button, findsOneWidget);
    await tester.drag(list, const Offset(0, -600));
    await frames(tester, 3);
    expect(position(tester).pixels, 0);
    expect(button, findsNothing);
    chunk(app, chat, sentences(61, 65));
    await frames(tester, 3);
    expect(onScreen(tester, richText(sentence(65))), isTrue);

    await scrollUp(tester);
    expect(button, findsOneWidget);
    await sendMessage(tester, 'And one more thing');
    expect(position(tester).pixels, 0);
    expect(button, findsNothing);
    expect(onScreen(tester, find.text('And one more thing')), isTrue);
  });

  testWidgets('sending a tall message from far up in a chat of short ones ends at the very bottom', (tester) async {
    // The lazy list keeps the offsets of the messages on the screen, but
    // the new one moves each of them on by one place: jumping down, they
    // no longer fit, and Flutter puts the list off by the difference.
    final fake = FakeServer();
    fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
    fake.addChat('ada', 'c1', name: 'Short').entries.addAll([
      for (var i = 0; i < 60; i++) ...[entry(2 * i, user('Q$i')), entry(2 * i + 1, assistant('A$i'))],
    ]);
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    await frames(tester, 20);
    for (final up in [300.0, 900.0, 2400.0]) {
      await scrollUp(tester, up);
      expect(button, findsOneWidget);
      await sendMessage(tester, List.filled(12, 'A tall message from ${up.round()}.').join('\n'));
      await frames(tester, 20);
      expect(position(tester).pixels, 0, reason: 'sent from $up above the bottom');
      expect(button, findsNothing);
    }
  });

  testWidgets('a fling away from the bottom keeps its way while text arrives', (tester) async {
    final (app, chat) = await streaming(tester);
    await tester.fling(list, const Offset(0, 300), 1500);
    await tester.pump(const Duration(milliseconds: 50));
    final before = position(tester).pixels;
    chunk(app, chat, sentences(61, 65));
    await tester.pump(const Duration(milliseconds: 50));
    expect(position(tester).pixels, greaterThan(before), reason: 'still moving away from the bottom');
    await frames(tester, 40);
    final (text, y) = landmark(tester);
    chunk(app, chat, sentences(66, 70));
    await frames(tester, 3);
    expect(tester.getTopLeft(text).dy, y);
  });
}
