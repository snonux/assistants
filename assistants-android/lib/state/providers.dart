/// Application state (Riverpod, as in the other apps).
library;

import 'dart:async';
import 'dart:convert';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../direct/keys.dart';
import '../chat/reader.dart';
import '../chat/temporary.dart';
import '../editing/modal.dart';
import '../models/bot.dart';
import '../models/catalog.dart';
import '../models/json.dart';
import '../models/server_info.dart';
import '../net/api.dart';
import '../net/changes.dart';
import '../net/transport.dart';
import '../notify/answers.dart';
import '../notify/approval_push.dart';
import '../notify/confirm.dart';
import '../offline/background.dart';
import '../offline/queue.dart';
import '../offline/runner.dart';
import '../platform/biometric.dart';
import '../platform/image_prep.dart';
import '../platform/network_watch.dart';
import '../platform/notification_gate.dart';
import '../platform/pickers.dart';
import '../platform/screen_privacy.dart';
import '../platform/share_intake.dart';
import '../platform/speech.dart';
import '../platform/tts.dart';
import '../storage/store.dart';
import '../ui/themes.dart';

/// Overridden in main() with the loaded store.
final storeProvider = Provider<SettingsStore>((ref) => throw UnimplementedError());

/// The server loaded at start, overridden in main(); null before setup.
final initialServerProvider = Provider<ServerSettings?>((ref) => null);

/// How bytes travel; tests override it with a fake server.
final transportProvider = Provider<Transport>((ref) => IoTransport());

final pickerProvider = Provider<AttachmentPicker>((ref) => const DevicePicker());

/// Fingerprint / device-credential lock of the cached chats.
final biometricProvider = Provider<Biometric>((ref) => DeviceBiometric());

/// Whether this phone can offer the lock. Asked again each time the
/// settings open: a screen lock can be set or removed at any time.
final biometricAvailableProvider = FutureProvider.autoDispose<bool>((ref) => ref.watch(biometricProvider).available());

class BiometricLockNotifier extends Notifier<bool> {
  @override
  bool build() => ref.read(storeProvider).biometricLock();

  /// Turning it on asks once, so a phone without a working lock cannot
  /// be locked by accident.
  Future<bool> set(bool on) async {
    final bio = ref.read(biometricProvider);
    if (on) {
      if (!await bio.available()) return false;
      if (!await bio.authenticate('Confirm your identity to lock your chats')) return false;
    }
    await ref.read(storeProvider).setBiometricLock(on);
    state = on;
    return true;
  }
}

final biometricLockProvider = NotifierProvider<BiometricLockNotifier, bool>(BiometricLockNotifier.new);

/// Where a downloaded file goes; tests collect them instead.
final saverProvider = Provider<FileSaver>((ref) => const DeviceSaver());

/// Shrinks images before upload (in an isolate, which widget tests'
/// fake clock never runs, so they replace it).
final prepareProvider = Provider<Future<PickedFile> Function(PickedFile)>((ref) => downscaleIfLarge);
final speechProvider = Provider<SpeechInput>((ref) => PlatformSpeech());
final shareProvider = Provider<ShareChannel>((ref) => AndroidShareChannel());

/// The phone's text-to-speech engine; tests put a recording one here.
final ttsProvider = Provider<SpeechOutput>((ref) => PlatformTts());

/// Whether there is an engine: without one "Read aloud" is hidden
/// everywhere.
final ttsAvailableProvider = FutureProvider<bool>((ref) => ref.watch(ttsProvider).available());

/// "Read answers aloud", voice and rate (Settings); stored on the phone.
class ReadSettingsNotifier extends Notifier<ReadSettings> {
  @override
  ReadSettings build() => ref.read(storeProvider).readSettings();

  Future<void> set(ReadSettings s) async {
    state = s;
    await ref.read(storeProvider).setReadSettings(s);
  }
}

final readSettingsProvider = NotifierProvider<ReadSettingsNotifier, ReadSettings>(ReadSettingsNotifier.new);

