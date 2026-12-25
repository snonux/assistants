/// Branches (docs/API.md, "Branching"): a sent message is never
/// rewritten. The server makes a new chat with the history before it, and
/// the app opens that chat and sends the message there: as it was edited
/// (chat/message_edit.dart), or once more ("Ask again" on an older
/// answer).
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

/// The message a branch starts with: sent as soon as its chat opens.
class Compose {
  const Compose(this.text, this.attachments);
  final String text;

  /// On the server already; attached by id.
  final List<Attachment> attachments;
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
/// chat in place of this one, where the message is sent: as [edited], or
/// as it was. [entry] is the message's id where the caller knows it, and
/// [onBranched] is called when the branch is there and this chat is about
/// to be left. When there is none, the person is told why and stays.
Future<void> branchAt(BuildContext context, WidgetRef ref, ChatSession session, Msg m,
    {String entry = '', Compose? edited, VoidCallback? onBranched}) async {
  final api = ref.read(apiProvider), chat = session.chatId;
  if (api == null || chat == null) return;
  final messenger = ScaffoldMessenger.of(context), nav = Navigator.of(context);
  void say(String text) => messenger.showSnackBar(SnackBar(content: Text(text)));
  final Fork fork;
  try {
    // Only the question's id is needed: the screen's, when it has one.
    final id = [entry, m.entryId].firstWhere((e) => e.isNotEmpty, orElse: () => '');
    final at = id.isNotEmpty ? id : (await locateEntries(api, session, m))?.question;
    if (at == null) return say(_moved);
    fork = await api.fork(session.botId, chat, at);
  } on ApiException catch (e) {
    return say(e.kind == ApiFailure.busy ? _busy : e.message);
  }
  unawaited(ref.read(botsProvider.notifier).refresh());
  // Left while the server worked: nothing is opened over what is there
  // now. The branch is in the list.
  if (!context.mounted) return;
  onBranched?.call();
  unawaited(nav.pushReplacement(MaterialPageRoute<void>(
    builder: (_) => ChatScreen(
      botId: session.botId,
      chatId: fork.chat.id,
      compose: edited ?? Compose(fork.text, fork.attachments),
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

/// The top of a chat that belongs to a tree of branches: where it came
/// from ([from], a [BranchedLine]), and a button for the tree. A chat
/// that was only branched from has the button alone: it used to say
/// nothing of its branches.
class BranchHeader extends StatelessWidget {
  const BranchHeader({super.key, this.from, required this.label, required this.onTree});
  final Widget? from;

  /// "3 branches"
  final String label;
  final VoidCallback onTree;

  @override
  Widget build(BuildContext context) => Column(mainAxisSize: MainAxisSize.min, children: [
        ?from,
        TextButton.icon(
          icon: const Icon(Icons.account_tree_outlined, size: 16),
          label: Text(label),
          onPressed: onTree,
        ),
      ]);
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
