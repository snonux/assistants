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
  Future<void> listen({
    required void Function(String text) onText,
    required void Function() onDone,
    bool finalOnly = false,
  });

  Future<void> stop();
  Future<void> cancel();
}

class PlatformSpeech implements SpeechInput {
  final _speech = SpeechToText();
  static const _channel = MethodChannel('org.buetow.assistants/platform');
  bool? _supported;
  bool _ready = false;
  int _generation = 0;
  Future<void> _stopping = Future<void>.value();
  void Function()? _onDone;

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
      return _ready || (_ready = await _speech.initialize());
    } on Exception {
      return _ready = false;
    }
  }

  @override
  Future<void> listen({
    required void Function(String text) onText,
    required void Function() onDone,
    bool finalOnly = false,
  }) async {
    final generation = ++_generation;
    _onDone = onDone;
    bool current() => generation == _generation && _onDone != null;
    void finish() {
      if (!current()) return;
      _onDone = null;
      onDone();
    }

    await _stopping;
    if (!current()) return;
    final ready = await _initialize();
    if (!current()) return;
    if (!ready) return finish();
    _speech.statusListener = (status) {
      // notListening can arrive before Android sends the final words.
      if (status == SpeechToText.doneStatus) finish();
    };
    _speech.errorListener = (_) => finish();
    try {
      await _speech.listen(
        onResult: (r) {
          if (current() && (!finalOnly || r.finalResult)) onText(r.recognizedWords);
        },
        listenOptions: SpeechListenOptions(partialResults: true, cancelOnError: true),
      );
    } on Exception {
      finish();
    }
  }

  @override
  Future<void> stop() => _speech.stop();

  @override
  Future<void> cancel() {
    _generation++;
    final done = _onDone;
    _onDone = null;
    _stopping = _cancel();
    done?.call();
    return _stopping;
  }

  Future<void> _cancel() async {
    try {
      await _speech.cancel();
    } on Exception {
      // The recogniser can already be idle or unavailable.
    }
  }
}

/// No recogniser: what tests and unsupported phones get.
class NoSpeech implements SpeechInput {
  const NoSpeech();

  @override
  Future<bool> available() async => false;

  @override
  Future<void> listen({
    required void Function(String text) onText,
    required void Function() onDone,
    bool finalOnly = false,
  }) async => onDone();

  @override
  Future<void> stop() async {}

  @override
  Future<void> cancel() async {}
}
