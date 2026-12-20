import 'dart:async';

import 'package:flutter/foundation.dart';

import '../platform/speech.dart';
import 'chat_session.dart';
import 'messages.dart';
import 'outbox.dart';
import 'reader.dart';

enum VoicePhase { off, listening, waiting, speaking, paused }

/// A foreground conversation made of short recognition turns. Replies
/// follow the local prompt ID so a run started elsewhere is never read
/// as the answer to an utterance here.
class VoiceChat extends ChangeNotifier {
  VoiceChat(this.session, this.input, this.reader, this.canListen) {
    reader.addListener(_readerChanged);
  }

  final ChatSession session;
  final SpeechInput input;
  final Reader reader;
  final bool Function() canListen;
  VoicePhase phase = VoicePhase.off;
  String note = '';

  bool get active => phase != VoicePhase.off;
  final Object _voiceKey = Object();
  int _generation = 0;
  String? _prompt;

  void _set(VoicePhase next, [String message = '']) {
    phase = next;
    note = message;
    notifyListeners();
  }

  Future<void> listen() async {
    if ((phase != VoicePhase.off && phase != VoicePhase.paused) || !canListen()) return;
    final generation = ++_generation;
    var utterance = '';
    _set(VoicePhase.listening);
    try {
      await input.listen(
        finalOnly: true,
        onText: (text) => utterance = text.trim(),
        onDone: () {
          // A stopped recogniser can still deliver its last callback.
          if (generation == _generation && phase == VoicePhase.listening) _heard(utterance);
        },
      );
    } on Exception {
      if (generation == _generation && phase == VoicePhase.listening) {
        _set(VoicePhase.paused, 'Voice recognition is unavailable.');
      }
    }
  }

  void _heard(String text) {
    if (!canListen()) return stop();
    if (text.isEmpty) return _set(VoicePhase.paused, 'No speech heard.');
    final id = newClientId();
    _prompt = id;
    _set(VoicePhase.waiting);
    unawaited(session.send(text, clientId: id));
  }

  void sync() {
    if (!active) return;
    if (session.link == LinkState.reconnecting || session.link == LinkState.gone || session.ended != null) {
      return stop();
    }
    if (phase == VoicePhase.listening && session.busy) return stop();
    if (phase != VoicePhase.waiting || session.busy) return;
    final id = _prompt;
    final pending = session.outbox.where((m) => m.clientId == id).firstOrNull;
    if (pending != null && pending.state != SendState.failed) return;
    final reply = _reply(id);
    if (reply == null) return _set(VoicePhase.paused, 'No spoken reply.');
    unawaited(_read(reply));
  }

  Msg? _reply(String? id) {
    final messages = session.transcript.messages;
    Msg? answer;
    for (final m in messages.reversed) {
      if (m.role == 'user') return m.localClientId == id ? answer : null;
      if (m.role == 'assistant' && m.stopReason != 'toolUse' && answer == null) {
        if (m.stopReason == 'error' || m.stopReason == 'aborted' || m.text.trim().isEmpty) return null;
        answer = m;
      }
    }
    return null;
  }

  Future<void> _read(Msg reply) async {
    final generation = _generation;
    _set(VoicePhase.speaking);
    final finished = await reader.read(_voiceKey, reply.text);
    if (generation != _generation) return;
    if (!finished) return stop();
    if (!canListen()) return stop();
    _set(VoicePhase.paused);
    await listen();
  }

  void _readerChanged() {
    if (phase == VoicePhase.listening && reader.speaking != null) stop();
  }

  void stop() {
    if (!active) return;
    _generation++;
    final wasListening = phase == VoicePhase.listening;
    _prompt = null;
    _set(VoicePhase.off);
    if (wasListening) unawaited(input.cancel());
    if (reader.isSpeaking(_voiceKey)) reader.stop();
  }

  @override
  void dispose() {
    reader.removeListener(_readerChanged);
    _generation++;
    if (phase == VoicePhase.listening) unawaited(input.cancel());
    phase = VoicePhase.off;
    scheduleMicrotask(() {
      if (reader.isSpeaking(_voiceKey)) reader.stop();
    });
    super.dispose();
  }
}
