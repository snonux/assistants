/// Run only on a disposable emulator with --dart-define=DISPOSABLE_EMULATOR=true.
/// Start with a saved server, cached bot and queued message. Nothing listens
/// on the loopback port and the test never contacts a model provider.
library;

import 'dart:convert';

import 'package:assistants/direct/banner.dart';
import 'package:assistants/direct/keys.dart';
import 'package:assistants/main.dart' as app;
import 'package:assistants/net/api.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'screenshots_test.dart' show until;

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('a cold offline start opens the cached chat in Direct mode and leaves a waiting message to the server', (tester) async {
    expect(const bool.fromEnvironment('DISPOSABLE_EMULATOR'), isTrue);
    final prefs = await SharedPreferences.getInstance();
    await prefs.clear();
    const settings = ServerSettings(url: 'http://127.0.0.1:18493', token: 'fixture');
    const secrets = KeystoreSecrets();
    final store = SettingsStore(prefs, secrets);
    await store.save(settings);
    final keys = DirectKeys(ApiClient(settings.endpoint, IoTransport()), prefs, secrets);
    await keys.manual('fixture'); // nothing is sent, so it need not be valid
    await prefs.setBool('${keys.prefix}enabled', true);
    await store.setBotsCache(jsonEncode([
      {'id': 'ada', 'name': 'Ada', 'last_chat': 'recent', 'last_active': DateTime.now().toUtc().toIso8601String()},
    ]));
    final queued = PendingMessage(bot: 'ada', chat: 'recent', text: 'Wait for the server');
    await PrefsQueueStore(prefs).write(jsonEncode([queued.toJson()]));
    await app.main();
    await until(tester, () => find.text('Ada').evaluate().isNotEmpty, 'cached bot');
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('New direct chat'), findsNothing);
    await tester.tap(find.text('Ada'));
    await until(tester, () => find.byType(DirectMark).evaluate().isNotEmpty, 'Direct mode by itself');
    expect(find.byType(ChatScreen), findsOneWidget);
    expect(find.textContaining('Reconnecting'), findsNothing);
    expect(find.textContaining('Messages go to OpenRouter'), findsOneWidget);
    expect(find.text('Wait for the server'), findsOneWidget);
    await tester.enterText(find.byType(TextField), 'Direct draft');
    expect(find.text('Direct draft'), findsOneWidget);
    expect(PrefsQueueStore(prefs).read(), contains('Wait for the server'));
  });
}
