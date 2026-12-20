/// Reads answers aloud: one at the tap of its speaker button, or a live
/// one sentence by sentence as it arrives. One voice for the whole app:
/// starting to read something stops what was being read.
library;

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../platform/tts.dart';
import 'language.dart';
import 'speech_text.dart';

/// "Read answers aloud" and how: kept on the device.
class ReadSettings {
  const ReadSettings({this.auto = false, this.voice = '', this.rate = 1});

  /// Speak live answers as they arrive.
  final bool auto;

  /// A [TtsVoice.id]; empty is Automatic: a voice for the answer's
  /// language when it can be told and the engine has one, else the
  /// phone's.
  final String voice;

  /// 1 is the engine's normal speed.
  final double rate;

  ReadSettings copyWith({bool? auto, String? voice, double? rate}) =>
      ReadSettings(auto: auto ?? this.auto, voice: voice ?? this.voice, rate: rate ?? this.rate);
}

class Reader extends ChangeNotifier {
  Reader(this.out, this.settings) {
    // Another app took the audio: be quiet, and stay so.
    out.onInterrupted = stop;
  }

  final SpeechOutput out;
  final ReadSettings Function() settings;

  /// What is being read: the key its screen gave it; null when silent.
  Object? get speaking => _speaking;
  Object? _speaking;

  final _queue = <String>[];
  String _language = '';
  bool _pumping = false;
  Completer<bool>? _reading;

  /// Counts starts and stops, so a sentence that returns late knows it
  /// was overtaken.
  int _run = 0;

  /// The live answer being followed, how many of its sentences were
  /// queued, and whether more may come.
  Object? _live;
  int _liveQueued = 0;
  bool _liveOpen = false;

  /// A live answer the user silenced: its later sentences stay unsaid.
  Object? _muted;

  bool isSpeaking(Object key) => _speaking == key;

  /// The speaker button: reads [markdown], or stops when it is being read.
  void toggle(Object key, String markdown) {
    if (_speaking == key) return stop();
    unawaited(read(key, markdown));
  }

  /// True once a complete answer has finished playing and released audio.
  Future<bool> read(Object key, String markdown) {
    _begin(key);
    final reading = _reading = Completer<bool>();
    _language = guessLanguage(markdown);
    _queue.addAll(speechText(markdown));
    _liveOpen = false;
    unawaited(_pump());
    return reading.future;
  }

  /// A live answer grew, or ended ([done]). Complete sentences that
  /// were not queued yet are; the last one of a growing text may still
  /// be half written and waits.
  void feed(Object key, String markdown, {required bool done}) {
    if (_muted == key) return;
    final sentences = speechText(markdown);
    if (!done && sentences.isNotEmpty) sentences.removeLast();
    if (_live != key) {
      if (sentences.isEmpty) return;
      _begin(key);
      _live = key;
      _liveQueued = 0;
    }
    _liveOpen = !done;
    if (sentences.length > _liveQueued) {
      _language = guessLanguage(markdown);
      _queue.addAll(sentences.sublist(_liveQueued));
      _liveQueued = sentences.length;
    }
    _pump();
  }

  void _begin(Object key) {
    _finishReading(false);
    _run++;
    _queue.clear();
    _live = null;
    _muted = null;
    _speaking = key;
    unawaited(out.stop());
    _changed();
  }

  /// Silence: on a tap, on send, on Stop, on leaving the chat, when the
  /// audio is taken away.
  void stop() {
    if (_speaking == null && _queue.isEmpty) return;
    _run++;
    _queue.clear();
    if (_live != null && _liveOpen) _muted = _live;
    _live = null;
    _speaking = null;
    _finishReading(false);
    unawaited(out.stop());
    _changed();
  }

  void _finishReading(bool finished) {
    _reading?.complete(finished);
    _reading = null;
  }

  bool _disposed = false;

  /// A screen that closes after the reader (the app shutting down) may
  /// still ask for silence.
  void _changed() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _queue.clear();
    _run++;
    _finishReading(false);
    unawaited(out.stop());
    super.dispose();
  }

  /// Says the queue, one sentence at a time, so a stop is never more
  /// than a sentence late even with an engine that will not be cut off.
  Future<void> _pump() async {
    if (_pumping) return;
    _pumping = true;
    final run = _run;
    while (_queue.isNotEmpty && run == _run) {
      final s = settings();
      await out.speak(_queue.removeAt(0), voice: TtsVoice.parse(s.voice), language: _language, rate: s.rate);
    }
    _pumping = false;
    if (run != _run) {
      // Overtaken by a new start: that one's queue is waiting.
      if (_queue.isNotEmpty) unawaited(_pump());
      return;
    }
    if (_liveOpen) return; // more of the answer is to come
    _live = null;
    // Give audio back before handing the turn to a microphone.
    await out.stop();
    if (run != _run) return;
    _speaking = null;
    _finishReading(true);
    _changed();
  }
}
