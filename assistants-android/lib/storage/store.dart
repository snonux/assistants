/// Where the app keeps its settings: the server address and proxy user in
/// shared preferences, the server's password and the proxy password in the Android
/// keystore-backed secure storage.
library;

import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';
import 'package:shared_preferences_platform_interface/types.dart';

import '../chat/chat_session.dart';
import '../chat/reader.dart';
import '../editing/modal.dart';
import '../net/endpoint.dart';
import 'preferences_lock.dart';

/// Secrets by name. An interface so tests need no keystore.
abstract class SecretStore {
  Future<String> read(String key);
  Future<void> write(String key, String value);
}

class KeystoreSecrets implements SecretStore {
  const KeystoreSecrets();
  static const _storage = FlutterSecureStorage();

  @override
  Future<String> read(String key) async => await _storage.read(key: key) ?? '';

  @override
  Future<void> write(String key, String value) => _storage.write(key: key, value: value);
}

class MemorySecrets implements SecretStore {
  final values = <String, String>{};

  @override
  Future<String> read(String key) async => values[key] ?? '';

  @override
  Future<void> write(String key, String value) async => values[key] = value;
}

/// The selected backend and its optional partner.
class ServerSettings {
  const ServerSettings({required this.url, this.otherUrl = '', this.onSecondary = false, this.username = '', this.password = '', this.token = ''});

  // Keep url as the active address for background workers and older installs.
  final String url;
  final String otherUrl;
  final bool onSecondary;
  String get primaryUrl => onSecondary ? otherUrl : url;
  String get secondaryUrl => onSecondary ? url : otherUrl;
  final String username;
  final String password;
  final String token;

  Endpoint get endpoint =>
      Endpoint(normalizeBaseUrl(url), token: token,
          username: onSecondary ? '' : username, password: onSecondary ? '' : password);

  /// Plain http sends the token and every message unencrypted.
  bool get isCleartext => endpoint.base.scheme == 'http';
}

const _serverKey = 'server';
const _generationKey = 'server_generation';
const _editorKeysKey = 'editor_keys';
const _tokenKey = 'token';
const _passwordKey = 'proxy_password';

/// The key set called [name] ("standard", "vi", "helix"), in the
/// preferences and in the server's settings alike; null for anything else.
EditorKeys? editorKeysNamed(Object? name) {
  for (final k in EditorKeys.values) {
    if (k.name == name) return k;
  }
  return null;
}

/// Whether saving [nextURL] changes servers. A damaged or unreadable
/// saved address is treated as a change: it must never leave old data
/// visible to the new server.
bool serverChanged(String? saved, String nextURL) {
  if (saved == null) return false;
  try {
    final decoded = jsonDecode(saved);
    if (decoded is! Map<String, dynamic>) return true;
    final previous = decoded['url'];
    if (previous is! String) return true;
    return normalizeBaseUrl(previous) != normalizeBaseUrl(nextURL);
  } on FormatException {
    return true;
  } on TypeError {
    return true;
  }
}

/// Switching roles is explicit. Editing the active address or replacing
/// an already configured pair must not forward old work to a new server.
bool switchesBackend(ServerSettings? old, ServerSettings next) {
  if (old == null || old.onSecondary == next.onSecondary || next.secondaryUrl.isEmpty) return false;
  return _sameServers(old, next);
}

// Adding the first secondary opts it into sharing. Once paired, both
// addresses matter, even if the owner edits the inactive one first.
bool _sameServers(ServerSettings old, ServerSettings next) {
  try {
    return normalizeBaseUrl(old.primaryUrl) == normalizeBaseUrl(next.primaryUrl) &&
        (old.secondaryUrl.isEmpty || normalizeBaseUrl(old.secondaryUrl) == normalizeBaseUrl(next.secondaryUrl));
  } on FormatException {
    return false;
  }
}

/// Reads and writes [ServerSettings], each part where it belongs.
class SettingsStore implements HistoryCache {
  SettingsStore(this._prefs, this._secrets);
  final SharedPreferences _prefs;
  final SecretStore _secrets;
  final _invalidChats = <String>{};
  final _invalidBots = <String>{};

