import 'dart:convert';

import 'package:assistants/platform/speech.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('Android closing the mic does not complete a turn before the final words', () async {
    const channel = MethodChannel('plugin.csdcorp.com/speech_to_text');
    final messenger = TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(channel, (_) async => true);
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    final speech = PlatformSpeech();
    addTearDown(speech.cancel);
    final words = <String>[];
    var completions = 0;
    await speech.listen(finalOnly: true, onText: words.add, onDone: () => completions++);

    Future<void> event(String method, String value) async {
      await messenger.handlePlatformMessage(
        channel.name,
        channel.codec.encodeMethodCall(MethodCall(method, value)),
        null,
      );
    }

    String result(String text, int type) => jsonEncode({
      'alternates': [
        {'recognizedWords': text, 'confidence': 1.0},
      ],
      'resultType': type,
    });

    await event('notifyStatus', 'listening');
    await event('textRecognition', result('Partial', 0));
    await event('notifyStatus', 'notListening');
    expect(words, isEmpty);
    expect(completions, 0);

    await event('textRecognition', result('Complete phrase', 2));
    await event('notifyStatus', 'done');
    await event('notifyStatus', 'done');
    expect(words, ['Complete phrase']);
    expect(completions, 1);
  });
}
