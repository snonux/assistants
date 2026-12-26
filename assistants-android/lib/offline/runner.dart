/// When the app itself retries the offline queue: at once when the app
/// returns to the front, when the phone gets a network, when a chat's
/// stream connects, and on a gentle clock while something waits.
library;

import 'dart:async';

import '../net/api.dart';
import 'background.dart';
import 'queue.dart';
import 'sender.dart';

/// Waits between retries while the app is open; the last one repeats.
const retryDelays = [Duration(seconds: 5), Duration(seconds: 15), Duration(seconds: 60), Duration(minutes: 5)];

class QueueRunner {
  QueueRunner({
    required this.queue,
    required this.api,
    required this.jobs,
    required this.setting,
    this.notify = _never,
    this.lock,
    this.foreground = _always,
  }) {
    queue.addListener(_queueChanged);
    _queueChanged();
    // What an earlier run of the app left is tried as soon as the app
    // is up, not at the first tick of the clock.
    if (queue.waiting > 0) scheduleMicrotask(() => unawaited(tryNow()));
  }

  static bool _always() => true;
  static BackgroundRetry _never() => BackgroundRetry.off;

  final PendingQueue queue;

  /// Null before the app has a server.
  final ApiClient? Function() api;
  final BackgroundJobs jobs;
  final BackgroundRetry Function() setting;

  /// "Check for new answers in the background", as it applies: the
  /// same job does that, whether or not anything is queued.
  final BackgroundRetry Function() notify;

  /// Shared with the background worker; null in tests.
  final Future<QueueLock> Function()? lock;
  final bool Function() foreground;

  Timer? _timer;
  int _step = 0;
  int _known = -1;
  bool _disposed = false;
  Future<SendReport?>? _sending;

  /// The queue changed: the background job follows what waits, and a message that was just queued starts the clock.
  void _queueChanged() {
    final waiting = queue.waiting;
    if (waiting == _known) return;
    final grew = waiting > _known;
    _known = waiting;
    unawaited(syncJob());
    if (waiting == 0) {
      _timer?.cancel();
      _timer = null;
    } else if (grew && _timer == null) {
      _step = 0;
      _schedule();
    }
  }

  /// After a change of either setting, too.
  Future<void> syncJob() => jobs.sync(wanted: queue.waiting > 0, setting: setting(), notify: notify());

  void _schedule() {
    _timer?.cancel();
    if (_disposed || queue.waiting == 0) return;
    final delay = retryDelays[_step < retryDelays.length ? _step : retryDelays.length - 1];
    _step++;
    _timer = Timer(delay, () {
      _timer = null;
      unawaited(tryNow(restart: false));
    });
  }

  /// Sends the queue now: "Try all again", the app is back in front, a
  /// network came, a stream connected. [restart] begins the clock anew
  /// (5 s, 15 s, …) when the server still does not answer.
  Future<SendReport?> tryNow({bool restart = true}) =>
      _sending ??= _send(restart).whenComplete(() => _sending = null);

  // Finish the old attempt before reloading the same queue on the new
  // backend. In particular, keep any ack received during the switch.
  Future<void> switched() async {
    await _sending;
    if (!_disposed) await tryNow();
  }

  Future<SendReport?> _send(bool restart) async {
    if (_disposed) return null;
    final client = api();
    if (client == null || queue.waiting == 0) return null;
    // A closed app sends through its background job, not on a timer.
    if (!foreground()) return null;
    if (restart) _step = 0;
    final lock = await this.lock?.call();
    if (lock != null && !await lock.take()) {
      _schedule();
      return null;
    }
    try {
      final report = await QueueSender(client, queue, current: () => !_disposed && api() == client).run();
      return report;
    } finally {
      await lock?.release();
      if (queue.waiting > 0) _schedule();
    }
  }

  /// The app is in front again: the worker may have sent things.
  Future<void> resumed() async {
    await queue.reload();
    _known = -1;
    _queueChanged();
    await tryNow();
  }

  void dispose() {
    _disposed = true;
    _timer?.cancel();
    queue.removeListener(_queueChanged);
  }
}
