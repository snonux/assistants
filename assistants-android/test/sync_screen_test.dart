import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/sync_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';

void main() {
  for (final (key, choices, local, remote, edit) in [
    ('state/schedules', ['local', 'remote'], true, true, false),
    ('memory/a', ['remote'], false, true, false),
    ('memory/a', <String>[], false, false, false),
    ('state/vault', null, true, true, false),
    ('upload/a/b', null, false, false, false),
    ('memory/a', null, true, true, true),
  ]) {
    testWidgets('review $key with $choices choices', (tester) async {
      final app = await pumpApp(tester);
      app.fake.syncConflict = {
        'id': 'a',
        'key': key,
        'local': {'hash': 'a'},
        'remote': {'hash': 'b'},
        'choices': ?choices,
      };
      Navigator.of(tester.element(find.byType(Scaffold).first))
          .push(MaterialPageRoute<void>(builder: (_) => const SyncScreen()));
      await frames(tester);
      await tester.tap(find.text('Review conflict'));
      await frames(tester);
      expect(find.text('Keep coordinator'), local ? findsOneWidget : findsNothing);
      expect(find.text('Keep peer'), remote ? findsOneWidget : findsNothing);
      expect(find.byType(TextField), edit ? findsOneWidget : findsNothing);
      expect(find.text('Apply reviewed text'), edit ? findsOneWidget : findsNothing);
    });
  }

  testWidgets(
    'a conflict stays visible across routes until the next clear count',
    (tester) async {
      final app = await pumpApp(tester);
      app.fake.info['sync_conflicts'] = 2;
      await tester.pump(const Duration(seconds: 16));
      await frames(tester);
      final warning = find.textContaining('Sync paused for 2 conflicts');
      expect(warning, findsOneWidget);
      await tester.tap(warning);
      await frames(tester);
      expect(find.byType(SyncScreen), findsOneWidget);
      expect(warning, findsOneWidget);
      app.fake.info.remove('sync_conflicts');
      await tester.pump(const Duration(seconds: 16));
      await frames(tester);
      expect(warning, findsOneWidget);
      app.container.invalidate(infoProvider);
      await frames(tester);
      expect(warning, findsOneWidget);
      app.fake.info['sync_conflicts'] = 0;
      await tester.pump(const Duration(seconds: 16));
      await frames(tester);
      expect(warning, findsNothing);
    },
  );

  testWidgets('the conflicts of one server are not shown for the next one', (tester) async {
    final app = await pumpApp(tester);
    app.fake.info['sync_conflicts'] = 2;
    app.container.invalidate(infoProvider);
    await frames(tester);
    final warning = find.textContaining('Sync paused for');
    expect(warning, findsOneWidget);
    app.fake.offline = true; // the next server does not answer
    await app.container
        .read(serverProvider.notifier)
        .save(const ServerSettings(url: 'https://other.example.org/', token: 'tok'));
    await frames(tester);
    expect(warning, findsNothing);
  });

  testWidgets('sync status and timestamped activity load on demand', (
    tester,
  ) async {
    await pumpApp(tester);
    Navigator.of(tester.element(find.byType(Scaffold).first))
        .push(MaterialPageRoute<void>(builder: (_) => const SyncScreen()));
    await frames(tester);
    expect(find.text('Coordinator'), findsOneWidget);
    expect(find.textContaining('Deferred 2'), findsOneWidget);
    expect(find.text('agent_settled'), findsOneWidget);
    expect(find.text('5.0 ms'), findsOneWidget);
  });
}
