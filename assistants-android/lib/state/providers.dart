/// Application state (Riverpod, as in the other apps).
library;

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
}

final serverProvider = NotifierProvider<ServerNotifier, ServerSettings?>(ServerNotifier.new);

/// The "Editor keys" setting; a change applies to open fields at once.
class EditorKeysNotifier extends Notifier<EditorKeys> {
  @override
  EditorKeys build() => ref.read(storeProvider).editorKeys();

  Future<void> set(EditorKeys keys) async {
    state = keys;
    await ref.read(storeProvider).setEditorKeys(keys);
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
