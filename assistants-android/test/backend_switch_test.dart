import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/setup_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';

void main() {
  testWidgets(
    'manual fallback persists the active URL and keeps proxy credentials on primary',
    (tester) async {
      final app = await pumpApp(
        tester,
        settings: const ServerSettings(
          url: 'https://primary.example.org/',
          token: 'tok',
          username: 'me',
          password: 'proxy',
        ),
      );
      final store = app.container.read(storeProvider);
      Future<void> settings() async {
        final context = tester.element(find.byType(Scaffold).first);
        Navigator.of(context)
            .push(MaterialPageRoute<void>(builder: (_) => const SetupScreen()));
        await frames(tester);
      }

      app.container.read(tempChatsProvider).saved['bot'] = 'previous';
      await settings();
      await tapAndWait(tester, find.text('Add fallback'));
      await tester.enterText(
        find.widgetWithText(TextFormField, 'Fallback address (optional)'),
        'backup.example.org',
      );
      await tapAndWait(tester, find.text('Use fallback server'));
      expect(app.container.read(serverProvider)!.onFallback, isFalse);
      await tapAndWait(tester, find.text('Save'));
      expect(app.container.read(tempChatsProvider).saved, isEmpty);
      final saved = (await store.load())!;
      expect(saved.url, 'https://backup.example.org/');
      expect(saved.endpoint.headers, {'X-Assistants-Token': 'tok'});
      expect(app.container.read(serverProvider)!.url, saved.url);
      await settings();
      await tapAndWait(tester, find.text('Use fallback server'));
      await tapAndWait(tester, find.text('Save'));
      final back = (await store.load())!;
      expect(back.url, 'https://primary.example.org/');
      expect(back.fallbackUrl, saved.url);
      expect(back.endpoint.headers, contains('Authorization'));
    },
  );
}
