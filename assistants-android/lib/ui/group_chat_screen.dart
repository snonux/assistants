import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../chat/outbox.dart' show newClientId;
import '../models/group_chat.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'format.dart';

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

  void _mention(GroupParticipant participant) {
    final draft = _draft.text;
    final selection = _draft.selection;
    final start = selection.isValid ? selection.start : draft.length;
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
    ref.listen(foregroundProvider, (_, front) {
      if (front) {
        unawaited(_refresh());
      } else {
        _poll?.cancel();
      }
    });
    final room = _room;
    return Scaffold(
      appBar: AppBar(title: const Text('Group chat')),
      body: SafeArea(
        child: Column(
          children: [
            if (room != null) _participants(room.participants),
            Expanded(child: _messages(room)),
            if (_loadError.isNotEmpty)
              ListTile(
                title: Text(_loadError),
                trailing: TextButton(onPressed: _refresh, child: const Text('Retry')),
              ),
            if (room != null) ...[_status(room), _composer()],
          ],
        ),
      ),
    );
  }

  Widget _participants(List<GroupParticipant> participants) {
    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      padding: const EdgeInsets.symmetric(horizontal: 12),
      child: Row(
        children: [
          for (final participant in participants)
            if (participant.handle.isNotEmpty)
              Padding(
                key: ValueKey(participant.id),
                padding: const EdgeInsets.only(right: 6),
                child: ActionChip(
                  label: Text('@${participant.handle}'),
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
      padding: const EdgeInsets.all(12),
      reverse: true,
      itemCount: room.messages.length,
      itemBuilder: (context, index) {
        final message = room.messages[room.messages.length - index - 1];
        final name = message.botId.isEmpty ? 'You' : message.name;
        return Card(
          key: ValueKey(message.id),
          child: Padding(
            padding: const EdgeInsets.all(12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(child: Text(name, style: Theme.of(context).textTheme.titleSmall)),
                    if (message.at != null) Text(relativeTime(message.at)),
                  ],
                ),
                const SizedBox(height: 4),
                SelectableText(message.text),
              ],
            ),
          ),
        );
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
      padding: const EdgeInsets.all(12),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.end,
        children: [
          Expanded(
            child: TextField(
              controller: _draft,
              focusNode: _focus,
              minLines: 1,
              maxLines: 4,
              decoration: const InputDecoration(labelText: 'Message', border: OutlineInputBorder()),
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
