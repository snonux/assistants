/// "Waiting for you": which chats have a question of the bot's browser
/// open (docs/API.md, "Browser and vault"), for the marks in the lists,
/// and the notification for one that arrives while the app is behind
/// another. No widgets here.
///
/// The chat that is open tells this from its stream; the lists ask the
/// one all-chats route, or, on a server from before it, the per-chat
/// route for the chats that are answering right now. Kept in memory
/// only. The native push service handles alerts after the process dies.
library;

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../chat/confirmations.dart';
import '../models/bot.dart';
import '../models/chat.dart';
import '../net/api.dart';
import 'answers.dart';

/// The notification's tag for a bot's waiting question: its own, so
/// that it neither replaces nor is removed with "2 new answers".
String confirmTag(String bot) => 'confirm:$bot';

/// The notification for a question. The title names the bot and that
/// it waits; what is asked and where it would go only when the person
/// chose to see message text in notifications (the origin is a page's).
AnswerNote confirmNoteFor(Bot bot, String chat, Confirmation c, {required bool showText}) => AnswerNote(
      tag: confirmTag(bot.id),
      bot: bot.id,
      chat: chat,
      title: '${bot.label}: $waitingMark',
      text: showText ? '${c.title} ${c.origin}'.trim() : '',
    );

class ConfirmNotes extends ChangeNotifier {
  ConfirmNotes(this.platform);
  final NotePlatform platform;

  /// "bot/chat" of the chats known to wait.
  final _waiting = <String>{};

  /// The bots with a notification on screen.
  final _noted = <String>{};

  bool chatWaits(String bot, String chat) => _waiting.contains('$bot/$chat');
  bool botWaits(String bot) => _waiting.any((k) => k.startsWith('$bot/'));

  void _set(String bot, String chat, bool waiting) {
    final changed = waiting ? _waiting.add('$bot/$chat') : _waiting.remove('$bot/$chat');
    if (changed) _tell();
  }

  bool _disposed = false;
  int _revision = 0;

  /// The lists hear of a change after the frame at hand: a chat tells
  /// what its stream said while it is being built, and a list may not
  /// be marked for rebuilding in that moment.
  void _tell() => scheduleMicrotask(() {
        if (!_disposed) notifyListeners();
      });

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  /// The open chat says whether its browser asks something. Once
  /// nothing waits for the bot any more, its notification goes.
  void follow(String bot, String chat, {required bool waiting}) {
    _revision++;
    _set(bot, chat, waiting);
    if (!waiting && !botWaits(bot)) _cancel(bot);
  }

  /// The person is looking at the chat: the card is the notice.
  Future<void> seen(String bot) async => _cancel(bot);

  void _cancel(String bot) {
    if (_noted.remove(bot)) platform.cancel(confirmTag(bot));
  }

  /// A question arrived while the app is not in front.
  Future<void> announce(Bot bot, String chat, Confirmation c, {required bool showText}) async {
    if (!await platform.allowed()) return;
    _noted.add(bot.id);
    await platform.show(confirmNoteFor(bot, chat, c, showText: showText));
  }

  /// Asks every chat's questions in one request. False when the
  /// server has no such route (an older one), so the caller can fall
  /// back to [check] and [checkBots].
  Future<bool> checkAll(ApiClient api) async {
    final revision = ++_revision;
    try {
      final questions = await api.confirmationsAll();
      if (_disposed || revision != _revision) return true;
      final now = <String>{};
      for (final q in questions) {
        final bot = q['bot_id'];
        final chat = q['chat_id'];
        if (bot is String && chat is String) now.add('$bot/$chat');
      }
      if (setEquals(_waiting, now)) return true;
      _waiting
        ..clear()
        ..addAll(now);
      for (final bot in _noted.toList()) {
        if (!now.any((k) => k.startsWith('$bot/'))) _cancel(bot);
      }
      _tell();
      return true;
    } on ApiException {
      // Fallback belongs to the current poll. An old failure must
      // not launch a new check after sign-out or a newer update.
      return _disposed || revision != _revision;
    }
  }

  /// Asks the server about the chats of [bot] that are answering: a
  /// question can only wait in one of those. Failures change nothing.
  Future<void> check(ApiClient api, String bot, List<ChatInfo> chats) async {
    for (final c in chats) {
      if (!c.running) {
        _set(bot, c.id, false);
        continue;
      }
      try {
        _set(bot, c.id, (await api.confirmations(bot, c.id)).isNotEmpty);
      } on ApiException {
        // Not known: the mark stays as it was.
      }
    }
  }

  /// The same for the list of bots: only those with a run in flight
  /// are asked for their chats; the others cannot be waiting.
  Future<void> checkBots(ApiClient api, List<Bot> bots) async {
    for (final b in bots) {
      if (b.running == 0) {
        final gone = _waiting.where((k) => k.startsWith('${b.id}/')).toList();
        if (gone.isEmpty) continue;
        _waiting.removeAll(gone);
        _tell();
        continue;
      }
      try {
        await check(api, b.id, await api.chats(b.id));
      } on ApiException {
        // Not known.
      }
    }
  }

  /// Signed out: nothing of that server stays.
  void clear() {
    _revision++;
    for (final bot in _noted.toList()) {
      _cancel(bot);
    }
    _waiting.clear();
    _tell();
  }
}
