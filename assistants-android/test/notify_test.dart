/// Notifications for new answers: what the background check shows and
/// never shows twice, the settings with the permission, the job that
/// does it together with the offline queue, and what a tap opens.
library;

import 'dart:async';

import 'package:assistants/chat/confirmations.dart';
import 'package:assistants/chat/unread.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/notify/answers.dart';
import 'package:assistants/notify/confirm.dart';
import 'package:assistants/offline/background.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/offline/runner.dart';
import 'package:assistants/platform/notification_gate.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/notify_setting.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;
import 'offline_queue_test.dart' show CountingJobs;

class _ConfirmationPolls extends ApiClient {
  _ConfirmationPolls() : super(Endpoint(Uri.parse('https://bots.example.org/'), token: 'tok'), FakeServer());

  final pending = <Completer<List<Json>>>[];

  @override
  Future<List<Json>> confirmationsAll() {
    final poll = Completer<List<Json>>();
    pending.add(poll);
    return poll.future;
  }
}

UnreadChat unread(String bot, String chat, {int minute = 0, String preview = 'An answer.', String? name}) => UnreadChat(
    bot: bot,
    chat: chat,
    botName: name ?? (bot == 'coach' ? 'Coach' : 'News'),
    lastAnswer: DateTime.utc(2026, 12, 19, 7, minute),
    lastPreview: preview);

Future<(AnswerNotifier, FakeNotes, SharedPreferences)> notifier({Map<String, Object> prefs = const {}}) async {
  SharedPreferences.setMockInitialValues(prefs);
  final p = await SharedPreferences.getInstance();
  final notes = FakeNotes(permitted: true);
  return (AnswerNotifier(p, notes), notes, p);
}

