/// What API level 3 added, without widgets: the JSON as the app reads
/// it, schedule rules, the words for the new tools, the files a bot
/// wrote, the pictures in the usage line.
library;

import 'package:assistants/chat/messages.dart';
import 'package:assistants/chat/phase.dart';
import 'package:assistants/chat/tool_labels.dart';
import 'package:assistants/chat/transcript.dart';
import 'package:assistants/chat/view.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/models/chat.dart';
import 'package:assistants/models/json.dart';
import 'package:assistants/models/schedule.dart';
import 'package:assistants/models/server_info.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/ui/budget_line.dart';
import 'package:flutter_test/flutter_test.dart';

import 'transcript_test.dart' show assistantWithCall;

Json wrote(String id, String path, {bool error = false}) => {
      'role': 'toolResult',
      'toolCallId': id,
      'toolName': 'write',
      'isError': error,
      'content': [
        {'type': 'text', 'text': 'ok'}
      ],
      'details': {
        'files': [
          {'path': path, 'name': path.split('/').last}
        ]
      },
    };

void main() {
  test('the app speaks API level 4', () => expect(appApiLevel, 4));

  group('/api/info', () {
    final info = ServerInfo.fromJson({
      'api': 3,
      'usage': {'requests': 212, 'tokens': 4100000, 'cost_usd': 0.41, 'images': 3},
      'limits': {'requests': 3000, 'tokens': 30000000, 'cost_usd': 5, 'images': 20},
      'images': {'enabled': true, 'model': 'google/some-image', 'used': 3, 'limit': 20},
      'timezone': 'Europe/Sofia',
    });

    test('images and timezone are read', () {
      expect([info.level3, info.canMakePictures, info.images.used, info.images.limit, info.timezone],
          [true, true, 3, 20, 'Europe/Sofia']);
    });

    test('a level 2 server makes no pictures, whatever it says', () {
      final old = ServerInfo.fromJson({'api': 2, 'images': {'enabled': true}});
      expect([old.level3, old.canMakePictures, old.timezone], [false, false, '']);
    });

    test('the usage line counts pictures where the server makes them', () {
      expect(BudgetLine.text(info), 'Today: 212 of 3k requests · 4.1M of 30M tokens · \$0.41 of \$5 · 3 of 20 pictures');
      expect(BudgetLine.pictures(const ImageBudget(used: 1)), '1 picture');
      expect(BudgetLine.text(const ServerInfo(api: 3)), isNot(contains('picture')));
      // Four fifths of the day's pictures: amber.
      expect(BudgetLine.high(const ServerInfo(api: 3, images: ImageBudget(enabled: true, used: 16, limit: 20))), isTrue);
    });
  });

  test('a bot carries images, a chat scheduled_by, a share bot_name', () {
    final bot = Bot.fromJson({'id': 'b', 'name': 'Ada', 'images': true});
    expect(bot.images, isTrue);
    expect(bot.copyWith(images: false).toProfile()['images'], isFalse);
    expect(ChatInfo.fromJson({'id': 'c', 'scheduled_by': 's1'}).scheduledBy, 's1');
    expect(ChatInfo.fromJson({'id': 'c'}).scheduledBy, '');
    expect(ShareInfo.fromJson({'id': 'x', 'bot_name': 'Coach'}).botName, 'Coach');
  });

  group('schedule rules', () {
    test('each kind sends its own fields and no others', () {
      const r = ScheduleRule(time: '18:05', days: ['fri', 'mon'], hours: 6, at: '2026-12-24T18:00');
      expect(r.copyWith(kind: RuleKind.daily).toJson(), {'kind': 'daily', 'time': '18:05'});
      // In the week's order, whatever order they were picked in.
      expect(r.copyWith(kind: RuleKind.weekdays).toJson(), {'kind': 'weekdays', 'time': '18:05', 'days': ['mon', 'fri']});
      expect(r.copyWith(kind: RuleKind.hours).toJson(), {'kind': 'hours', 'hours': 6});
      expect(r.copyWith(kind: RuleKind.once).toJson(), {'kind': 'once', 'at': '2026-12-24T18:00'});
    });

    test('the server\'s spelling is read, a once time as its clock says it', () {
      final once = ScheduleRule.fromJson({'kind': 'once', 'at': '2026-12-24T18:00:00+02:00'});
      expect([once.kind, once.at, once.atClock], [RuleKind.once, '2026-12-24T18:00', DateTime(2026, 12, 24, 18)]);
      final week = ScheduleRule.fromJson({'kind': 'weekdays', 'time': '08:00', 'days': ['mon', 'tue', 'bogus']});
      expect([week.kind, week.time, week.days, week.hour, week.minute], [RuleKind.weekdays, '08:00', ['mon', 'tue'], 8, 0]);
      expect(ScheduleRule.fromJson({'kind': 'hours', 'hours': 12}).hours, 12);
      expect(ScheduleRule.fromJson(const {}).kind, RuleKind.daily);
    });

    test('what cannot be sent is said first', () {
      const r = ScheduleRule();
      expect(r.problem(), isNull);
      expect(r.copyWith(kind: RuleKind.weekdays, days: []).problem(), 'Pick at least one day.');
      expect(r.copyWith(kind: RuleKind.hours, hours: 0).problem(), contains('1 to 744'));
      expect(r.copyWith(kind: RuleKind.hours, hours: 745).problem(), contains('1 to 744'));
      expect(r.copyWith(kind: RuleKind.once).problem(), 'Pick a date and a time.');
      final now = DateTime(2026, 12, 19, 8, 12);
      expect(r.copyWith(kind: RuleKind.once, at: '2026-12-19T08:00').problem(now: now), 'That time is already past.');
      expect(r.copyWith(kind: RuleKind.once, at: '2026-12-19T09:00').problem(now: now), isNull);
    });

    test('clock helpers write what the server reads', () {
      expect(ScheduleRule.clock(7, 5), '07:05');
      expect(ScheduleRule.clockAt(DateTime(2026, 1, 2, 3, 4)), '2026-01-02T03:04');
    });
  });

  group('a schedule list', () {
    final list = ScheduleList.fromJson({
      'timezone': 'Europe/Sofia',
      'now': '2026-12-19T08:12:00+02:00',
      'max_per_bot': 20,
      'schedules': [
        {
          'id': 's1',
          'bot': 'b',
          'bot_name': 'News',
          'title': 'Morning news',
          'prompt': 'What happened overnight?',
          'rule': {'kind': 'daily', 'time': '07:30'},
          'summary': 'Daily at 07:30',
          'enabled': true,
          'keep': 30,
          'next_run': '2026-12-20T07:30:00+02:00',
          'last_run': {'at': '2026-12-19T05:30:02Z', 'status': 'ok', 'chat': 'c9'},
        },
        {'id': 's2', 'prompt': 'A long prompt\nwith a second line', 'enabled': false, 'disabled_by': 'failures',
          'last_run': {'at': '2026-12-19T05:30:02Z', 'status': 'timeout', 'error': 'No answer within 15 minutes.'}},
        {'id': 's3', 'prompt': 'x', 'rule': {'kind': 'once', 'at': '2026-12-01T10:00:00+02:00'}, 'enabled': false, 'disabled_by': 'done'},
      ],
    });

    test('times are shown on the server\'s clock, whatever the phone\'s zone', () {
      expect(list.offset, const Duration(hours: 2));
      expect(list.when(list.schedules.first.nextRun), 'Sun 20 Dec 07:30');
      expect(list.clockNow, DateTime.utc(2026, 12, 19, 8, 12));
      expect(zoneOffset('2026-06-01T10:00:00-03:30'), -const Duration(hours: 3, minutes: 30));
      expect(zoneOffset('2026-06-01T10:00:00Z'), Duration.zero);
    });

    test('names, last runs and the reasons the server switched one off', () {
      final [a, b, c] = list.schedules;
      expect([a.name, a.summary, a.lastRun!.ok, a.lastRun!.chat, a.disabledReason], ['Morning news', 'Daily at 07:30', true, 'c9', '']);
      expect([b.name, b.lastRun!.label, b.lastRun!.error], ['A long prompt', 'timed out', 'No answer within 15 minutes.']);
      expect(b.disabledReason, 'Switched off after three failed runs in a row.');
      expect(c.disabledReason, 'Its time was missed.');
    });

    test('the editor\'s fields', () {
      final fields = list.schedules.first.copyWith(title: ' News ', keep: 5).toFields();
      expect(fields, {'title': 'News', 'prompt': 'What happened overnight?', 'rule': {'kind': 'daily', 'time': '07:30'}, 'keep': 5});
    });
  });

  group('the new tools in words', () {
    test('generate_image is "Made a picture"', () {
      final l = toolLabel('generate_image', {'prompt': 'a red bicycle', 'aspect': 'square'});
      expect([l.verb, l.detail], ['Made a picture', 'a red bicycle']);
      expect(toolSummary([('generate_image', {})]), 'Made a picture');
      expect(toolSummary([('generate_image', {}), ('generate_image', {})]), 'Made 2 pictures');
      expect(toolPhase('generate_image', const {}), 'Making a picture…');
    });

    test('a deep research run reads as searches, pages, notes and a file', () {
      expect(toolLabel('research_note', {'text': 'Heat pumps cost less to run.'}).verb, 'Took a note');
      expect(
          toolSummary([
            ('web_search', {'query': 'a'}),
            ('web_fetch', {'url': 'https://example.org'}),
            ('research_note', {'text': 'n'}),
            ('web_fetch', {'url': 'https://example.com'}),
            ('research_note', {'text': 'm'}),
            ('write', {'path': 'research/2026-12-19-heat-pumps.md'}),
          ]),
          'Searched the web · read 2 pages · took 2 notes · used 1 file');
    });
  });

  group('details.files', () {
    test('entries without a path are left out', () {
      expect(ToolFile.of({'details': {'files': [{'path': 'a/b.md'}, {'name': 'no path'}, 'junk']}}).map((f) => '${f.path} ${f.name}'),
          ['a/b.md b.md']);
      expect(ToolFile.of({'details': 'text'}), isEmpty);
    });

    test('an answer has one file per distinct path; a failed write has none', () {
      final t = Transcript();
      const report = 'bots/b/research/2026-12-19-heat-pumps.md';
      for (final m in [
        {'role': 'user', 'content': 'go'},
        assistantWithCall('1', 'write', {'path': report}),
        wrote('1', report),
        assistantWithCall('2', 'edit', {'path': report}),
        wrote('2', report),
        assistantWithCall('3', 'write', {'path': 'bots/b/list.txt'}),
        wrote('3', 'bots/b/list.txt'),
        assistantWithCall('4', 'write', {'path': 'bots/b/broken.md'}),
        wrote('4', 'bots/b/broken.md', error: true),
        {'role': 'assistant', 'content': [{'type': 'text', 'text': 'Done.'}], 'stopReason': 'stop'},
      ]) {
        t.messages.add(Msg.fromJson(m));
      }
      final answer = buildView(t).whereType<AnswerView>().single;
      expect(answer.files.map((f) => f.name), ['2026-12-19-heat-pumps.md', 'list.txt']);
    });
  });

  test('the tools\' own status line is kept under its key and cleared with the text', () {
    final t = Transcript();
    Json status(String text) =>
        {'type': 'extension_ui_request', 'method': 'setStatus', 'statusKey': 'assistants', 'statusText': text};
    t.apply({'type': 'agent_start'});
    t.apply({'type': 'tool_execution_start', 'toolCallId': 't1', 'toolName': 'web_search', 'args': {'query': 'heat pump cost'}});
    t.apply(status('Searching source 3 of 25: heat pump cost'));
    expect(t.toolStatus, 'Searching source 3 of 25: heat pump cost');
    // The server leaves the line standing after the tool: between
    // tools the phase speaks, not the last tool.
    t.apply({'type': 'tool_execution_end', 'toolCallId': 't1', 'toolName': 'web_search', 'result': {}});
    expect(t.toolStatus, '');
    expect(t.statuses[toolStatusKey], isNotEmpty);
    t.apply({'type': 'tool_execution_start', 'toolCallId': 't2', 'toolName': 'web_fetch', 'args': {'url': 'https://example.org'}});
    t.apply(status(''));
    expect(t.toolStatus, '');
  });
}
