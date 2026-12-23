/// The whole app on a [FakeServer], for widget tests.
library;

import 'dart:convert';
import 'dart:typed_data';

import 'package:assistants/app.dart';
import 'package:assistants/direct/controller.dart';
import 'package:assistants/platform/biometric.dart';
import 'package:assistants/platform/speech.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/chat/svg_block.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show MethodCall, MethodChannel, MissingPluginException;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'direct_fakes.dart';
import 'fakes.dart';

const testServer = ServerSettings(url: 'https://bots.example.org/', token: 'tok');

class App {
  App(this.fake, this.container, this.picker, this.secrets, this.saver, this.tts, this.share, this.notes, this.gate);
  final FakeNotes notes;
  final FakeGate gate;
  final FakeTts tts;
  final FakeShare share;
  final FakeSaver saver;
  final FakeServer fake;
  final ProviderContainer container;
  final FakePicker picker;
  final MemorySecrets secrets;
}

/// Starts the app; [configured] false starts on the setup screen.
/// [prefs] is what the phone has stored (a second start of the app).
Future<App> pumpApp(WidgetTester tester,
    {FakeServer? fake,
    bool configured = true,
    Map<String, Object> prefs = const {},
    FakeTts? tts,
    SpeechInput? speech,
    FakeShare? share,
    FakeNotes? notes,
    FakeGate? gate,
    Biometric? biometric,
    FakeDirect? direct,
    ServerSettings? settings,
    Future<Object?> Function(MethodCall)? approvalPush,
    Size size = const Size(1080, 2400)}) async {
  const approvalPushChannel = MethodChannel('org.buetow.assistants/approval_push');
  final messenger = tester.binding.defaultBinaryMessenger;
  // Answer inside the widget test's fake clock, even without a distributor.
  messenger.setMockMethodCallHandler(
      approvalPushChannel, approvalPush ?? (_) async => throw MissingPluginException());
  addTearDown(() => messenger.setMockMethodCallHandler(approvalPushChannel, null));
  // A phone's portrait screen, not the test's default landscape window.
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 2.625;
  addTearDown(tester.view.reset);
  SharedPreferences.setMockInitialValues(prefs);
  final secrets = MemorySecrets();
  final store = SettingsStore(await SharedPreferences.getInstance(), secrets);
  // The configured fixture acts like the app after a real first save:
  // the saved record must exist for the server-change check.
  if (configured) await store.save(settings ?? testServer);
  final server = fake ?? FakeServer();
  final picker = FakePicker();
  final saver = FakeSaver();
  // No engine unless the test brings one: most tests are about a phone
  // as it is without Google's apps.
  final voice = tts ?? FakeTts(engine: false);
  final shareChannel = share ?? FakeShare();
  // A phone that has not been asked for the notification permission.
  final noteShelf = notes ?? gate?.notes ?? FakeNotes();
  final noteGate = gate ?? FakeGate(noteShelf);
  final directParts = direct ?? FakeDirect();
  if (direct != null) await direct.setUp(store, settings ?? testServer, server);
  final container = ProviderContainer(
    retry: (_, _) => null,
    overrides: [
      storeProvider.overrideWithValue(store),
      initialServerProvider.overrideWithValue(configured ? (settings ?? testServer) : null),
      transportProvider.overrideWithValue(server),
      // Direct mode never reaches SQLite or OpenRouter in a widget test.
      directStorageProvider.overrideWithValue((_) => Future.value(directParts.db)),
      openRouterProvider.overrideWithValue(directParts.router),
      biometricProvider.overrideWithValue(biometric ?? const NoBiometric()),
      pickerProvider.overrideWithValue(picker),
      saverProvider.overrideWithValue(saver),
      prepareProvider.overrideWithValue((f) async => f),
      speechProvider.overrideWithValue(speech ?? const NoSpeech()),
      shareProvider.overrideWithValue(shareChannel),
      ttsProvider.overrideWithValue(voice),
      notePlatformProvider.overrideWithValue(noteShelf),
      notificationGateProvider.overrideWithValue(noteGate),
      // No rasteriser under the fake clock: a PNG is its SVG's text.
      svgRasterizerProvider.overrideWithValue((svg) async => Uint8List.fromList(utf8.encode('PNG:$svg'))),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(UncontrolledProviderScope(container: container, child: const AssistantsApp()));
  await frames(tester);
  return App(server, container, picker, secrets, saver, voice, shareChannel, noteShelf, noteGate);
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

/// Taps [finder] as a finger would: a widget that something else lies
/// on (a SnackBar over the composer) is a failure, where `tester.tap`
/// only warns and the tap goes to whatever is on top.
Future<void> tapExposed(WidgetTester tester, Finder finder) async {
  expect(finder.hitTestable(), findsOneWidget, reason: 'something lies on it: a tap would not reach it');
  await tapAndWait(tester, finder);
}

/// Markdown renders as rich text: finds text inside it too.
Finder richText(String text) => find.textContaining(text, findRichText: true);

/// Types [text] into the composer and taps Send.
Future<void> sendMessage(WidgetTester tester, String text) async {
  await tester.enterText(find.widgetWithText(TextField, 'Message'), text);
  await tester.pump();
  await tapAndWait(tester, find.byTooltip('Send'));
}
