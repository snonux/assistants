/// "Editor keys" follow the person: the server keeps them (GET and PUT
/// /api/settings), the phone keeps a copy.
library;

import 'package:assistants/editing/modal.dart';
import 'package:assistants/state/providers.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'app_test.dart' show fillSetup;
import 'fakes.dart';
import 'harness.dart';

Future<String?> stored() async => (await SharedPreferences.getInstance()).getString('editor_keys');

Iterable<String> settingsCalls(FakeServer fake) =>
    fake.requests.where((r) => r.$2.path == '/api/settings').map((r) => r.$1);

Future<void> chooseInSettings(WidgetTester tester, String label) async {
  await tapAndWait(tester, find.byTooltip('Settings'));
  await tester.ensureVisible(find.text(label));
  await tapAndWait(tester, find.text(label));
}

void main() {
  testWidgets('the server\'s value is read at the start, applied and cached', (tester) async {
    final fake = FakeServer()..settings = {'editor_keys': 'helix', 'sidebar_hidden': true};
    final app = await pumpApp(tester, fake: fake);
    expect(settingsCalls(fake), ['GET'], reason: 'read when the app connects, before any text field');
    expect(app.container.read(editorKeysProvider), EditorKeys.helix);
    expect(await stored(), 'helix');
  });

  testWidgets('it is read after the first setup too', (tester) async {
    final fake = FakeServer()..settings = {'editor_keys': 'vi'};
    final app = await pumpApp(tester, fake: fake, configured: false);
    expect(settingsCalls(fake), isEmpty);
    await fillSetup(tester);
    await tapAndWait(tester, find.text('Save'));
    expect(app.container.read(editorKeysProvider), EditorKeys.vi);
  });

  testWidgets('a server without the route leaves the local value, also on a change', (tester) async {
    final fake = FakeServer()..settings = null;
    final app = await pumpApp(tester, fake: fake);
    await app.container.read(editorKeysProvider.notifier).set(EditorKeys.vi);
    expect(app.container.read(editorKeysProvider), EditorKeys.vi);
    await chooseInSettings(tester, 'Helix');
    expect(app.container.read(editorKeysProvider), EditorKeys.helix);
    expect(await stored(), 'helix');
    expect(find.byType(SnackBar), findsNothing, reason: 'an old server is not an error');
  });

  testWidgets('an unknown value and an unreachable server leave the local value', (tester) async {
    final fake = FakeServer()..settings = {'editor_keys': 'emacs'};
    final app = await pumpApp(tester, fake: fake);
    expect(app.container.read(editorKeysProvider), EditorKeys.standard);
    expect(await stored(), isNull);
  });

  testWidgets('a change in Settings is sent to the server', (tester) async {
    final fake = FakeServer();
    final app = await pumpApp(tester, fake: fake);
    await chooseInSettings(tester, 'Vi');
    expect(fake.settings, {'editor_keys': 'vi'});
    expect(settingsCalls(fake), ['GET', 'PUT']);
    expect(app.container.read(editorKeysProvider), EditorKeys.vi);
    expect(find.byType(SnackBar), findsNothing);
  });

  testWidgets('a failed save keeps the local value and says so', (tester) async {
    final fake = FakeServer()..settingsStatus = 500;
    final app = await pumpApp(tester, fake: fake);
    await chooseInSettings(tester, 'Helix');
    expect(fake.settings, {'editor_keys': 'standard'});
    expect(app.container.read(editorKeysProvider), EditorKeys.helix);
    expect(await stored(), 'helix');
    expect(find.textContaining('Not saved on the server'), findsOneWidget);
  });

  testWidgets('a change made while the first read is on its way is not undone by it', (tester) async {
    final fake = FakeServer()..settings = {'editor_keys': 'helix'};
    SharedPreferences.setMockInitialValues({});
    final app = await pumpApp(tester, fake: fake);
    // A second read starts (as after a new server is saved) and the
    // person changes the setting before its answer is there.
    app.container.invalidate(editorKeysProvider);
    final notifier = app.container.read(editorKeysProvider.notifier);
    fake.settings = {'editor_keys': 'helix'};
    final set = notifier.set(EditorKeys.vi);
    await frames(tester);
    await set;
    expect(app.container.read(editorKeysProvider), EditorKeys.vi);
  });
}