  /// A write that started before a server change belongs to the old
  /// server and must not repopulate the new one's cache. The writers
  /// carry the generation they read before their request.
  @override
  int get cacheGeneration => _prefs.getInt(_generationKey) ?? 0;
  @override
  bool cacheCurrent(int generation) => generation == cacheGeneration;

  // A background worker has its own isolate. It must see a sign-out
  // even when the owner has already signed back in at the same address.
  Future<void> _advanceGeneration() => _prefs.setInt(_generationKey, cacheGeneration + 1);

  /// A cache write on behalf of one server, conditional on no server
  /// change having happened since [generation] was read.
  Future<void> writeServerCache(int generation, Future<void> Function() write) async {
    if (cacheCurrent(generation)) await write();
  }

  /// No late response may recreate a chat or bot the owner deleted.
  bool cacheAllowed(String bot, [String? chat]) =>
      !_invalidBots.contains(bot) && (chat == null || !_invalidChats.contains('$bot/$chat'));

  /// The preferences themselves: the offline queue keeps its list there.
  SecretStore get secrets => _secrets;
  SharedPreferences get prefs => _prefs;

  /// "Unlock with fingerprint": ask for the phone's biometrics or
  /// screen lock before showing the chats cached on it.
  bool biometricLock() => _prefs.getBool('biometric_lock') ?? false;
  Future<void> setBiometricLock(bool on) => _prefs.setBool('biometric_lock', on);

  /// "Retry queued messages in the background" (the setting's name).
  String? backgroundRetry() => _prefs.getString('queue_background');
  Future<void> setBackgroundRetry(String name) => _prefs.setString('queue_background', name);

  /// "Check for new answers in the background": the chosen interval's
  /// name, null while nothing was chosen (lib/notify/answers.dart).
  String? notifyEvery() => _prefs.getString('notify_check');
  Future<void> setNotifyEvery(String name) => _prefs.setString('notify_check', name);

  /// "Show message text in notifications"; off unless switched on.
  bool notifyText() => _prefs.getBool('notify_text') ?? false;
  Future<void> setNotifyText(bool on) => _prefs.setBool('notify_text', on);

  /// "Hide temporary chats from screenshots and the app switcher"; on
  /// unless switched off.
  bool hideTemporary() => _prefs.getBool('temp_secure') ?? true;
  Future<void> setHideTemporary(bool on) => _prefs.setBool('temp_secure', on);

  /// The bot list as the server last sent it, so that the home screen
  /// has something to show when the app starts without a connection.
  String botsCache() => _prefs.getString('bots_cache') ?? '';
  Future<void> setBotsCache(String json) async {
    if (_invalidBots.isNotEmpty) {
      try {
        final decoded = jsonDecode(json);
        if (decoded is List) {
          final kept = [for (final b in decoded) if (b is! Map || !_invalidBots.contains(b['id'])) b];
          await _prefs.setString('bots_cache', jsonEncode(kept));
          return;
        }
      } on FormatException {
        return;
      }
    }
    await _prefs.setString('bots_cache', json);
  }

  /// The chat list of one bot, and one chat's history, as the server
  /// last sent them. They are what makes a chat readable and a new
  /// message queueable when the app starts without a connection.
  /// Ordinary app-private preferences, not encrypted: the offline
  /// queue and the drafts live in the same place.
  String chatListCache(String bot) => _prefs.getString('cache:chats:$bot') ?? '';
  Future<void> setChatListCache(String bot, String json) async {
    if (!cacheAllowed(bot)) return;
    if (_invalidChats.isEmpty) {
      await _prefs.setString('cache:chats:$bot', json);
      return;
    }
    try {
      final decoded = jsonDecode(json);
      if (decoded is List) {
        final kept = [for (final c in decoded) if (c is! Map || !_invalidChats.contains('$bot/${c['id']}')) c];
        await _prefs.setString('cache:chats:$bot', jsonEncode(kept));
        return;
      }
    } on FormatException {
      return;
    }
  }

