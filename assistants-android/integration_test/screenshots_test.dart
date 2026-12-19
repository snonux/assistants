/// Takes the store listing's screenshots on a device or emulator, against
/// a running assistants server (the local pod: nothing of a real
/// installation appears in them). From assistants-android/:
///
///     flutter drive --driver=test_driver/integration_test.dart \
///       --target=integration_test/screenshots_test.dart -d DEVICE \
///       --dart-define=ASSISTANTS_URL=http://10.0.2.2:18480 \
///       --dart-define=ASSISTANTS_TOKEN=(password)
///
/// It wipes the app's stored server on that device. On the server it
/// creates the bots "Coach" and "Chef", asks three questions (three real
/// model runs), and deletes both again; other bots and their chats are
/// left alone.
library;

import 'package:assistants/app.dart';
import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/main.dart' as app;
import 'package:assistants/models/bot.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/platform/pickers.dart';
import 'package:assistants/platform/share_intake.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/bot_editor.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/svg_block.dart';
import 'package:assistants/ui/navigation.dart';
import 'package:assistants/ui/setup_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'meal_photo.dart';

const url = String.fromEnvironment('ASSISTANTS_URL');
const token = String.fromEnvironment('ASSISTANTS_TOKEN');

/// A real model answers: allow it a cold start and a slow provider.
const answerTimeout = Duration(minutes: 4);

Future<void> until(WidgetTester tester, bool Function() condition, String what,
    {Duration timeout = const Duration(seconds: 30)}) async {
  final deadline = DateTime.now().add(timeout);
  while (!condition()) {
    if (DateTime.now().isAfter(deadline)) fail('Timed out waiting for $what');
    await tester.pump(const Duration(milliseconds: 100));
  }
}

/// One pass over the screens the store listing shows.
class Shots {
  Shots(this.tester, this.binding, this.container);

  final WidgetTester tester;
  final IntegrationTestWidgetsFlutterBinding binding;
  final ProviderContainer container;

  /// The bots this run created, deleted again in [cleanUp].
  final created = <Bot>[];

  ApiClient get api => container.read(apiProvider)!;
  NavigatorState get navigator => tester.state<NavigatorState>(find.byType(Navigator));

  /// The open chat's session. The screen's state class is private, its
  /// `session` field is not: hence the dynamic access.
  ChatSession get session =>
      // ignore: avoid_dynamic_calls
      (tester.state(find.byType(ChatScreen)) as dynamic).session as ChatSession;

  /// Several frames before the picture: one pump after a state change
  /// can still show the frame from before it.
  Future<void> shot(String name) async {
    for (var i = 0; i < 5; i++) {
      await tester.pump(const Duration(milliseconds: 200));
    }
    await binding.takeScreenshot(name);
  }

  /// Leaves the screen on top and waits for its route to be gone: during
  /// the transition the old screen is still in the tree, and a finder
  /// for the next one of its kind would match both.
  Future<void> back(Type screen) async {
    navigator.pop();
    await until(tester, () => find.byType(screen).evaluate().isEmpty, 'the way back from $screen');
  }

  /// Two bots beside the server's own, so the list looks like one. Chef
  /// has the nutrition skill, which "Estimate calories" needs.
  Future<void> createBots() async {
    created.add(await api.createBot({
      'name': 'Coach',
      'persona': 'You are a calm health and fitness coach. You give short, practical advice.',
      'accent': '#2e9e6b',
    }));
    created.add(await api.createBot({
      'name': 'Chef',
      'persona': 'You are a cheerful chef. You know recipes, ingredients and nutrition, '
          'and you keep your answers short and practical.',
      'skills': ['nutrition'],
      'accent': '#e0803a',
    }));
    await container.read(botsProvider.notifier).refresh();
    await until(tester, () => find.text('Chef').evaluate().isNotEmpty, 'the new bots in the list');
  }

  /// Waits for the run in the open chat to end with an answer, then
  /// shows the chat from its first message (the list starts at its end).
  Future<void> answered() async {
    await until(tester, () => find.byType(ChatScreen).evaluate().isNotEmpty, 'the chat');
    bool done() =>
        !session.busy &&
        session.outbox.isEmpty &&
        session.transcript.messages.isNotEmpty &&
        session.transcript.messages.last.role == 'assistant' &&
        session.transcript.messages.last.text.trim().isNotEmpty;
    await until(tester, done, 'the answer', timeout: answerTimeout);
    final last = session.transcript.messages.last;
    expect(last.stopReason, isNot('error'), reason: last.errorMessage);
    FocusManager.instance.primaryFocus?.unfocus();
    await tester.pump(const Duration(seconds: 1));
    final list = tester.state<ScrollableState>(
        find.descendant(of: find.byType(ChatScreen), matching: find.byType(Scrollable)).first);
    list.position.jumpTo(list.position.maxScrollExtent);
    await tester.pump(const Duration(seconds: 1));
  }

