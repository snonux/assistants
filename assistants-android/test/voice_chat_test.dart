import 'package:assistants/platform/speech.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

void main() {
  testWidgets('voice chat sends one utterance and listens again only after reading its reply', (tester) async {
    final speech = TestSpeech();
    final tts = FakeTts()..hold = true;
    final app = await openVoiceChat(tester, speech, tts);
    await tapAndWait(tester, find.byTooltip('Start voice chat'));
    expect(speech.listens, 1);
    speech.speak('Hello');
    await frames(tester);
    expect(app.fake.prompts, isEmpty);
    speech.finish();
    await frames(tester, 20);
    expect(app.fake.prompts.single['text'], 'Hello');
    expect(tts.spoken, isNotEmpty);
    expect(speech.listens, 1);
    tts.release();
    await frames(tester, 20);
    expect(speech.listens, 2);
    await tapAndWait(tester, find.byTooltip('Stop voice chat'));
    speech.speak('Do not send');
    speech.finish();
    await frames(tester);
    expect(app.fake.prompts, hasLength(1));
  });

  testWidgets('leaving the foreground discards a pending voice utterance', (tester) async {
    final speech = TestSpeech();
    final app = await openVoiceChat(tester, speech, FakeTts());
    await tapAndWait(tester, find.byTooltip('Start voice chat'));
    speech.speak('Do not send');
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    await frames(tester);
    speech.finish();
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await frames(tester);
    expect(app.fake.prompts, isEmpty);
    expect(speech.listens, 1);
    expect(speech.stops, greaterThan(0));
  });

  testWidgets('silence pauses and interruption ends the voice session', (tester) async {
    final speech = TestSpeech();
    final tts = FakeTts()..hold = true;
    final app = await openVoiceChat(tester, speech, tts);
    await tapAndWait(tester, find.byTooltip('Start voice chat'));
    speech.finish();
    await frames(tester);
    expect(find.text('No speech heard.'), findsOneWidget);
    expect(app.fake.prompts, isEmpty);
    await tapAndWait(tester, find.text('Resume listening'));
    speech.speak('Hello again');
    speech.finish();
    await frames(tester, 20);
    expect(tts.spoken, isNotEmpty);
    tts.interrupted?.call();
    await frames(tester);
    expect(find.byTooltip('Stop voice chat'), findsNothing);
    expect(speech.listens, 2);
  });
}

Future<App> openVoiceChat(WidgetTester tester, TestSpeech speech, FakeTts tts) async {
  final fake = FakeServer();
  fake.addBot('ada', 'Ada', lastActive: DateTime.now(), lastChat: 'c1');
  fake.addChat('ada', 'c1');
  final app = await pumpApp(tester, fake: fake, tts: tts, speech: speech);
  await tapAndWait(tester, find.text('Ada'));
  return app;
}

class TestSpeech implements SpeechInput {
  int listens = 0;
  int stops = 0;
  void Function(String)? _onText;
  void Function()? _onDone;

  @override
  Future<bool> available() async => true;

  @override
  Future<void> listen({
    required void Function(String) onText,
    required void Function() onDone,
    bool finalOnly = false,
  }) async {
    listens++;
    _onText = onText;
    _onDone = onDone;
  }

  void speak(String text) => _onText?.call(text);

  void finish() => _onDone?.call();

  @override
  Future<void> stop() async => stops++;

  @override
  Future<void> cancel() => stop();
}
