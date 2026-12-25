import 'package:assistants/chat/messages.dart';
import 'package:assistants/chat/phase.dart';
import 'package:assistants/chat/transcript.dart';
import 'package:assistants/chat/view.dart';
import 'package:flutter_test/flutter_test.dart';

typedef Json = Map<String, dynamic>;

Json user(String text) => {
      'role': 'user',
      'content': [
        {'type': 'text', 'text': text}
      ],
    };

Json delta(String type, String delta, {int index = 0}) => {
      'type': 'message_update',
      'assistantMessageEvent': {'type': type, 'contentIndex': index, 'delta': delta},
    };

Json toolStart(String id, String name, Json args) =>
    {'type': 'tool_execution_start', 'toolCallId': id, 'toolName': name, 'args': args};

Json assistantWithCall(String id, String name, Json args) => {
      'role': 'assistant',
      'content': [
        {'type': 'toolCall', 'id': id, 'name': name, 'arguments': args}
      ],
      'stopReason': 'toolUse',
    };

Json result(String id, String name, {bool error = false}) => {
      'role': 'toolResult',
      'toolCallId': id,
      'toolName': name,
      'content': [
        {'type': 'text', 'text': 'ok'}
      ],
      'isError': error,
    };

/// Applies [events] in order, collecting the effects.
List<Effect> run(Transcript t, List<Json> events) => [for (final e in events) ...t.apply(e)];

