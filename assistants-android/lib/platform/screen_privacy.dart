/// Android's FLAG_SECURE for the app's window: no screenshots, and a
/// blank card in the app switcher. Set while a temporary chat is on
/// screen, when the setting says so.
library;

import 'package:flutter/services.dart';

/// Counts who wants the window hidden: two chat screens overlap for a
/// moment when one replaces the other, and the flag must not drop
/// between them.
abstract class ScreenPrivacy {
  int _holders = 0;

  /// Whether the window is hidden right now.
  bool get hidden => _holders > 0;

  Future<void> acquire() async {
    _holders++;
    if (_holders == 1) await apply(true);
  }

  Future<void> release() async {
    if (_holders == 0) return;
    _holders--;
    if (_holders == 0) await apply(false);
  }

  /// Tells the platform.
  Future<void> apply(bool secure);
}

/// Other platforms, and tests.
class NoScreenPrivacy extends ScreenPrivacy {
  @override
  Future<void> apply(bool secure) async {}
}

class AndroidScreenPrivacy extends ScreenPrivacy {
  static const _channel = MethodChannel('org.buetow.assistants/platform');

  @override
  Future<void> apply(bool secure) async {
    try {
      await _channel.invokeMethod<void>('secure', secure);
    } on PlatformException {
      // Not hidden then: the chat itself works without it.
    } on MissingPluginException {
      // No Android under the app (a test, another platform).
    }
  }
}
