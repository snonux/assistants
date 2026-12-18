import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'app.dart';
import 'state/providers.dart';
import 'storage/store.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  final store = SettingsStore(await SharedPreferences.getInstance(), const KeystoreSecrets());
  final server = await store.load();
  runApp(ProviderScope(
    // A failed request is shown with its own Retry; Riverpod's automatic
    // retries would only repeat a wrong token in the background.
    retry: (_, _) => null,
    overrides: [
      storeProvider.overrideWithValue(store),
      initialServerProvider.overrideWithValue(server),
    ],
    child: const AssistantsApp(),
  ));
}