/// The one voice of the app (a [ChangeNotifier]: the speaker buttons
/// listen to it).
final readerProvider = Provider<Reader>((ref) {
  final reader = Reader(ref.watch(ttsProvider), () => ref.read(readSettingsProvider));
  ref.onDispose(reader.dispose);
  return reader;
});

/// The server has what API level 2 added (fork, export, unread marks,
/// pictures of tools); false until it has said so.
final level2Provider = Provider<bool>((ref) => ref.watch(infoProvider).value?.level2 ?? false);

/// The server has what API level 3 added (scheduled tasks, generated
/// pictures, /deepresearch, the files a bot wrote).
final level3Provider = Provider<bool>((ref) => ref.watch(infoProvider).value?.level3 ?? false);

/// The server has what API level 4 added: temporary chats.
final level4Provider = Provider<bool>((ref) => ref.watch(infoProvider).value?.level4 ?? false);

/// The server has what API level 5 added: a model for a scheduled task
/// and the history of its runs.
final level5Provider = Provider<bool>((ref) => ref.watch(infoProvider).value?.level5 ?? false);

/// The server has what API level 6 added: the browser's questions.
final level6Provider = Provider<bool>((ref) => ref.watch(infoProvider).value?.level6 ?? false);

/// The server has what API level 7 added: a thinking level for a
/// scheduled task.
final level7Provider = Provider<bool>((ref) => ref.watch(infoProvider).value?.level7 ?? false);

/// A temporary chat can be made right now (`temporary` of /api/info).
/// While it is false the entry is shown as unavailable; a create then
/// answers why.
final temporaryProvider = Provider<bool>((ref) => ref.watch(infoProvider).value?.temporary ?? false);

/// Why no temporary chat can be made right now, for the disabled
/// entry: the server's sentence (`temporary_reason`), or words of the
/// app's own for a server that gives none.
final temporaryReasonProvider = Provider<String>((ref) {
  final reason = ref.watch(infoProvider).value?.temporaryReason ?? '';
  return reason.isEmpty ? 'This server makes no temporary chats right now.' : reason;
});

/// The temporary chats that are open, in memory only (a
/// [ChangeNotifier]: the chat drawer listens to it).
final tempChatsProvider = Provider<TempChats>((ref) {
  final chats = TempChats();
  ref.onDispose(chats.dispose);
  return chats;
});

/// The window's FLAG_SECURE; main() puts Android's here.
final screenPrivacyProvider = Provider<ScreenPrivacy>((ref) => NoScreenPrivacy());

/// "Hide temporary chats from screenshots and the app switcher"
/// (Settings); on unless switched off, stored on the phone.
class HideTemporaryNotifier extends Notifier<bool> {
  @override
  bool build() => ref.read(storeProvider).hideTemporary();

  Future<void> set(bool on) async {
    state = on;
    await ref.read(storeProvider).setHideTemporary(on);
  }
}

final hideTemporaryProvider = NotifierProvider<HideTemporaryNotifier, bool>(HideTemporaryNotifier.new);

/// The server can make pictures (level 3 and `images.enabled`).
final picturesProvider = Provider<bool>((ref) => ref.watch(infoProvider).value?.canMakePictures ?? false);

/// Share links are on at the server.
final sharesProvider = Provider<bool>((ref) => ref.watch(infoProvider).value?.shares ?? false);

/// The offline queue's parts. main() puts the real ones here (files in
/// the app's storage, WorkManager, the lock shared with the background
/// job, the network listener); tests and other platforms get these.
final queueFilesProvider = Provider<QueueFiles>((ref) => MemoryQueueFiles());
final backgroundJobsProvider = Provider<BackgroundJobs>((ref) => NoBackgroundJobs());
final queueLockProvider = Provider<Future<QueueLock> Function()?>((ref) => null);
final networkWatchProvider = Provider<NetworkWatch>((ref) => const NoNetworkWatch());

/// The messages that wait for the server (lib/offline/queue.dart); a
/// [ChangeNotifier] the banner and the bubbles listen to.
final queueProvider = Provider<PendingQueue>((ref) {
  final queue = PendingQueue(PrefsQueueStore(ref.watch(storeProvider).prefs), ref.watch(queueFilesProvider));
  // What a chat was still sending when the app last died waits now: no
  // screen of this start holds it.
  unawaited(queue.adopt());
  ref.onDispose(queue.dispose);
  return queue;
});