void main() {
  test('history entries load as messages; system and unknown entries are left out', () {
    final t = Transcript();
    t.loadHistory([
      {'id': '1', 'type': 'message', 'message': user('hi')},
      {
        'id': '2',
        'type': 'message',
        'message': {
          'role': 'assistant',
          'content': [
            {'type': 'thinking', 'thinking': 'hmm'},
            {'type': 'text', 'text': 'Hello'},
          ],
          'stopReason': 'stop',
        }
      },
      {'id': '3', 'type': 'compaction', 'summary': 'Earlier: greetings'},
      {'id': '4', 'type': 'model_change'},
    ], model: 'p/m', name: 'Greeting');
    expect(t.messages.map((m) => m.role), ['user', 'assistant', 'compaction']);
    expect(t.model, 'p/m');
    expect(t.name, 'Greeting');
    final view = buildView(t);
    expect(view, hasLength(3));
    final answer = view[1] as AnswerView;
    expect([answer.text, answer.thinking, answer.live], ['Hello', 'hmm', false]);
    expect((view[2] as NoteView).text, 'Earlier: greetings');
  });

  test('a user message may have plain string content and attachments', () {
    final t = Transcript()
      ..loadHistory([
        {
          'id': '1',
          'type': 'message',
          'message': {
            'role': 'user',
            'content': 'look',
            'attachments': [
              {'id': 'u1', 'name': 'meal.jpg', 'kind': 'image'}
            ],
          }
        },
      ]);
    final msg = (buildView(t).single as UserView).msg;
    expect(msg.text, 'look');
    expect(msg.attachments.single.isImage, isTrue);
  });

  test('a live run streams text deltas, reports the user message, and settles', () {
    final t = Transcript();
    final effects = run(t, [
      {'type': 'starting'},
    ]);
    expect(effects, isEmpty);
    expect(t.phase.kind, PhaseKind.waking);
    final more = run(t, [
      {'type': 'agent_start'},
      {'type': 'message_start', 'message': user('hi')},
      {'type': 'message_end', 'message': user('hi')},
      {'type': 'message_start', 'message': {'role': 'assistant', 'content': [], 'stopReason': 'pending'}},
      delta('thinking_delta', 'Let me see'),
    ]);
    expect(more.whereType<UserArrived>().single.msg.text, 'hi');
    expect(t.running, isTrue);
    expect(t.phase.kind, PhaseKind.thinking);
    // Index 0 is the thinking block, the text is block 1.
    run(t, [delta('text_delta', 'Hel', index: 1), delta('text_delta', 'lo', index: 1)]);
    expect(t.phase.kind, PhaseKind.streaming);
    var answer = buildView(t).last as AnswerView;
    expect([answer.live, answer.text, answer.thinking], [true, 'Hello', 'Let me see']);
    final settled = run(t, [
      {
        'type': 'message_end',
        'message': {
          'role': 'assistant',
          'content': [
            {'type': 'text', 'text': 'Hello'}
          ],
          'stopReason': 'stop',
        }
      },
      {'type': 'agent_settled', 'aborted': false},
    ]);
    expect(settled.whereType<RunSettled>(), hasLength(1));
    answer = buildView(t).last as AnswerView;
    expect([answer.text, answer.live, t.running, t.phase.kind], ['Hello', false, false, PhaseKind.idle]);
  });

  test('an event carrying the whole partial message wins over deltas', () {
    final t = Transcript();
    run(t, [
      {'type': 'agent_start'},
      {
        'type': 'message_update',
        'message': {
          'role': 'assistant',
          'content': [
            {'type': 'text', 'text': 'Whole so far'}
          ],
        },
        'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': ' far'},
      },
    ]);
    expect(t.live!.text, 'Whole so far');
  });

  test('tool calls fold into one summary line with labelled rows', () {
    final t = Transcript();
    run(t, [
      {'type': 'agent_start'},
      {'type': 'message_end', 'message': user('weather?')},
      {'type': 'message_end', 'message': assistantWithCall('1', 'web_search', {'query': 'Sofia weather'})},
      toolStart('1', 'web_search', {'query': 'Sofia weather'}),
    ]);
    expect(t.phase.label('Ada'), 'Searching the web…');
    run(t, [
      {'type': 'tool_execution_end', 'toolCallId': '1', 'isError': false},
      {'type': 'message_end', 'message': result('1', 'web_search')},
      {'type': 'message_end', 'message': assistantWithCall('2', 'web_fetch', {'url': 'https://example.org/a?q=1'})},
      {'type': 'message_end', 'message': result('2', 'web_fetch')},
      {'type': 'message_end', 'message': assistantWithCall('3', 'web_fetch', {'url': 'https://example.org/b'})},
      {'type': 'message_end', 'message': result('3', 'web_fetch', error: true)},
      {'type': 'message_end', 'message': assistantWithCall('4', 'write', {'path': 'memory/sofia.md', 'content': 'x'})},
      {'type': 'message_end', 'message': result('4', 'write')},
      {
        'type': 'message_end',
        'message': {
          'role': 'assistant',
          'content': [
            {'type': 'text', 'text': 'Sunny.'}
          ],
          'stopReason': 'stop'
        }
      },
      {'type': 'agent_settled'},
    ]);
    final answer = buildView(t).last as AnswerView;
    expect(answer.summary, 'Searched the web · read 2 pages · updated its memory');
    expect(answer.tools.map((r) => '${r.label.verb} ${r.label.detail}'), [
      'Searched the web Sofia weather',
      'Read example.org/a',
      'Read example.org/b',
      'Remembered sofia.md',
    ]);
    expect(answer.tools.map((r) => r.state), [ToolState.done, ToolState.done, ToolState.failed, ToolState.done]);
    expect(answer.tools.last.label.memory, 'sofia.md');
    expect(answer.tools.map((r) => r.output), everyElement('ok'), reason: 'the results\' text, for the rows');
    expect(answer.tools.first.seconds, 1, reason: 'watched live: at least a second');
    expect(answer.tools.last.seconds, isNull, reason: 'no start and end seen');
    expect(answer.text, 'Sunny.');
  });

  test('a call that is being written shows its tool and, when long, its size', () {
    final t = Transcript();
    Json call(String type, Json more) =>
        {'type': 'message_update', 'assistantMessageEvent': {'type': type, 'contentIndex': 0, ...more}};
    run(t, [
      {'type': 'agent_start'},
      {'type': 'extension_ui_request', 'method': 'setStatus', 'statusKey': toolStatusKey, 'statusText': 'Reading source 2 of 25'},
      call('toolcall_start', {'id': '1', 'toolName': 'write'}),
      call('toolcall_delta', {'delta': 'x' * 250}),
    ]);
    expect([t.phase.label('Ada'), t.toolStatus], ['Writing…', '']);
    run(t, [call('toolcall_delta', {'delta': 'x' * 4000})]);
    expect(t.phase.label('Ada'), 'Writing… 4200 characters');
    run(t, [toolStart('1', 'write', {'path': 'report.md'})]);
    expect(t.phase.label('Ada'), 'Writing…');
  });

  test('the simulated model\'s prefill estimate becomes a phase until text flows', () {
    final t = Transcript();
    run(t, [
      {'type': 'starting'},
      {
        'type': 'extension_ui_request',
        'id': 'x',
        'method': 'setStatus',
        'statusKey': 'mac-studio-sim',
        'statusText': 'sim M5 Max 64GB | ctx 1K | cached 0 | prefill ~24s'
      },
      {'type': 'agent_start'},
    ]);
    expect(t.phase.label('Ada'), 'Reading the conversation, about 24 s…');
    run(t, [delta('text_delta', 'Hi')]);
    run(t, [
      {
        'type': 'extension_ui_request',
        'method': 'setStatus',
        'statusKey': 'mac-studio-sim',
        'statusText': 'sim | prefill ~3s'
      },
    ]);
    expect(t.phase.kind, PhaseKind.streaming);
  });

  test('queue_cleared, dialogs and notices come back as effects', () {
    final t = Transcript();
    final effects = run(t, [
      {'type': 'queue_cleared', 'steering': ['first'], 'followUp': ['second']},
      {'type': 'extension_ui_request', 'id': 'd1', 'method': 'select', 'title': 'Pick', 'options': ['a', 'b']},
      {'type': 'extension_ui_request', 'id': 'n', 'method': 'notify', 'message': 'Saved', 'notifyType': 'info'},
      {'type': 'dialog_closed', 'id': 'd1'},
    ]);
    expect((effects[0] as QueueCleared).texts, ['first', 'second']);
    final dialog = effects[1] as DialogRequest;
    expect([dialog.id, dialog.method, dialog.title, dialog.options], ['d1', 'select', 'Pick', ['a', 'b']]);
    expect((effects[2] as Notice).message, 'Saved');
    expect((effects[3] as DialogClosed).id, 'd1');
  });

  test('a fatal error ends the run and keeps the partial answer', () {
    final t = Transcript();
    run(t, [
      {'type': 'agent_start'},
      {'type': 'message_end', 'message': user('long task')},
      delta('text_delta', 'Starting'),
      {'type': 'error', 'code': 'process_died', 'fatal': true, 'message': 'The assistant\'s process died'},
    ]);
    expect(t.running, isFalse);
    expect(t.fatal, 'The assistant\'s process died');
    final answer = buildView(t).last as AnswerView;
    expect([answer.text, answer.stopped], ['Starting', true]);
    run(t, [{'type': 'agent_start'}]);
    expect(t.fatal, isNull);
  });

  test('model and name changes update the labels', () {
    final t = Transcript();
    run(t, [
      {'type': 'model_changed', 'model': 'a/b'},
      {'type': 'session_info_changed', 'name': 'Trip'},
    ]);
    expect([t.model, t.name], ['a/b', 'Trip']);
  });

  test('a history that is running starts in the thinking phase', () {
    final t = Transcript()..loadHistory([], running: true);
    expect(t.running, isTrue);
    expect(t.phase.label('Ada'), 'Thinking…');
  });

