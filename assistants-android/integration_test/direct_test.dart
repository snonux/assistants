/// Run only on a disposable emulator with a dedicated HTTPS test server.
/// The host cuts access on DIRECT_OFFLINE and restores it on DIRECT_ONLINE.
/// Pass the test ingress certificate as base64 TEST_CA and a fresh PAIR_CODE.
/// Only the ingress certificate is installed in this process's trust store.
library;

import 'dart:convert';
import 'dart:io';

import 'package:assistants/app.dart';
import 'package:assistants/direct/chat.dart';
import 'package:assistants/direct/controller.dart';
import 'package:assistants/direct/provider.dart';
import 'package:assistants/models/json.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/navigation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';

import 'screenshots_test.dart' show startConfigured, until, url;

Future<void> waitForServer(WidgetTester tester, ApiClient api, bool online) async {
  final deadline = DateTime.now().add(const Duration(seconds: 45));
  while (DateTime.now().isBefore(deadline)) {
    try {
      await api.info();
      if (online) return;
    } on ApiException catch (e) {
      if (!online && (e.status == 503 || e.kind == ApiFailure.network)) return;
    }
    await tester.pump(const Duration(milliseconds: 300));
  }
  fail('Test ingress failed to switch availability');
}

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('pair, chat during outage, import once and resume on server', (tester) async {
    expect(Uri.parse(url).scheme, 'https');
    SecurityContext.defaultContext.setTrustedCertificatesBytes(base64Decode(const String.fromEnvironment('TEST_CA')));
    await startConfigured();
    await tester.pump(const Duration(seconds: 1));
    final container = ProviderScope.containerOf(tester.element(find.byType(AssistantsApp)));
    final direct = container.read(directProvider)!;
    final api = direct.keys.api;
    await direct.keys.pair(const String.fromEnvironment('PAIR_CODE'));
    expect((await direct.keys.key()).isNotEmpty, isTrue);
    await direct.enable(true);
    final bot = await api.createBot({
      'name': 'Direct test',
      'model': 'openrouter/qwen/qwen4-35b-a3b',
      'persona': 'Answer in a single short line.',
    });
    try {
      await container.read(botsProvider.notifier).refresh();
      debugPrint('DIRECT_OFFLINE');
      await waitForServer(tester, api, false);
      openChat(tester.state<NavigatorState>(find.byType(Navigator)).context, bot.id);
      await until(tester, () => find.text('New direct chat').evaluate().isNotEmpty, 'Direct mode button');
      await tester.pump(const Duration(seconds: 1));
      await tester.tap(find.text('New direct chat'));
      await until(tester, () => find.byType(DirectChat).evaluate().isNotEmpty, 'Direct mode');
      await tester.pump(const Duration(seconds: 1));
      await tester.enterText(find.byType(TextField), 'Reply with the single word kumquat.');
      await tester.pump(const Duration(milliseconds: 300));
      await tester.tap(find.byTooltip('Send'));
      await until(
        tester,
        () => direct.threads.any((j) => j['bot'] == bot.id && objects(j, 'turns').isNotEmpty),
        'encrypted pending answer',
        timeout: const Duration(minutes: 2),
      );
      final row = direct.threads.singleWhere((j) => j['bot'] == bot.id);
      expect(str(objects(row, 'turns').single, 'answer').toLowerCase(), contains('kumquat'));
      await waitForServer(tester, api, false);
      debugPrint('DIRECT_ONLINE');
      await waitForServer(tester, api, true);
      await until(
        tester,
        () => direct.threads.isEmpty && find.byType(DirectChat).evaluate().isEmpty,
        'synchronization',
        timeout: const Duration(minutes: 3),
      );
      await tester.pump(const Duration(seconds: 1));
      final chat = (await api.chats(bot.id)).single;
      final history = contextFor(await api.messages(bot.id, chat.id));
      expect(history, hasLength(2));
      expect(str(history.last, 'content').toLowerCase(), contains('kumquat'));
      expect(find.byType(ChatScreen), findsOneWidget);
      await tester.enterText(find.byType(TextField), 'What word did I ask for? Just the word.');
      await tester.pump(const Duration(milliseconds: 300));
      await tester.tap(find.byTooltip('Send'));
      final deadline = DateTime.now().add(const Duration(minutes: 2));
      while (DateTime.now().isBefore(deadline)) {
        await tester.pump(const Duration(seconds: 1));
        final entries = contextFor(await api.messages(bot.id, chat.id));
        if (entries.length < 4) continue;
        expect(entries, hasLength(4));
        expect(str(entries.last, 'content').toLowerCase(), contains('kumquat'));
        debugPrint('DIRECT_RESUMED');
        return;
      }
      fail('No server follow-up');
    } finally {
      debugPrint('DIRECT_ONLINE');
      await waitForServer(tester, api, true);
      await api.deleteBot(bot.id);
      await direct.enable(false);
      await direct.keys.unpair();
      expect((await direct.keys.key()).isEmpty, isTrue);
    }
  });
}