void main() {
  group('what a notification says', () {
    test('the bot and how many, and nothing of the answer unless asked for', () {
      final two = [unread('coach', 'c2', minute: 5, preview: 'Run 5 km\ntoday.'), unread('coach', 'c1')];
      final quiet = noteFor(two, showText: false);
      expect([quiet.bot, quiet.title, quiet.text, quiet.chat], ['coach', 'Coach: 2 new answers', '', '']);
      // With the text: the newest answer's preview, on one line.
      expect(noteFor(two, showText: true).text, 'Run 5 km today.');
      final one = noteFor([unread('news', 'n1')], showText: false);
      // One chat: a tap opens it.
      expect([one.title, one.chat], ['News: 1 new answer', 'n1']);
      expect(noteFor([unread('x', 'c', preview: 'a' * 400)], showText: true).text.length, notePreviewLimit + 1);
    });
  });

  group('the check', () {
    test('one notification per bot with unread chats', () async {
      final (n, notes, _) = await notifier();
      final shown = await n.notify([unread('coach', 'c2', minute: 5), unread('news', 'n1', minute: 3), unread('coach', 'c1')]);
      expect(shown.map((s) => s.title), ['Coach: 2 new answers', 'News: 1 new answer']);
      expect(notes.shown.keys, ['coach', 'news']);
    });

    test('nothing is notified twice; a newer answer is news again', () async {
      final (n, notes, _) = await notifier();
      await n.notify([unread('coach', 'c1')]);
      expect(await n.notify([unread('coach', 'c1')]), isEmpty);
      expect(notes.shows, hasLength(1));
      // The same chat, answered again later.
      await n.notify([unread('coach', 'c1', minute: 30)]);
      expect(notes.shows, hasLength(2));
      // Another chat of the bot: the count covers both.
      final more = await n.notify([unread('coach', 'c2', minute: 40), unread('coach', 'c1', minute: 30)]);
      expect(more.single.title, 'Coach: 2 new answers');
    });

    test('the memory survives the process: a second notifier knows what was shown', () async {
      final (n, notes, prefs) = await notifier();
      await n.notify([unread('coach', 'c1')]);
      final again = AnswerNotifier(prefs, notes);
      expect(await again.notify([unread('coach', 'c1')]), isEmpty);
    });

    test('a bot whose chats were read elsewhere loses its notification', () async {
      final (n, notes, _) = await notifier();
      await n.notify([unread('coach', 'c1'), unread('news', 'n1')]);
      await n.notify([unread('news', 'n1')]);
      expect(notes.cancels, ['coach']);
      expect(notes.shown.keys, ['news']);
      // Read and then answered anew: news again, though the time of
      // the first answer was once notified.
      expect(await n.notify([unread('coach', 'c1', minute: 50), unread('news', 'n1')]), hasLength(1));
    });

    test('the text only with "Show message text in notifications"', () async {
      final (n, notes, prefs) = await notifier();
      await n.notify([unread('coach', 'c1', preview: 'Secret plan')]);
      expect(notes.shows.last.text, '');
      await prefs.setBool(notifyTextKey, true);
      await n.notify([unread('coach', 'c1', minute: 9, preview: 'Secret plan')]);
      expect(notes.shows.last.text, 'Secret plan');
    });

    test('reading a chat in the app clears a notification that was for it alone', () async {
      final (n, notes, _) = await notifier();
      await n.notify([unread('coach', 'c2', minute: 5), unread('coach', 'c1'), unread('news', 'n1')]);
      await n.chatRead('news', 'n1');
      expect(notes.cancels, ['news']);
      // Two chats: it goes with the second.
      await n.chatRead('coach', 'c1');
      expect(notes.shown.keys, ['coach']);
      await n.chatRead('coach', 'c2');
      expect(notes.shown, isEmpty);
      // A chat nobody was notified about changes nothing.
      await n.chatRead('coach', 'other');
      expect(notes.cancels, ['news', 'coach']);
    });

    test('reset forgets everything', () async {
      final (n, notes, _) = await notifier();
      await n.notify([unread('coach', 'c1')]);
      await n.reset();
      expect(notes.shown, isEmpty);
      expect(await n.notify([unread('coach', 'c1')]), hasLength(1));
    });
  });

  group('waiting browser questions', () {
    const waiting = <Json>[{'bot_id': 'coach', 'chat_id': 'c1'}];

    test('an old empty poll does not clear a question or its notification', () async {
      final api = _ConfirmationPolls();
      final platform = FakeNotes(permitted: true);
      final notes = ConfirmNotes(platform);
      addTearDown(notes.dispose);

      final poll = notes.checkAll(api);
      notes.follow('coach', 'c1', waiting: true);
      await notes.announce(const Bot(id: 'coach', name: 'Coach'), 'c1',
          const Confirmation(id: 'q1', kind: 'submit'), showText: false);
      api.pending.single.complete([]);

      expect(await poll, isTrue);
      expect(notes.chatWaits('coach', 'c1'), isTrue);
      expect(platform.shown.keys, [confirmTag('coach')]);
      expect(platform.cancels, isEmpty);
    });

    test('an old poll does not restore a question that the stream ended', () async {
      final api = _ConfirmationPolls();
      final notes = ConfirmNotes(FakeNotes());
      addTearDown(notes.dispose);

      notes.follow('coach', 'c1', waiting: true);
      final poll = notes.checkAll(api);
      notes.follow('coach', 'c1', waiting: false);
      api.pending.single.complete(waiting);

      expect(await poll, isTrue);
      expect(notes.chatWaits('coach', 'c1'), isFalse);
    });

    test('the newer of two overlapping polls wins', () async {
      final api = _ConfirmationPolls();
      final notes = ConfirmNotes(FakeNotes());
      addTearDown(notes.dispose);

      final old = notes.checkAll(api);
      final recent = notes.checkAll(api);
      api.pending.last.complete(waiting);
      expect(await recent, isTrue);
      api.pending.first.complete([]);

      expect(await old, isTrue);
      expect(notes.chatWaits('coach', 'c1'), isTrue);
    });

    test('every chat is one request, and an ended one clears its mark', () async {
      final fake = FakeServer()..info['api'] = 6;
      fake.addBot('coach', 'Coach');
      fake.addBot('news', 'News');
      final c1 = fake.addChat('coach', 'c1');
      final c2 = fake.addChat('news', 'n1');
      fake.ask(c1, {'id': 'q1', 'kind': 'submit', 'text': 'Send?', 'expires_at': '2026-12-20T10:02:00Z'});
      fake.ask(c2, {
        'id': 'q2',
        'kind': 'login',
        'text': 'Sign in?',
        'login': {'label': 'Gazette', 'origin': 'https://gazette.example', 'username': 'ada'},
        'expires_at': '2026-12-20T10:02:00Z',
      });
      final api = ApiClient(Endpoint(Uri.parse('https://bots.example.org/'), token: 'tok'), fake);
      final notes = ConfirmNotes(FakeNotes(permitted: true));
      expect(await notes.checkAll(api), isTrue);
      expect(notes.chatWaits('coach', 'c1'), isTrue);
      expect(notes.chatWaits('news', 'n1'), isTrue);
      expect(fake.requests.where((r) => r.$2.path == '/api/confirmations'), hasLength(1));
      fake.closeConfirm(c1, 'q1', 'no');
      expect(await notes.checkAll(api), isTrue);
      expect(notes.chatWaits('coach', 'c1'), isFalse);
      expect(notes.chatWaits('news', 'n1'), isTrue);
      notes.dispose();
    });

    test('an older level-6 server falls back to the per-chat route', () async {
      final fake = FakeServer()
        ..info['api'] = 6
        ..allConfirmationsRoute = false;
      fake.addBot('coach', 'Coach', running: 1);
      final c = fake.addChat('coach', 'c1')..running = true;
      fake.ask(c, {'id': 'q1', 'kind': 'submit', 'text': 'Send?', 'expires_at': '2026-12-20T10:02:00Z'});
      final api = ApiClient(Endpoint(Uri.parse('https://bots.example.org/'), token: 'tok'), fake);
      final notes = ConfirmNotes(FakeNotes(permitted: true));
      expect(await notes.checkAll(api), isFalse);
      await notes.checkBots(api, await api.bots());
      expect(notes.chatWaits('coach', 'c1'), isTrue);
      expect(fake.requests.map((r) => r.$2.path), contains('/api/bots/coach/chats/c1/confirmations'));
      notes.dispose();
    });
  });

  group('the background job', () {
    Future<(ApiClient, FakeServer)> server() async {
      final fake = FakeServer()..autoAnswer = false;
      fake.addBot('coach', 'Coach');
      final chat = fake.addChat('coach', 'c1', name: 'Plan');
      chat.entries.addAll([entry(0, user('Plan?')), entry(1, assistant('Run.'))]);
      chat
        ..unread = true
        ..lastAnswer = DateTime.utc(2026, 12, 19, 7);
      return (ApiClient(Endpoint(Uri.parse('https://bots.example.org/'), token: 'tok'), fake), fake);
    }

    test('asks GET /api/unread and notifies, once per interval', () async {
      final (api, fake) = await server();
      final (n, notes, _) = await notifier();
      final t0 = DateTime(2026, 12, 19, 9);
      final first = await checkAnswers(api, n, BackgroundRetry.hourly, now: t0);
      expect(first.single.title, 'Coach: 1 new answer');
      expect(first.single.chat, 'c1');
      int asked() => fake.requests.where((r) => r.$2.path == '/api/unread').length;
      expect(asked(), 1);
      // The job came again after 15 minutes (for the queue): not due.
      await checkAnswers(api, n, BackgroundRetry.hourly, now: t0.add(const Duration(minutes: 15)));
      expect(asked(), 1);
      await checkAnswers(api, n, BackgroundRetry.hourly, now: t0.add(const Duration(minutes: 58)));
      expect(asked(), 2);
      expect(notes.shows, hasLength(1));
    });

    test('does nothing while the setting is off or the app is on screen', () async {
      final (api, fake) = await server();
      final (n, notes, _) = await notifier();
      expect(await checkAnswers(api, n, BackgroundRetry.off), isEmpty);
      notes.inFront = true;
      expect(await checkAnswers(api, n, BackgroundRetry.hourly), isEmpty);
      expect(fake.requests, isEmpty);
      // Still unread when the app is closed: news at the next check.
      notes.inFront = false;
      expect(await checkAnswers(api, n, BackgroundRetry.hourly), hasLength(1));
    });

    test('runs at the shorter interval of what is switched on, and not at all for nothing', () {
      const off = BackgroundRetry.off, hourly = BackgroundRetry.hourly, quarter = BackgroundRetry.quarterHour;
      expect(jobInterval(queued: false, retry: hourly, notify: off), isNull);
      expect(jobInterval(queued: true, retry: off, notify: off), isNull);
      expect(jobInterval(queued: true, retry: hourly, notify: off), const Duration(hours: 1));
      // Nothing queued: the notification check alone decides.
      expect(jobInterval(queued: false, retry: quarter, notify: hourly), const Duration(hours: 1));
      expect(jobInterval(queued: true, retry: quarter, notify: hourly), const Duration(minutes: 15));
      expect(jobInterval(queued: true, retry: BackgroundRetry.sixHours, notify: hourly), const Duration(hours: 1));
    });

    test('the runner keeps the job in step with the notification setting', () async {
      final jobs = CountingJobs();
      var notify = BackgroundRetry.hourly;
      final queue = PendingQueue(MemoryQueueStore(), MemoryQueueFiles());
      final runner = QueueRunner(
          queue: queue, api: () => null, jobs: jobs, setting: () => BackgroundRetry.hourly, notify: () => notify);
      await Future<void>.delayed(Duration.zero);
      // Nothing queued, and still a job is asked for: the check wants it.
      expect((jobs.calls.last, jobs.notifyCalls.last), ((false, BackgroundRetry.hourly), BackgroundRetry.hourly));
      notify = BackgroundRetry.off;
      await runner.syncJob();
      expect(jobs.notifyCalls.last, BackgroundRetry.off);
      runner.dispose();
      queue.dispose();
    });

    test('the setting applies only where notifications are allowed', () {
      // Nothing chosen: hourly where no permission is needed or it was given.
      expect(effectiveNotify(null, allowed: true), BackgroundRetry.hourly);
      expect(effectiveNotify(null, allowed: false), BackgroundRetry.off);
      expect(effectiveNotify('sixHours', allowed: true), BackgroundRetry.sixHours);
      // Chosen, then forbidden in the system's settings.
      expect(effectiveNotify('sixHours', allowed: false), BackgroundRetry.off);
      expect(effectiveNotify('off', allowed: true), BackgroundRetry.off);
    });
  });

  group('Settings', () {
    Finder chip(String label) =>
        find.descendant(of: find.byType(NotifySetting), matching: find.widgetWithText(ChoiceChip, label));
    // scrollUntilVisible stops as soon as the lazy list has built a
    // row, which can still be below the screen: bring it in first.
    Future<void> press(WidgetTester tester, Finder target) async {
      await tester.ensureVisible(target);
      await frames(tester);
      await tapAndWait(tester, target);
    }

    bool selected(WidgetTester tester, String label) => tester.widget<ChoiceChip>(chip(label)).selected;

    Future<App> settings(WidgetTester tester, {required FakeGate gate, Map<String, Object> prefs = const {}}) async {
      final app = await pumpApp(tester, fake: FakeServer()..addBot('ada', 'Ada'), gate: gate, prefs: prefs);
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Show message text in notifications'), 300,
          scrollable: find.byType(Scrollable).first);
      return app;
    }

    testWidgets('nothing is asked at start; switching it on asks, and a yes keeps the choice', (tester) async {
      final gate = FakeGate(FakeNotes());
      final app = await settings(tester, gate: gate);
      expect(gate.asked, 0);
      // No permission yet: Off, whatever the default would be.
      expect(selected(tester, 'Off'), isTrue);
      expect(find.textContaining('Android may delay background work to save battery, so a notification'), findsOneWidget);
      await press(tester, chip('Hourly'));
      expect(gate.asked, 1);
      expect(selected(tester, 'Hourly'), isTrue);
      expect(app.container.read(notifySettingsProvider).every, BackgroundRetry.hourly);
      expect((await SharedPreferences.getInstance()).getString(notifyEveryKey), 'hourly');
      expect(find.text(notifyRefused), findsNothing);
    });

    testWidgets('a refusal puts it back to Off and says why', (tester) async {
      final gate = FakeGate(FakeNotes(), grants: false);
      final app = await settings(tester, gate: gate);
      await press(tester, chip('Every 15 min'));
      expect(gate.asked, 1);
      expect(selected(tester, 'Off'), isTrue);
      expect(find.text(notifyRefused), findsOneWidget);
      expect(app.container.read(notifySettingsProvider).every, BackgroundRetry.off);
    });

    testWidgets('where notifications are allowed already, the default is hourly and nothing is asked', (tester) async {
      final gate = FakeGate(FakeNotes(permitted: true));
      await settings(tester, gate: gate);
      expect(selected(tester, 'Hourly'), isTrue);
      await press(tester, chip('Every 6 hours'));
      expect(gate.asked, 0);
      expect(selected(tester, 'Every 6 hours'), isTrue);
    });

    testWidgets('"Show message text in notifications" is off until switched on', (tester) async {
      await settings(tester, gate: FakeGate(FakeNotes(permitted: true)));
      final tile = find.widgetWithText(SwitchListTile, 'Show message text in notifications');
      expect(tester.widget<SwitchListTile>(tile).value, isFalse);
      await press(tester, tile);
      expect(tester.widget<SwitchListTile>(tile).value, isTrue);
      expect((await SharedPreferences.getInstance()).getBool(notifyTextKey), isTrue);
    });

    testWidgets('Off clears what is on screen', (tester) async {
      final notes = FakeNotes(permitted: true);
      final app = await settings(tester, gate: FakeGate(notes));
      await app.container.read(answerNotifierProvider).notify([unread('ada', 'c1', name: 'Ada')]);
      expect(notes.shown, isNotEmpty);
      await press(tester, chip('Off'));
      expect(notes.shown, isEmpty);
    });
  });

  group('a tap', () {
    Future<App> withChats(WidgetTester tester, FakeGate gate) async {
      final fake = FakeServer()..autoAnswer = false;
      fake.addBot('ada', 'Ada');
      fake.addChat('ada', 'c1', name: 'Trip').entries.addAll([entry(0, user('Where to?')), entry(1, assistant('To Sofia.'))]);
      return pumpApp(tester, fake: fake, gate: gate);
    }

    testWidgets('on a notification for one chat opens that chat, and clears it', (tester) async {
      final notes = FakeNotes(permitted: true);
      final gate = FakeGate(notes);
      final app = await withChats(tester, gate);
      await app.container.read(answerNotifierProvider).notify([unread('ada', 'c1', name: 'Ada')]);
      gate.controller.add(const ChatTarget('ada', 'c1'));
      await frames(tester, 12);
      expect(richText('To Sofia.'), findsOneWidget);
      // The chat is on screen: its notification has done its work.
      expect(notes.shown, isEmpty);
    });

    testWidgets('on one for several chats opens the bot\'s chat list', (tester) async {
      final gate = FakeGate(FakeNotes(permitted: true));
      await withChats(tester, gate);
      gate.controller.add(const ChatTarget('ada', ''));
      await frames(tester, 12);
      expect(find.byType(Drawer), findsOneWidget);
      expect(find.text('Trip'), findsOneWidget);
    });

    testWidgets('that started the app opens its chat too', (tester) async {
      final gate = FakeGate(FakeNotes(permitted: true))..start = const ChatTarget('ada', 'c1');
      await withChats(tester, gate);
      await frames(tester, 12);
      expect(richText('To Sofia.'), findsOneWidget);
    });

    test('an intent without a bot is no target', () {
      expect(ChatTarget.decode({'chat': 'c1'}), isNull);
      expect(ChatTarget.decode({'bot': 'b'})!.chat, '');
      expect(ChatTarget.decode('junk'), isNull);
    });
  });
}
