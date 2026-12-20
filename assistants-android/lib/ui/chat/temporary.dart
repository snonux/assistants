/// What a temporary chat looks like (docs/API.md, "Temporary chats"):
/// the banner that says what the name promises, the end of one, the
/// questions before it is ended, and the way into a new one.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/chat_session.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import 'chat_screen.dart';
import 'temporary_sheet.dart';

/// The mark of a temporary chat: in the app bar, the banner, the menu
/// and the drawer.
const temporaryIcon = Icons.auto_delete_outlined;

/// The line every client shows for as long as the chat is open.
const temporaryPromise = 'Not saved on this server. Still sent to the model provider.';

/// What a failed upload or message says when there is no server: there
/// is no queue for a temporary chat to wait in.
const temporaryNotQueued = 'Not sent: ${ChatSession.notQueued}';

/// "in 59 min", "in 1 h 5 min", "in less than a minute": how long
/// until [expires].
String endsIn(DateTime expires, {DateTime? now}) {
  final left = expires.difference(now ?? DateTime.now());
  if (left.inSeconds < 60) return 'in less than a minute';
  if (left.inMinutes < 60) return 'in ${left.inMinutes} min';
  final minutes = left.inMinutes % 60;
  return minutes == 0 ? 'in ${left.inHours} h' : 'in ${left.inHours} h $minutes min';
}

/// The line about the chat's end: its time runs only while nothing is
/// said, and not at all while the bot answers.
String expiryLine(ChatSession session, {DateTime? now}) {
  if (session.transcript.running) return 'Stays open while the bot answers.';
  final expires = session.expires;
  return expires == null ? 'Ends when nothing is said in it for a while.' : 'Ends ${endsIn(expires, now: now)} if nothing is said.';
}

/// How often the banner's "in 59 min" is counted again.
const _tick = Duration(seconds: 15);

/// Under the app bar of a temporary chat, for as long as it lives:
/// what it is, when it ends, and "End now".
class TempBanner extends StatefulWidget {
  const TempBanner({super.key, required this.session, required this.onEnd});
  final ChatSession session;
  final VoidCallback onEnd;

  @override
  State<TempBanner> createState() => _TempBannerState();
}

class _TempBannerState extends State<TempBanner> {
  late final Timer _clock = Timer.periodic(_tick, (_) => setState(() {}));

  @override
  void initState() {
    super.initState();
    _clock; // started with the banner
  }

  @override
  void dispose() {
    _clock.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final quiet = theme.colorScheme.onSurfaceVariant;
    final small = theme.textTheme.bodySmall?.copyWith(color: quiet);
    return Container(
      width: double.infinity,
      color: theme.colorScheme.surfaceContainerHighest,
      padding: const EdgeInsets.fromLTRB(16, 4, 4, 6),
      child: Row(children: [
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('Temporary chat', style: theme.textTheme.labelLarge?.copyWith(color: quiet)),
            Text(temporaryPromise, style: small),
            Text(expiryLine(widget.session), style: small),
          ]),
        ),
        TextButton(onPressed: widget.onEnd, child: const Text('End now')),
      ]),
    );
  }
}

/// Where the composer was, once the chat has ended: the server's
/// sentence, and the two ways on. What was said stays readable above.
class TempEnded extends StatelessWidget {
  const TempEnded({super.key, required this.message, required this.onNew, required this.onBack});
  final String message;
  final VoidCallback onNew;
  final VoidCallback onBack;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return SafeArea(
      top: false,
      child: Container(
        width: double.infinity,
        color: theme.colorScheme.surfaceContainerHighest,
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Row(children: [
            Icon(temporaryIcon, size: 18, color: theme.colorScheme.onSurfaceVariant),
            const SizedBox(width: 8),
            Expanded(child: Text(message)),
          ]),
          const SizedBox(height: 4),
          Wrap(spacing: 8, children: [
            FilledButton.tonal(onPressed: onNew, child: const Text('New temporary chat')),
            TextButton(onPressed: onBack, child: const Text('Back')),
          ]),
        ]),
      ),
    );
  }
}

