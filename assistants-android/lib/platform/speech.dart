/// Dictation through the phone's own speech recogniser. Phones without one
/// (common without Google's apps) get no mic button at all.
library;

import 'package:flutter/services.dart';
import 'package:speech_to_text/speech_to_text.dart';

abstract class SpeechInput {
  /// Whether the phone has a speech recogniser. Asks for nothing: the
  /// microphone permission is requested at the first [listen].
  Future<bool> available();

  /// Listens until a pause; [onText] gets the words so far, [onDone] once
  /// at the end.
  Future<void> listen({required void Function(String text) onText, required void Function() onDone});

  Future<void> stop();
}

class PlatformSpeech implements SpeechInput {
  final _speech = SpeechToText();
  static const _channel = MethodChannel('org.buetow.assistants/platform');
  bool? _supported;
  bool? _ready;

  /// SpeechRecognizer.isRecognitionAvailable, through MainActivity.kt:
  /// unlike the plugin's initialize() it needs no permission, so the mic
  /// can be hidden before the user ever taps it.
  @override
  Future<bool> available() async {
    try {
      return _supported ??= await _channel.invokeMethod<bool>('speechAvailable') ?? false;
    } on Exception {
      return _supported = false;
    }
  }

  Future<bool> _initialize() async {
    try {
      return _ready ??= await _speech.initialize();
    } on Exception {
      return _ready = false;
    }
  }

  @override
  Future<void> listen({required void Function(String text) onText, required void Function() onDone}) async {
    if (!await _initialize()) return onDone();
    _speech.statusListener = (status) {
      if (status == SpeechToText.doneStatus || status == SpeechToText.notListeningStatus) onDone();
    };
    await _speech.listen(
      onResult: (r) => onText(r.recognizedWords),
      listenOptions: SpeechListenOptions(partialResults: true, cancelOnError: true),
    );
  }

  @override
  Future<void> stop() => _speech.stop();
}

/// No recogniser: what tests and unsupported phones get.
class NoSpeech implements SpeechInput {
  const NoSpeech();

  @override
  Future<bool> available() async => false;

  @override
  Future<void> listen({required void Function(String text) onText, required void Function() onDone}) async =>
      onDone();

  @override
  Future<void> stop() async {}
}
