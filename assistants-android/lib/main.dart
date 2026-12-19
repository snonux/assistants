import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'app.dart';
import 'notify/answers.dart';
import 'offline/background.dart';
import 'platform/network_watch.dart';
import 'platform/notification_gate.dart';
import 'platform/screen_privacy.dart';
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
      // The offline queue: its files in the app's storage, its retries
      // in the background through WorkManager.
      queueFilesProvider.overrideWithValue(await diskQueueFiles()),
      backgroundJobsProvider.overrideWithValue(WorkmanagerJobs()),
      queueLockProvider.overrideWithValue(queueLock),
      networkWatchProvider.overrideWithValue(AndroidNetworkWatch()),
      // Notifications for new answers, and what a tap on one opens.
      notePlatformProvider.overrideWithValue(const AndroidNotes()),
      notificationGateProvider.overrideWithValue(AndroidNotificationGate()),
      // FLAG_SECURE while a temporary chat is on screen.
      screenPrivacyProvider.overrideWithValue(AndroidScreenPrivacy()),
    ],
    child: const AssistantsApp(),
  ));
}
