import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import '../models/json.dart';
import '../net/api.dart';

/// The native distributor handles delivery even with no Flutter engine.
class ApprovalPush extends ChangeNotifier {
  ApprovalPush() {
    _channel.setMethodCallHandler((call) async {
      if (call.method == 'changed') await sync(_api);
    });
  }

  static const _channel = MethodChannel('org.buetow.assistants/approval_push');

  ApiClient? _api;
  String? _uploaded;
  int _revision = 0;
  Future<void> _updates = Future.value();
  bool enabled = false;
  bool registered = false;
  String? error;

  Future<Json> _state() async =>
      Map<String, dynamic>.from(await _channel.invokeMapMethod<String, dynamic>('state') ?? const {});

  Future<void> sync(ApiClient? api) {
    final revision = ++_revision;
    _api = api;
    if (api == null) return _updates;
    return _updates = _updates.then((_) => _sync(api, revision));
  }

  Future<void> _sync(ApiClient api, int revision) async {
    if (revision != _revision) return;
    try {
      final state = await _state();
      if (revision != _revision) return;
      final device = state['id'] as String?;
      enabled = device != null && state['scope'] == api.endpoint.base.toString();
      registered = false;
      error = enabled ? state['error'] as String? : null;
      if (enabled && device != null) {
        await _upload(api, device, state, revision);
      }
      if (revision == _revision) notifyListeners();
    } on MissingPluginException {
      // Only Android has a distributor.
    } on PlatformException catch (e) {
      if (revision != _revision) return;
      error = e.message ?? 'Could not check the push distributor.';
      notifyListeners();
    }
  }

  Future<void> _upload(ApiClient api, String device, Json state, int revision) async {
    final endpoint = state['endpoint'];
    try {
      if (endpoint == null) {
        if (_uploaded != null || state['error'] != null) {
          await api.deleteConfirmationPush(device);
        }
        if (revision == _revision) _uploaded = null;
        return;
      }
      final fingerprint = '${api.endpoint.base}::$device::$endpoint::${state['p256dh']}::${state['auth']}';
      if (_uploaded != fingerprint) {
        await api.putConfirmationPush(device, {
          'endpoint': endpoint,
          'p256dh': state['p256dh'],
          'auth': state['auth'],
        });
      }
      if (revision != _revision) return;
      _uploaded = fingerprint;
      registered = true;
    } on ApiException catch (e) {
      if (revision == _revision) error = e.message;
    }
  }

  Future<void> enable(ApiClient api) async {
    try {
      final vapid = await api.confirmationPushKey();
      if (vapid == null) {
        error = 'This server has no browser approval push relay configured.';
      } else {
        await _channel.invokeMethod<bool>('enable', {'scope': api.endpoint.base.toString(), 'vapid': vapid});
        await sync(api);
        return;
      }
    } on ApiException catch (e) {
      error = e.status == 404 ? 'This server does not support browser approval push yet.' : e.message;
    } on PlatformException catch (e) {
      error = e.message ?? 'Could not start browser approval alerts.';
    } on MissingPluginException {
      error = 'Browser approval push is available on Android.';
    }
    notifyListeners();
  }

  Future<void> disable(ApiClient? api) async {
    final revision = ++_revision;
    final previous = _updates;
    _api = null;
    try {
      final snapshot = await _state();
      await _channel.invokeMethod<void>('disable');
      if (api != null && snapshot['scope'] == api.endpoint.base.toString() && snapshot['id'] is String) {
        // An endpoint update may already be on the wire. Remove the
        // subscription after it settles so sign-out cannot recreate it.
        final deletion = previous.then((_) => api.deleteConfirmationPush(snapshot['id'] as String));
        await deletion.timeout(const Duration(seconds: 3));
      }
    } on MissingPluginException {
      return;
    } on Exception {
      // The distributor registration was removed locally. A relay that
      // later reports it gone also removes the remote subscription.
    } finally {
      if (revision == _revision) {
        _uploaded = null;
        enabled = registered = false;
        error = null;
        notifyListeners();
      }
    }
  }

  @override
  void dispose() {
    _revision++;
    _channel.setMethodCallHandler(null);
    super.dispose();
  }
}