  /// A chat with a short Markdown answer.
  Future<void> chat() async {
    await tester.tap(find.text('Coach'));
    await until(tester, () => find.byType(ChatScreen).evaluate().isNotEmpty, 'the chat');
    await tester.enterText(find.byType(TextField), 'Give me three tips for better sleep, as a short list.');
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.byTooltip('Send'));
    await answered();
    await shot('2');
    await back(ChatScreen);
  }

  /// "Estimate calories" on a photo. The photo arrives the way one
  /// shared from another app does (no picker to drive), and the chip
  /// sends /nutrition with it.
  Future<void> nutrition() async {
    final photo = PickedFile('lunch.jpg', mealPhoto(), 'image/jpeg');
    openChat(navigator.context, created.last.id, shared: SharedContent(files: [photo]));
    await until(tester, () => find.text('Estimate calories').evaluate().isNotEmpty, 'the photo in the composer');
    await tester.tap(find.text('Estimate calories'));
    await answered();
    // The photo in the bubble is fetched from the server.
    await tester.pump(const Duration(seconds: 2));
    await shot('3');
    await back(ChatScreen);
  }

  /// The bots, with the two chats' last lines.
  Future<void> home() async {
    await container.read(botsProvider.notifier).refresh();
    bool chatted(String id) => (botById(container.read(botsProvider).value, id)?.lastPreview ?? '').isNotEmpty;
    await until(tester, () => created.every((b) => chatted(b.id)), 'the chats in the bot list');
    await shot('1');
  }

  /// Chef in the editor, as a long press on a bot opens it.
  Future<void> editor() async {
    await tester.longPress(find.text('Chef'));
    await until(tester, () => find.byType(BotEditorScreen).evaluate().isNotEmpty, 'the bot editor');
    await until(tester, () => find.text('nutrition').evaluate().isNotEmpty, 'the skills');
    await shot('4');
    await back(BotEditorScreen);
  }

  /// Settings with "Editor keys". The address field gets the form's own
  /// example instead of the test server's (never saved); the password
  /// stays hidden, as the form shows it.
  Future<void> settings() async {
    await tester.tap(find.byTooltip('Settings'));
    await until(tester, () => find.byType(EditorKeysSetting).evaluate().isNotEmpty, 'settings');
    await tester.enterText(find.widgetWithText(TextFormField, 'Server address'), 'https://bots.example.org');
    FocusManager.instance.primaryFocus?.unfocus();
    await shot('5');
    await back(SetupScreen);
  }

  /// A picture the bot drew: an SVG answer, shown as the picture. Last
  /// of all, so its code is not the bot list's preview in picture 1.
  /// What a model draws is its own business: when the answer holds no
  /// SVG the app would draw, the picture is skipped (the listing keeps
  /// the one it has) instead of failing the pass after five good ones.
  Future<void> svg() async {
    openChat(navigator.context, created.first.id);
    await until(tester, () => find.byType(ChatScreen).evaluate().isNotEmpty, 'the chat');
    await tester.enterText(
        find.byType(TextField),
        'Draw a yellow sun over two green hills under a light blue sky as an SVG picture, '
        '200 by 200. Reply with only the svg code block.');
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.byTooltip('Send'));
    await answered();
    if (find.byType(SvgCanvas).evaluate().isEmpty) {
      debugPrint('screenshots: the answer has no SVG that is drawn; picture 6 is skipped');
    } else {
      await shot('6');
    }
    await back(ChatScreen);
  }

  /// Stops a run still in flight in an open chat (a pass that failed half
  /// way). A bot deleted while it answers leaves a session file behind
  /// on the server, written after its directory went to the trash.
  Future<void> stopRuns() async {
    final open = [
      for (final e in find.byType(ChatScreen).evaluate())
        // ignore: avoid_dynamic_calls
        ((e as StatefulElement).state as dynamic).session as ChatSession,
    ];
    for (final s in open.where((s) => s.busy)) {
      s.abort();
    }
    final deadline = DateTime.now().add(const Duration(seconds: 20));
    while (open.any((s) => s.busy) && DateTime.now().isBefore(deadline)) {
      await tester.pump(const Duration(milliseconds: 100));
    }
  }

  /// Deletes what [createBots] made (their chats go with them).
  Future<void> cleanUp() async {
    await stopRuns();
    for (final bot in created) {
      await api.deleteBot(bot.id);
    }
  }
}

/// The app as after a finished setup, with nothing left of an earlier run.
Future<void> startConfigured() async {
  final prefs = await SharedPreferences.getInstance();
  await prefs.clear();
  await const FlutterSecureStorage().deleteAll();
  await SettingsStore(prefs, const KeystoreSecrets()).save(const ServerSettings(url: url, token: token));
  await app.main();
}

void main() {
  final binding = IntegrationTestWidgetsFlutterBinding.ensureInitialized();

  testWidgets('store screenshots', (tester) async {
    expect(url, isNotEmpty, reason: 'pass --dart-define=ASSISTANTS_URL=...');
    expect(token, isNotEmpty, reason: 'pass --dart-define=ASSISTANTS_TOKEN=...');
    // The app follows the system's theme; the listing is in the light one.
    tester.platformDispatcher.platformBrightnessTestValue = Brightness.light;
    addTearDown(tester.platformDispatcher.clearPlatformBrightnessTestValue);
    await startConfigured();
    await tester.pump(const Duration(seconds: 1));
    await binding.convertFlutterSurfaceToImage();
    final shots = Shots(tester, binding,
        ProviderScope.containerOf(tester.element(find.byType(AssistantsApp))));
    try {
      await shots.createBots();
      await shots.chat();
      await shots.nutrition();
      await shots.home();
      await shots.editor();
      await shots.settings();
      await shots.svg();
    } finally {
      await shots.cleanUp();
    }
  });
}
