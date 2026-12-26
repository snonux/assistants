/// Which model gave which answer: pi's `provider` and `model` on
/// assistant messages become one small label per answer.
library;

import 'package:assistants/chat/transcript.dart';
import 'package:assistants/chat/view.dart';
import 'package:assistants/models/catalog.dart';
import 'package:assistants/ui/chat/answer_tile.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/format.dart';
import 'package:assistants/chat/messages.dart';
import 'package:flutter_test/flutter_test.dart';

import 'chat_test.dart' show openChat, openDraft;
import 'fakes.dart';
import 'harness.dart';

Json assistant(String text, {String? provider, String? model, bool call = false}) => {
      'role': 'assistant',
      'content': [
        if (call) {'type': 'toolCall', 'id': 't1', 'name': 'web_search', 'arguments': {'query': 'x'}},
        if (text.isNotEmpty) {'type': 'text', 'text': text},
      ],
      'stopReason': call ? 'toolUse' : 'stop',
      'provider': ?provider,
      'model': ?model,
    };

Json entry(int id, Json message) => {'id': '$id', 'type': 'message', 'message': message};

Json user(String text) => {
      'role': 'user',
      'content': [
        {'type': 'text', 'text': text}
      ],
    };

void main() {
  test('an answer of several assistant messages has one model', () {
    final t = Transcript()
      ..loadHistory([
        entry(1, user('weather?')),
        entry(2, assistant('', provider: 'ollama-cloud', model: 'text-model', call: true)),
        entry(3, {'role': 'toolResult', 'toolCallId': 't1', 'toolName': 'web_search', 'content': []}),
        entry(4, assistant('Sunny.', provider: 'ollama-cloud', model: 'text-model')),
        entry(5, user('and tomorrow?')),
        entry(6, assistant('Rain.', provider: 'openrouter', model: 'qwen/big')),
      ]);
    final answers = buildView(t).whereType<AnswerView>().toList();
    expect(answers.map((a) => a.model), ['ollama-cloud/text-model', 'openrouter/qwen/big']);
  });

  test('two answers stay two when the question between them was deleted', () {
    final t = Transcript()
      ..loadHistory([
        entry(1, user('weather?')),
        entry(2, assistant('', call: true)),
        entry(3, {'role': 'toolResult', 'toolCallId': 't1', 'toolName': 'web_search', 'content': []}),
        entry(4, assistant('Sunny.')),
        entry(6, assistant('Rain.')),
      ]);
    final answers = buildView(t).whereType<AnswerView>().toList();
    expect(answers.map((a) => a.text), ['Sunny.', 'Rain.']);
    expect(answers.map((a) => a.entries), [{'2', '3', '4'}, {'6'}], reason: 'what a deletion sends');
  });

  test('absent or odd fields give no model; a model alone is taken as it is', () {
    final t = Transcript()
      ..loadHistory([
        entry(1, user('a')),
        entry(2, assistant('one')),
        entry(3, user('b')),
        entry(4, {...assistant('two'), 'provider': 7, 'model': null}),
        entry(5, user('c')),
        entry(6, assistant('three', model: 'lonely')),
      ]);
    expect(buildView(t).whereType<AnswerView>().map((a) => a.model), ['', '', 'lonely']);
  });

  test('the streaming answer already names its model', () {
    final t = Transcript();
    t.apply({'type': 'agent_start'});
    t.apply({
      'type': 'message_start',
      'message': {'role': 'assistant', 'content': [], 'stopReason': 'pending', 'provider': 'p', 'model': 'm'},
    });
    t.apply({
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': 'Hi'},
    });
    final answer = buildView(t).last as AnswerView;
    expect([answer.live, answer.model], [true, 'p/m']);
  });

  test('the label is the name from /api/models, else the id', () {
    const models = [ModelInfo(id: 'ollama-cloud/text-model', name: 'Text Model')];
    expect(modelLabel(models, 'ollama-cloud/text-model'), 'Text Model');
    expect(modelLabel(models, 'elsewhere/unknown', name: 'unknown'), 'unknown', reason: 'the bare id');
    expect(modelLabel(models, 'other/text-model', name: 'text-model'), 'Text Model',
        reason: 'the one listed model with that id');
    const twice = [...models, ModelInfo(id: 'b/text-model', name: 'Other')];
    expect(modelLabel(twice, 'c/text-model', name: 'text-model'), 'text-model');
  });

  testWidgets('each answer shows its model once, by its display name', (tester) async {
    final fake = FakeServer()..answerFields = {'provider': 'ollama-cloud', 'model': 'text-model'};
    await openDraft(tester, fake: fake);
    await sendMessage(tester, 'Hi there');
    expect(find.text('Text Model'), findsOneWidget);
    fake.answerFields = {'provider': 'elsewhere', 'model': 'unlisted'};
    await sendMessage(tester, 'Again');
    expect(find.text('Text Model'), findsOneWidget);
    expect(find.text('unlisted'), findsOneWidget);
  });

  test('stats are read leniently and shown without what is absent', () {
    final full = AnswerStats.fromMessage({
      'stats': {
        'ttft_ms': 812,
        'duration_ms': 5000,
        'input_tokens': 900,
        'output_tokens': 210,
        'tokens_per_second': 42.4,
        'prefill_tokens_per_second': 1912,
        'context_tokens': 12300,
      }
    });
    expect(answerFooter('gemma4 31B', full), 'gemma4 31B · 42 tok/s · first token 0.8 s · prefill 1.9k tok/s');
    final some = AnswerStats.fromMessage({
      'stats': {'tokens_per_second': 7.25, 'ttft_ms': 'soon', 'prefill_tokens_per_second': -1}
    });
    expect(answerFooter('', some), '7.3 tok/s');
    expect(AnswerStats.fromMessage({'stats': 'fast'}), isNull);
    expect(AnswerStats.fromMessage({'stats': <String, dynamic>{}}), isNull);
    expect(answerFooter('m', null), 'm');
    expect(answerFooter('', null), '');
    expect([tokenCount(950), tokenCount(1900), tokenCount(12300), tokenCount(128000), tokenCount(1000000)],
        ['950', '1.9k', '12.3k', '128k', '1M']);
  });

  test('an answer of several requests sums its figures as the web UI does', () {
    const first = AnswerStats(
        ttftMs: 800, durationMs: 2800, outputTokens: 100, tokensPerSecond: 50, prefillTokensPerSecond: 1900);
    const second = AnswerStats(ttftMs: 500, durationMs: 1500, outputTokens: 20, tokensPerSecond: 20, contextTokens: 4000);
    final sum = AnswerStats.ofAnswer(const [first, second])!;
    expect(sum.tokensPerSecond, 40, reason: '120 tokens in 3 s of writing');
    expect([sum.ttftMs, sum.prefillTokensPerSecond, sum.contextTokens], [800, 1900, 4000]);
    expect(answerFooter('', sum), '40 tok/s · first token 0.8 s · prefill 1.9k tok/s');
    expect(AnswerStats.ofAnswer(const []), isNull);
  });

  test('the context size is that of the newest answer that says it', () {
    Json withContext(String text, int? tokens) => {
          ...assistant(text),
          if (tokens != null) 'stats': {'context_tokens': tokens},
        };
    final t = Transcript();
    expect(t.contextTokens, isNull);
    t.loadHistory([
      entry(1, user('a')),
      entry(2, withContext('one', 5000)),
      entry(3, user('b')),
      entry(4, withContext('two', 12300)),
      entry(5, user('c')),
      entry(6, withContext('three', null)),
    ]);
    expect(t.contextTokens, 12300, reason: 'right after reopening, from the history');
    t.apply({'type': 'agent_start'});
    t.apply({'type': 'message_end', 'message': withContext('four', 20000)});
    expect(t.contextTokens, 20000);
    expect(contextSize(12300, 128000), '12.3k / 128k (10%)');
    expect(contextSize(12300, 0), '12.3k tokens');
    expect(contextSize(1500000, 1048576), '1.5M / 1M (143%)');
    expect(contextSize(null, 128000), '');
  });

  testWidgets('an answer shows its speed, and the app bar the context, also after reopening', (tester) async {
    final fake = FakeServer()
      ..models[0]['context_window'] = 128000
      ..answerFields = {
        'provider': 'ollama-cloud',
        'model': 'vision-model',
        'stats': {'tokens_per_second': 42, 'ttft_ms': 800, 'context_tokens': 12300},
      };
    await openDraft(tester, fake: fake);
    expect(find.byType(ContextLine), findsNothing, reason: 'nothing known in a new chat');
    await sendMessage(tester, 'Hi there');
    expect(find.text(keepUnits('Vision Model · 42 tok/s · first token 0.8 s')), findsOneWidget);
    expect(find.text('Context 12.3k / 128k (10%)'), findsOneWidget);
    (fake.answerFields['stats'] as Json)['context_tokens'] = 25600;
    // The bot list learns of the chat with the refresh after a send, so
    // that a tap on Ada reopens it.
    fake.bots.single
      ..['last_chat'] = fake.chats['ada']!.single.id
      ..['last_active'] = DateTime.now().toUtc().toIso8601String();
    await sendMessage(tester, 'More');
    expect(find.text('Context 25.6k / 128k (20%)'), findsOneWidget);

    await tapAndWait(tester, find.byTooltip('Back'));
    await frames(tester, 12); // the route's way out
    await tapAndWait(tester, find.text('Ada'));
    expect(find.text('Context 25.6k / 128k (20%)'), findsOneWidget);
    expect(find.text(keepUnits('Vision Model · 42 tok/s · first token 0.8 s')), findsNWidgets(2));
  });

  testWidgets('a server that does not say the model gets no label', (tester) async {
    final (app, chat) = await openChat(tester);
    await sendMessage(tester, 'Hi');
    expect(richText('Hello from the fake.'), findsOneWidget);
    expect(find.byKey(AnswerTile.footerKey), findsNothing);
    expect(find.byType(ContextLine), findsNothing);
    expect(app.fake.chats['ada'], contains(chat));
  });
}
