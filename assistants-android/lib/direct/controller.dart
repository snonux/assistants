import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:workmanager/workmanager.dart';

import '../models/json.dart';
import '../offline/background.dart';
import '../state/providers.dart';
import 'keys.dart';
import 'sync.dart';

final directProvider = Provider<DirectController?>((ref) {
  final api = ref.watch(apiProvider);
  if (api == null) return null;
  final store = ref.read(storeProvider);
  final c = DirectController(DirectKeys(api, store.prefs, store.secrets));
  ref.onDispose(c.dispose);
  if (c.keys.enabled) unawaited(c.update());
  ref.listen(infoProvider, (old, next) {
    if (next.hasValue && !next.isLoading && c.keys.enabled && (old?.hasError == true || c.threads.isNotEmpty)) {
      unawaited(c.update());
    }
  });
  return c;
});

class DirectController extends ChangeNotifier {
  DirectController(DirectKeys keys) : sync = DirectSync(keys);
  final DirectSync sync;
  DirectKeys get keys => sync.keys;
  List<Json> get threads => sync.threads;
  bool _closed = false;
  Timer? _timer;
  void changed() {
    if (!_closed) notifyListeners();
  }

  Future<void> update() async {
    if (_closed || !keys.enabled) return;
    _timer ??= Timer.periodic(const Duration(minutes: 2), (_) => unawaited(update()));
    await sync.run(loaded: changed);
    changed();
  }

  Future<void> enable(bool on) async {
    if (on) await sync.database;
    await keys.prefs.setBool('${keys.prefix}enabled', on);
    if (on) {
      unawaited(update());
    } else {
      _timer?.cancel();
      _timer = null;
    }
    changed();
    await Workmanager().initialize(backgroundDispatcher);
    if (!on) {
      await Workmanager().cancelByUniqueName('direct-sync');
      return;
    }
    await Workmanager().registerPeriodicTask(
      'direct-sync',
      'direct-sync',
      frequency: const Duration(minutes: 15),
      constraints: Constraints(networkType: NetworkType.connected),
      existingWorkPolicy: ExistingPeriodicWorkPolicy.update,
    );
  }

  @override
  void dispose() {
    _closed = true;
    _timer?.cancel();
    super.dispose();
  }
}
