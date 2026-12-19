import 'package:flutter/material.dart';

import '../models/bot.dart';
import 'auth_image.dart';
import 'format.dart';
import 'queue_banner.dart';

/// A bot in the contact list: face, name, last message, when,
/// "answering…" while one of its chats runs, and how many of its chats
/// have an answer not read yet.
class BotTile extends StatelessWidget {
  const BotTile(
      {super.key, required this.bot, required this.onTap, required this.onNewChat, required this.onEdit, this.waiting = false});

  /// Messages for this bot wait in the offline queue: a small clock.
  final bool waiting;

  final Bot bot;
  final VoidCallback onTap;
  final VoidCallback onNewChat;
  final VoidCallback onEdit;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final answering = bot.running > 0;
    final preview = bot.lastPreview.isEmpty ? 'No chats yet' : _oneLine(bot.lastPreview);
    return ListTile(
      leading: BotAvatar(bot),
      title: Row(children: [
        Expanded(
          child: Text(bot.name,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: bot.unread > 0 ? const TextStyle(fontWeight: FontWeight.bold) : null),
        ),
        if (waiting) const WaitingClock(),
        if (bot.unread > 0) UnreadCount(bot.unread),
        Text(relativeTime(bot.lastActive), style: theme.textTheme.bodySmall),
      ]),
      subtitle: answering
          ? Text('answering…', style: TextStyle(color: theme.colorScheme.primary, fontStyle: FontStyle.italic))
          : Text(bot.lastRole == 'user' ? 'You: $preview' : preview, maxLines: 1, overflow: TextOverflow.ellipsis),
      trailing: IconButton(
        tooltip: 'New chat with ${bot.name}',
        icon: const Icon(Icons.add_comment_outlined),
        onPressed: onNewChat,
      ),
      onTap: onTap,
      onLongPress: onEdit,
    );
  }

  static String _oneLine(String s) => s.replaceAll(RegExp(r'\s+'), ' ').trim();
}

/// How many chats have an unread answer, in a small filled pill.
class UnreadCount extends StatelessWidget {
  const UnreadCount(this.count, {super.key});
  final int count;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Semantics(
      label: '$count unread',
      child: ExcludeSemantics(
        child: Container(
          margin: const EdgeInsets.only(right: 8),
          padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
          decoration: BoxDecoration(color: scheme.primary, borderRadius: BorderRadius.circular(10)),
          child: Text('$count', style: TextStyle(color: scheme.onPrimary, fontSize: 12, fontWeight: FontWeight.w600)),
        ),
      ),
    );
  }
}

/// The mark of one unread chat.
class UnreadDot extends StatelessWidget {
  const UnreadDot({super.key});

  @override
  Widget build(BuildContext context) => Semantics(
        label: 'Unread',
        child: Container(
          width: 10,
          height: 10,
          decoration: BoxDecoration(color: Theme.of(context).colorScheme.primary, shape: BoxShape.circle),
        ),
      );
}
