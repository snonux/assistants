/// Scheduled tasks on the fake server: the list (per bot and for all
/// bots), its switch and menu, the editor with the rule builder, and
/// the marks of a chat a run made.
library;

import 'package:assistants/models/schedule.dart';
import 'package:assistants/ui/chat/branching.dart';
import 'package:assistants/ui/schedule_editor.dart';
import 'package:assistants/ui/schedules_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, user;

/// Ada with a chat, on a level 3 server unless [api] says otherwise.
Future<App> start(WidgetTester tester, {int api = 3, void Function(FakeServer)? setup}) async {
  final fake = FakeServer()..autoAnswer = false;
  fake.info['api'] = api;
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addBot('bob', 'Bob');
  fake.addChat('ada', 'c1', name: 'Trip').entries.addAll([entry(0, user('Hi')), entry(1, assistant('Hello.'))]);
  setup?.call(fake);
  final app = await pumpApp(tester, fake: fake);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

/// The bot's menu → "Scheduled tasks".
Future<void> openTasks(WidgetTester tester) async {
  await tapAndWait(tester, find.byTooltip('More'));
  await tapAndWait(tester, find.text('Scheduled tasks'));
}

void main() {
  group('the list', () {
    testWidgets('shows title, the server\'s summary, the next run in its zone and the last run', (tester) async {
      await start(tester, setup: (f) {
        f.addSchedule('ada', 's1', title: 'Morning news')['last_run'] = {'at': '2026-12-19T05:30:02Z', 'status': 'ok', 'chat': 'c1'};
        f.addSchedule('bob', 's2', title: 'Bob\'s own');
      });
      await openTasks(tester);
      expect(find.text('Ada\'s scheduled tasks'), findsOneWidget);
      expect(find.text('Morning news'), findsOneWidget);
      expect(find.text('Daily at 07:30'), findsOneWidget);
      expect(find.text('Next: Sun 20 Dec 07:30'), findsOneWidget);
      expect(find.textContaining('Times are in Europe/Sofia'), findsOneWidget);
      expect(find.textContaining('Last run: ok', findRichText: true), findsOneWidget);
      // Only this bot's.
      expect(find.text('Bob\'s own'), findsNothing);
      expect(tester.widget<Switch>(find.byType(Switch)).value, isTrue);
    });

    testWidgets('a tap on the last run opens its chat; a deleted one is said', (tester) async {
      final app = await start(tester, setup: (f) {
        f.addSchedule('ada', 's1', title: 'News')['last_run'] = {'at': '2026-12-19T05:30:02Z', 'status': 'ok', 'chat': 'gone'};
      });
      await openTasks(tester);
      await tapAndWait(tester, find.textContaining('Open chat', findRichText: true));
      expect(find.text('That chat was deleted.'), findsOneWidget);
      app.fake.schedules.single['last_run'] = {'at': '2026-12-19T05:30:02Z', 'status': 'ok', 'chat': 'c1'};
      await tester.drag(find.byType(ListView).last, const Offset(0, 400));
      await frames(tester, 30);
      await tapAndWait(tester, find.textContaining('Open chat', findRichText: true));
      expect(richText('Hello.'), findsOneWidget);
    });

    testWidgets('the switch turns a task off and on', (tester) async {
      final app = await start(tester, setup: (f) => f.addSchedule('ada', 's1', title: 'News'));
      await openTasks(tester);
      await tapAndWait(tester, find.byType(Switch));
      expect(app.fake.scheduleWrites.single, {'enabled': false});
      expect(find.text('Off'), findsOneWidget);
      await tapAndWait(tester, find.byType(Switch));
      expect(app.fake.scheduleWrites.last, {'enabled': true});
    });

    testWidgets('why the server switched one off, and a failed run\'s reason', (tester) async {
      await start(tester, setup: (f) {
        f.addSchedule('ada', 's1', title: 'Flaky')
          ..['enabled'] = false
          ..['disabled_by'] = 'failures'
          ..remove('next_run')
          ..['last_run'] = {'at': '2026-12-19T05:30:02Z', 'status': 'timeout', 'error': 'No answer within 15 minutes.'};
        f.addSchedule('ada', 's2', title: 'One time', rule: {'kind': 'once', 'at': '2026-12-01T10:00:00+02:00'})
          ..['enabled'] = false
          ..['disabled_by'] = 'done'
          ..remove('next_run')
          ..['last_run'] = {'at': '2026-12-01T08:00:02Z', 'status': 'ok'};
      });
      await openTasks(tester);
      expect(find.text('Off. Switched off after three failed runs in a row.'), findsOneWidget);
      expect(find.textContaining('Last run: timed out', findRichText: true), findsOneWidget);
      expect(find.textContaining('No answer within 15 minutes.', findRichText: true), findsOneWidget);
      expect(find.text('Off. It has run.'), findsOneWidget);
    });

    testWidgets('a run in flight can be watched in its chat', (tester) async {
      final app = await start(tester, setup: (f) {
        f.addChat('ada', 'r1', name: 'News run').entries.add(entry(0, user('What is new?')));
        f.addSchedule('ada', 's1', title: 'News')
          ..['running'] = true
          ..['running_chat'] = 'r1';
      });
      await openTasks(tester);
      await tapAndWait(tester, find.textContaining('Watch it work'));
      expect(app.fake.sockets.last.chat.id, 'r1');
    });

    testWidgets('Run now follows the run until it is over', (tester) async {
      final app = await start(tester, setup: (f) => f.addSchedule('ada', 's1', title: 'News'));
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Run now'));
      expect(find.text('Running now…'), findsOneWidget);
      // Still running after a poll.
      await tester.pump(schedulePoll);
      await frames(tester, 2);
      expect(find.text('Running now…'), findsOneWidget);
      app.fake.finishRun('s1', chat: 'c1');
      await tester.pump(schedulePoll);
      await frames(tester, 2);
      expect(find.text('Running now…'), findsNothing);
      expect(find.textContaining('Last run: ok', findRichText: true), findsOneWidget);
      // And no more polling once nothing runs.
      int lists() => app.fake.requests.where((r) => r.$2.path.endsWith('/schedules')).length;
      final asked = lists();
      await tester.pump(schedulePoll * 3);
      expect(lists(), asked);
    });

    testWidgets('Delete asks first', (tester) async {
      final app = await start(tester, setup: (f) => f.addSchedule('ada', 's1', title: 'News'));
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Delete'));
      expect(find.text('Delete this scheduled task?'), findsOneWidget);
      await tapAndWait(tester, find.text('Cancel'));
      expect(app.fake.schedules, hasLength(1));
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Delete'));
      await tapAndWait(tester, find.widgetWithText(FilledButton, 'Delete'));
      expect(app.fake.schedules, isEmpty);
      expect(find.textContaining('No scheduled tasks yet'), findsOneWidget);
    });

    testWidgets('Settings lists the tasks of all bots, each with its bot', (tester) async {
      final fake = FakeServer()..info['api'] = 3;
      fake.addBot('ada', 'Ada');
      fake.addBot('bob', 'Bob');
      fake.addSchedule('ada', 's1', title: 'News');
      fake.addSchedule('bob', 's2', title: 'Workout');
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Scheduled tasks'), 300, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.text('Scheduled tasks'));
      expect(find.text('Ada · Daily at 07:30'), findsOneWidget);
      expect(find.text('Bob · Daily at 07:30'), findsOneWidget);
      // A new one asks for the bot first.
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      expect(find.text('A task for which bot?'), findsOneWidget);
      await tapAndWait(tester, find.text('Bob').last);
      expect(find.textContaining('Bob is asked this'), findsOneWidget);
    });

    testWidgets('a level 2 server has no scheduled tasks anywhere', (tester) async {
      await start(tester, api: 2);
      await tapAndWait(tester, find.byTooltip('More'));
      expect(find.text('Scheduled tasks'), findsNothing);
      expect(find.text('Memory'), findsOneWidget);
    });
  });

  group('the editor', () {
    testWidgets('a new task: title, prompt, weekdays with day chips, keep', (tester) async {
      final app = await start(tester);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      // Saving without a prompt says what is missing, and asks nobody.
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('Write what the bot should be asked.'), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Title (optional)'), 'Weekend plan');
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'What is on this weekend?');
      await tester.scrollUntilVisible(find.widgetWithText(ChoiceChip, 'Weekdays'), 200, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.widgetWithText(ChoiceChip, 'Weekdays'));
      // Monday to Friday are on: leave Friday, add Saturday.
      for (final day in ['Mon', 'Tue', 'Wed', 'Thu', 'Sat']) {
        await tester.scrollUntilVisible(find.widgetWithText(FilterChip, day), 200, scrollable: find.byType(Scrollable).first);
        await tapAndWait(tester, find.widgetWithText(FilterChip, day));
      }
      expect(find.textContaining('Clock times are in Europe/Sofia'), findsOneWidget);
      await tester.scrollUntilVisible(find.widgetWithText(TextField, 'Result chats to keep'), 200, scrollable: find.byType(Scrollable).first);
      await tester.enterText(find.widgetWithText(TextField, 'Result chats to keep'), '5');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single, {
        'title': 'Weekend plan',
        'prompt': 'What is on this weekend?',
        'rule': {'kind': 'weekdays', 'time': '07:30', 'days': ['fri', 'sat']},
        'keep': 5,
      });
      // Back on the list, with the new task.
      await frames(tester);
      expect(find.widgetWithText(ScheduleTile, 'Weekend plan'), findsOneWidget);
    });

    testWidgets('every N hours, and what the server refuses is shown as it says it', (tester) async {
      final app = await start(tester);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tester.scrollUntilVisible(find.widgetWithText(ChoiceChip, 'Every N hours'), 200, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.widgetWithText(ChoiceChip, 'Every N hours'));
      final hours = find.descendant(of: find.byType(RuleBuilder), matching: find.byType(TextField));
      await tester.enterText(hours, '0');
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('Every 1 to 744 hours.'), findsOneWidget);
      await tester.enterText(hours, '12');
      app.fake.scheduleError = (400, 'This bot has 20 schedules already. Delete one first.');
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('This bot has 20 schedules already. Delete one first.'), findsOneWidget);
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single['rule'], {'kind': 'hours', 'hours': 12});
    });

    testWidgets('once needs a date and a time, picked from the server\'s today', (tester) async {
      await start(tester);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tester.scrollUntilVisible(find.widgetWithText(ChoiceChip, 'Once'), 200, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.widgetWithText(ChoiceChip, 'Once'));
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('Pick a date and a time.'), findsOneWidget);
      await tester.scrollUntilVisible(find.text('Pick a date'), 200, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.text('Pick a date'));
      // The server's clock says 19 December 2026 (the fake's `now`).
      expect(find.text('December 2026'), findsOneWidget);
      await tapAndWait(tester, find.text('24'));
      await tapAndWait(tester, find.text('OK'));
      expect(find.text('24 Dec 2026'), findsOneWidget);
      // The time starts an hour from the server's now.
      expect(find.text('09:12'), findsOneWidget);
    });

    testWidgets('renaming a completed one-time task leaves its rule and switch alone', (tester) async {
      final app = await start(tester, setup: (f) {
        f.addSchedule('ada', 's1', title: 'News', rule: {'kind': 'once', 'at': '2026-12-18T10:00:00+02:00'})
          ..['enabled'] = false
          ..['disabled_by'] = 'done'
          ..remove('next_run')
          ..['last_run'] = {'at': '2026-12-18T08:00:02Z', 'status': 'ok'};
      });
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Edit'));
      await tester.enterText(find.widgetWithText(TextField, 'Title (optional)'), 'Yesterday');
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('That time is already past.'), findsNothing);
      expect(app.fake.scheduleWrites.single, {'title': 'Yesterday', 'prompt': 'p', 'keep': 30});
    });

    for (final editing in [false, true]) {
      testWidgets('a ${editing ? 'changed' : 'new'} one-time task cannot be scheduled in the past', (tester) async {
        final app = await start(tester, setup: (f) {
          if (editing) f.addSchedule('ada', 's1', rule: {'kind': 'once', 'at': '2026-12-20T10:00:00+02:00'});
        });
        await openTasks(tester);
        if (editing) {
          await tapAndWait(tester, find.byTooltip('Task actions'));
          await tapAndWait(tester, find.text('Edit'));
        } else {
          await tapAndWait(tester, find.byTooltip('New scheduled task'));
          await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
        }
        tester.widget<RuleBuilder>(find.byType(RuleBuilder)).onChanged(
              const ScheduleRule(kind: RuleKind.once, at: '2026-12-19T08:00'),
            );
        await tester.pump();
        await tapAndWait(tester, find.text('Save'));
        expect(find.text('That time is already past.'), findsOneWidget);
        expect(app.fake.scheduleWrites, isEmpty);
      });
    }

    testWidgets('an edit sends the rule only when it changed', (tester) async {
      final app = await start(tester, setup: (f) => f.addSchedule('ada', 's1', title: 'News', prompt: 'Headlines?'));
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Edit'));
      expect(find.text('Edit scheduled task'), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Title (optional)'), 'Morning news');
      await tapAndWait(tester, find.text('Save'));
      // No rule: the next run stays where it was planned.
      expect(app.fake.scheduleWrites.single, {'title': 'Morning news', 'prompt': 'Headlines?', 'keep': 30});
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Edit'));
      await tester.scrollUntilVisible(find.widgetWithText(ChoiceChip, 'Every N hours'), 200, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.widgetWithText(ChoiceChip, 'Every N hours'));
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.last['rule'], {'kind': 'hours', 'hours': 6});
    });
  });

  group('a chat a run made', () {
    Future<App> scheduled(WidgetTester tester, {int api = 3, bool task = true}) => start(tester, api: api, setup: (f) {
          if (task) f.addSchedule('ada', 's1', title: 'Morning news');
          f.chat('ada', 'c1')!.scheduledBy = 's1';
        });

    testWidgets('says "From the scheduled task …" and has a clock in the chat list', (tester) async {
      await scheduled(tester);
      expect(find.byType(ScheduledLine), findsOneWidget);
      expect(find.textContaining('From the scheduled task Morning news', findRichText: true), findsOneWidget);
      await tapAndWait(tester, find.byTooltip('Chats'));
      expect(find.descendant(of: find.byType(Drawer), matching: find.byIcon(Icons.schedule)), findsOneWidget);
    });

    testWidgets('a task that is gone leaves the line without a name', (tester) async {
      await scheduled(tester, task: false);
      expect(find.textContaining('From a scheduled task', findRichText: true), findsOneWidget);
    });

    testWidgets('a level 2 server shows no line', (tester) async {
      await scheduled(tester, api: 2);
      expect(find.byType(ScheduledLine), findsNothing);
    });
  });

  test('weekday chips are in the week\'s order', () => expect(weekdayLabels.first, 'Mon'));
}
