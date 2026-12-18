/// The whole app on a [FakeServer], for widget tests.
library;

import 'package:assistants/app.dart';
import 'package:assistants/platform/speech.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';

const testServer = ServerSettings(url: 'https://bots.example.org/', token: 'tok');

class App {
  App(this.fake, this.container, this.picker, this.secrets, this.saver);
  final FakeSaver saver;
  final FakeServer fake;
  final ProviderContainer container;
  final FakePicker picker;
  final MemorySecrets secrets;
}

/// Starts the app; [configured] false starts on the setup screen.
/// [prefs] is what the phone has stored (a second start of the app).
Future<App> pumpApp(WidgetTester tester,
    {FakeServer? fake, bool configured = true, Map<String, Object> prefs = const {}}) async {
  // A phone's portrait screen, not the test's default landscape window.
  tester.view.physicalSize = const Size(1080, 2400);
  tester.view.devicePixelRatio = 2.625;
  addTearDown(tester.view.reset);
  SharedPreferences.setMockInitialValues(prefs);
  final secrets = MemorySecrets();
  final store = SettingsStore(await SharedPreferences.getInstance(), secrets);
  final server = fake ?? FakeServer();
  final picker = FakePicker();
  final saver = FakeSaver();
  final container = ProviderContainer(
    retry: (_, _) => null,
    overrides: [
      storeProvider.overrideWithValue(store),
      initialServerProvider.overrideWithValue(configured ? testServer : null),
      transportProvider.overrideWithValue(server),
      pickerProvider.overrideWithValue(picker),
      saverProvider.overrideWithValue(saver),
      prepareProvider.overrideWithValue((f) async => f),
      speechProvider.overrideWithValue(const NoSpeech()),
      shareProvider.overrideWithValue(FakeShare()),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(UncontrolledProviderScope(container: container, child: const AssistantsApp()));
  await frames(tester);
  return App(server, container, picker, secrets, saver);
}

/// Pumps a few frames, letting the fake server's answers arrive. Not
/// pumpAndSettle: spinners and the status line's clock never settle.
Future<void> frames(WidgetTester tester, [int n = 8]) async {
  for (var i = 0; i < n; i++) {
    await tester.pump(const Duration(milliseconds: 50));
  }
}

Future<void> tapAndWait(WidgetTester tester, Finder finder) async {
  await tester.tap(finder);
  await frames(tester);
}

/// Markdown renders as rich text: finds text inside it too.
Finder richText(String text) => find.textContaining(text, findRichText: true);

/// Types [text] into the composer and taps Send.
Future<void> sendMessage(WidgetTester tester, String text) async {
  await tester.enterText(find.widgetWithText(TextField, 'Message'), text);
  await tester.pump();
  await tapAndWait(tester, find.byTooltip('Send'));
}
