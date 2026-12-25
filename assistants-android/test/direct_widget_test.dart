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

  testWidgets('the outcome is on the screen, and says what to check', (tester) async {
    await pumpApp(tester);
    await tapAndWait(tester, find.byTooltip('Settings'));
    await frames(tester);
    final tile = find.text('Direct mode');
    await tester.scrollUntilVisible(tile, 300, scrollable: find.byType(Scrollable).first);
    await tapAndWait(tester, tile);
    await frames(tester);
    // hitTestable: a line below the screen's edge is "found" as well.
    await tester.enterText(find.widgetWithText(TextField, 'Pairing code'), '123456');
    await tapAndWait(tester, find.text('Pair phone'));
    await frames(tester);
    expect(find.textContaining('Not paired. Check the code').hitTestable(), findsOneWidget);

    final save = find.text('Save model');
    await tester.scrollUntilVisible(save, 200, scrollable: find.byType(Scrollable).first);
    await tester.enterText(find.widgetWithText(TextField, 'Fallback OpenRouter model'), 'no model');
    await tapAndWait(tester, save);
    await frames(tester);
    expect(find.textContaining('It looks like provider/model').hitTestable(), findsOneWidget);
  });
}