  @override
  String readHistory(String bot, String chat) => _prefs.getString('cache:history:$bot:$chat') ?? '';

  static final _historyLock = PreferencesLock('assistants.history.write');

  /// A Direct worker can outlive a sign-out or a newer foreground snapshot.
  Future<void> updateImportedHistory(
    int generation, String bot, String chat, String? Function(String history) update,
  ) {
    final before = readHistory(bot, chat);
    final key = 'flutter.cache:history:$bot:$chat';
    final deleted = 'flutter.cache:deleted:$bot:$chat', forgotten = 'flutter.cache:deleted:$bot';
    return _editHistory(generation, (values) async {
      if (!cacheAllowed(bot, chat)) return;
      // A worker may never have seen the history the app just deleted.
      // A missing snapshot alone is also normal for a first import.
      if (values[deleted] == true || values[forgotten] == true) return;
      final current = values[key] as String? ?? '';
      if (current.isEmpty && before.isNotEmpty) return; // A snapshot was evicted.
      final next = update(current);
      if (next != null) await _writeHistory(bot, chat, next);
    }, keys: {key, deleted, forgotten});
  }

  // Hold the lock from the platform read through both writes. Reloading
  // the whole preferences cache could undo unrelated settings changed
  // while the read was in flight.
  Future<void> _editHistory(int generation, Future<void> Function(Map<String, Object>) edit, {Set<String> keys = const {}}) {
    const server = 'flutter.$_serverKey', epoch = 'flutter.$_generationKey';
    final filter = PreferencesFilter(prefix: 'flutter.', allowList: {server, epoch, ...keys});
    final platform = SharedPreferencesStorePlatform.instance;
    return _historyLock.update(() => platform.getAllWithParameters(GetAllParameters(filter: filter)), (values) async {
      if (!cacheCurrent(generation) || (values[epoch] ?? 0) != generation ||
          values[server] != _prefs.getString(_serverKey)) {
        return;
      }
      await edit(values);
    });
  }

  /// The offline reader and Direct use the same snapshot. Keep the optional
  /// encrypted copy in order too, so a slow write cannot undo a deletion.
  Future<void> Function(String bot, String chat, String? json)? mirrorHistory;
  Future<void> _writeHistory(String bot, String chat, String json) async {
    final key = 'cache:history:$bot:$chat';
    if (json.isEmpty) {
      await _prefs.remove(key);
    } else {
      await _prefs.setString(key, json);
    }
    try {
      await mirrorHistory?.call(bot, chat, json.isEmpty ? null : json);
    } on Object {
      // The offline snapshot remains usable if the encrypted store fails.
    }
  }

  @override
  Future<void> writeHistory(String bot, String chat, String json) => _editHistory(cacheGeneration, (_) async {
    if (json.isNotEmpty && !cacheAllowed(bot, chat)) return;
    await _writeHistory(bot, chat, json);
  });

  @override
  Future<void> dropHistory(String bot, String chat) => writeHistory(bot, chat, '');

  @override
  Future<void> forgetChat(String bot, String chat) => dropCachedChat(bot, chat);

  /// Undo of a delete/clear: the chat is allowed in the cache again.
  Future<void> restoreChat(String bot, String chat) {
    _invalidChats.remove('$bot/$chat');
    return _editHistory(cacheGeneration, (_) async {
      await _prefs.remove('cache:deleted:$bot:$chat');
    });
  }

  /// A deleted chat: its history and its row in the cached list.
  Future<void> dropCachedChat(String bot, String chat) async {
    _invalidChats.add('$bot/$chat');
    await _editHistory(cacheGeneration, (_) async {
      await _prefs.setBool('cache:deleted:$bot:$chat', true);
      await _writeHistory(bot, chat, '');
    });
    final raw = chatListCache(bot);
    if (raw.isEmpty) return;
    try {
      final list = jsonDecode(raw);
      if (list is! List) return;
      final kept = [for (final c in list) if (c is! Map || c['id'] != chat) c];
      await setChatListCache(bot, jsonEncode(kept));
    } on FormatException {
      await _prefs.remove('cache:chats:$bot');
    }
  }

