/// Android's NotificationManager for the app, over one method channel
/// (android/.../AnswerNotifyPlugin.kt). It works without an activity,
/// so the background job's isolate can use it.
library;

import 'package:flutter/services.dart';

class AnswerNotify {
  const AnswerNotify();

  static const _channel = MethodChannel('org.buetow.assistants/notify');

  /// Shows (or replaces) the notification called [tag]. A tap starts
  /// the app with [bot] and [chat] (see MainActivity). On the lock
  /// screen only [publicTitle] is shown. [silent]: no sound again for
  /// one that is replaced.
  Future<void> show({
    required String tag,
    required String title,
    String text = '',
    String publicTitle = '',
    String bot = '',
    String chat = '',
    bool silent = false,
  }) =>
      _channel.invokeMethod<void>('show', {
        'tag': tag,
        'title': title,
        'text': text,
        'publicTitle': publicTitle,
        'bot': bot,
        'chat': chat,
        'silent': silent,
      });

  Future<void> cancel(String tag) => _channel.invokeMethod<void>('cancel', {'tag': tag});

  Future<void> cancelAll() => _channel.invokeMethod<void>('cancelAll');

  /// Whether the app may show notifications at all: the permission
  /// (Android 13 and later) and the switch in the system's settings.
  Future<bool> allowed() async => await _channel.invokeMethod<bool>('allowed') ?? false;

  /// Whether the app is on screen right now.
  Future<bool> foreground() async => await _channel.invokeMethod<bool>('foreground') ?? false;
}
