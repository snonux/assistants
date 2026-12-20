/// What API level 5 added to scheduled tasks: a model of its own for a
/// task (the editor's picker, the list), `/tasks` in a chat with the
/// switch between this bot and all bots, and the past runs of a task.
library;

import 'package:assistants/models/schedule.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/ui/chat/command_suggestions.dart';
import 'package:assistants/ui/model_picker.dart';
import 'package:assistants/ui/schedule_model.dart';
import 'package:assistants/ui/schedule_runs.dart';
import 'package:assistants/ui/schedules_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';
import 'schedules_test.dart' show openTasks, start;

Future<void> openEdit(WidgetTester tester) async {
  await tapAndWait(tester, find.byTooltip('Task actions'));
  await tapAndWait(tester, find.text('Edit'));
}

/// The requests that reached the bot as a message.
Iterable<String> sent(App app) => app.fake.prompts.map((p) => '${p['text']}');

void main() {
  group('the model in JSON', () {
    test('absent is the bot\'s default; a set one is read, with the run\'s fields', () {
      expect(Schedule.fromJson({'id': 's'}).model, '');
      final s = Schedule.fromJson({
        'id': 's',
        'model': 'ollama-cloud/text-model',
        'last_run': {
          'at': '2026-12-19T05:30:02Z',
          'finished': '2026-12-19T05:30:43Z',
          'status': 'ok',
          'model': 'ollama-cloud/text-model',
          'chat': 'c1'
        },
      });
      expect(s.model, 'ollama-cloud/text-model');
      expect(s.lastRun!.model, 'ollama-cloud/text-model');
      expect(s.lastRun!.duration, const Duration(seconds: 41));
      // The model is the editor's to send, not part of every write.
      expect(s.toFields().containsKey('model'), isFalse);
    });

    test('a run of the history: chat_deleted, no finished, the failure sentence', () {
      final runs = ScheduleRuns.fromJson({
        'runs': [
          {'at': '2026-12-19T05:30:02Z', 'status': 'ok', 'chat_deleted': true},
          {'at': '2026-12-18T05:30:02Z', 'status': 'failed', 'error': 'The model x/y cannot be used.'},
        ],
        'max': 50,
      });
      expect(runs.max, 50);
      expect(runs.runs.first.chatDeleted, isTrue);
      expect(runs.runs.first.chat, '');
      expect(runs.runs.first.duration, isNull);
      expect(runs.runs.last.outcome, 'failed: The model x/y cannot be used.');
    });

    test('durations in words', () {
      expect(durationLabel(const Duration(seconds: 41)), '41 s');
      expect(durationLabel(const Duration(seconds: 125)), '2 min 5 s');
      expect(durationLabel(const Duration(minutes: 3)), '3 min');
      expect(durationLabel(const Duration(minutes: 63)), '1 h 3 min');
    });

    test('level5 of the server', () {
      expect(ServerInfo.fromJson({'api': 5}).level5, isTrue);
      expect(ServerInfo.fromJson({'api': 4}).level5, isFalse);
    });
  });

  group('the model picker of the editor', () {
    testWidgets('a new task: "Bot\'s default (currently …)" is first and chosen, and no model is sent', (tester) async {
      final app = await start(tester, api: 5);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      expect(find.text('Bot\'s default (currently Vision Model)'), findsOneWidget);
      await tapAndWait(tester, find.byType(TaskModelField));
      final tiles = tester.widgetList<ListTile>(find.descendant(of: find.byType(BottomSheet), matching: find.byType(ListTile))).toList();
      expect((tiles.first.title! as Text).data, 'Bot\'s default (currently Vision Model)');
      expect(tiles.first.selected, isTrue);
      expect(tiles.skip(1).any((t) => t.selected), isFalse);
      // The unavailable one is listed, greyed, with its reason.
      final router = find.widgetWithText(ModelTile, 'Router X');
      await tester.scrollUntilVisible(router, 200, scrollable: find.descendant(of: find.byType(BottomSheet), matching: find.byType(Scrollable)).first);
      expect(find.textContaining('no OpenRouter key'), findsOneWidget);
      expect(tester.widget<ListTile>(find.descendant(of: router, matching: find.byType(ListTile))).enabled, isFalse);
      await tapAndWait(tester, router);
      expect(find.byType(BottomSheet), findsOneWidget, reason: 'an unavailable model cannot be picked');
      await tapAndWait(tester, find.textContaining('Bot\'s default').last);
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single.containsKey('model'), isFalse);
    });

    testWidgets('a new task with a model sends it, and the list shows it', (tester) async {
      final app = await start(tester, api: 5, setup: (f) => f.addSchedule('ada', 's0', title: 'Plain'));
      await openTasks(tester);
      // A task without a model of its own does not mention one.
      expect(find.textContaining('Model:'), findsNothing);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      await tapAndWait(tester, find.byType(TaskModelField));
      await tapAndWait(tester, find.widgetWithText(ModelTile, 'Text Model'));
      expect(find.descendant(of: find.byType(TaskModelField), matching: find.text('Text Model')), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single['model'], 'ollama-cloud/text-model');
      await frames(tester);
      expect(find.text('Model: Text Model'), findsOneWidget);
    });

    testWidgets('the default follows the bot the task is for', (tester) async {
      final fake = FakeServer()..info['api'] = 5;
      fake.addBot('ada', 'Ada');
      fake.addBot('bob', 'Bob')['model'] = 'ollama-cloud/text-model';
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Scheduled tasks'), 300, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.text('Scheduled tasks'));
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      await tapAndWait(tester, find.text('Bob').last);
      expect(find.text('Bot\'s default (currently Text Model)'), findsOneWidget);
    });

    testWidgets('an edit sends the model only when it changed; the default is ""', (tester) async {
      final app = await start(tester, api: 5, setup: (f) {
        f.addSchedule('ada', 's1', title: 'News', prompt: 'Headlines?')['model'] = 'ollama-cloud/text-model';
      });
      await openTasks(tester);
      await openEdit(tester);
      expect(find.descendant(of: find.byType(TaskModelField), matching: find.text('Text Model')), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Title (optional)'), 'Morning news');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single, {'title': 'Morning news', 'prompt': 'Headlines?', 'keep': 30});
      await frames(tester);
      await openEdit(tester);
      await tapAndWait(tester, find.byType(TaskModelField));
      expect(tester.widget<ModelTile>(find.widgetWithText(ModelTile, 'Text Model')).selected, isTrue);
      await tapAndWait(tester, find.descendant(of: find.byType(BottomSheet), matching: find.textContaining('Bot\'s default')));
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.last['model'], '');
      await frames(tester);
      await openEdit(tester);
      await tapAndWait(tester, find.byType(TaskModelField));
      await tapAndWait(tester, find.widgetWithText(ModelTile, 'Slow Sim'));
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.last['model'], 'mac-studio-sim/slow');
    });

    testWidgets('a model the server lost stays shown and chosen, and is not lost on save', (tester) async {
      final app = await start(tester, api: 5, setup: (f) {
        f.addSchedule('ada', 's1', title: 'News', prompt: 'Headlines?')['model'] = 'gone/model';
      });
      await openTasks(tester);
      expect(find.text('Model: gone/model'), findsOneWidget);
      await openEdit(tester);
      expect(find.text('gone/model (not available)'), findsOneWidget);
      await tapAndWait(tester, find.byType(TaskModelField));
      final lost = find.descendant(of: find.byType(BottomSheet), matching: find.widgetWithText(ListTile, 'gone/model (not available)'));
      expect(tester.widget<ListTile>(lost).selected, isTrue);
      await tapAndWait(tester, lost);
      await tapAndWait(tester, find.text('Save'));
      // Unchanged: not sent, so the server keeps what it has.
      expect(app.fake.scheduleWrites.single.containsKey('model'), isFalse);
      expect(app.fake.schedules.single['model'], 'gone/model');
    });

    testWidgets('a level 4 server: the picker is off, says why, and nothing is sent', (tester) async {
      final app = await start(tester, api: 4);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      expect(find.text(taskModelTooOld), findsOneWidget);
      final tile = find.descendant(of: find.byType(TaskModelField), matching: find.byType(ListTile));
      expect(tester.widget<ListTile>(tile).enabled, isFalse);
      await tapAndWait(tester, find.byType(TaskModelField));
      expect(find.byType(BottomSheet), findsNothing);
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single.containsKey('model'), isFalse);
    });
  });

  group('/tasks', () {
    Future<App> withTasks(WidgetTester tester, {int api = 5}) => start(tester, api: api, setup: (f) {
          f.addSchedule('ada', 's1', title: 'Ada\'s news');
          f.addSchedule('bob', 's2', title: 'Bob\'s workout');
        });

    bool all(WidgetTester tester) =>
        tester.widget<SegmentedButton<bool>>(find.byType(SegmentedButton<bool>)).selected.single;

    for (final command in ['/tasks', '/scheduled', '/cron']) {
      testWidgets('$command opens this bot\'s tasks and is not sent to the bot', (tester) async {
        final app = await withTasks(tester);
        await sendMessage(tester, command);
        expect(find.byType(SchedulesScreen), findsOneWidget);
        expect(find.text('Ada\'s scheduled tasks'), findsOneWidget);
        expect(all(tester), isFalse);
        expect(find.text('Ada\'s news'), findsOneWidget);
        expect(find.text('Bob\'s workout'), findsNothing);
        expect(sent(app), isEmpty);
      });
    }

    testWidgets('/tasks all opens the tasks of all bots; the switch leads back', (tester) async {
      final app = await withTasks(tester);
      await sendMessage(tester, '/tasks all');
      expect(all(tester), isTrue);
      expect(find.text('Scheduled tasks'), findsOneWidget);
      expect(find.text('Ada · Daily at 07:30'), findsOneWidget);
      expect(find.text('Bob · Daily at 07:30'), findsOneWidget);
      await tapAndWait(tester, find.text('This bot'));
      expect(find.text('Bob\'s workout'), findsNothing);
      expect(find.text('Ada\'s news'), findsOneWidget);
      await tapAndWait(tester, find.text('All bots'));
      expect(find.text('Bob\'s workout'), findsOneWidget);
      expect(sent(app), isEmpty);
    });

    testWidgets('from Settings there is one list and no switch', (tester) async {
      final fake = FakeServer()..info['api'] = 5;
      fake.addBot('ada', 'Ada');
      await pumpApp(tester, fake: fake);
      await tapAndWait(tester, find.byTooltip('Settings'));
      await tester.scrollUntilVisible(find.text('Scheduled tasks'), 300, scrollable: find.byType(Scrollable).first);
      await tapAndWait(tester, find.text('Scheduled tasks'));
      expect(find.byType(SegmentedButton<bool>), findsNothing);
    });

    testWidgets('/tasks is in the completion, on a server that has tasks', (tester) async {
      await withTasks(tester);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), '/ta');
      await frames(tester);
      expect(find.text('/tasks [all]'), findsOneWidget);
    });

    testWidgets('a level 2 server: offered with the reason, said why, and still not sent', (tester) async {
      final app = await withTasks(tester, api: 2);
      await tester.enterText(find.widgetWithText(TextField, 'Message'), '/ta');
      await frames(tester);
      // Listed with the reason, not hidden: a command that is silently
      // not there looks like a typo.
      expect(find.text('/tasks [all]'), findsOneWidget);
      expect(find.textContaining('Unavailable: The server is too old for this (it needs assistants 0.4.1'), findsOneWidget);
      await sendMessage(tester, '/tasks');
      expect(find.byType(SchedulesScreen), findsNothing);
      expect(find.text('The server is too old for this (it needs assistants 0.4.1 or newer).'), findsOneWidget);
      expect(sent(app), isEmpty);
    });

    test('only the three names, alone or with "all"', () {
      expect(tasksCommand('/tasks'), isFalse);
      expect(tasksCommand('/cron  all'), isTrue);
      expect(tasksCommand('/tasks tomorrow'), isNull);
      expect(tasksCommand('/tasksfoo'), isNull);
      // Listed on every server; one that is too old says so in the row
      // instead of hiding the command.
      expect(withLocal(const []).where((c) => c.name == 'tasks'), hasLength(1));
      final old = withLocal(const [], info: const ServerInfo(api: 2)).singleWhere((c) => c.name == 'tasks');
      expect(old.description, startsWith('Unavailable: The server is too old'));
    });
  });

  group('past runs', () {
    Future<App> withRuns(WidgetTester tester, {int api = 5}) => start(tester, api: api, setup: (f) {
          f.addSchedule('ada', 's1', title: 'News');
          f.scheduleRuns['s1'] = [
            {
              'at': '2026-12-19T05:30:02Z',
              'finished': '2026-12-19T05:32:07Z',
              'status': 'ok',
              'model': 'ollama-cloud/text-model',
              'chat': 'c1'
            },
            {
              'at': '2026-12-18T05:30:02Z',
              'finished': '2026-12-18T05:30:02Z',
              'status': 'failed',
              'error': 'The model x/y this task is set to cannot be used.'
            },
            {
              'at': '2026-12-17T05:30:02Z',
              'finished': '2026-12-17T05:30:43Z',
              'status': 'ok',
              'model': 'ollama-cloud/vision-model',
              'chat_deleted': true
            },
          ];
        });

    Future<void> openRuns(WidgetTester tester) async {
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      await tapAndWait(tester, find.text('Past runs'));
    }

    testWidgets('time, duration, result, model; a deleted chat has no link', (tester) async {
      await withRuns(tester);
      await openRuns(tester);
      expect(find.byType(ScheduleRunsScreen), findsOneWidget);
      expect(find.byType(RunTile), findsNWidgets(3));
      expect(find.text('Sat 19 Dec 07:30 · 2 min 5 s'), findsOneWidget);
      expect(find.text('Model: Text Model'), findsOneWidget);
      expect(find.text('failed: The model x/y this task is set to cannot be used.'), findsOneWidget);
      expect(find.text('Thu 17 Dec 07:30 · 41 s'), findsOneWidget);
      expect(find.text('chat deleted'), findsOneWidget);
      // One link: the run whose chat is there.
      expect(find.text('Open chat'), findsOneWidget);
      final deleted = find.ancestor(of: find.text('chat deleted'), matching: find.byType(RunTile));
      expect(find.descendant(of: deleted, matching: find.text('Open chat')), findsNothing);
    });

    testWidgets('"Open chat" opens the chat the run made', (tester) async {
      await withRuns(tester);
      await openRuns(tester);
      await tapAndWait(tester, find.text('Open chat'));
      expect(richText('Hello.'), findsOneWidget);
    });

    testWidgets('a task that never ran says so', (tester) async {
      await start(tester, api: 5, setup: (f) => f.addSchedule('ada', 's1', title: 'News'));
      await openRuns(tester);
      expect(find.text('It has not run yet.'), findsOneWidget);
    });

    testWidgets('a level 4 server keeps no history: not offered', (tester) async {
      final app = await withRuns(tester, api: 4);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('Task actions'));
      expect(find.text('Past runs'), findsNothing);
      expect(find.text('Edit'), findsOneWidget);
      expect(app.fake.requests.where((r) => r.$2.path.endsWith('/runs')), isEmpty);
    });
  });
}
