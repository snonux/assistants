import 'package:flutter/material.dart';

import '../models/bot.dart';
import 'auth_image.dart';
import 'format.dart';

/// A bot in the contact list: face, name, last message, when, and
/// "answering…" while one of its chats runs.
class BotTile extends StatelessWidget {
  const BotTile({super.key, required this.bot, required this.onTap, required this.onNewChat, required this.onEdit});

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
        Expanded(child: Text(bot.name, maxLines: 1, overflow: TextOverflow.ellipsis)),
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
