/// The activity's side of the "new answers" notifications: asking for
/// the permission, and what a tapped notification wants opened.
/// MainActivity.kt does the Android side; showing and clearing the
/// notifications is lib/notify/answers.dart.
library;

import 'dart:async';

import 'package:flutter/services.dart';

/// The chat a notification leads to; an empty [chat] means the bot's
/// list of chats (several of them have news).
class ChatTarget {
  const ChatTarget(this.bot, this.chat);
  final String bot;
  final String chat;

  bool get approvals => bot.isEmpty;

  const ChatTarget.approvals() : bot = '', chat = '';

  static ChatTarget? decode(Object? raw) {
    if (raw is! Map) return null;
    if (raw['approval'] == 'pending') return const ChatTarget.approvals();
    final bot = raw['bot'];
    final chat = raw['chat'];
    return bot is String && bot.isNotEmpty
        ? ChatTarget(bot, chat is String ? chat : '')
        : null;
  }
}

abstract class NotificationGate {
  /// Asks the person (Android 13 and later; a no-op that answers true
  /// before); whether the app may show notifications afterwards.
  Future<bool> request();

  /// The notification the app was started by, once; else null.
  Future<ChatTarget?> initial();

  /// Notifications tapped while the app runs.
  Stream<ChatTarget> get taps;
}

class AndroidNotificationGate implements NotificationGate {
  AndroidNotificationGate() {
    _channel.setMethodCallHandler((call) async {
      final target = call.method == 'open'
          ? ChatTarget.decode(call.arguments)
          : null;
      if (target != null) _taps.add(target);
    });
  }

  static const _channel = MethodChannel('org.buetow.assistants/notify_gate');
  final _taps = StreamController<ChatTarget>.broadcast();

  @override
  Stream<ChatTarget> get taps => _taps.stream;

  @override
  Future<bool> request() async {
    try {
      return await _channel.invokeMethod<bool>('request') ?? false;
    } on MissingPluginException {
      return false; // not on Android
    }
  }

  @override
  Future<ChatTarget?> initial() async {
    try {
      return ChatTarget.decode(await _channel.invokeMethod<Object?>('initial'));
    } on MissingPluginException {
      return null;
    }
  }
}

/// Tests and other platforms: nothing is asked, nothing is tapped.
class NoNotificationGate implements NotificationGate {
  const NoNotificationGate({this.grants = false});

  /// What [request] answers.
  final bool grants;

  @override
  Future<bool> request() async => grants;

  @override
  Future<ChatTarget?> initial() async => null;

  @override
  Stream<ChatTarget> get taps => const Stream.empty();
}
