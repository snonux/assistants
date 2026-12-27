import 'dart:async';
import 'dart:isolate';
import 'dart:ui' show IsolateNameServer;

/// Serializes a short preferences edit across the app and worker isolates.
/// Keep network requests outside the lock. Edits must not re-enter it.
class PreferencesLock {
  PreferencesLock(this._name);
  final String _name;
  Future<void>? _pending;

  // Flutter's name registry is shared by the app and worker isolates in
  // this process. Registration claims a free name atomically.
  Future<void> _acquire() async {
    final self = Isolate.current.controlPort;
    while (!IsolateNameServer.registerPortWithName(self, _name)) {
      await Future<void>.delayed(const Duration(milliseconds: 10));
      final owner = IsolateNameServer.lookupPortByName(_name);
      if (owner == null || owner == self) continue;

      // WorkManager may have killed the isolate before its finally ran.
      // A living isolate answers even while waiting for preferences.
      final reply = ReceivePort();
      try {
        Isolate(owner).ping(reply.sendPort);
        await reply.first.timeout(const Duration(seconds: 5));
      } on TimeoutException {
        if (IsolateNameServer.lookupPortByName(_name) == owner) {
          IsolateNameServer.removePortNameMapping(_name);
        }
      } finally {
        reply.close();
      }
    }
  }

  bool get _ownsLock => IsolateNameServer.lookupPortByName(_name) == Isolate.current.controlPort;

  // Preserve call order within an isolate even when the first edit
  // has to wait for the worker (e.g. holding and releasing a message).
  Future<T> update<S, T>(Future<S> Function() read, Future<T> Function(S) write) async {
    final previous = _pending;
    final done = Completer<void>();
    _pending = done.future;
    if (previous != null) await previous;
    try {
      while (true) {
        await _acquire();
        try {
          final snapshot = await read();
          if (!_ownsLock) continue; // Suspended long enough to miss a ping.
          return await write(snapshot);
        } finally {
          if (_ownsLock) IsolateNameServer.removePortNameMapping(_name);
        }
      }
    } finally {
      if (_pending == done.future) _pending = null;
      done.complete();
    }
  }

  Future<void> run(Future<void> Function() write) => update<void, void>(() async {}, (_) => write());
}
