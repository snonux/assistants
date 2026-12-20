/// What API level 7 added to scheduled tasks: a thinking level of its
/// own for a task (the editor's picker, the list). Absent is the bot's
/// level when a run starts; "off" is a level of its own.
library;

import 'package:assistants/models/schedule.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/ui/schedule_thinking.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';
import 'level5_schedules_test.dart' show openEdit;
import 'schedules_test.dart' show openTasks, start;

void main() {
  test('next runs and UTC history use the server offset on the run date', () {
    final winter = ScheduleList.fromJson({
      'timezone': 'Europe/Sofia',
      'now': '2026-01-01T10:00:00+02:00',
      'schedules': [
        {'next_run': '2026-07-01T11:00:00+03:00'},
      ],
    });
    expect(winter.when(winter.schedules.single.nextRun), 'Wed 1 Jul 11:00');

    final summer = ScheduleList.fromJson({'timezone': 'Europe/Sofia', 'now': '2026-07-01T10:00:00+03:00'});
    final history = ScheduleRuns.fromJson({
      'runs': [
        {'at': '2026-01-01T22:30:00Z'},
      ],
    });
    expect(summer.when(history.runs.single.at), 'Fri 2 Jan 00:30');
    expect(summer.when(DateTime.utc(2026, 12, 31, 9)), 'Thu 31 Dec 11:00');
  });

  test('an unknown server zone falls back to the offset in now', () {
    final list = ScheduleList.fromJson({'timezone': 'Unknown', 'now': '2026-01-01T10:00:00+05:30'});
    expect(list.when(DateTime.utc(2026, 7, 1, 8)), 'Wed 1 Jul 13:30');
  });

  test('one-time tasks must be ahead of the server clock in any phone zone', () {
    final list = ScheduleList.fromJson({'now': '2026-01-01T10:00:00+02:00'});
    String? problem(String time) => ScheduleRule(kind: RuleKind.once, at: '2026-01-01T$time').problem(now: list.clockNow);

    expect(problem('11:00'), isNull);
    expect(problem('10:00'), 'That time is already past.');
    expect(problem('09:59'), 'That time is already past.');
  });

  testWidgets('deep research toggles the command without changing thinking', (tester) async {
    final app = await start(tester, api: 7, setup: (f) {
      f.addSchedule('ada', 's1', title: 'News', prompt: 'Headlines?')['thinking'] = 'high';
    });
    await openTasks(tester);
    await openEdit(tester);
    await tapAndWait(tester, find.widgetWithText(SwitchListTile, 'Deep research'));
    await tapAndWait(tester, find.text('Save'));
    expect(app.fake.scheduleWrites.single['prompt'], '/deepresearch Headlines?');
    expect(app.fake.scheduleWrites.single.containsKey('thinking'), isFalse);
    await frames(tester);
    await openEdit(tester);
    await tapAndWait(tester, find.widgetWithText(SwitchListTile, 'Deep research'));
    await tapAndWait(tester, find.text('Save'));
    expect(app.fake.scheduleWrites.last['prompt'], 'Headlines?');
  });

  group('the thinking level in JSON', () {
    test('absent is the bot\'s default; a set one is read, including off', () {
      expect(Schedule.fromJson({'id': 's'}).thinking, '');
      expect(Schedule.fromJson({'id': 's', 'thinking': 'off'}).thinking, 'off');
      expect(Schedule.fromJson({'id': 's', 'thinking': 'high'}).thinking, 'high');
      expect(Schedule.fromJson({'id': 's', 'thinking': 'off'}).toFields().containsKey('thinking'), isFalse);
    });

    test('level7 of the server', () {
      expect(ServerInfo.fromJson({'api': 7}).level7, isTrue);
      expect(ServerInfo.fromJson({'api': 6}).level7, isFalse);
    });
  });

  group('the thinking picker of the editor', () {
    testWidgets('a new task: the bot\'s default is first and chosen, and no thinking is sent', (tester) async {
      final app = await start(tester, api: 7);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      expect(find.textContaining('Bot\'s default'), findsWidgets);
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single.containsKey('thinking'), isFalse);
    });

    testWidgets('a new task with off sends it, and the list shows it', (tester) async {
      final app = await start(tester, api: 7, setup: (f) => f.addSchedule('ada', 's0', title: 'Plain'));
      await openTasks(tester);
      expect(find.textContaining('Thinking:'), findsNothing);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      await tapAndWait(tester, find.byType(TaskThinkingField));
      await tapAndWait(tester, find.text('Off (fastest)'));
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single['thinking'], 'off');
      await frames(tester);
      expect(find.text('Thinking: Off (fastest)'), findsOneWidget);
    });

    testWidgets('an edit sends thinking only when it changed; the default is ""', (tester) async {
      final app = await start(tester, api: 7, setup: (f) {
        f.addSchedule('ada', 's1', title: 'News', prompt: 'Headlines?')['thinking'] = 'off';
      });
      await openTasks(tester);
      expect(find.text('Thinking: Off (fastest)'), findsOneWidget);
      await openEdit(tester);
      await tester.enterText(find.widgetWithText(TextField, 'Title (optional)'), 'Morning news');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single.containsKey('thinking'), isFalse);
      await frames(tester);
      await openEdit(tester);
      await tapAndWait(tester, find.byType(TaskThinkingField));
      await tapAndWait(tester, find.descendant(of: find.byType(BottomSheet), matching: find.textContaining('Bot\'s default')));
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.last['thinking'], '');
    });

    testWidgets('a level 6 server: the picker is off, says why, and nothing is sent', (tester) async {
      final app = await start(tester, api: 6);
      await openTasks(tester);
      await tapAndWait(tester, find.byTooltip('New scheduled task'));
      expect(find.text(taskThinkingTooOld), findsOneWidget);
      await tester.enterText(find.widgetWithText(TextField, 'Prompt'), 'Ping');
      await tapAndWait(tester, find.text('Save'));
      expect(app.fake.scheduleWrites.single.containsKey('thinking'), isFalse);
    });
  });
}
