/// Run only on a disposable emulator with --dart-define=DISPOSABLE_EMULATOR=true.
/// Start with a saved server, cached bot and queued message. Nothing listens
/// on the loopback port and the test never contacts a model provider.
library;

import 'dart:convert';

import 'package:assistants/direct/chat.dart';
import 'package:assistants/direct/keys.dart';
import 'package:assistants/main.dart' as app;
import 'package:assistants/net/api.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'screenshots_test.dart' show until;

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('cold offline start offers a direct chat before and during stream retries', (tester) async {
    expect(const bool.fromEnvironment('DISPOSABLE_EMULATOR'), isTrue);
    final prefs = await SharedPreferences.getInstance();
    await prefs.clear();
    const settings = ServerSettings(url: 'http://127.0.0.1:18493', token: 'fixture');
    const secrets = KeystoreSecrets();
    final store = SettingsStore(prefs, secrets);
    await store.save(settings);
    final keys = DirectKeys(ApiClient(settings.endpoint, IoTransport()), prefs, secrets);
    await prefs.setBool('${keys.prefix}enabled', true);
    await store.setBotsCache(jsonEncode([
      {'id': 'ada', 'name': 'Ada', 'last_chat': 'recent', 'last_active': DateTime.now().toUtc().toIso8601String()},
    ]));
    final queued = PendingMessage(bot: 'ada', chat: 'recent', text: 'Wait for the server');
    await PrefsQueueStore(prefs).write(jsonEncode([queued.toJson()]));
    await app.main();
    await until(tester, () => find.text('Ada').evaluate().isNotEmpty, 'cached bot');
    await tester.pump(const Duration(seconds: 1));
    await tester.tap(find.text('New direct chat'));
    await tester.pump(const Duration(milliseconds: 500));
    await tester.tap(find.text('Ada').last);
    await until(tester, () => find.byType(DirectChat).evaluate().isNotEmpty, 'home direct composer');
    await tester.pump(const Duration(seconds: 1));
    expect(find.byType(TextField), findsOneWidget);
    await tester.pageBack();
    await tester.pump(const Duration(seconds: 1));
    await tester.tap(find.text('Ada'));
    await until(tester, () => find.textContaining('Reconnecting').evaluate().isNotEmpty, 'retries');
    await tester.pump(const Duration(seconds: 2));
    expect(find.text('Wait for the server'), findsOneWidget);
    expect(find.text('New direct chat'), findsOneWidget);
    await tester.tap(find.text('New direct chat'));
    await until(tester, () => find.byType(DirectChat).evaluate().isNotEmpty, 'direct composer');
    await until(tester, () => find.byType(ChatScreen).evaluate().isEmpty, 'server route offstage');
    expect(find.text('Wait for the server'), findsNothing);
    await tester.enterText(find.byType(TextField), 'Direct draft');
    expect(find.text('Direct draft'), findsOneWidget);
    expect(PrefsQueueStore(prefs).read(), contains('Wait for the server'));

    await tester.pageBack();
    await tester.pump(const Duration(seconds: 1));
    await tester.pageBack();
    await tester.pump(const Duration(seconds: 1));
    await store.setBotsCache('[]');
    final container = ProviderScope.containerOf(tester.element(find.text('New direct chat')));
    container.invalidate(botsProvider);
    await until(tester, () => find.text('No bots yet.').evaluate().isNotEmpty, 'empty cache');
    await tester.tap(find.text('New direct chat'));
    await tester.pump(const Duration(milliseconds: 500));
    await tester.tap(find.textContaining('Start without a bot'));
    await until(tester, () => find.byType(DirectChat).evaluate().isNotEmpty, 'chat without a bot');
    expect(find.byType(TextField), findsOneWidget);
  });
}
