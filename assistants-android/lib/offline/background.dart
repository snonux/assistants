/// The offline queue and notifications share a periodic WorkManager job
/// (the workmanager plugin: androidx.work, no Google Play services)
/// that needs a network and does two things, each when it is switched
/// on: it retries the offline queue (while something is queued), and
/// it asks the server for new answers and shows a notification for
/// them (lib/notify/answers.dart). The job exists only while one of
/// the two has something to do, at the shorter of their intervals.
///
/// Direct mode registers a separate job while enabled.
/// Each job runs in an isolate of its own, without the app's widgets. It
/// reads the server's address from the preferences and its password
/// from the keystore-backed storage, as the app does at start.
library;

import 'dart:async';
import 'dart:io';
import 'dart:ui';

import 'package:flutter/widgets.dart';
import 'package:path_provider/path_provider.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:workmanager/workmanager.dart';

import '../direct/keys.dart';
import '../direct/sync.dart';
import '../net/api.dart';
import '../chat/unread.dart';
import '../net/transport.dart';
import '../notify/answers.dart';
import '../storage/store.dart';
import 'queue.dart';
import 'sender.dart';

/// How often something is done in the background: the choices of
/// "Retry queued messages in the background" and of "Check for new
/// answers in the background".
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

/// Coordinates send attempts between the app and worker. The app can
/// still queue or delete messages during a send. [PendingQueue] locks
/// the shorter read-modify-write operations separately.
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

/// How often the job must run: the shorter of the two intervals that
/// apply. The queue counts only while something waits in it ([queued]);
/// null: no job at all.
Duration? jobInterval({required bool queued, required BackgroundRetry retry, required BackgroundRetry notify}) {
  final every = [if (queued) ?retry.every, ?notify.every];
  return every.isEmpty ? null : every.reduce((a, b) => a < b ? a : b);
}

/// Schedules or cancels the job. An interface so tests need no plugin.
abstract class BackgroundJobs {
  /// The job exists exactly when the queue has something to send
  /// ([wanted]) and its [setting] is not Off, or [notify] is not Off;
  /// it runs at [jobInterval].
  Future<void> sync({required bool wanted, required BackgroundRetry setting, BackgroundRetry notify = BackgroundRetry.off});
}

class WorkmanagerJobs implements BackgroundJobs {
  bool _initialized = false;
  String _scheduled = '';

  @override
  Future<void> sync(
      {required bool wanted, required BackgroundRetry setting, BackgroundRetry notify = BackgroundRetry.off}) async {
    final every = jobInterval(queued: wanted, retry: setting, notify: notify);
    final now = every == null ? '' : '${every.inMinutes}';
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
  Future<void> sync(
      {required bool wanted, required BackgroundRetry setting, BackgroundRetry notify = BackgroundRetry.off}) async {}
}

/// The job's entry point, called by WorkManager in a fresh isolate.
@pragma('vm:entry-point')
void backgroundDispatcher() {
  Workmanager().executeTask((task, input) async {
    WidgetsFlutterBinding.ensureInitialized();
    DartPluginRegistrant.ensureInitialized();
    try {
      if (task == 'direct-sync') {
        await _syncDirect();
      } else {
        await runInBackground();
      }
    } on Object {
      // Never a failed job: WorkManager would retry on its own clock,
      // and the next period comes anyway.
    }
    return true;
  });
}

/// What the job does: loads the server and the settings from storage,
/// sends what waits in the queue, looks for new answers, and cancels
/// itself when neither is wanted any more.
Future<void> runInBackground() async {
  final prefs = await SharedPreferences.getInstance();
  await prefs.reload();
  final store = SettingsStore(prefs, const KeystoreSecrets());
  final server = await store.load();
  // Signed out, or the password could not be read here: nothing to do.
  if (server == null || server.token.isEmpty && server.password.isEmpty) return;
  final api = ApiClient(server.endpoint, IoTransport());
  const notes = AndroidNotes();
  final retry = BackgroundRetry.named(prefs.getString(backgroundRetryKey));
  final notify = effectiveNotify(prefs.getString(notifyEveryKey), allowed: await notes.allowed());
  final queued = retry == BackgroundRetry.off ? false : await _sendStoredQueue(api, store, server);
  try {
    await checkAnswers(api, AnswerNotifier(prefs, notes), notify);
  } on ApiException {
    // No server right now: the next period asks again.
  }
  if (jobInterval(queued: queued, retry: retry, notify: notify) == null) {
    await Workmanager().cancelByUniqueName(_jobName);
  }
}

/// Sends the stored queue; true when something still waits afterwards.
/// A message an open chat was sending when the app died ([orphanAge])
/// is the queue's from here on.
Future<bool> _sendStoredQueue(ApiClient api, SettingsStore store, ServerSettings server) async {
  final queue = PendingQueue(PrefsQueueStore(store.prefs, worker: true), await diskQueueFiles(),
      ownsQueue: () => store.sharesQueue(server));
  try {
    await queue.adopt(olderThan: orphanAge);
    if (queue.waiting == 0) return false;
    final lock = await queueLock();
    if (!await lock.take()) return true; // the app is sending right now
    try {
      await QueueSender(api, queue, current: () => store.selected(api.endpoint.base)).run();
    } finally {
      await lock.release();
    }
    return queue.waiting > 0;
  } finally {
    queue.dispose();
  }
}

/// The job's look for new answers, apart from where the server and the
/// memory come from: nothing while the setting is off, while a check is
/// not due yet, or while the app is on screen (the person sees the
/// answers there; what stays unread is news at the next check).
Future<List<AnswerNote>> checkAnswers(ApiClient api, AnswerNotifier notifier, BackgroundRetry setting,
    {DateTime? now}) async {
  final every = setting.every;
  if (every == null || !notifier.due(every, now: now)) return const [];
  if (await notifier.platform.foreground()) return const [];
  final notes = await notifier.notify(await fetchUnread(api));
  await notifier.checked(now: now);
  return notes;
}

/// The worker's send function, apart from where the queue and the
/// server come from: every chat's messages in order, each until acked.
Future<SendReport> sendQueue(ApiClient api, PendingQueue queue) => QueueSender(api, queue).run();

// Direct imports can be pending even when the ordinary prompt queue is
// empty and notifications are off, so they have a separate periodic job.
Future<void> _syncDirect() async {
  final prefs = await SharedPreferences.getInstance();
  await prefs.reload();
  const secrets = KeystoreSecrets();
  final store = SettingsStore(prefs, secrets);
  final server = await store.load();
  if (server == null) return;
  final api = ApiClient(server.endpoint, IoTransport());
  await DirectSync(DirectKeys.forStore(api, store)).run();
}
