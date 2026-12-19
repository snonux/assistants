import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/chat.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import '../bot_tile.dart';
import '../format.dart';
import '../queue_banner.dart';

/// Search waits for a pause in typing this long.
const searchDebounce = Duration(milliseconds: 300);

/// How long a deleted chat can be taken back.
const undoWindow = Duration(seconds: 7);

/// A bot's chats: open, rename, delete with undo, and search.
class ChatListDrawer extends ConsumerStatefulWidget {
  const ChatListDrawer({
    super.key,
    required this.botId,
    this.currentChat,
    required this.onOpen,
    required this.onOpenHit,
    required this.onNew,
  });
  final String botId;
  final String? currentChat;
  final void Function(String chatId) onOpen;

  /// A search hit: its chat, and the entry of the message to show.
  final void Function(String chatId, String entryId) onOpenHit;
  final VoidCallback onNew;

  @override
  ConsumerState<ChatListDrawer> createState() => _ChatListDrawerState();
}

class _ChatListDrawerState extends ConsumerState<ChatListDrawer> {
  final _query = TextEditingController();
  Timer? _debounce;
  List<ChatInfo>? _chats;
  List<SearchHit>? _hits;
  String? _error;

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _query.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final chats = await _api.chats(widget.botId);
      if (mounted) setState(() => _chats = chats);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  void _typed(String q) {
    _debounce?.cancel();
    if (q.trim().isEmpty) return setState(() => _hits = null);
    _debounce = Timer(searchDebounce, () => unawaited(_search(q.trim())));
  }

