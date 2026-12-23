/// The server's stream of what to load again (docs/API.md, "Changes"):
/// a list or the group room has changed, on whatever device. It only
/// makes the screens ask sooner than their timers, which go on: for a
/// server without it, and while the connection is gone.
library;

import 'dart:async';
import 'dart:convert';

import '../models/json.dart';
import 'api.dart';
import 'transport.dart';

/// What to load again.
class Changes {
  const Changes({this.lists = false, this.group = false});

  /// The bots, or one bot's chats.
  final bool lists;

  /// The group room.
  final bool group;

  /// Null for a record that says nothing of the kind (a ping).
  static Changes? of(Json record) {
    switch (str(record, 'type')) {
      case 'listening': // nothing is missed from now on: load all once
        return const Changes(lists: true, group: true);
      case 'changed':
        final what = objects(record, 'changes').map((c) => str(c, 'what')).toSet();
        return Changes(lists: what.contains('bots') || what.contains('chats'), group: what.contains('group'));
    }
    return null;
  }
}

/// Keeps the connection open until [close], which also ends one that is
/// just being made. A plain class and not an `async*` function: that one
/// would hold its socket until the next record after it was cancelled.
class ChangeFeed {
  ChangeFeed(this._api, {this.retry = const Duration(seconds: 10), this.silence = const Duration(seconds: 60)}) {
    unawaited(_connect());
  }

  final ApiClient _api;

  /// How long to wait before connecting again.
  final Duration retry;

  /// A connection that says nothing for this long is dead: the server
  /// sends a ping every 25 seconds.
  final Duration silence;

  final _out = StreamController<Changes>();
  WireSocket? _socket;
  Timer? _timer; // the silence while connected, the wait otherwise
  bool _closed = false;

  Stream<Changes> get stream => _out.stream;

  Future<void> _connect() async {
    try {
      final socket = await _api.openEvents();
      if (_closed) return unawaited(socket.close());
      _socket = socket;
      _listenOut(socket);
      socket.messages.listen((text) {
        if (_socket != socket) return;
        _listenOut(socket);
        final record = jsonDecode(text);
        final changes = record is Json ? Changes.of(record) : null;
        if (changes != null) _out.add(changes);
      }, onError: (Object _) => _lost(socket), onDone: () => _lost(socket));
    } on ApiException {
      _again();
    }
  }

  void _listenOut(WireSocket socket) {
    _timer?.cancel();
    _timer = Timer(silence, () => _lost(socket));
  }

  void _lost(WireSocket socket) {
    if (_socket != socket) return;
    _socket = null;
    unawaited(socket.close());
    _again();
  }

  void _again() {
    _timer?.cancel();
    if (!_closed) _timer = Timer(retry, () => unawaited(_connect()));
  }

  void close() {
    _closed = true;
    _timer?.cancel();
    final socket = _socket;
    _socket = null;
    if (socket != null) unawaited(socket.close());
    unawaited(_out.close());
  }
}
