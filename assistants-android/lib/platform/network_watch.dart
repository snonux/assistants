/// Tells the app when the phone gets a network (again), so the offline
/// queue is tried at once instead of at its next timer. MainActivity.kt
/// listens with ConnectivityManager; no plugin.
library;

import 'dart:async';

import 'package:flutter/services.dart';

abstract class NetworkWatch {
  /// Fires when a network becomes available.
  Stream<void> get available;
}

class AndroidNetworkWatch implements NetworkWatch {
  AndroidNetworkWatch() {
    _channel.setMethodCallHandler((call) async {
      if (call.method == 'available') _available.add(null);
    });
    // Starts the listener on the Android side; absent elsewhere.
    unawaited(_channel.invokeMethod<void>('watch').catchError((Object _) {}));
  }

  static const _channel = MethodChannel('org.buetow.assistants/network');
  final _available = StreamController<void>.broadcast();

  @override
  Stream<void> get available => _available.stream;
}

class NoNetworkWatch implements NetworkWatch {
  const NoNetworkWatch();

  @override
  Stream<void> get available => const Stream.empty();
}