  Future<void> _search(String q) async {
    try {
      final hits = await _api.search(widget.botId, q);
      if (mounted && _query.text.trim() == q) setState(() => _hits = hits);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  Future<void> _rename(ChatInfo chat) async {
    final name = await _askName(chat.title);
    if (name == null || name.trim().isEmpty) return;
    await _guard(() => _api.renameChat(widget.botId, chat.id, name.trim()));
    await _load();
  }

  Future<String?> _askName(String current) {
    final c = TextEditingController(text: current);
    return showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Rename chat'),
        content: TextField(controller: c, autofocus: true),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, c.text), child: const Text('Rename')),
        ],
      ),
    );
    // [c] is not disposed: the closing animation still shows the field.
  }

  /// Deletes at once (to the server's trash) and offers Undo for
  /// [undoWindow], which restores it. The Undo outlives this drawer (the
  /// open chat may be the deleted one, and then a draft replaces it), so
  /// it holds the API and messenger itself.
  Future<void> _delete(ChatInfo chat) async {
    final messenger = ScaffoldMessenger.of(context);
    final api = _api;
    final bot = widget.botId;
    if (!await _guard(() => api.deleteChat(bot, chat.id))) return;
    if (!mounted) return;
    setState(() => _chats = [for (final c in _chats ?? <ChatInfo>[]) if (c.id != chat.id) c]);
    messenger.showSnackBar(SnackBar(
      content: Text('Deleted “${chat.title}”'),
      duration: undoWindow,
      action: SnackBarAction(label: 'Undo', onPressed: () => unawaited(_restore(api, bot, chat, messenger))),
    ));
    if (chat.id == widget.currentChat) widget.onNew();
  }

  Future<void> _restore(ApiClient api, String bot, ChatInfo chat, ScaffoldMessengerState messenger) async {
    try {
      await api.restoreChat(bot, chat.id);
    } on ApiException catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(e.message)));
      return;
    }
    if (mounted) await _load();
  }

  Future<bool> _guard(Future<void> Function() call) async {
    try {
      await call();
      return true;
    } on ApiException catch (e) {
      if (mounted) ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(e.message)));
      return false;
    }
  }

  @override
  Widget build(BuildContext context) {
    return Drawer(
      child: SafeArea(
        child: Column(children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 12, 12, 4),
            child: TextField(
              controller: _query,
              onChanged: _typed,
              decoration: const InputDecoration(
                  prefixIcon: Icon(Icons.search), hintText: 'Search chats', border: OutlineInputBorder(), isDense: true),
            ),
          ),
          ListTile(leading: const Icon(Icons.add_comment_outlined), title: const Text('New chat'), onTap: widget.onNew),
          const Divider(height: 1),
          Expanded(child: _hits != null ? _hitList(_hits!) : _chatList()),
        ]),
      ),
    );
  }

  Widget _chatList() {
    final chats = _chats;
    if (chats == null) {
      return _error != null ? Center(child: Text(_error!)) : const Center(child: CircularProgressIndicator());
    }
    if (chats.isEmpty) return const Center(child: Text('No chats yet.'));
    return ListView(children: [for (final c in chats) _tile(c)]);
  }

  Widget _tile(ChatInfo c) => ListTile(
        selected: c.id == widget.currentChat,
        // An unread answer: bold, with a dot. Not the chat that is open:
        // it is being read.
        title: Row(children: [
          // A chat a scheduled task made (level 3).
          if (c.scheduledBy.isNotEmpty)
            const Padding(
              padding: EdgeInsets.only(right: 4),
              child: Icon(Icons.schedule, size: 16, semanticLabel: 'From a scheduled task'),
            ),
          Expanded(
            child: ChatTitle(c.title, style: _unread(c) ? const TextStyle(fontWeight: FontWeight.bold) : null),
          ),
        ]),
        subtitle: Text(c.lastPreview, maxLines: 1, overflow: TextOverflow.ellipsis),
        leading: c.running
            ? const SizedBox.square(dimension: 18, child: CircularProgressIndicator(strokeWidth: 2))
            : (_unread(c) ? const UnreadDot() : null),
        minLeadingWidth: 12,
        trailing: Row(mainAxisSize: MainAxisSize.min, children: [
          if (ref.watch(queueProvider).hasChat(c.id)) const WaitingClock(),
          Text(relativeTime(c.modified), style: Theme.of(context).textTheme.bodySmall),
          PopupMenuButton<String>(
            tooltip: 'Chat actions',
            onSelected: (v) => unawaited(v == 'rename' ? _rename(c) : _delete(c)),
            itemBuilder: (_) => const [
              PopupMenuItem(value: 'rename', child: Text('Rename')),
              PopupMenuItem(value: 'delete', child: Text('Delete')),
            ],
          ),
        ]),
        onTap: () => widget.onOpen(c.id),
      );

  bool _unread(ChatInfo c) => c.unread && c.id != widget.currentChat;

  Widget _hitList(List<SearchHit> hits) {
    if (hits.isEmpty) return const Center(child: Text('Nothing found.'));
    return ListView(children: [
      for (final h in hits)
        ListTile(
          title: Text(h.chatName.isEmpty ? 'Chat' : h.chatName, maxLines: 1, overflow: TextOverflow.ellipsis),
          subtitle: Text(h.snippet, maxLines: 2, overflow: TextOverflow.ellipsis),
          trailing: Text(relativeTime(h.when), style: Theme.of(context).textTheme.bodySmall),
          onTap: () => widget.onOpenHit(h.chatId, h.entryId),
        ),
    ]);
  }
}

/// The mark the server puts behind a branch's name (docs/API.md,
/// "Branching"): " (branch)", " (branch 2)".
final _branchMark = RegExp(r'^(.*\S)( \(branch(?: \d+)?\))$', dotAll: true);

/// A chat's title on one line. A branch keeps its "(branch 2)" in view:
/// a long name is cut in front of the mark, not through it, or two
/// branches of one chat could not be told apart in a narrow drawer.
class ChatTitle extends StatelessWidget {
  const ChatTitle(this.title, {super.key, this.style});
  final String title;
  final TextStyle? style;

  @override
  Widget build(BuildContext context) {
    final m = _branchMark.firstMatch(title);
    if (m == null) return Text(title, maxLines: 1, overflow: TextOverflow.ellipsis, style: style);
    return Row(children: [
      Flexible(child: Text(m.group(1)!, maxLines: 1, overflow: TextOverflow.ellipsis, style: style)),
      Text(m.group(2)!, maxLines: 1, softWrap: false, style: style),
    ]);
  }
}
