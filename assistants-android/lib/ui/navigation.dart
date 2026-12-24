/// Opening chats: which one a tap on a bot means.
library;

import 'dart:async';

import 'package:flutter/material.dart';

import '../models/bot.dart';
import '../platform/share_intake.dart';
import 'chat/chat_screen.dart';

/// A bot's last chat, once read, is continued when it was active this
/// recently; after that a tap starts fresh.
const continueWindow = Duration(hours: 6);

/// The chat a tap on [bot] opens: one with an unread answer, however
/// old, else the most recent one if it is recent, else null (a new
/// draft). Unread goes first because the tile shows the count: an empty
/// chat behind it looks as if the history were lost.
String? chatToContinue(Bot bot, {DateTime? now}) {
  if (bot.unread > 0) {
    // A server that only counts: the last chat is the best guess.
    final chat = bot.unreadChat.isEmpty ? bot.lastChat : bot.unreadChat;
    if (chat.isNotEmpty) return chat;
  }
  final last = bot.lastActive;
  if (bot.lastChat.isEmpty || last == null) return null;
  return (now ?? DateTime.now()).difference(last) < continueWindow ? bot.lastChat : null;
}

void openBot(BuildContext context, Bot bot) => openChat(context, bot.id, chatId: chatToContinue(bot));

/// Opens a chat of [botId]; without [chatId] a new draft. [shared] fills
/// the composer (never sent by itself).
/// [reveal] is the history entry of a search hit to scroll to.
void openChat(BuildContext context, String botId,
    {String? chatId, SharedContent? shared, bool replace = false, String reveal = ''}) {
  final route = MaterialPageRoute<void>(
      builder: (_) => ChatScreen(botId: botId, chatId: chatId, shared: shared, reveal: reveal));
  final nav = Navigator.of(context);
  unawaited(replace ? nav.pushReplacement(route) : nav.push(route));
}
