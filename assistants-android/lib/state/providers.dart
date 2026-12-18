/// Application state (Riverpod, as in the other apps).
library;

import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../editing/modal.dart';
import '../models/bot.dart';
import '../models/catalog.dart';
import '../models/server_info.dart';
import '../net/api.dart';
import '../net/transport.dart';
import '../platform/image_prep.dart';
import '../platform/pickers.dart';
import '../platform/share_intake.dart';
import '../platform/speech.dart';
import '../storage/store.dart';

/// Overridden in main() with the loaded store.
final storeProvider = Provider<SettingsStore>((ref) => throw UnimplementedError());

/// The server loaded at start, overridden in main(); null before setup.
final initialServerProvider = Provider<ServerSettings?>((ref) => null);

/// How bytes travel; tests override it with a fake server.
final transportProvider = Provider<Transport>((ref) => IoTransport());

final pickerProvider = Provider<AttachmentPicker>((ref) => const DevicePicker());

/// Where a downloaded file goes; tests collect them instead.
final saverProvider = Provider<FileSaver>((ref) => const DeviceSaver());

/// Shrinks images before upload (in an isolate, which widget tests'
/// fake clock never runs, so they replace it).
final prepareProvider = Provider<Future<PickedFile> Function(PickedFile)>((ref) => downscaleIfLarge);
final speechProvider = Provider<SpeechInput>((ref) => PlatformSpeech());
final shareProvider = Provider<ShareChannel>((ref) => AndroidShareChannel());

class ServerNotifier extends Notifier<ServerSettings?> {
  @override
  ServerSettings? build() => ref.read(initialServerProvider);

  Future<void> save(ServerSettings settings) async {
    await ref.read(storeProvider).save(settings);
    state = settings;
  }

  /// Sign out: forgets the server and its password; the app is back at
  /// the setup screen.
  Future<void> forget() async {
    await ref.read(storeProvider).forget();
    state = null;
  }
}

final serverProvider = NotifierProvider<ServerNotifier, ServerSettings?>(ServerNotifier.new);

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
    final EditorKeys? keys;
    try {
      keys = editorKeysNamed((await api.settings())['editor_keys']);
    } on ApiException {
      return;
    }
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

/// The bots, refreshed by the home screen's poll without flashing a
/// spinner: a refresh keeps the old list until the new one is there.
class BotsNotifier extends AsyncNotifier<List<Bot>> {
  @override
  Future<List<Bot>> build() => requireApi(ref).bots();

  Future<void> refresh() async {
    final api = ref.read(apiProvider);
    if (api == null) return;
    try {
      final bots = await api.bots();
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