test('a budget error is one plain sentence and not a retry', () {
  final t = Transcript();
  final raw = {
    'role': 'assistant',
    'content': [],
    'stopReason': 'error',
    'errorMessage': '429: {"message":"the daily LLM budget of this server is used up"}',
  };
  t.apply({'type': 'message_end', 'message': raw});
  t.apply({'type': 'message_end', 'message': raw});
  expect(t.messages.where((m) => m.role == 'assistant'), hasLength(1));
  expect(t.messages.last.errorMessage, budgetUsedError);
  final answer = buildView(t, resetsAt: DateTime(2026, 12, 20, 2, 0)).whereType<AnswerView>().single;
  expect(answer.error, "Today's budget is used up. It resets at 02:00.");
  t.apply({'type': 'auto_retry_start', 'attempt': 1, 'maxAttempts': 3, 'delayMs': 2000});
  expect(t.phase.kind, PhaseKind.idle);
  expect(budgetErrorText('the daily spending limit of this server is reached'), spendingLimitError);
});

test('a spending-limit error shows the reset time and is not a retry', () {
  final t = Transcript();
  final raw = {
    'role': 'assistant',
    'content': [],
    'stopReason': 'error',
    'errorMessage':
        '429: {"message":"the daily spending limit of this server is reached: models that are billed per request answer again tomorrow"}',
  };
  t.apply({'type': 'message_end', 'message': raw});
  t.apply({'type': 'message_end', 'message': raw});
  expect(t.messages.where((m) => m.role == 'assistant'), hasLength(1));
  expect(t.messages.last.errorMessage, spendingLimitError);
  expect(t.hasBudgetError, isTrue);
  final withReset = buildView(t, resetsAt: DateTime(2026, 12, 20, 2, 0)).whereType<AnswerView>().single;
  expect(withReset.error, '$spendingLimitError It resets at 02:00.');
  expect(withReset.error.contains("Today's budget is used up"), isFalse);
  final absent = buildView(t).whereType<AnswerView>().single;
  expect(absent.error, spendingLimitError);
  expect(budgetWithReset(spendingLimitError, null), spendingLimitError);
  t.apply({'type': 'auto_retry_start', 'attempt': 1, 'maxAttempts': 3, 'delayMs': 2000});
  expect(t.phase.kind, PhaseKind.idle);
});
}