/// Android's notifications, and the activity's side of them (the
/// permission, a tapped notification). main() puts the real ones here.
final notePlatformProvider = Provider<NotePlatform>((ref) => const NoNotes());
final notificationGateProvider = Provider<NotificationGate>((ref) => const NoNotificationGate());

/// What was notified and what is on screen of it (lib/notify).
final answerNotifierProvider = Provider<AnswerNotifier>(
    (ref) => AnswerNotifier(ref.watch(storeProvider).prefs, ref.watch(notePlatformProvider)));

/// Which chats wait for an answer to the browser's question, and the
/// notification for one that arrives behind another app (a
/// [ChangeNotifier]: the lists listen to it).
final confirmNotesProvider = Provider<ConfirmNotes>((ref) {
  final notes = ConfirmNotes(ref.watch(notePlatformProvider));
  ref.onDispose(notes.dispose);
  return notes;
});

/// "Check for new answers in the background" and "Show message text in
/// notifications", with whether the app may notify at all.
class NotifySettings {
  const NotifySettings({this.stored, this.allowed = false, this.showText = false});

  /// The chosen interval's name; null: nothing chosen yet.
  final String? stored;

  /// Notifications are permitted (asked from the system at start and
  /// whenever the app returns to the front).
  final bool allowed;
  final bool showText;

  /// The interval that applies ([effectiveNotify]).
  BackgroundRetry get every => effectiveNotify(stored, allowed: allowed);

  NotifySettings copyWith({String? stored, bool? allowed, bool? showText}) => NotifySettings(
      stored: stored ?? this.stored, allowed: allowed ?? this.allowed, showText: showText ?? this.showText);
}

class NotifySettingsNotifier extends Notifier<NotifySettings> {
  @override
  NotifySettings build() {
    final store = ref.read(storeProvider);
    unawaited(refresh());
    // The person may have changed the permission in the system's settings.
    ref.listen(foregroundProvider, (_, front) {
      if (front) unawaited(refresh());
    });
    return NotifySettings(stored: store.notifyEvery(), showText: store.notifyText());
  }

  /// Asks the system whether the app may notify.
  Future<void> refresh() async {
    final allowed = await ref.read(notePlatformProvider).allowed();
    if (ref.mounted && allowed != state.allowed) state = state.copyWith(allowed: allowed);
  }

  /// Chooses an interval. Switching it on asks for the permission
  /// first (Android 13 and later): false when the person refused, and
  /// the setting is Off then.
  Future<bool> setEvery(BackgroundRetry value) async {
    final store = ref.read(storeProvider);
    var granted = true;
    if (value != BackgroundRetry.off && !state.allowed) {
      granted = await ref.read(notificationGateProvider).request();
      if (!ref.mounted) return granted;
    }
    final chosen = granted ? value : BackgroundRetry.off;
    await store.setNotifyEvery(chosen.name);
    state = state.copyWith(stored: chosen.name, allowed: granted ? (value != BackgroundRetry.off || state.allowed) : false);
    if (chosen == BackgroundRetry.off) await ref.read(answerNotifierProvider).reset();
    return granted;
  }

  Future<void> setShowText(bool on) async {
    await ref.read(storeProvider).setNotifyText(on);
    state = state.copyWith(showText: on);
  }
}

final notifySettingsProvider = NotifierProvider<NotifySettingsNotifier, NotifySettings>(NotifySettingsNotifier.new);

/// "Retry queued messages in the background": hourly unless chosen
/// otherwise; stored on the phone.
class BackgroundRetryNotifier extends Notifier<BackgroundRetry> {
  @override
  BackgroundRetry build() => BackgroundRetry.named(ref.read(storeProvider).backgroundRetry());

  Future<void> set(BackgroundRetry value) async {
    state = value;
    await ref.read(storeProvider).setBackgroundRetry(value.name);
    await ref.read(queueRunnerProvider).syncJob();
  }
}

