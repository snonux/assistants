import 'package:assistants/direct/controller.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';

void main() {
  testWidgets('Direct mode settings mask the key and allow switching back to the paired key', (tester) async {
    final app = await pumpApp(tester);
    final keys = app.container.read(directProvider)!.keys;
    await keys.manual('fixture-manual-1234');
    await keys.secrets.write('${keys.prefix}server', 'fixture-server-4321');
    await tapAndWait(tester, find.byTooltip('Settings'));
    await frames(tester);
    final tile = find.text('Direct mode');
    await tester.scrollUntilVisible(tile, 300, scrollable: find.byType(Scrollable).first);
    await tapAndWait(tester, tile);
    await frames(tester);
    expect(find.text('Using custom key'), findsOneWidget);
    expect(find.textContaining('fixture-manual'), findsNothing);
    expect(find.textContaining('1234'), findsOneWidget);
    await tapAndWait(tester, find.text('Use server key'));
    await frames(tester);
    expect(await keys.key(), 'fixture-server-4321');
    expect(find.textContaining('4321'), findsOneWidget);
    expect(find.textContaining('fixture-server'), findsNothing);
  });
}
