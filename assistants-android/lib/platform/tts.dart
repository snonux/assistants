/// Reading aloud through the phone's own text-to-speech engine
/// (flutter_tts). Phones without an engine get no speaker button at all.
library;

import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_tts/flutter_tts.dart';

/// A voice of the engine.
class TtsVoice {
  const TtsVoice(this.name, this.locale);
  final String name;

  /// A language tag, e.g. "en-US".
  final String locale;

  /// How the setting stores it.
  String get id => '$locale|$name';

  static TtsVoice? parse(String id) {
    final at = id.indexOf('|');
    return at <= 0 ? null : TtsVoice(id.substring(at + 1), id.substring(0, at));
  }
}

abstract class SpeechOutput {
  /// Whether the phone has a text-to-speech engine.
  Future<bool> available();

  /// The engine's voices, by language then name.
  Future<List<TtsVoice>> voices();

  /// Says [text] and returns when it has been said, or was stopped.
  /// [voice] null: the engine's voice for [language] (a tag like "de"),
  /// or its default when it has none for it. [rate] 1 is normal speed.
  Future<void> speak(String text, {TtsVoice? voice, String language = '', double rate = 1});

  Future<void> stop();

  /// Fires when another app takes the audio (music starts, a call).
  set onInterrupted(void Function()? handler);
}

/// The rates the setting offers; 1 is the engine's normal speed.
const ttsMinRate = 0.5;
const ttsMaxRate = 2.0;

class PlatformTts implements SpeechOutput {
  PlatformTts() {
    _channel.setMethodCallHandler((call) async {
      if (call.method == 'focusLost') _interrupted?.call();
    });
  }

  /// MainActivity.kt: whether an engine exists, and the audio focus
  /// (the plugin's own focus handling tells nobody when it is lost).
  static const _channel = MethodChannel('org.buetow.assistants/tts');
  final _tts = FlutterTts();
  bool? _available;
  bool _ready = false;
  void Function()? _interrupted;

  @override
  set onInterrupted(void Function()? handler) => _interrupted = handler;

  @override
  Future<bool> available() async {
    try {
      return _available ??= await _channel.invokeMethod<bool>('available') ?? false;
    } on Exception {
      return _available = false;
    }
  }

  Future<void> _prepare() async {
    if (_ready) return;
    _ready = true;
    await _tts.awaitSpeakCompletion(true);
  }

  @override
  Future<List<TtsVoice>> voices() async {
    if (!await available()) return const [];
    try {
      final raw = await _tts.getVoices;
      final out = <TtsVoice>[
        for (final v in raw is List ? raw : const <Object?>[])
          if (v is Map && v['name'] is String && v['locale'] is String) TtsVoice(v['name'] as String, v['locale'] as String),
      ];
      return out..sort((a, b) => a.id.compareTo(b.id));
    } on Exception {
      return const [];
    }
  }

  /// One sentence. flutter_tts maps Android's normal speed to 0.5, so
  /// the rate is halved. Errors of the engine end the sentence quietly:
  /// the caller goes on, or the user taps again.
  @override
  Future<void> speak(String text, {TtsVoice? voice, String language = '', double rate = 1}) async {
    try {
      await _prepare();
      if (voice != null) {
        await _tts.setVoice({'name': voice.name, 'locale': voice.locale});
      } else if (language.isNotEmpty && await _tts.isLanguageAvailable(language) == true) {
        await _tts.setLanguage(language);
      }
      await _tts.setSpeechRate(rate.clamp(ttsMinRate, ttsMaxRate) / 2);
      await _channel.invokeMethod<bool>('focus');
      await _tts.speak(text);
    } on Exception {
      // Nothing to say it with.
    }
  }

  @override
  Future<void> stop() async {
    try {
      await _tts.stop();
      await _channel.invokeMethod<void>('abandon');
    } on Exception {
      // Nothing was speaking.
    }
  }
}

/// No engine: what tests and phones without one get.
class NoTts implements SpeechOutput {
  const NoTts();

  @override
  Future<bool> available() async => false;

  @override
  Future<List<TtsVoice>> voices() async => const [];

  @override
  Future<void> speak(String text, {TtsVoice? voice, String language = '', double rate = 1}) async {}

  @override
  Future<void> stop() async {}

  @override
  set onInterrupted(void Function()? handler) {}
}