final backgroundRetryProvider = NotifierProvider<BackgroundRetryNotifier, BackgroundRetry>(BackgroundRetryNotifier.new);

/// Retries the queue while the app is open, and keeps the background
/// job in step with it. Kept alive by the app from its start.
final queueRunnerProvider = Provider<QueueRunner>((ref) {
  final runner = QueueRunner(
    queue: ref.watch(queueProvider),
    api: () => ref.read(apiProvider),
    jobs: ref.watch(backgroundJobsProvider),
    setting: () => ref.read(backgroundRetryProvider),
    notify: () => ref.read(notifySettingsProvider).every,
    lock: ref.watch(queueLockProvider),
    foreground: () => ref.read(foregroundProvider),
  );
  // The job follows "Check for new answers" as well.
  ref.listen(notifySettingsProvider, (before, now) {
    if (before?.every != now.every) unawaited(runner.syncJob());
  });
  // Back in front (the background job may have sent things meanwhile),
  // or a network came: try at once.
  ref.listen(foregroundProvider, (_, front) {
    if (front) unawaited(runner.resumed());
  });
  final network = ref.watch(networkWatchProvider).available.listen((_) => unawaited(runner.tryNow()));
  ref.onDispose(network.cancel);
  ref.onDispose(runner.dispose);
  return runner;
});

final approvalPushProvider = Provider<ApprovalPush>((ref) {
  final push = ApprovalPush();
  ref.onDispose(push.dispose);
  return push;
});

class ServerNotifier extends Notifier<ServerSettings?> {
  @override
  ServerSettings? build() => ref.read(initialServerProvider);

  Future<void> _forgetDirect(ServerSettings? old) async {
    if (old == null) return;
    final store = ref.read(storeProvider);
    final keys = DirectKeys(ApiClient(old.endpoint, ref.read(transportProvider)), store.prefs, store.secrets);
    await keys.forget();
  }

  Future<void> _disablePush(ServerSettings? old) {
    // apiProvider depends on this notifier. Use the previous settings
    // directly so cleanup never targets the new server.
    final api = old == null ? null : ApiClient(old.endpoint, ref.read(transportProvider));
    return ref.read(approvalPushProvider).disable(api);
  }

  // A chat id or notification on one server has no meaning on another.
  Future<void> _clearSession() async {
    ref.read(tempChatsProvider).clear();
    ref.read(confirmNotesProvider).clear();
    try {
      await ref.read(answerNotifierProvider).reset();
    } on Object {
      // Notifications of that server do not matter any more.
    }
  }

  Future<void> save(ServerSettings settings) async {
    // Compare the saved record too, not only the loaded state: a broken
    // unreadable record is still a server the new one must not inherit.
    final changed = serverChanged(ref.read(storeProvider).prefs.getString('server'), settings.url);
    final old = state;
    await ref.read(storeProvider).save(settings);
    if (changed) {
      // Only after the save succeeded: a keystore failure must not
      // destroy the configured server's queue. The store has already
      // dropped its caches by then.
      await ref.read(queueProvider).clear();
      await _clearSession();
      await _forgetDirect(old);
      await _disablePush(old);
    }
    state = settings;
  }

  /// Sign out: forgets the server and its password; the app is back at
  /// the setup screen.
  Future<void> forget() async {
    final old = state;
    // Every step is best effort: a broken keystore or notification
    // store must not keep the server (and the setup screen) hostage.
    try {
      await ref.read(queueProvider).clear();
    } on Object {
      // The queue is gone with the preferences below all the same.
    }
    await _clearSession();
    await _disablePush(old);
    try {
      await _forgetDirect(old);
    } on Object {
      // Continue signing out if storage is unavailable.
    }
    await ref.read(storeProvider).forget();
    state = null;
  }
}

final serverProvider = NotifierProvider<ServerNotifier, ServerSettings?>(ServerNotifier.new);

