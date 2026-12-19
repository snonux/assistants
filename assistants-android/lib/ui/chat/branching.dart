/// Edit and branch (docs/API.md, "Branching"): an earlier message is
/// never rewritten. The server makes a new chat with the history before
/// it, and the app opens that chat with the message in the composer, or
/// sends it again at once ("Ask again" on an older answer).
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/branch.dart';
import '../../chat/chat_session.dart';
import '../../chat/messages.dart';
import '../../models/catalog.dart';
import '../../models/chat.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import 'chat_screen.dart';

/// What a chat screen starts with in its composer: a branched message.
class Compose {
  const Compose(this.text, this.attachments, {this.send = false});
  final String text;

  /// On the server already; attached by id.
  final List<Attachment> attachments;

  /// Sent at once instead of waiting in the composer.
  final bool send;
}

const _busy = 'The chat is answering. Try again when it is done.';
const _moved = 'This message could not be found in the chat\'s history. Reopen the chat and try again.';

/// The entry ids of [question] and its answer. From the screen when all
/// of it came from the history; otherwise the history is loaded first
/// (a message that arrived live has no id). Null when it is not there.
Future<Located?> locateEntries(ApiClient api, ChatSession session, Msg question) async {
  final shown = session.transcript.messages;
  return locateShown(shown, question) ?? locate(shown, question, await api.messages(session.botId, session.chatId!));
}

/// Branches [session]'s chat at its user message [m] and opens the new
/// chat in place of this one: with the message in the composer, or
/// ([send]) sent again as it was.
Future<void> branchAt(BuildContext context, WidgetRef ref, ChatSession session, Msg m, {bool send = false}) async {
  final api = ref.read(apiProvider), chat = session.chatId;
  if (api == null || chat == null) return;
  final messenger = ScaffoldMessenger.of(context), nav = Navigator.of(context);
  void say(String text) => messenger.showSnackBar(SnackBar(content: Text(text)));
  final Fork fork;
  try {
    // Only the question's id is needed: the screen's, when it has one.
    final entry = m.entryId.isNotEmpty ? m.entryId : (await locateEntries(api, session, m))?.question;
    if (entry == null) return say(_moved);
    fork = await api.fork(session.botId, chat, entry);
  } on ApiException catch (e) {
    return say(e.kind == ApiFailure.busy ? _busy : e.message);
  }
  unawaited(ref.read(botsProvider.notifier).refresh());
  unawaited(nav.pushReplacement(MaterialPageRoute<void>(
    builder: (_) => ChatScreen(
      botId: session.botId,
      chatId: fork.chat.id,
      compose: Compose(fork.text, fork.attachments, send: send),
      forkedFrom: fork.chat.forkedFrom.isNotEmpty ? fork.chat.forkedFrom : chat,
    ),
  )));
}

/// "Branched from Holiday plans", at the top of a branched chat; a tap
/// opens that chat. Without a link when it is gone.
class BranchedLine extends StatelessWidget {
  const BranchedLine({super.key, required this.name, this.onOpen});

  /// The old chat's title; empty while it is being asked for.
  final String name;

  /// Null: the chat no longer exists.
  final VoidCallback? onOpen;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final style = theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.outline);
    final gone = onOpen == null;
    return Center(
      child: InkWell(
        onTap: onOpen,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
          child: Text.rich(
            TextSpan(style: style, children: [
              const TextSpan(text: 'Branched from '),
              TextSpan(
                text: gone ? 'a chat that no longer exists' : name,
                style: gone ? null : TextStyle(color: theme.colorScheme.primary, decoration: TextDecoration.underline),
              ),
            ]),
            textAlign: TextAlign.center,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ),
    );
  }
}

/// "From the scheduled task Morning news", at the top of a chat a
/// scheduled run made; a tap opens the bot's scheduled tasks. Without
/// the name when the task is gone (or not known yet).
class ScheduledLine extends StatelessWidget {
  const ScheduledLine({super.key, required this.name, this.onOpen});
  final String name;
  final VoidCallback? onOpen;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final style = theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.outline);
    return Center(
      child: InkWell(
        onTap: onOpen,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
          child: Text.rich(
            TextSpan(style: style, children: [
              WidgetSpan(
                  alignment: PlaceholderAlignment.middle,
                  child: Padding(
                    padding: const EdgeInsets.only(right: 4),
                    child: Icon(Icons.schedule, size: 14, color: theme.colorScheme.outline),
                  )),
              TextSpan(text: name.isEmpty ? 'From a scheduled task' : 'From the scheduled task '),
              if (name.isNotEmpty)
                TextSpan(
                    text: name,
                    style: TextStyle(color: theme.colorScheme.primary, decoration: TextDecoration.underline)),
            ]),
            textAlign: TextAlign.center,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ),
    );
  }
}
