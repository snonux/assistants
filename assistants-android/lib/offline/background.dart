/// Retrying the offline queue while the app is closed: a periodic
/// WorkManager job (the workmanager plugin: androidx.work, no Google
/// Play services) that needs a network, exists only while something is
/// queued, and is cancelled when the queue empties.
///
/// The job runs in an isolate of its own, without the app's widgets: it
/// reads the server's address from the preferences and its password
/// from the keystore-backed storage, as the app does at start, sends the
/// queue (lib/offline/sender.dart) and ends. It shows no notification:
/// answers appear as unread when the app is opened.
library;

import 'dart:async';
import 'dart:io';
import 'dart:ui';

import 'package:flutter/widgets.dart';
import 'package:path_provider/path_provider.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:workmanager/workmanager.dart';

import '../net/api.dart';
import '../net/transport.dart';
import '../storage/store.dart';
import 'queue.dart';
import 'sender.dart';

/// "Retry queued messages in the background".
enum BackgroundRetry {
  off('Off', null),
  quarterHour('Every 15 min', Duration(minutes: 15)),
  hourly('Hourly', Duration(hours: 1)),
  sixHours('Every 6 hours', Duration(hours: 6));

  const BackgroundRetry(this.label, this.every);
  final String label;

  /// Null: never. Android runs periodic work at most every 15 minutes,
  /// and later than asked when it saves battery.
  final Duration? every;

  static BackgroundRetry named(String? name) => values.where((v) => v.name == name).firstOrNull ?? hourly;
}

const backgroundRetryKey = 'queue_background';
const _jobName = 'queue-retry';

/// Where the queued files are: the app's private storage.
Future<QueueFiles> diskQueueFiles() async =>
    DiskQueueFiles(Directory('${(await getApplicationSupportDirectory()).path}/queue'));

/// A lock between the app and the worker, so the two never send the
/// queue at the same moment (the server would ack the repeat, but the
/// stored queue has one writer at a time this way).
///
/// The file holds its owner's process id. The worker runs in the app's
/// own process when the app is alive, so a lock of another process is
/// from one that died (the app was swiped away or killed in the middle
/// of a try, which lasts up to a minute without a server): it is taken
/// at once. Waiting for it to age would hold the queue back for minutes
/// after the next start. A lock of this process older than [_stale] is
/// from an isolate that was stopped.
class QueueLock {
  QueueLock(this.file, {int? owner}) : owner = owner ?? pid;
  final File file;

  /// This process; another number in tests.
  final int owner;
  static const _stale = Duration(minutes: 5);

  Future<bool> take() async {
    try {
      if (_held()) return false;
      await file.parent.create(recursive: true);
      await file.writeAsString('$owner');
      return true;
    } on FileSystemException {
      return true; // no lock is better than no sending
    }
  }

  /// Whether a living holder has the lock: this process, not long ago.
  bool _held() {
    if (!file.existsSync()) return false;
    if (int.tryParse(file.readAsStringSync().trim()) != owner) return false;
    return DateTime.now().difference(file.lastModifiedSync()) < _stale;
  }

  Future<void> release() async {
    try {
      if (file.existsSync()) await file.delete();
    } on FileSystemException {
      // It goes stale by itself.
    }
  }
}

Future<QueueLock> queueLock() async => QueueLock(File('${(await getApplicationSupportDirectory()).path}/queue.lock'));

/// Schedules or cancels the job. An interface so tests need no plugin.
abstract class BackgroundJobs {
  /// The job exists exactly when [wanted] and the setting is not Off.
  Future<void> sync({required bool wanted, required BackgroundRetry setting});
}

class WorkmanagerJobs implements BackgroundJobs {
  bool _initialized = false;
  String _scheduled = '';

  @override
  Future<void> sync({required bool wanted, required BackgroundRetry setting}) async {
    final every = wanted ? setting.every : null;
    final now = every == null ? '' : setting.name;
    if (now == _scheduled) return;
    try {
      if (!_initialized) {
        await Workmanager().initialize(backgroundDispatcher);
        _initialized = true;
      }
      if (every == null) {
        await Workmanager().cancelByUniqueName(_jobName);
      } else {
        await Workmanager().registerPeriodicTask(
          _jobName,
          _jobName,
          frequency: every,
          initialDelay: every,
          constraints: Constraints(networkType: NetworkType.connected),
          existingWorkPolicy: ExistingPeriodicWorkPolicy.update,
        );
      }
      _scheduled = now;
    } on Exception {
      // No WorkManager here (a test, another platform): foreground only.
    }
  }
}

class NoBackgroundJobs implements BackgroundJobs {
  @override
  Future<void> sync({required bool wanted, required BackgroundRetry setting}) async {}
}

/// The job's entry point, called by WorkManager in a fresh isolate.
@pragma('vm:entry-point')
void backgroundDispatcher() {
  Workmanager().executeTask((task, input) async {
    WidgetsFlutterBinding.ensureInitialized();
    DartPluginRegistrant.ensureInitialized();
    try {
      await sendQueueInBackground();
    } on Object {
      // Never a failed job: WorkManager would retry on its own clock,
      // and the next period comes anyway.
    }
    return true;
  });
}

/// What the job does: loads the server and the queue from storage,
/// sends what waits, and cancels the job when nothing is left.
Future<SendReport?> sendQueueInBackground() async {
  final prefs = await SharedPreferences.getInstance();
  await prefs.reload();
  final server = await SettingsStore(prefs, const KeystoreSecrets()).load();
  final queue = PendingQueue(PrefsQueueStore(prefs), await diskQueueFiles());
  // Signed out, or the password could not be read here: nothing to do.
  if (server == null || server.token.isEmpty && server.password.isEmpty) return null;
  final lock = await queueLock();
  if (!await lock.take()) return null; // the app is sending right now
  try {
    final report = await sendQueue(ApiClient(server.endpoint, IoTransport()), queue);
    if (queue.isEmpty) await Workmanager().cancelByUniqueName(_jobName);
    return report;
  } finally {
    await lock.release();
    queue.dispose();
  }
}

/// The worker's send function, apart from where the queue and the
/// server come from: every chat's messages in order, each until acked.
Future<SendReport> sendQueue(ApiClient api, PendingQueue queue) => QueueSender(api, queue).run();