/// The person's settings as the server keeps them (GET /api/settings),
/// read once for every server the app connects to: the editor keys and
/// the theme both come from this one answer. Null when it cannot be
/// read (no network, a server without the route).
final serverSettingsProvider = FutureProvider<Json?>((ref) async {
  final api = ref.watch(apiProvider);
  if (api == null) return null;
  try {
    return await api.settings();
  } on ApiException {
    return null;
  }
});

/// The "Editor keys" setting; a change applies to open fields at once.
///
/// The setting follows the person: the server keeps it (GET and PUT
/// /api/settings), and its value wins over the phone's. The phone's copy
/// in the preferences is what the fields use until the server has
/// answered, and all there is when it cannot be reached or is too old to
/// have the route.
class EditorKeysNotifier extends Notifier<EditorKeys> {
  /// Counts local changes, so that an answer to a read that started
  /// before one does not undo it.
  int _changes = 0;

  @override
  EditorKeys build() {
    // Read again for every server the app connects to.
    final api = ref.watch(apiProvider);
    if (api != null) unawaited(_load(api, _changes));
    return ref.read(storeProvider).editorKeys();
  }

  /// Takes the server's value. Any failure (no network, 404 from a
  /// server without the route, a value this app does not know) leaves
  /// the local one.
  Future<void> _load(ApiClient api, int changes) async {
    final keys = editorKeysNamed((await ref.read(serverSettingsProvider.future))?['editor_keys']);
    if (keys == null || !ref.mounted || changes != _changes || ref.read(apiProvider) != api) return;
    state = keys;
    await ref.read(storeProvider).setEditorKeys(keys);
  }

  /// Applies [keys] here and stores them on the phone and on the server.
  /// Returns what went wrong on the server, or null: the local value
  /// stays either way. A server without the route is not an error.
  Future<String?> set(EditorKeys keys) async {
    _changes++;
    state = keys;
    await ref.read(storeProvider).setEditorKeys(keys);
    final api = ref.read(apiProvider);
    if (api == null) return null;
    try {
      await api.putSettings({'editor_keys': keys.name});
    } on ApiException catch (e) {
      return e.kind == ApiFailure.notFound ? null : e.message;
    }
    return null;
  }
}

final editorKeysProvider = NotifierProvider<EditorKeysNotifier, EditorKeys>(EditorKeysNotifier.new);

/// The theme the app wears. It follows the person the way the editor
/// keys do: the server keeps it (/api/settings: theme, theme_light,
/// theme_dark), so that the web UI and the phone wear the same; the
/// phone's copy is what is worn until the server has answered, and all
/// there is with a server before 0.5.0 (which refuses a named theme:
/// the choice then stays on this phone).
class ThemeNotifier extends Notifier<ThemeChoice> {
  int _changes = 0;

  @override
  ThemeChoice build() {
    final api = ref.watch(apiProvider);
    if (api != null) unawaited(_load(api, _changes));
    final n = ref.read(storeProvider).themeNames();
    return ThemeChoice.from(n[0], n[1], n[2]);
  }

  Future<void> _load(ApiClient api, int changes) async {
    final s = await ref.read(serverSettingsProvider.future);
    // An older server has no theme_light: its "light" or "dark" is all it knows, and a named theme chosen here stays.
    if (s == null || s['theme_light'] == null) return;
    if (!ref.mounted || changes != _changes || ref.read(apiProvider) != api) return;
    final choice = ThemeChoice.from(s['theme'], s['theme_light'], s['theme_dark']);
    state = choice;
    await ref.read(storeProvider).setThemeNames(choice.toJson());
  }

  /// Wears [choice] without keeping it: the picker's preview.
  void preview(ThemeChoice choice) => state = choice;

  /// Wears [choice] and keeps it, on the phone and on the server.
  /// Returns what went wrong on the server, or null; the phone keeps
  /// the choice either way.
  Future<String?> set(ThemeChoice choice) async {
    _changes++;
    state = choice;
    await ref.read(storeProvider).setThemeNames(choice.toJson());
    final api = ref.read(apiProvider);
    if (api == null) return null;
    try {
      await api.putSettings(choice.toJson());
    } on ApiException catch (e) {
      // No route, or a server that does not know the theme (before 0.5.0): this phone's alone.
      return e.kind == ApiFailure.notFound || e.status == 400 ? null : e.message;
    }
    return null;
  }
}

