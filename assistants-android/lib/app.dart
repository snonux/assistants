import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'platform/notification_gate.dart';
import 'platform/share_intake.dart';
import 'state/providers.dart';
import 'ui/chat/chat_screen.dart';
import 'ui/home_screen.dart';
import 'ui/setup_screen.dart';
import 'ui/share_sheet.dart';

/// The logo's blue: the seed of the app's colours.
const brandColor = Color(0xFF4F6BED);

class AssistantsApp extends ConsumerStatefulWidget {
  const AssistantsApp({super.key});

  @override
  ConsumerState<AssistantsApp> createState() => _AssistantsAppState();
}

class _AssistantsAppState extends ConsumerState<AssistantsApp> with WidgetsBindingObserver {
  final _navigator = GlobalKey<NavigatorState>();
  StreamSubscription<SharedContent>? _shares;
  StreamSubscription<ChatTarget>? _taps;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    final channel = ref.read(shareProvider);
    _shares = channel.incoming.listen(_shared);
    unawaited(channel.initial().then((c) {
      if (c != null) _shared(c);
    }));
    final gate = ref.read(notificationGateProvider);
    _taps = gate.taps.listen(_openTarget);
    unawaited(gate.initial().then((t) {
      if (t != null) _openTarget(t);
    }));
  }

  /// A tapped notification: its chat, or (several chats have news) the
  /// bot's chat list, over whatever is open. The first frame may not be
  /// there yet when the app was started by the tap.
  void _openTarget(ChatTarget target) {
    if (ref.read(serverProvider) == null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      unawaited(_navigator.currentState?.push(MaterialPageRoute<void>(
          builder: (_) => ChatScreen(
              botId: target.bot, chatId: target.chat.isEmpty ? null : target.chat, showChats: target.chat.isEmpty))));
    });
    WidgetsBinding.instance.scheduleFrame();
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    unawaited(_shares?.cancel());
    unawaited(_taps?.cancel());
    super.dispose();
  }

  /// Polling and the chat stream follow the foreground: open chats
  /// reconnect at once when the app comes back (see ChatScreen).
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    ref.read(foregroundProvider.notifier).set(state == AppLifecycleState.resumed);
  }

  /// Something shared from another app: pick a bot and a chat for it,
  /// once a server is set up. It lands in the composer, never sent.
  void _shared(SharedContent content) {
    final context = _navigator.currentContext;
    if (context == null || ref.read(serverProvider) == null) return;
    unawaited(showShareSheet(context, content));
  }

  ThemeData _theme(Brightness brightness) => ThemeData(
        colorSchemeSeed: brandColor,
        brightness: brightness,
        useMaterial3: true,
      );

  @override
  Widget build(BuildContext context) {
    final configured = ref.watch(serverProvider) != null;
    // Kept alive from the start, so the server's "Editor keys" are read
    // when the app connects, not when the first text field opens.
    ref.listen(editorKeysProvider, (_, _) {});
    // And the offline queue's retries, whichever screen is open.
    ref.watch(queueRunnerProvider);
    return MaterialApp(
      navigatorKey: _navigator,
      title: 'Assistants',
      debugShowCheckedModeBanner: false,
      theme: _theme(Brightness.light),
      darkTheme: _theme(Brightness.dark),
      home: configured ? const HomeScreen() : const SetupScreen(firstRun: true),
    );
  }
}
