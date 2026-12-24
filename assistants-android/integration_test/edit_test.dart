/// Editing a sent message, in the app on a device, against a running
/// assistants server with a real model:
///
///     flutter drive --driver=test_driver/integration_test.dart \
///       --target=integration_test/edit_test.dart -d DEVICE \
///       --dart-define=ASSISTANTS_URL=http://10.0.2.2:18480 \
///       --dart-define=ASSISTANTS_TOKEN=(password) \
///       --dart-define=E2E_MODEL=(provider/model)
///
/// It wipes the app's stored server on that device, and makes and deletes
/// a bot on the server. Its pictures land in build/ (the driver's place).
library;

import 'package:assistants/app.dart';
import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';

import 'screenshots_test.dart' show answerTimeout, startConfigured, token, until, url;

const _model = String.fromEnvironment('E2E_MODEL');

void main() {
  final binding = IntegrationTestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('a sent message is edited in place and goes on in a branch', (tester) async {
    expect([url, token], everyElement(isNotEmpty), reason: 'pass the two --dart-defines');
    await startConfigured();
    await tester.pump(const Duration(seconds: 1));
    await binding.convertFlutterSurfaceToImage();
    final container = ProviderScope.containerOf(tester.element(find.byType(AssistantsApp)));
    final api = container.read(apiProvider)!;
    final bot = await api.createBot({'name': 'Edit check', if (_model.isNotEmpty) 'model': _model});
    ChatSession session() =>
        // ignore: avoid_dynamic_calls
        (tester.state(find.byType(ChatScreen)) as dynamic).session as ChatSession;
    TextEditingController box() => tester.widget<TextField>(find.widgetWithText(TextField, 'Message')).controller!;

    Future<void> answered(String word) async {
      await until(tester, () {
        final s = session(), all = s.transcript.messages;
        return !s.busy && s.outbox.isEmpty && all.isNotEmpty && all.last.role == 'assistant' && all.last.text.contains(word);
      }, 'the answer "$word"', timeout: answerTimeout);
    }

    Future<void> say(String word) async {
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'Reply with exactly: $word');
      await tester.pump(const Duration(milliseconds: 300));
      await tester.tap(find.byTooltip('Send'));
    }

    Future<void> tap(Finder what) async {
      await tester.tap(what);
      await tester.pump(const Duration(milliseconds: 600));
    }

    try {
      await container.read(botsProvider.notifier).refresh();
      await until(tester, () => find.text('Edit check').evaluate().isNotEmpty, 'the bot in the list');
      await tester.tap(find.text('Edit check'));
      await until(tester, () => find.byType(ChatScreen).evaluate().isNotEmpty, 'the chat');
      await say('walnut');
      await answered('walnut');
      await say('hazelnut');
      await answered('hazelnut');
      final old = session().chatId;

      // The pencil of the last message, the arrow to the one before, and out again.
      await tester.enterText(find.widgetWithText(TextField, 'Message'), 'half a thought');
      await tap(find.byTooltip('Edit this message').first);
      expect(box().text, contains('hazelnut'));
      await tap(find.byTooltip('Earlier message'));
      expect(box().text, contains('walnut'));
      await binding.takeScreenshot('edit-1');
      await tap(find.byTooltip('Cancel edit'));
      expect(box().text, 'half a thought');
      expect((await api.chats(bot.id)).length, 1, reason: 'no chat was made by looking');

      // Sent, it is a branch: the history before the message, and the new words.
      await tap(find.byTooltip('Edit this message').first);
      await say('chestnut');
      await until(tester, () => find.byType(ChatScreen).evaluate().length == 1 && session().chatId != old, 'the branch');
      await answered('chestnut');
      final said = [for (final m in session().transcript.messages) m.text].join('\n');
      expect(said, allOf(contains('walnut'), isNot(contains('hazelnut'))));
      expect(box().text, isEmpty);
      await tester.pump(const Duration(seconds: 1));
      await binding.takeScreenshot('edit-2');
      expect((await api.chats(bot.id)).length, 2);
      expect((await api.messages(bot.id, old!)).length, greaterThanOrEqualTo(4), reason: 'the old chat is whole');
    } finally {
      await api.deleteBot(bot.id);
    }
  });
}
