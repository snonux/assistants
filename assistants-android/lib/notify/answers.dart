/// Notifications for answers that arrived while the app was not open:
/// the results of scheduled tasks, and answers that finished after the
/// person left. The background job asks the server which chats are
/// unread (GET /api/unread) and shows one notification per bot.
///
/// **Never twice.** What was notified is remembered per chat with the
/// time of its newest answer (`last_answer`): a chat is news again only
/// when that time moved. The memory is in the preferences, which the
/// app and the background job share.
///
/// No Flutter widgets here: the WorkManager isolate runs it.
library;

import 'dart:convert';

import 'package:answer_notify/answer_notify.dart';
import 'package:flutter/services.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../chat/unread.dart';
import '../models/label.dart';
import '../offline/background.dart';

/// One notification: a bot's unread chats.
class AnswerNote {
  const AnswerNote({required this.bot, required this.title, this.text = '', this.chat = '', String tag = ''})
      : tag = tag == '' ? bot : tag;

  /// What the notification is called: showing one with the same tag
  /// replaces it. The bot's id for its new answers (one per bot); a
  /// waiting question of its browser has a tag of its own.
  final String tag;

  /// The bot's id: whose chat a tap opens.
  final String bot;

  /// "Coach: 2 new answers".
  final String title;

  /// The newest answer's preview, when the person chose to see it.
  final String text;

  /// The chat a tap opens; empty for several (the bot's chat list).
  final String chat;
}

/// What the lock screen shows instead of a notification's content.
const publicNoteTitle = 'New answers';

/// Longest preview put into a notification.
const notePreviewLimit = 300;

/// Shows and removes notifications. An interface so tests need no phone.
abstract class NotePlatform {
  Future<void> show(AnswerNote note);
  Future<void> cancel(String bot);
  Future<void> cancelAll();

  /// The app may show notifications (permission and system switch).
  Future<bool> allowed();

  /// The app is on screen: the person sees new answers there.
  Future<bool> foreground();
}

/// The answer_notify plugin (packages/answer_notify). Where it does not
/// exist (another platform, a test) nothing is shown and nothing is
/// allowed.
class AndroidNotes implements NotePlatform {
  const AndroidNotes();
  static const _plugin = AnswerNotify();

  @override
  Future<void> show(AnswerNote n) =>
      _quiet(() => _plugin.show(tag: n.tag, title: n.title, text: n.text, publicTitle: publicNoteTitle, bot: n.bot, chat: n.chat));

  @override
  Future<void> cancel(String bot) => _quiet(() => _plugin.cancel(bot));

  @override
  Future<void> cancelAll() => _quiet(_plugin.cancelAll);

  @override
  Future<bool> allowed() => _ask(_plugin.allowed);

  @override
  Future<bool> foreground() => _ask(_plugin.foreground);

  Future<void> _quiet(Future<void> Function() call) async {
    try {
      await call();
    } on MissingPluginException {
      // Not on Android.
    } on PlatformException {
      // The system refused (notifications were just switched off).
    }
  }

  Future<bool> _ask(Future<bool> Function() call) async {
    try {
      return await call();
    } on MissingPluginException {
      return false;
    } on PlatformException {
      return false;
    }
  }
}

class NoNotes implements NotePlatform {
  const NoNotes();

  @override
  Future<void> show(AnswerNote note) async {}
  @override
  Future<void> cancel(String bot) async {}
  @override
  Future<void> cancelAll() async {}
  @override
  Future<bool> allowed() async => false;
  @override
  Future<bool> foreground() async => false;
}

/// The settings' keys in the preferences (the job reads them itself).
const notifyEveryKey = 'notify_check';
const notifyTextKey = 'notify_text';
const _seenKey = 'notify_seen';
const _shownKey = 'notify_shown';
const _lastKey = 'notify_last_check';

/// "Check for new answers in the background" as it applies: the chosen
/// interval, hourly when nothing was chosen yet, and Off whenever the
/// app may not show notifications (a check would be for nothing). So
/// the default is hourly where no permission is needed (before Android
/// 13), and Off until the person switches it on where one is.
BackgroundRetry effectiveNotify(String? stored, {required bool allowed}) =>
    allowed ? BackgroundRetry.named(stored) : BackgroundRetry.off;

