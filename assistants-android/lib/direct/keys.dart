import 'dart:convert';

import 'package:crypto/crypto.dart';
import 'package:sqflite/sqflite.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../net/api.dart';
import '../net/endpoint.dart';
import '../storage/store.dart';
import '../models/json.dart';

class DirectKeys {
  DirectKeys(this.api, this.prefs, this.secrets, {String? home, this.store})
      : home = home == null ? api.endpoint.base : normalizeBaseUrl(home);

  factory DirectKeys.forStore(ApiClient api, SettingsStore store) =>
      DirectKeys(api, store.prefs, store.secrets, home: store.offlineHome, store: store);

  final SettingsStore? store;
  final Uri home;
  bool get selected => store?.selected(api.endpoint.base) ?? true;
  bool get canPair => api.endpoint.base == home;
  final ApiClient api;
  final SharedPreferences prefs;
  final SecretStore secrets;
  String get scope => sha256.convert(utf8.encode(home.toString())).toString();
  String get prefix => 'direct.$scope.';
  bool get enabled => prefs.getBool('${prefix}enabled') ?? false;
  bool get custom => prefs.getBool('${prefix}custom') ?? false;
  String get model => prefs.getString('${prefix}model') ?? '';
  String get device => prefs.getString('${prefix}device') ?? '';
  String get updated => prefs.getString('${prefix}updated') ?? '';
  Future<String> key() => secrets.read(prefix + (custom ? 'manual' : 'server'));
  Future<void> manual(String value) async {
    await secrets.write('${prefix}manual', value);
    await prefs.setBool('${prefix}custom', value.isNotEmpty);
  }

  Future<Json> _request(String method, String path, {String code = '', String credential = ''}) async {
    // The device credential belongs to its issuing host, unlike the
    // shared app password. A peer cannot refresh or revoke that pairing.
    if (!canPair) throw const FormatException('Switch back to manage device pairing.');
    if (api.endpoint.base.scheme != 'https') {
      throw const FormatException('Device pairing requires HTTPS.');
    }
    final r = await api.transport.request(
      method,
      api.endpoint.resolve('/api/devices/$path'),
      headers: {
        ...api.endpoint.headers,
        'Content-Type': 'application/json',
        if (credential.isNotEmpty) 'X-Assistants-Device': credential,
      },
      body: code.isEmpty ? null : utf8.encode(jsonEncode({'code': code})),
    );
    if (r.status != 200 || r.json == null) throw errorOf(r);
    return r.json!;
  }

  Future<void> pair(String code) async {
    final j = await _request('POST', 'pair', code: code);
    if (str(j, 'credential').isEmpty || str(j, 'id').isEmpty) {
      throw const FormatException();
    }
    await secrets.write('${prefix}credential', str(j, 'credential'));
    await prefs.setString('${prefix}device', str(j, 'id'));
    await refresh();
  }

  Future<void> refresh() async {
    final token = await secrets.read('${prefix}credential');
    if (token.isEmpty) return;
    try {
      final j = await _request('GET', 'openrouter-key', credential: token);
      if (j['key'] is! String || await secrets.read('${prefix}credential') != token) {
        return;
      }
      await secrets.write('${prefix}server', str(j, 'key'));
      await prefs.setString('${prefix}updated', DateTime.now().toLocal().toString().split('.').first);
    } on ApiException catch (e) {
      if (e.code == 'device_revoked' && await secrets.read('${prefix}credential') == token) {
        await clear();
      }
      rethrow;
    }
  }

  Future<void> unpair() async {
    final token = await secrets.read('${prefix}credential');
    if (token.isNotEmpty) {
      try {
        await _request('DELETE', 'current', credential: token);
      } on ApiException catch (e) {
        if (e.code != 'device_revoked') rethrow;
      }
    }
    await clear();
  }

  Future<void> forget() async {
    final names = prefs.getKeys().where((k) => k.startsWith(prefix)).toList();
    if (names.isEmpty) return;
    await clear();
    await secrets.write('${prefix}manual', '');
    await secrets.write('${prefix}database', '');
    for (final k in names) {
      await prefs.remove(k);
    }
    await deleteDatabase('${await getDatabasesPath()}/$scope.db');
  }

  Future<void> clear() async {
    await secrets.write('${prefix}credential', '');
    await secrets.write('${prefix}server', '');
    await prefs.remove('${prefix}device');
    await prefs.remove('${prefix}updated');
  }
}
