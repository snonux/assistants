/// Use a disposable emulator (settings are erased), adb reverse and a local
/// assistantsd with mail sending enabled against a capture-only SMTP server.
library;

import 'package:assistants/app.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/navigation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';

import 'screenshots_test.dart' show Shots, startConfigured, until, url;

void main() {
  final binding = IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('each email needs its own approval', (tester) async {
    expect(Uri.parse(url).host, '127.0.0.1');
    await startConfigured();
    await tester.pump(const Duration(seconds: 1));
    final container = ProviderScope.containerOf(tester.element(find.byType(AssistantsApp)));
    final shots = Shots(tester, binding, container);
    final api = shots.api;
    final bot = await api.createBot({
      'name': 'Mail test',
      'model': 'openrouter/google/gemma-4-31b-it',
      'skills': ['mail-send'],
      'tools': 'noshell',
    });
    try {
      await container.read(botsProvider.notifier).refresh();
      openChat(shots.navigator.context, bot.id);
      await until(tester, () => find.byType(ChatScreen).evaluate().isNotEmpty, 'chat');
      await tester.pump(const Duration(seconds: 1));
      for (final (subject, answer, result) in [
        ('Copper', 'no', 'Email not sent. Approval was declined'),
        ('Silver', 'yes', 'accepted the approved email'),
      ]) {
        await tester.enterText(find.byType(TextField),
            'Use mail_send once to send a new email to android@example.invalid '
            'with subject "$subject" and body "Hello". Do not retry. Report the result briefly.');
        await tester.pump(const Duration(milliseconds: 300));
        await tester.tap(find.byTooltip('Send'));
        await until(tester, () => find.text('Send this email?').evaluate().isNotEmpty, 'approval',
            timeout: const Duration(seconds: 75));
        expect(find.text('android@example.invalid'), findsOneWidget);
        expect(find.textContaining('Subject: $subject\n\nHello'), findsOneWidget);
        await tester.pump(const Duration(seconds: 2));
        await tester.tap(find.byKey(ValueKey('confirm-$answer')));
        await until(tester, () => !shots.session.busy && find.text('Send this email?').evaluate().isEmpty,
            'mail result', timeout: const Duration(seconds: 75));
        final messages = await api.messages(bot.id, shots.session.chatId!);
        expect(messages.toString(), contains(result));
      }
    } finally {
      await api.deleteBot(bot.id);
    }
  });
}