/// "End now": true when the person means it.
Future<bool> confirmEndNow(BuildContext context) async =>
    await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('End this temporary chat now?'),
        content: const Text('It is removed from the server at once. Nothing of it can be brought back.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('End')),
        ],
      ),
    ) ??
    false;

/// Leaving a temporary chat that lives: true ends it, false keeps it
/// open, null stays in it.
Future<bool?> askEndOnLeave(BuildContext context) => showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('End the temporary chat?'),
        content: const Text('Kept open, it can be reached from this bot\'s chat list until the app is closed '
            'or its time is up.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Keep open')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('End')),
        ],
      ),
    );

/// "New temporary chat": made on the server at once (its id is needed
/// for the uploads, and its time runs from then), kept in memory only,
/// and opened. 429 `temporary_limit` opens the list of the open ones
/// under the server's sentence, to end some or to go into one; ending
/// one retries the same create. Canceling, a failed end, a second 429
/// and a disposed screen leave the person where they were. What else
/// the server refuses (403 `temporary_off`) is shown as it wrote it.
/// [current] is the temporary chat on screen, if one is.
Future<void> openTemporaryChat(BuildContext context, WidgetRef ref, String botId,
    {bool replace = false, String? current}) async {
  final api = ref.read(apiProvider);
  if (api == null) return;
  final messenger = ScaffoldMessenger.of(context), nav = Navigator.of(context);
  final open = ref.read(tempChatsProvider);
  final container = ProviderScope.containerOf(context, listen: false);
  void show(String bot, String id, DateTime? expires) {
    open.keep(bot, id, expires);
    if (!context.mounted) return;
    final route =
        MaterialPageRoute<void>(builder: (_) => ChatScreen(botId: bot, chatId: id, temporary: true, expires: expires));
    unawaited(replace ? nav.pushReplacement(route) : nav.push(route));
  }

  while (true) {
    try {
      final chat = await api.createChat(botId, temporary: true);
      show(botId, chat.id, chat.expires);
      return;
    } on ApiException catch (e) {
      // Whether one can be made may have changed: the entry follows.
      container.invalidate(infoProvider);
      if (!context.mounted) return;
      if (!e.temporaryLimit) {
        messenger.showSnackBar(SnackBar(content: Text(e.message)));
        return;
      }
      final chosen = await showTemporaryChats(context, notice: e.message, current: current, retryOnLimit: true);
      if (!context.mounted) return;
      final openChat = chosen?.chat;
      if (openChat != null) {
        show(openChat.bot, openChat.id, openChat.expires);
        return;
      }
      if (chosen?.retryCreate != true) return;
    }
  }
}

/// The "New temporary chat" entry of a menu or list: plain while the
/// server makes them; while it does not (`temporary` of /api/info is
/// false), greyed with the server's reason under it. The entry itself
/// is disabled then by whoever shows it: the sentence is the one a
/// create would answer, so nothing is asked.
class NewTemporaryLabel extends ConsumerWidget {
  const NewTemporaryLabel({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    if (ref.watch(temporaryProvider)) return const Text('New temporary chat');
    return Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
      Text('New temporary chat', style: TextStyle(color: theme.disabledColor)),
      Text(ref.watch(temporaryReasonProvider), style: theme.textTheme.bodySmall?.copyWith(color: theme.disabledColor)),
    ]);
  }
}

/// "Hide temporary chats from screenshots and the app switcher", in
/// the settings of a server that has temporary chats.
class TemporarySetting extends ConsumerWidget {
  const TemporarySetting({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (!ref.watch(level4Provider)) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 32),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Temporary chats', style: Theme.of(context).textTheme.titleMedium),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Hide temporary chats from screenshots and the app switcher'),
          subtitle: const Text('While a temporary chat is on screen, Android takes no screenshot of the app and '
              'shows it blank in the list of recent apps.'),
          value: ref.watch(hideTemporaryProvider),
          onChanged: (v) => unawaited(ref.read(hideTemporaryProvider.notifier).set(v)),
        ),
      ]),
    );
  }
}
