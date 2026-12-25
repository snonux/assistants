import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../chat/outbox.dart' show newClientId;
import '../models/group_chat.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'format.dart';
import 'group_settings_sheet.dart';

/// Opens the room with all bots.
void openGroupChat(BuildContext context, WidgetRef ref) {
  final api = ref.read(apiProvider);
  if (api == null) return;
  unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => GroupChatScreen(api: api))));
}

class GroupChatScreen extends ConsumerStatefulWidget {
  const GroupChatScreen({super.key, required this.api});

  final ApiClient api;

  @override
  ConsumerState<GroupChatScreen> createState() => _GroupChatScreenState();
}

class _GroupChatScreenState extends ConsumerState<GroupChatScreen> {
  final _draft = TextEditingController();
  final _focus = FocusNode();
  Timer? _poll;
  GroupChat? _room;
  ({String id, String text})? _attempt;
  bool _sending = false;
  int _readGeneration = 0;
  String _loadError = '';
  String _sendError = '';

  @override
  void initState() {
    super.initState();
    unawaited(_refresh());
  }

  @override
  void dispose() {
    _poll?.cancel();
    _draft.dispose();
    _focus.dispose();
    super.dispose();
  }

  Future<void> _refresh() async {
    _poll?.cancel();
    final generation = ++_readGeneration;
    try {
      final room = await widget.api.groupChat();
      if (!mounted || generation != _readGeneration) return;
      setState(() {
        _room = room;
        _loadError = '';
      });
    } on ApiException catch (error) {
      if (!mounted || generation != _readGeneration) return;
      setState(() => _loadError = error.message);
    } finally {
      if (mounted && generation == _readGeneration && ref.read(foregroundProvider)) {
        final interval = Duration(seconds: _room?.running == true ? 1 : 8);
        _poll = Timer(interval, () => unawaited(_refresh()));
      }
    }
  }

  bool get _blocked => _sending || _room == null || _room!.running || _room!.off.isNotEmpty;