/// "Coach: 2 new answers", with the newest preview when [showText].
/// [chats] are one bot's unread chats, newest first.
AnswerNote noteFor(List<UnreadChat> chats, {required bool showText}) {
  final first = chats.first, n = chats.length;
  // "Dr. Lagos · Nutritionist": the bot as the app names it everywhere.
  final name = first.botName.isEmpty ? 'Assistant' : botLabel(first.botName, first.botRole);
  final preview = first.lastPreview.replaceAll(RegExp(r'\s+'), ' ').trim();
  return AnswerNote(
    bot: first.bot,
    title: '$name: $n new ${n == 1 ? 'answer' : 'answers'}',
    text: !showText
        ? ''
        : preview.length > notePreviewLimit
            ? '${preview.substring(0, notePreviewLimit)}…'
            : preview,
    chat: n == 1 ? first.chat : '',
  );
}

class AnswerNotifier {
  AnswerNotifier(this.prefs, this.platform);
  final SharedPreferences prefs;
  final NotePlatform platform;

  bool get showText => prefs.getBool(notifyTextKey) ?? false;

  /// Chat id → the `last_answer` it was notified with.
  Map<String, String> _seen() => _map(_seenKey).map((k, v) => MapEntry(k, v is String ? v : ''));

  /// Bot id → the chats its notification stands for.
  Map<String, List<String>> _shown() =>
      _map(_shownKey).map((k, v) => MapEntry(k, v is List ? v.whereType<String>().toList() : <String>[]));

  Map<String, dynamic> _map(String key) {
    try {
      final j = jsonDecode(prefs.getString(key) ?? '{}');
      return j is Map<String, dynamic> ? j : {};
    } on FormatException {
      return {};
    }
  }

  static String _stamp(UnreadChat c) => c.lastAnswer?.toUtc().toIso8601String() ?? '';

  /// Whether a check is due: the last one is [every] ago, less a
  /// little (the job's own clock is not exact). The job may run more
  /// often than this setting asks, for the offline queue.
  bool due(Duration every, {DateTime? now}) {
    final last = DateTime.tryParse(prefs.getString(_lastKey) ?? '');
    if (last == null) return true;
    return (now ?? DateTime.now()).difference(last) >= every - const Duration(minutes: 5);
  }

  Future<void> checked({DateTime? now}) => prefs.setString(_lastKey, (now ?? DateTime.now()).toUtc().toIso8601String());

  /// Takes the server's list of unread chats ([unread], newest first)
  /// and shows a notification for every bot that has one that was not
  /// notified yet; removes those of bots with nothing unread any more
  /// (read on another device). Returns the notifications shown.
  Future<List<AnswerNote>> notify(List<UnreadChat> unread) async {
    final seen = _seen(), shown = _shown();
    final byBot = <String, List<UnreadChat>>{};
    for (final c in unread) {
      byBot.putIfAbsent(c.bot, () => []).add(c);
    }
    final notes = <AnswerNote>[];
    for (final chats in byBot.values) {
      if (chats.every((c) => seen[c.chat] == _stamp(c))) continue; // old news
      final note = noteFor(chats, showText: showText);
      await platform.show(note);
      notes.add(note);
      shown[note.bot] = [for (final c in chats) c.chat];
    }
    for (final bot in shown.keys.where((b) => !byBot.containsKey(b)).toList()) {
      await platform.cancel(bot);
      shown.remove(bot);
    }
    // Only what is still unread is remembered: a chat that was read
    // can become news again only with a newer answer.
    await prefs.setString(_seenKey, jsonEncode({for (final c in unread) c.chat: _stamp(c)}));
    await prefs.setString(_shownKey, jsonEncode(shown));
    return notes;
  }

  /// The chat is being read in the app: a notification that stands for
  /// it alone goes; one for several chats stays until they are read.
  Future<void> chatRead(String bot, String chat) async {
    final shown = _shown();
    final chats = shown[bot];
    if (chats == null) return;
    chats.remove(chat);
    if (chats.isEmpty) {
      shown.remove(bot);
      await platform.cancel(bot);
    }
    await prefs.setString(_shownKey, jsonEncode(shown));
  }

  /// Switched off, or signed out: nothing stays on screen or in memory.
  Future<void> reset() async {
    await platform.cancelAll();
    for (final key in [_seenKey, _shownKey, _lastKey]) {
      await prefs.remove(key);
    }
  }
}