  /// A bot's cached chats: also called when its chat list is gone.
  Future<void> forgetBot(String bot) async {
    _invalidBots.add(bot);
    final prefix = 'cache:history:$bot:';
    // Include histories the worker created since the app started.
    await _editHistory(cacheGeneration, (_) async {
      await _prefs.setBool('cache:deleted:$bot', true);
      final values = await SharedPreferencesStorePlatform.instance.getAllWithParameters(
        GetAllParameters(filter: PreferencesFilter(prefix: 'flutter.$prefix')),
      );
      await _prefs.remove('cache:chats:$bot');
      final chats = {
        for (final key in _prefs.getKeys().where((k) => k.startsWith(prefix))) key.substring(prefix.length),
        for (final key in values.keys) key.substring('flutter.$prefix'.length),
      };
      for (final chat in chats) {
        await _writeHistory(bot, chat, '');
      }
    });
  }

  /// The saved server, or null before the first setup. A keystore that
  /// cannot be read leaves the secrets empty: setup then asks again.
  Future<ServerSettings?> load() async {
    final s = _addresses();
    if (s == null) return null;
    return ServerSettings(
      url: s.url, otherUrl: s.otherUrl, onSecondary: s.onSecondary, username: s.username,
      token: await _safeRead(_tokenKey),
      password: await _safeRead(_passwordKey),
    );
  }

  ServerSettings? _addresses() {
    final j = _record();
    final url = j['url'];
    if (url is! String || url.isEmpty) return null;
    if (j.containsKey('otherUrl') && j['otherUrl'] is! String) return null;
    // Installs from before the second server was called secondary saved 'onFallback'.
    final onSecondary = j['onSecondary'] ?? j['onFallback'];
    if (onSecondary != null && onSecondary is! bool) return null;
    return ServerSettings(
      url: url,
      otherUrl: j['otherUrl'] as String? ?? '',
      onSecondary: onSecondary == true,
      username: j['username'] is String ? j['username'] as String : '',
    );
  }

  Map<String, dynamic> _record() {
    try {
      final j = jsonDecode(_prefs.getString(_serverKey) ?? '{}');
      if (j is Map<String, dynamic>) return j;
    } on FormatException {
      // A damaged record cannot authorize a handoff.
    }
    return {};
  }

  /// Keep the original encrypted database name even on an upgrade where
  /// the secondary was already selected. Never move or copy the secrets.
  String? get offlineHome {
    final j = _record();
    final home = j['offlineHome'] ?? j['url'];
    return home is String ? home : null;
  }

  bool switching(ServerSettings next) => switchesBackend(_addresses(), next);

  /// An in-flight acknowledgement still belongs to the queue after a
  /// switch between partners, but not after either address is replaced.
  bool sharesQueue(ServerSettings original) {
    final current = _addresses();
    return current != null && _sameServers(original, current);
  }

  bool changesServer(ServerSettings next) {
    if (serverChanged(_prefs.getString(_serverKey), next.url)) return true;
    final old = _addresses();
    return old == null ? _prefs.containsKey(_serverKey) : !_sameServers(old, next);
  }

  /// Workers may still have the old client when the owner flips the switch.
  bool selected(Uri base) {
    final current = _addresses();
    return current != null && current.endpoint.base == base;
  }

  Future<String> _safeRead(String key) async {
    try {
      return await _secrets.read(key);
    } on Exception {
      return '';
    }
  }

  /// "Editor keys": Standard, Vi or Helix for the multi-line text
  /// fields with a hardware keyboard; Standard when unset or unknown.
  EditorKeys editorKeys() => editorKeysNamed(_prefs.getString(_editorKeysKey)) ?? EditorKeys.standard;

  Future<void> setEditorKeys(EditorKeys keys) => _prefs.setString(_editorKeysKey, keys.name);

