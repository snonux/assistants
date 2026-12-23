import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:workmanager/workmanager.dart';

import '../models/json.dart';
import '../offline/background.dart';
import '../state/providers.dart';
import 'database.dart';
import 'keys.dart';
import 'provider.dart';
import 'sync.dart';

/// Where the turns are kept; tests give a store in memory.
final directStorageProvider = Provider<Future<DirectDatabase> Function(DirectKeys)?>((_) => null);

/// Makes the connection of one answer; tests script it.
final openRouterProvider = Provider<OpenRouter Function()>((_) => OpenRouter.new);

final directProvider = Provider<DirectController?>((ref) {
  final api = ref.watch(apiProvider);
  if (api == null) return null;
  final store = ref.read(storeProvider);
  final keys = DirectKeys(api, store.prefs, store.secrets);
  final c = DirectController(keys, storage: ref.read(directStorageProvider)?.call(keys));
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
  DirectController(DirectKeys keys, {Future<DirectDatabase>? storage}) : sync = DirectSync(keys, storage: storage);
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

  /// Reads again what waits, without asking the server.
  Future<void> reload() async {
    await sync.reload();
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