final themeProvider = NotifierProvider<ThemeNotifier, ThemeChoice>(ThemeNotifier.new);

/// The API of the configured server; null before setup.
final apiProvider = Provider<ApiClient?>((ref) {
  final server = ref.watch(serverProvider);
  if (server == null) return null;
  return ApiClient(server.endpoint, ref.watch(transportProvider));
});

/// The API, for screens that only exist after setup.
ApiClient requireApi(Ref ref) {
  final api = ref.watch(apiProvider);
  if (api == null) throw const ApiException(ApiFailure.server, 'No server is set up');
  return api;
}

final infoProvider = FutureProvider<ServerInfo>((ref) => requireApi(ref).info());

/// What to load again, as the server says it; silent for a server that
/// does not. Connected only in the foreground, like the polls: a closed
/// app costs no connection.
final changesProvider = StreamProvider<Changes>((ref) {
  final api = ref.watch(apiProvider);
  final has = ref.watch(infoProvider.select((info) => info.value?.events ?? false));
  final front = ref.watch(foregroundProvider);
  if (api == null || !has || !front) return const Stream.empty();
  final feed = ChangeFeed(api);
  ref.onDispose(feed.close);
  return feed.stream;
});

/// The bots, refreshed by the home screen's poll without flashing a
/// spinner: a refresh keeps the old list until the new one is there.
class BotsNotifier extends AsyncNotifier<List<Bot>> {
  /// Without a connection at the start the list is the last one the
  /// server sent, kept in the preferences: old, but the bots and their
  /// queued messages can be reached. Any other failure is shown.
  @override
  Future<List<Bot>> build() async {
    final api = requireApi(ref);
    try {
      return await _load(api);
    } on ApiException catch (e) {
      final cached = cachedBots();
      if (classify(e) != Failure.unreachable || cached == null) rethrow;
      return cached;
    }
  }

  Future<List<Bot>> _load(ApiClient api) async {
    final generation = ref.read(storeProvider).cacheGeneration;
    final raw = objects(await api.getJson('/api/bots'), 'bots');
    // A response that was in flight while the server changed belongs
    // to the old one; it must not refill the cleared cache.
    unawaited(ref.read(storeProvider).writeServerCache(generation, () => ref.read(storeProvider).setBotsCache(jsonEncode(raw))));
    return raw.map(Bot.fromJson).toList();
  }

  List<Bot>? cachedBots() {
    try {
      final list = jsonDecode(ref.read(storeProvider).botsCache());
      return list is List ? list.whereType<Json>().map(Bot.fromJson).toList() : null;
    } on FormatException {
      return null;
    }
  }

  Future<void> refresh() async {
    final api = ref.read(apiProvider);
    if (api == null) return;
    try {
      final bots = await _load(api);
      if (ref.mounted) state = AsyncData(bots);
    } on ApiException catch (e, st) {
      if (ref.mounted && !state.hasValue) state = AsyncError(e, st);
    }
  }
}

final botsProvider = AsyncNotifierProvider<BotsNotifier, List<Bot>>(BotsNotifier.new);

/// One bot from the list, by id; null when the list does not have it.
Bot? botById(List<Bot>? bots, String id) {
  for (final b in bots ?? const <Bot>[]) {
    if (b.id == id) return b;
  }
  return null;
}

final modelsProvider = FutureProvider<List<ModelInfo>>((ref) => requireApi(ref).models());

final skillsProvider = FutureProvider<List<NamedText>>((ref) => requireApi(ref).skills());

/// The slash commands of a bot, for autocomplete (read from files: no
/// process starts).
final commandsProvider =
    FutureProvider.family<List<CommandInfo>, String>((ref, bot) => requireApi(ref).commands(bot));

/// Whether the app is in the foreground; polling stops while it is not.
class ForegroundNotifier extends Notifier<bool> {
  @override
  bool build() => true;

  void set(bool value) => state = value;
}

final foregroundProvider = NotifierProvider<ForegroundNotifier, bool>(ForegroundNotifier.new);
