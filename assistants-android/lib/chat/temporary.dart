/// The temporary chats this app has open (docs/API.md, "Temporary
/// chats"). The server lists them nowhere: a client reaches one by the
/// id it was given, and keeps that id in memory only. This list is
/// that memory. Nothing here is ever written to the preferences, the
/// offline queue or a notification, so the chats are out of reach when
/// the app's process dies (the server ends them when their time is up).
library;

import 'package:flutter/foundation.dart';

/// One temporary chat that lives, as far as this app knows.
class TempChat {
  TempChat(this.bot, this.id, this.expires);
  final String bot;
  final String id;

  /// When it ends unless something is said in it before; as last heard.
  DateTime? expires;
}

class TempChats extends ChangeNotifier {
  final _open = <TempChat>[];

  /// The saved chat last on screen, by bot: where "Saved" goes back to
  /// out of a temporary one.
  final saved = <String, String>{};

  /// The open temporary chats of [bot], oldest first.
  List<TempChat> of(String bot) => [for (final c in _open) if (c.bot == bot) c];

  /// How many this app knows of, over all bots.
  int get count => _open.length;

  /// What the server's list says is open: the chats this app held that
  /// are not in it have ended, and their rows go.
  void reconcile(Set<String> live) {
    final before = _open.length;
    _open.removeWhere((c) => !live.contains(c.id));
    if (_open.length != before) notifyListeners();
  }

  bool has(String chat) => _open.any((c) => c.id == chat);

  /// A chat was made, or its end has moved.
  void keep(String bot, String chat, DateTime? expires) {
    final known = _open.where((c) => c.id == chat).firstOrNull;
    if (known == null) {
      _open.add(TempChat(bot, chat, expires));
    } else if (expires == null || known.expires == expires) {
      return;
    } else {
      known.expires = expires;
    }
    notifyListeners();
  }

  /// The chat has ended.
  void forget(String chat) {
    final before = _open.length;
    _open.removeWhere((c) => c.id == chat);
    if (_open.length != before) notifyListeners();
  }

  /// Signed out: the chats were another server's.
  void clear() {
    saved.clear();
    if (_open.isEmpty) return;
    _open.clear();
    notifyListeners();
  }
}
