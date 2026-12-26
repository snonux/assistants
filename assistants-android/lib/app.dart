import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'platform/notification_gate.dart';
import 'platform/share_intake.dart';
import 'state/providers.dart';
import 'ui/approval_inbox.dart';
import 'ui/biometric_gate.dart';
import 'ui/chat/chat_screen.dart';
import 'ui/home_screen.dart';
import 'ui/setup_screen.dart';
import 'ui/share_sheet.dart';
import 'ui/themes.dart';
import 'ui/sync_warning.dart';

class AssistantsApp extends ConsumerStatefulWidget {
  const AssistantsApp({super.key});

  @override
  ConsumerState<AssistantsApp> createState() => _AssistantsAppState();
}

class _AssistantsAppState extends ConsumerState<AssistantsApp> with WidgetsBindingObserver {
  final _navigator = GlobalKey<NavigatorState>();
  StreamSubscription<SharedContent>? _shares;
  StreamSubscription<ChatTarget>? _taps;
  SharedContent? _pendingShare;
  ChatTarget? _pendingTarget;
  bool _unlocked = false;
  bool _deliveryScheduled = false;
  bool _resetting = false;

  /// Signing out, also from the lock's recovery: hide the navigator at
  /// once, take every chat route off it, and only then show the setup
  /// screen. Otherwise the route that was on screen before the lock
  /// would flash back during the pop.
  Future<void> _resetForSignOut() async {
    if (_resetting) return;
    _unlocked = false;
    _pendingShare = null;
    _pendingTarget = null;
    setState(() => _resetting = true);
    _navigator.currentState?.popUntil((route) => route.isFirst);
    await Future<void>.delayed(const Duration(milliseconds: 350));
    if (mounted) {
      setState(() => _resetting = false);
      _scheduleDelivery();
    }
  }

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    unawaited(ref.read(approvalPushProvider).sync(ref.read(apiProvider)));
    final channel = ref.read(shareProvider);
    var receivedWarmShare = false;
    _shares = channel.incoming.listen((content) {
      receivedWarmShare = true;
      _shared(content);
    });
    unawaited(channel.initial().then((c) {
      if (c != null && !receivedWarmShare) _shared(c);
    }));
    final gate = ref.read(notificationGateProvider);
    var receivedWarmTap = false;
    _taps = gate.taps.listen((target) {
      receivedWarmTap = true;
      _openTarget(target);
    });
    unawaited(gate.initial().then((t) {
      if (t != null && !receivedWarmTap) _openTarget(t);
    }));
  }

  void _openTarget(ChatTarget target) {
    if (!mounted || ref.read(serverProvider) == null) return;
    _pendingTarget = target;
    _scheduleDelivery();
  }

  void _onUnlocked() {
    _unlocked = true;
    _scheduleDelivery();
  }

  void _scheduleDelivery() {
    if (!_unlocked || _resetting || _deliveryScheduled || (_pendingTarget == null && _pendingShare == null)) return;
    _deliveryScheduled = true;
    // The gate can unlock before the navigator is mounted in that frame.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _deliveryScheduled = false;
      if (mounted && _unlocked && !_resetting) _deliverIntents();
    });
    WidgetsBinding.instance.scheduleFrame();
  }

  void _deliverIntents() {
    final navigator = _navigator.currentState;
    if (navigator == null) return;
    final target = _pendingTarget;
    final share = _pendingShare;
    _pendingTarget = null;
    _pendingShare = null;
    if (target?.approvals == true) {
      final api = ref.read(apiProvider);
      if (api != null) {
        unawaited(navigator.push(MaterialPageRoute<void>(builder: (_) => ApprovalInbox(api: api))));
      }
    } else if (target != null) {
      unawaited(navigator.push(MaterialPageRoute<void>(
          builder: (_) => ChatScreen(
              botId: target.bot, chatId: target.chat.isEmpty ? null : target.chat, showChats: target.chat.isEmpty))));
    }
    if (share != null) unawaited(showShareSheet(navigator.context, share));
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
    if (state == AppLifecycleState.resumed) {
      unawaited(ref.read(approvalPushProvider).sync(ref.read(apiProvider)));
    }
  }

  /// Something shared from another app: pick a bot and a chat for it,
  /// once a server is set up. It lands in the composer, never sent.
  void _shared(SharedContent content) {
    if (!mounted || ref.read(serverProvider) == null) return;
    _pendingShare = content;
    _scheduleDelivery();
  }

  @override
  Widget build(BuildContext context) {
    final configured = ref.watch(serverProvider) != null;
    // Signing out (or the lock's "forget this server") leaves no chat
    // route on the navigator: the next person starts at the setup
    // screen, not at a conversation that was on screen before.
    ref.listen(serverProvider, (before, now) {
      if (now == null && before != null) unawaited(_resetForSignOut());
    });
    // Kept alive from the start, so the server's "Editor keys" are read
    // when the app connects, not when the first text field opens.
    ref.listen(editorKeysProvider, (_, _) {});
    // And the offline queue's retries, whichever screen is open.
    ref.watch(queueRunnerProvider);
    // The chosen theme; with "System" the phone's light or dark setting
    // picks between the two themes chosen for them.
    final choice = ref.watch(themeProvider);
    final named = findTheme(choice.theme);
    return MaterialApp(
      navigatorKey: _navigator,
      title: 'Assistants',
      debugShowCheckedModeBanner: false,
      theme: themeData(named ?? choice.resolve(Brightness.light)),
      darkTheme: themeData(named ?? choice.resolve(Brightness.dark)),
      themeMode: named == null ? ThemeMode.system : (named.dark ? ThemeMode.dark : ThemeMode.light),
      // The status bar and the navigation bar wear the theme too.
      // The gate wraps the whole navigator, not only the home: a
      // notification or share opened while locked must not put a chat
      // on screen above the lock.
      builder: (context, child) {
        final content = _resetting ? const Scaffold(body: Center(child: CircularProgressIndicator())) : (child ?? const SizedBox.shrink());
        return AnnotatedRegion<SystemUiOverlayStyle>(
            value: systemBars(Theme.of(context)),
            child: configured ? BiometricGate(onUnlocked: _onUnlocked, child: SyncWarning(navigator: _navigator, child: content)) : content);
      },
      home: configured ? const HomeScreen() : const SetupScreen(firstRun: true),
    );
  }
}
