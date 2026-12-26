import 'package:assistants/ui/sync_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';

void main() {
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
