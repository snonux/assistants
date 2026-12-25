import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/confirmations.dart';
import '../../chat/temporary.dart';
import '../../models/chat.dart';
import '../../net/api.dart';
import '../../offline/queue.dart' show Failure, classify;
import '../../state/providers.dart';
import '../../storage/store.dart';
import '../bot_tile.dart';
import '../format.dart';
import '../queue_banner.dart';
import 'temporary.dart';
import 'temporary_sheet.dart';

/// Search waits for a pause in typing this long.
const searchDebounce = Duration(milliseconds: 300);

/// How long a deleted chat can be taken back.
const undoWindow = Duration(seconds: 7);

/// Asks for a chat's name (the list's "Rename" and /rename); null
/// when cancelled.
Future<String?> askChatName(BuildContext context, String current) {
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

/// A bot's chats: open, rename, delete with undo, and search.
class ChatListDrawer extends ConsumerStatefulWidget {
  const ChatListDrawer({
    super.key,
    required this.botId,
    this.currentChat,
    this.query = '',
    required this.onOpen,
    required this.onOpenHit,
    required this.onNew,
    this.onDeletingCurrent,
    required this.onNewTemporary,
    required this.onOpenTemporary,
  });
  final String botId;
  final String? currentChat;

  /// What the search looks for from the start (`/search words`).
  final String query;
  final void Function(String chatId) onOpen;

  /// A search hit: its chat, and the entry of the message to show.
  final void Function(String chatId, String entryId) onOpenHit;
  final VoidCallback onNew;

  /// The open chat is about to be deleted from this list (true), or
  /// that failed (false): the screen then says nothing about the end
  /// its stream reports.
  final void Function(bool deleting)? onDeletingCurrent;

  /// "New temporary chat" (level 4), and a tap on one that is open.
  final VoidCallback onNewTemporary;
  final void Function(TempChat chat) onOpenTemporary;

  @override
  ConsumerState<ChatListDrawer> createState() => _ChatListDrawerState();
}

class _ChatListDrawerState extends ConsumerState<ChatListDrawer> {
  final _query = TextEditingController();
  Timer? _debounce;
  List<ChatInfo>? _chats;
  List<SearchHit>? _hits;
  String? _error;
  late int _generation;
  late final SettingsStore _store;

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    if (widget.query.trim().isNotEmpty) {
      _query.text = widget.query;
      unawaited(_search(widget.query.trim()));
    }
    _store = ref.read(storeProvider);
    _generation = _store.cacheGeneration;
    unawaited(_load());
    _temps.addListener(_tempsChanged);
    _asks.addListener(_asksChanged);
    unawaited(_checkTemporary());
  }

  /// Which chats wait for an answer to the browser's question; held
  /// from the start, since dispose() may not ask for it.
  late final _asks = ref.read(confirmNotesProvider);

  void _asksChanged() {
    if (mounted) setState(() {});
  }

  /// The temporary chats this app holds, in memory only. The row's
  /// number is the server's (GET /api/temporary), which also knows the
  /// ones a process that died left open; this is what stands in for
  /// it until the server has answered, and when it cannot be reached.
  late final TempChats _temps = ref.read(tempChatsProvider);

  /// How many temporary chats the server has open, over all bots (its
  /// limit counts them together); null until it has said.
  int? _tempCount;

  /// Those of this bot, as the server lists them: rows of their own.
  List<TempOpen> _tempHere = const [];

  void _tempsChanged() {
    if (mounted) setState(() {});
    unawaited(_checkTemporary()); // one was made or ended: the number follows
  }

  /// Asks the server which temporary chats are open, when the drawer
  /// opens and when this app's own list changes; never on a timer, and
  /// the answer is kept in this drawer alone. Chats this app held that
  /// have ended meanwhile (their time was up, the server restarted) are
  /// forgotten. A server that cannot be reached leaves things as they are.
  Future<void> _checkTemporary() async {
    if (!ref.read(level4Provider)) return;
    try {
      final list = await _api.temporaryChats();
      if (!mounted) return;
      setState(() {
        _tempCount = list.chats.length;
        _tempHere = [for (final c in list.chats) if (c.bot == widget.botId) c];
      });
      _temps.reconcile({for (final c in list.chats) c.id});
    } on ApiException {
      // Offline: the count of what this app holds is shown instead.
    }
  }

  /// The row "N temporary chats open": the sheet with all of them, and
  /// the chat "Open" was chosen on.
  Future<void> _showTemporary() async {
    final chosen = await showTemporaryChats(context, current: widget.currentChat);
    if (!mounted) return;
    final chat = chosen?.chat;
    if (chat == null) return unawaited(_checkTemporary());
    widget.onOpenTemporary(TempChat(chat.bot, chat.id, chat.expires));
  }

  @override
  void dispose() {
    _temps.removeListener(_tempsChanged);
    _asks.removeListener(_asksChanged);
    _debounce?.cancel();
    _query.dispose();
    super.dispose();
  }

  Future<void> _load() async {
    try {
      final raw = await _api.chatsRaw(widget.botId);
      final chats = raw.map(ChatInfo.fromJson).toList();
      // For a start without the server: the chats can be opened from
      // the phone, with the histories ChatSession keeps. A list that
      // was in flight during a server change belongs to the old one.
      if (!mounted) return;
      final store = ref.read(storeProvider);
      unawaited(store.writeServerCache(_generation, () => store.setChatListCache(widget.botId, jsonEncode(raw))));
      if (!mounted) return;
      setState(() => _chats = chats);
      // Which of the answering chats wait for the person (level 6):
      // one all-chats request, or the per-chat route on an older server.
      if (ref.read(level6Provider)) {
        final notes = ref.read(confirmNotesProvider);
        if (!await notes.checkAll(_api)) await notes.check(_api, widget.botId, chats);
      }
    } on ApiException catch (e) {
      if (!mounted) return;
      final cached = classify(e) == Failure.unreachable ? _cachedChats() : null;
      setState(() {
        _chats = cached ?? _chats;
        _error = cached == null ? e.message : null;
      });
    }
  }

  List<ChatInfo>? _cachedChats() {
    try {
      final raw = jsonDecode(ref.read(storeProvider).chatListCache(widget.botId));
      if (raw is! List) return null;
      return raw.whereType<Map<String, dynamic>>().map(ChatInfo.fromJson).toList();
    } on FormatException {
      return null;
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

  Future<String?> _askName(String current) => askChatName(context, current);

  /// Deletes at once (to the server's trash) and offers Undo for
  /// [undoWindow], which restores it. The Undo outlives this drawer (the
  /// open chat may be the deleted one, and then a draft replaces it), so
  /// it holds the API and messenger itself.
  Future<void> _delete(ChatInfo chat) async {
    final messenger = ScaffoldMessenger.of(context);
    final api = _api;
    final bot = widget.botId;
    // The open chat hears of its end on its stream too: no news to it.
    final current = chat.id == widget.currentChat;
    if (current) widget.onDeletingCurrent?.call(true);
    if (!await _guard(() => api.deleteChat(bot, chat.id))) {
      if (current) widget.onDeletingCurrent?.call(false);
      return;
    }
    unawaited(ref.read(storeProvider).dropCachedChat(widget.botId, chat.id));
    if (!mounted) return;
    setState(() => _chats = [for (final c in _chats ?? <ChatInfo>[]) if (c.id != chat.id) c]);
    messenger.showSnackBar(SnackBar(
      content: Text('Deleted “${chat.title}”'),
      duration: undoWindow,
      // Flutter keeps a SnackBar with an action until it is answered
      // unless told otherwise: the notice is to leave by itself.
      persist: false,
      action: SnackBarAction(label: 'Undo', onPressed: () => unawaited(_restore(api, bot, chat, messenger))),
    ));
    if (chat.id == widget.currentChat) widget.onNew();
  }

  Future<void> _restore(ApiClient api, String bot, ChatInfo chat, ScaffoldMessengerState messenger) async {
    try {
      await api.restoreChat(bot, chat.id);
      // Undo may outlive this drawer: the store is held, not ref.
      _store.restoreChat(bot, chat.id);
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
    ref.listen(changesProvider, (_, next) {
      if (next.value?.lists ?? false) unawaited(_load());
    });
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
          if (ref.watch(level4Provider))
            ListTile(
                leading: const Icon(temporaryIcon),
                // Really disabled while the server makes none: the label
                // has the reason, and a tap would only ask for it again.
                enabled: ref.watch(temporaryProvider),
                title: const NewTemporaryLabel(),
                onTap: widget.onNewTemporary),
          const Divider(height: 1),
          if ((_tempCount ?? _temps.count) > 0) _temporaryTile(_tempCount ?? _temps.count),
          for (final c in _tempHere) _temporaryRow(c),
          Expanded(child: _hits != null ? _hitList(_hits!) : _chatList()),
        ]),
      ),
    );
  }

  /// The open temporary chats, of all bots: they are in no chat list,
  /// so this row is the way to them, also to those a process that
  /// died left open.
  Widget _temporaryTile(int n) => ListTile(
        dense: true,
        leading: const Icon(temporaryIcon, size: 20),
        title: Text(temporaryOpenLabel(n)),
        subtitle: const Text('Open or end them'),
        onTap: () => unawaited(_showTemporary()),
      );

  /// An open temporary chat of this bot, above the saved ones and with
  /// its mark, so the two kinds cannot be taken for each other.
  Widget _temporaryRow(TempOpen c) => ListTile(
        key: ValueKey('open-temp-${c.id}'),
        dense: true,
        selected: c.id == widget.currentChat,
        contentPadding: const EdgeInsets.only(left: 40, right: 16),
        leading: const Icon(temporaryIcon, size: 18),
        title: Text(c.name, maxLines: 1, overflow: TextOverflow.ellipsis),
        subtitle: Text('Not saved · ${tempRowEnds(c)}'),
        onTap: () => widget.onOpenTemporary(TempChat(c.bot, c.id, c.expires)),
      );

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
        // The bot's browser asks something in this chat: said in words,
        // in place of the preview, since a spinner alone looks like work.
        subtitle: _waits(c)
            ? Text(waitingMark,
                style: TextStyle(color: Theme.of(context).colorScheme.primary, fontWeight: FontWeight.w600))
            : Text(c.lastPreview, maxLines: 1, overflow: TextOverflow.ellipsis),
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

  bool _waits(ChatInfo c) => _asks.chatWaits(widget.botId, c.id);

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
