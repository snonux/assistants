import 'package:assistants/editing/modal.dart';
import 'package:assistants/state/providers.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';

/// The app on Ada's new chat with [keys] as the editor keys, the composer
/// focused and holding [text].
Future<App> composerWith(WidgetTester tester, EditorKeys keys, String text) async {
  final fake = FakeServer()..addBot('ada', 'Ada');
  final app = await pumpApp(tester, fake: fake);
  await app.container.read(editorKeysProvider.notifier).set(keys);
  await tapAndWait(tester, find.text('Ada'));
  await tester.enterText(composer, text);
  await tester.pump();
  return app;
}

final composer = find.widgetWithText(TextField, 'Message');

TextEditingController get _controller => composerField.controller!;
TextField get composerField => _tester.widget<TextField>(composer);
late WidgetTester _tester;

/// Presses one hardware key; [char] is what it types.
Future<void> key(WidgetTester tester, LogicalKeyboardKey k, [String? char]) async {
  await simulateKeyDownEvent(k, character: char, platform: 'android');
  await simulateKeyUpEvent(k, platform: 'android');
  await tester.pump();
}

/// Types printable keys one by one ("dw" → d, w).
Future<void> keys(WidgetTester tester, String chars) async {
  for (final c in chars.split('')) {
    await key(tester, LogicalKeyboardKey(c.toLowerCase().codeUnitAt(0)), c);
  }
}

Future<void> esc(WidgetTester tester) => key(tester, LogicalKeyboardKey.escape);

void main() {
  testWidgets('Vi: Esc, a motion, delete a word, undo, insert, Enter sends', (tester) async {
    _tester = tester;
    final app = await composerWith(tester, EditorKeys.vi, 'hello brave world');
    expect(find.text('NORMAL'), findsNothing, reason: 'no chip before a hardware key');
    await esc(tester);
    expect(find.text('NORMAL'), findsOneWidget);
    expect(find.text('Hi, I\'m Ada.'), findsOneWidget, reason: 'Esc only left insert mode');
    await keys(tester, 'b');
    expect(_controller.selection, const TextSelection(baseOffset: 12, extentOffset: 13), reason: 'a block on "w"');
    await keys(tester, 'dw');
    expect(_controller.text, 'hello brave ');
    await keys(tester, '2d');
    expect(find.text('NORMAL 2d'), findsOneWidget);
    await esc(tester);
    await keys(tester, 'u');
    expect(_controller.text, 'hello brave world');
    await keys(tester, 'A');
    expect(find.text('INSERT'), findsOneWidget);
    expect(_controller.selection, const TextSelection.collapsed(offset: 17));
    await esc(tester);
    await key(tester, LogicalKeyboardKey.enter);
    await frames(tester);
    expect(app.fake.prompts.single['text'], 'hello brave world');
    expect(_controller.text, isEmpty);
    expect(find.text('INSERT'), findsOneWidget, reason: 'a sent message returns to insert mode');
  });

  testWidgets('a hardware Enter sends while typing, Shift+Enter does not, Alt+Enter sends as follow-up', (tester) async {
    for (final keySet in [EditorKeys.standard, EditorKeys.vi, EditorKeys.helix]) {
      _tester = tester;
      final app = await composerWith(tester, keySet, 'one');
      await simulateKeyDownEvent(LogicalKeyboardKey.shiftLeft, platform: 'android');
      await key(tester, LogicalKeyboardKey.enter);
      await simulateKeyUpEvent(LogicalKeyboardKey.shiftLeft, platform: 'android');
      expect(app.fake.prompts, isEmpty, reason: '$keySet: Shift+Enter is the line break');
      await key(tester, LogicalKeyboardKey.enter);
      await frames(tester);
      expect([app.fake.prompts.single['text'], app.fake.prompts.single['follow_up']], ['one', false], reason: '$keySet');
      await tester.enterText(composer, 'two');
      await simulateKeyDownEvent(LogicalKeyboardKey.altLeft, platform: 'android');
      await key(tester, LogicalKeyboardKey.enter);
      await simulateKeyUpEvent(LogicalKeyboardKey.altLeft, platform: 'android');
      await frames(tester);
      expect([app.fake.prompts.last['text'], app.fake.prompts.last['follow_up']], ['two', true], reason: '$keySet');
      await tester.pumpWidget(const SizedBox());
    }
  });

  testWidgets('Helix: select a word, delete it, undo, insert, Enter sends', (tester) async {
    _tester = tester;
    final app = await composerWith(tester, EditorKeys.helix, 'foo bar');
    await esc(tester);
    expect(find.text('NOR'), findsOneWidget);
    await keys(tester, 'gh');
    await keys(tester, 'w');
    expect(_controller.selection, const TextSelection(baseOffset: 0, extentOffset: 4));
    await keys(tester, 'd');
    expect(_controller.text, 'bar');
    await keys(tester, 'u');
    expect(_controller.text, 'foo bar');
    await keys(tester, 'v');
    expect(find.text('SEL'), findsOneWidget);
    await esc(tester);
    await keys(tester, 'i');
    expect(find.text('INS'), findsOneWidget);
    await esc(tester);
    await key(tester, LogicalKeyboardKey.enter);
    await frames(tester);
    expect(app.fake.prompts.single['text'], 'foo bar');
  });

  testWidgets('Standard: no chip, Esc and letters are the field\'s', (tester) async {
    _tester = tester;
    await composerWith(tester, EditorKeys.standard, 'abc');
    await esc(tester);
    await keys(tester, 'x');
    expect(find.text('NORMAL'), findsNothing);
    expect(find.text('NOR'), findsNothing);
  });

  testWidgets('the setting is on the settings screen, stored and applied at once', (tester) async {
    _tester = tester;
    final app = await pumpApp(tester);
    await tapAndWait(tester, find.byTooltip('Settings'));
    await tester.ensureVisible(find.text('Helix'));
    await tapAndWait(tester, find.text('Helix'));
    expect(app.container.read(editorKeysProvider), EditorKeys.helix);
    expect((await SharedPreferences.getInstance()).getString('editor_keys'), 'helix');
  });
}