  /// The theme, as three names (see ThemeChoice): the phone's copy of
  /// the server's setting, worn until the server has answered. Null
  /// names when nothing was chosen yet.
  List<String?> themeNames() =>
      [_prefs.getString('theme'), _prefs.getString('theme_light'), _prefs.getString('theme_dark')];

  Future<void> setThemeNames(Map<String, String> names) async {
    for (final e in names.entries) {
      await _prefs.setString(e.key, e.value);
    }
  }

  /// "Read answers aloud", the voice and the speech rate: this device's
  /// (its engine and its voices), so they are not kept on the server.
  ReadSettings readSettings() => ReadSettings(
        auto: _prefs.getBool('read_aloud') ?? false,
        voice: _prefs.getString('read_voice') ?? '',
        rate: _prefs.getDouble('read_rate') ?? 1,
      );

  Future<void> setReadSettings(ReadSettings s) async {
    await _prefs.setBool('read_aloud', s.auto);
    await _prefs.setString('read_voice', s.voice);
    await _prefs.setDouble('read_rate', s.rate);
  }

  /// The unsent text of a chat ([key]: "draft:" and the chat's id, or
  /// "draft:new:" and the bot's id), kept across restarts.
  String draft(String key) => _prefs.getString(key) ?? '';

  bool get hasDrafts => _prefs.getKeys().any((key) => key.startsWith('draft:'));

  Future<void> setDraft(String key, String text) async {
    if (text.isEmpty) {
      await _prefs.remove(key);
    } else {
      await _prefs.setString(key, text);
    }
  }

  /// Sign out: the address, the password and the proxy login are gone;
  /// the next start asks for a server again. "Editor keys" stay.
  Future<void> forget() async {
    // A keystore that cannot be written must not hold the person's
    // server (and the setup screen) hostage.
    try {
      await _secrets.write(_tokenKey, '');
      await _secrets.write(_passwordKey, '');
    } on Exception {
      // The preferences and the caches below are still removed.
    }
    await _historyLock.run(() async {
      await _prefs.remove(_serverKey);
      // Cached chats and unsent texts belong to that server too.
      await _dropServerCaches();
    });
  }

  Future<void> save(ServerSettings s) async {
    // Persist the new credentials first: a failed keystore write must
    // not erase the still-configured server's offline data.
    await _secrets.write(_tokenKey, s.token);
    await _secrets.write(_passwordKey, s.password);
    await _historyLock.run(() => _saveServer(s));
  }

  Future<void> _saveServer(ServerSettings s) async {
    final changed = changesServer(s);
    final handoff = changed && switching(s);
    final home = changed && !handoff ? s.primaryUrl : offlineHome;
    if (handoff) {
      // Ignore late responses from the previous host without deleting its cache.
      await _advanceGeneration();
    } else if (changed) {
      await _dropServerCaches();
    }
    await _prefs.setString(_serverKey, jsonEncode({
      'url': s.url, 'username': s.username,
      if (home != null && home != s.url) 'offlineHome': home,
      if (s.otherUrl.isNotEmpty) 'otherUrl': s.otherUrl,
      if (s.onSecondary) 'onSecondary': true,
    }));
  }

  /// Cached bots, chats and histories belong to the saved server, not
  /// to a new address the owner typed. The offline queue is dropped by
  /// the server notifier too; this store owns the read caches.
  Future<void> _dropServerCaches() async {
    await _advanceGeneration();
    mirrorHistory = null;
    _invalidChats.clear();
    _invalidBots.clear();
    await _prefs.remove('bots_cache');
    for (final key in _prefs.getKeys().where((k) => k.startsWith('cache:') || k.startsWith('draft:')).toList()) {
      await _prefs.remove(key);
    }
    // Another isolate can have saved a history or deletion the app never saw.
    await SharedPreferencesStorePlatform.instance.clearWithParameters(
      ClearParameters(filter: PreferencesFilter(prefix: 'flutter.cache:')),
    );
  }
}
