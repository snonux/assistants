/// The open temporary chats (GET /api/temporary), as a sheet: the way
/// back to one whose id the app lost with its process, and the way out
/// when the server's limit refuses a new one. The list is asked for
/// each time the sheet opens and lives in the sheet alone: nothing of
/// it is written to the phone.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/chat.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import 'temporary.dart';

/// "1 temporary chat open", "3 temporary chats open": the drawer's row.
String temporaryOpenLabel(int n) => n == 1 ? '1 temporary chat open' : '$n temporary chats open';

/// When a row's chat ends, in the words of the banner.
String tempRowEnds(TempOpen c, {DateTime? now}) {
  if (c.running) return 'Answering';
  final expires = c.expires;
  return expires == null ? 'Ends when nothing is said in it for a while' : 'Ends ${endsIn(expires, now: now)} if nothing is said';
}

/// How the sheet closed: a chat to open, or a slot that was freed so
/// the create the limit refused can be tried again.
class TemporarySheetResult {
  const TemporarySheetResult.open(TempOpen this.chat) : retryCreate = false;
  const TemporarySheetResult.retryCreate()
      : chat = null,
        retryCreate = true;
  final TempOpen? chat;
  final bool retryCreate;
}

/// Shows the sheet; answers the chat "Open" was chosen on, or that a
/// slot was freed when [retryOnLimit] is set. [notice] is the server's
/// sentence that led here (429 `temporary_limit`); [current] the
/// temporary chat on screen, which has no "Open". [retryOnLimit] is
/// for that refused create: a successful End then closes the sheet so
/// the same create can be tried again.
Future<TemporarySheetResult?> showTemporaryChats(BuildContext context,
        {String? notice, String? current, bool retryOnLimit = false}) =>
    showModalBottomSheet<TemporarySheetResult>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (_) => TemporaryChatsSheet(notice: notice, current: current, retryOnLimit: retryOnLimit),
    );

class TemporaryChatsSheet extends ConsumerStatefulWidget {
  const TemporaryChatsSheet({super.key, this.notice, this.current, this.retryOnLimit = false});
  final String? notice;
  final String? current;
  final bool retryOnLimit;

  @override
  ConsumerState<TemporaryChatsSheet> createState() => _TemporaryChatsSheetState();
}

class _TemporaryChatsSheetState extends ConsumerState<TemporaryChatsSheet> {
  TempList? _list;
  String? _error;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final api = ref.read(apiProvider);
    if (api == null) return;
    try {
      final list = await api.temporaryChats();
      if (!mounted) return;
      setState(() {
        _list = list;
        _error = null;
      });
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  /// Ends one chat, or all of them with [chat] null, and reads the
  /// list again. One that was gone already (404) is ended too. When
  /// this sheet is the way on from a refused create, a successful end
  /// closes it so that create can be tried again.
  Future<void> _end(TempOpen? chat) async {
    final api = ref.read(apiProvider), open = ref.read(tempChatsProvider);
    if (api == null || _busy) return;
    setState(() => _busy = true);
    final ended = chat == null ? (_list?.chats ?? const <TempOpen>[]) : [chat];
    var freed = true;
    try {
      chat == null ? await api.endTemporaryChats() : await api.deleteChat(chat.bot, chat.id);
    } on ApiException catch (e) {
      if (e.kind != ApiFailure.notFound) {
        freed = false;
        if (mounted) setState(() => _error = e.message);
      }
    }
    if (freed) {
      for (final c in ended) {
        open.forget(c.id);
      }
    }
    // Let the deletion finish even if the sheet was dismissed, but
    // leave the previous screen alone once the sheet starts closing.
    if (!mounted || ModalRoute.of(context)?.isActive == false) return;
    // A place may be free again: the "New temporary chat" entry follows.
    ref.invalidate(infoProvider);
    if (freed && widget.retryOnLimit) {
      Navigator.of(context).pop(const TemporarySheetResult.retryCreate());
      return;
    }
    await _load();
    if (mounted) setState(() => _busy = false);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final chats = _list?.chats;
    return SafeArea(
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: MediaQuery.of(context).size.height * 0.7),
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 4),
            child: Text('Temporary chats', style: theme.textTheme.titleLarge),
          ),
          if (widget.notice != null) _line(widget.notice!),
          if (_error != null) _line(_error!, color: theme.colorScheme.error),
          if (chats == null && _error == null) const Padding(padding: EdgeInsets.all(24), child: LinearProgressIndicator()),
          if (chats != null && chats.isEmpty) _line('No temporary chat is open.'),
          if (chats != null && chats.isNotEmpty)
            Flexible(child: ListView(shrinkWrap: true, children: [for (final c in chats) _row(c)])),
          if (chats != null && chats.isNotEmpty) _footer(_list!),
        ]),
      ),
    );
  }

  Widget _line(String text, {Color? color}) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 4),
        child: Text(text, style: TextStyle(color: color)),
      );

  /// One chat: its bot, its name (never a title made from what was
  /// said), when it ends, and the two things to do with it.
  Widget _row(TempOpen c) {
    final here = c.id == widget.current;
    return ListTile(
      key: ValueKey('temp-${c.id}'),
      leading: const Icon(temporaryIcon),
      title: Text('${c.botLabelText} · ${c.name}'),
      subtitle: Text(here ? '${tempRowEnds(c)} · open now' : tempRowEnds(c)),
      contentPadding: const EdgeInsets.only(left: 16, right: 4),
      trailing: Row(mainAxisSize: MainAxisSize.min, children: [
        if (!here) TextButton(onPressed: () => Navigator.of(context).pop(TemporarySheetResult.open(c)), child: const Text('Open')),
        TextButton(onPressed: _busy ? null : () => unawaited(_end(c)), child: const Text('End')),
      ]),
    );
  }

  /// How many of how many, and "End all": the limit counts the chats
  /// of all bots together.
  Widget _footer(TempList list) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 8, 8),
        child: Row(children: [
          Expanded(
            child: Text(list.limit > 0 ? '${list.chats.length} of ${list.limit} open, all bots together' : '',
                style: Theme.of(context).textTheme.bodySmall),
          ),
          FilledButton.tonal(onPressed: _busy ? null : () => unawaited(_end(null)), child: const Text('End all')),
        ]),
      );
}
