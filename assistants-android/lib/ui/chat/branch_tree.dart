/// The tree of a chat's branches (docs/API.md, "Branching"). A branch is
/// a chat of its own, named much like the one it left, so the chat list
/// does not show which came from where. The tree does, and every row
/// says the message with which that chat goes its own way.
library;

import 'package:flutter/material.dart';

import '../../models/chat.dart';
import '../format.dart';

const noBranches = 'This chat has no branches. Edit one of your earlier messages to make one: this chat stays as it is.';
const noBranchesTemporary = 'A temporary chat has no branches: a branch would be a chat that is kept.';
const noBranchesDraft = 'There is nothing to branch from yet. Send a message first.';

/// "1 branch", "3 branches", for a tree of [chats].
String branchCount(int chats) => chats == 2 ? '1 branch' : '${chats - 1} branches';

/// A chat's name when it says something the row does not say anyway: the
/// server names a chat after its first message, and a branch after its
/// origin with "(branch 2)". Only a name somebody gave is left.
String _ownName(TreeChat c, String first) {
  String plain(String s) => s.replaceFirst(RegExp(r' \(branch(?: \d+)?\)$'), '').replaceFirst(RegExp(r'…$'), '').trim();
  final name = plain(c.name);
  return (name == plain(first) && c.name != first) || plain(c.question).startsWith(name) ? '' : c.name;
}

/// A row's second line: the chat's own name, and where it left the chat
/// above it. [first] is the name of the tree's first chat.
String branchRow(TreeChat c, String first) => [
      if (_ownName(c, first) case final name when name.isNotEmpty) name,
      if (c.depth == 0) 'the first chat' else c.at > 0 ? 'from your message ${c.at}' : 'nothing said yet',
      c.messages == 1 ? '1 message' : '${c.messages} messages',
    ].join(' · ');

/// The branches in a sheet; answers the id of the chat that was chosen.
Future<String?> showBranchTree(BuildContext context, List<TreeChat> chats, String current) => showModalBottomSheet<String>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (_) => BranchTree(chats: chats, current: current),
    );

class BranchTree extends StatelessWidget {
  const BranchTree({super.key, required this.chats, required this.current});

  /// Every chat before its branches, as the server lists them.
  final List<TreeChat> chats;
  final String current;

  @override
  Widget build(BuildContext context) => SafeArea(
        child: ConstrainedBox(
          constraints: BoxConstraints(maxHeight: MediaQuery.sizeOf(context).height * 0.8),
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
              child: Text('Branches of this chat', style: Theme.of(context).textTheme.titleLarge),
            ),
            Flexible(child: ListView(shrinkWrap: true, children: [for (final c in chats) _row(context, c)])),
          ]),
        ),
      );

  /// One chat. A deleted one stays, to hold its branches together, and
  /// cannot be opened.
  Widget _row(BuildContext context, TreeChat c) {
    final here = c.id == current, row = branchRow(c, chats.first.name);
    final what = c.gone ? 'A deleted chat' : [c.question, c.name, 'New chat'].firstWhere((s) => s.isNotEmpty);
    return ListTile(
      key: ValueKey('branch-${c.id}'),
      dense: true,
      enabled: !c.gone,
      selected: here,
      // Deep trees stop moving to the right, or nothing is left to read.
      contentPadding: EdgeInsets.only(left: 16 + 20.0 * c.depth.clamp(0, 6), right: 16),
      horizontalTitleGap: 8,
      minLeadingWidth: 18,
      leading: Icon(c.depth == 0 ? Icons.chat_bubble_outline : Icons.subdirectory_arrow_right, size: 18),
      title: Text(what, maxLines: 2, overflow: TextOverflow.ellipsis),
      subtitle: c.gone ? null : Text(here ? 'You are here · $row' : row, maxLines: 2, overflow: TextOverflow.ellipsis),
      trailing: c.gone ? null : Text(c.running ? 'answering' : relativeTime(c.modified), style: Theme.of(context).textTheme.bodySmall),
      onTap: () => Navigator.of(context).pop(c.id),
    );
  }
}
