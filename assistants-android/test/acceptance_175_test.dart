/// Small acceptance defects of the Android client: names a screen reader
/// can act on, a bot name announced once, and exact figures near a cap.
library;

import 'package:assistants/ui/budget_line.dart';
import 'package:assistants/models/server_info.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

void main() {
  testWidgets('the fields of the setup have an accessible name', (tester) async {
    await pumpApp(tester, configured: false);
    for (final label in ['Primary server', 'Password']) {
      expect(find.bySemanticsLabel(label), findsOneWidget, reason: label);
    }
  });

  testWidgets('the message field and Send have an accessible name', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.text('Ada'));
    expect(find.bySemanticsLabel('Message'), findsOneWidget);
    expect(find.bySemanticsLabel('Send'), findsOneWidget);
  });

  testWidgets('a bot row does not announce its name twice', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    await pumpApp(tester, fake: fake);
    expect(find.bySemanticsLabel('Ada'), findsNothing);
    expect(find.text('Ada'), findsOneWidget);
  });

  testWidgets('the saved-login fields have an accessible name', (tester) async {
    final fake = FakeServer()..info['api'] = 6;
    fake.info['vault'] = true;
    await pumpApp(tester, fake: fake);
    await tapAndWait(tester, find.byTooltip('Settings'));
    await tester.scrollUntilVisible(find.text('Saved logins'), 300, scrollable: find.byType(Scrollable).first);
    await tapAndWait(tester, find.text('Saved logins'));
    await tapAndWait(tester, find.byTooltip('Add a login'));
    for (final label in ['Label', 'Sites', 'User name']) {
      expect(find.bySemanticsLabel(label), findsOneWidget, reason: label);
    }
  });

  test('the exact usage before a cap is not rounded into the cap', () {
    expect(BudgetLine.text(const ServerInfo(requests: 2961, requestLimit: 3000)), contains('2961 of 3k requests'));
  });
}