  Future<void> _send() async {
    final text = _draft.text.trim();
    if (text.isEmpty || _blocked) return;
    _attempt = _attempt?.text == text ? _attempt : (id: newClientId(), text: text);
    setState(() {
      _sending = true;
      _sendError = '';
    });
    try {
      await widget.api.postGroupMessage(_attempt!.id, text);
      if (!mounted) return;
      _attempt = null;
      if (_draft.text.trim() == text) _draft.clear();
      await _refresh();
    } on ApiException catch (error) {
      if (!mounted) return;
      setState(() => _sendError = error.message);
      if (error.kind == ApiFailure.busy) await _refresh();
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  Future<void> _settings(GroupChat room) async {
    await showGroupSettings(context, api: widget.api, settings: room.settings!, participants: room.participants);
    if (mounted) await _refresh(); // who takes part and "off" follow from them
  }

  /// What stands between an "@" and the cursor, while a name is being
  /// typed; null when none is.
  String? get _typedHandle {
    final draft = _draft.text, at = _draft.selection;
    final before = at.isValid && at.isCollapsed ? draft.substring(0, at.start) : draft;
    return RegExp(r'(?:^|\s)@([^\s@]*)$').firstMatch(before)?.group(1)?.toLowerCase();
  }

  /// Puts the mention in at the cursor, in place of the part of a name
  /// that was typed there.
  void _mention(GroupParticipant participant) {
    final draft = _draft.text;
    final selection = _draft.selection;
    final typed = _typedHandle;
    var start = selection.isValid ? selection.start : draft.length;
    if (typed != null) start -= typed.length + 1;
    final end = selection.isValid ? selection.end : draft.length;
    final separator = start > 0 && draft[start - 1].trim().isNotEmpty ? ' ' : '';
    final mention = '$separator@${participant.handle} ';
    _draft.value = TextEditingValue(
      text: draft.replaceRange(start, end, mention),
      selection: TextSelection.collapsed(offset: start + mention.length),
    );
    _focus.requestFocus();
  }

  @override
  Widget build(BuildContext context) {
    ref.listen(changesProvider, (_, next) {
      if (next.value?.group ?? false) unawaited(_refresh());
    });
    ref.listen(foregroundProvider, (_, front) {
      if (front) {
        unawaited(_refresh());
      } else {
        _poll?.cancel();
      }
    });
    final room = _room;
    return Scaffold(
      appBar: AppBar(title: const Text('Group chat'), actions: [
        if (room?.settings != null)
          IconButton(
              tooltip: 'Group chat settings', icon: const Icon(Icons.tune), onPressed: () => unawaited(_settings(room!))),
      ]),
      body: SafeArea(
        child: Column(
          children: [
            Expanded(child: _messages(room)),
            if (_loadError.isNotEmpty)
              ListTile(
                title: Text(_loadError),
                trailing: TextButton(onPressed: _refresh, child: const Text('Retry')),
              ),
            if (room != null) ...[_status(room), _mentions(room.participants), _composer()],
          ],
        ),
      ),
    );
  }

  /// Follows the message box, which does not rebuild the screen.
  Widget _mentions(List<GroupParticipant> all) =>
      ListenableBuilder(listenable: _draft, builder: (_, _) => _participants(all));

  /// Those a message can name: all of them, or while a name is being
  /// typed the ones it can become (their handle or name has the typed
  /// part in it). A muted one would not answer.
  Widget _participants(List<GroupParticipant> all) {
    final typed = _typedHandle ?? '';
    final participants = [
      for (final p in all)
        if (p.handle.isNotEmpty && !p.muted)
          if (p.handle.toLowerCase().contains(typed) || p.name.toLowerCase().contains(typed)) p,
    ];
    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      padding: const EdgeInsets.symmetric(horizontal: 12),
      child: Row(
        children: [
          for (final participant in participants)
            Padding(
              key: ValueKey(participant.id),
              padding: const EdgeInsets.only(right: 6),
              child: ActionChip(
                label: Text('@${participant.handle}'),
                visualDensity: VisualDensity.compact,
                materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                tooltip: 'Mention ${participant.name}',
                onPressed: () => _mention(participant),
              ),
            ),
        ],
      ),
    );
  }

  Widget _messages(GroupChat? room) {
    if (room == null) {
      return _loadError.isEmpty ? const Center(child: CircularProgressIndicator()) : const SizedBox.shrink();
    }
    if (room.messages.isEmpty) return const Center(child: Text('No messages yet'));
    return ListView.builder(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
      reverse: true,
      itemCount: room.messages.length,
      itemBuilder: (context, index) {
        final at = room.messages.length - index - 1;
        final message = room.messages[at];
        final before = at == 0 ? null : room.messages[at - 1];
        return _GroupRow(key: ValueKey(message.id), message: message, head: message.startsRun(before));
      },
    );
  }

  Widget _status(GroupChat room) {
    return Semantics(
      liveRegion: true,
      child: Column(
        children: [
          if (room.off.isNotEmpty) Text(room.off),
          if (room.error.isNotEmpty) Text(room.error),
          if (_sendError.isNotEmpty) Text(_sendError),
          if (room.running) const Text('Waiting for replies…'),
        ],
      ),
    );
  }

  Widget _composer() {
    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 4, 12, 8),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.end,
        children: [
          Expanded(
            child: TextField(
              controller: _draft,
              focusNode: _focus,
              minLines: 1,
              maxLines: 4,
              decoration: const InputDecoration(
                  hintText: 'Message the group', border: OutlineInputBorder(), isDense: true),
            ),
          ),
          ValueListenableBuilder<TextEditingValue>(
            valueListenable: _draft,
            builder: (_, value, _) => IconButton(
              tooltip: 'Send',
              onPressed: _blocked || value.text.trim().isEmpty ? null : _send,
              icon: const Icon(Icons.send_outlined),
            ),
          ),
        ],
      ),
    );
  }
}

/// One message, without a bubble: a small picture with the name and the
/// time on one line, the text under it. What the same sender adds
/// ([head] false) is only its text, so that the height of a phone goes
/// to what was said.
class _GroupRow extends ConsumerWidget {
  const _GroupRow({super.key, required this.message, required this.head});

  final GroupMessage message;
  final bool head;

  static const _picture = 28.0;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final text = SelectableText(message.text, style: theme.textTheme.bodyMedium?.copyWith(height: 1.3));
    if (!head) return Padding(padding: const EdgeInsets.only(left: _picture + 8, top: 2), child: text);
    final name = message.botId.isEmpty ? 'You' : message.name;
    final bot = (ref.watch(botsProvider).value ?? const []).where((b) => b.id == message.botId).firstOrNull;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        // You, and a bot that was deleted since, have only an initial.
        bot != null
            ? BotAvatar(bot, radius: _picture / 2, named: false)
            : CircleAvatar(
                radius: _picture / 2,
                child: ExcludeSemantics(child: Text(name.isEmpty ? '?' : name.characters.first.toUpperCase())),
              ),
        const SizedBox(width: 8),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Row(children: [
              Flexible(child: Text(name, overflow: TextOverflow.ellipsis, style: theme.textTheme.titleSmall)),
              const SizedBox(width: 8),
              Text(relativeTime(message.at), style: theme.textTheme.bodySmall),
            ]),
            text,
          ]),
        ),
      ]),
    );
  }
}
