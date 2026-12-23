import 'dart:async';

import 'package:flutter/material.dart';

import '../models/group_chat.dart';
import '../models/json.dart';
import '../net/api.dart';

/// The settings of the group chat: on or off, how readily the bots
/// speak, and which of them take part. Each change is saved at once on
/// the server and so holds for all clients.
Future<void> showGroupSettings(
  BuildContext context, {
  required ApiClient api,
  required GroupSettings settings,
  required List<GroupParticipant> participants,
}) => showModalBottomSheet<void>(
  context: context,
  isScrollControlled: true,
  showDragHandle: true,
  // The room stays visible above it, where a tap closes the sheet.
  constraints: BoxConstraints(maxHeight: MediaQuery.sizeOf(context).height * 0.85),
  builder: (_) => GroupSettingsSheet(api: api, settings: settings, participants: participants),
);

class GroupSettingsSheet extends StatefulWidget {
  const GroupSettingsSheet({super.key, required this.api, required this.settings, required this.participants});

  final ApiClient api;
  final GroupSettings settings;
  final List<GroupParticipant> participants;

  @override
  State<GroupSettingsSheet> createState() => _GroupSettingsSheetState();
}

class _GroupSettingsSheetState extends State<GroupSettingsSheet> {
  late GroupSettings _saved = widget.settings;

  /// What was chosen and is not confirmed yet, by the API's names: the
  /// controls show it at once.
  final Json _chosen = {};
  Future<void> _saving = Future.value();
  String _error = '';

  T _value<T>(String field, T saved) => _chosen[field] as T? ?? saved;

  /// Saves one field. One request after another: two at once could
  /// arrive the wrong way round and leave the older value.
  void _set(String field, Object value) {
    setState(() {
      _chosen[field] = value;
      _error = '';
    });
    _saving = _saving.then((_) async {
      try {
        _saved = await widget.api.changeGroupSettings({field: value});
      } on ApiException catch (e) {
        _error = e.message;
      }
      // A newer choice for the same field is still on its way.
      if (identical(_chosen[field], value)) _chosen.remove(field);
      if (mounted) setState(() {});
    });
    unawaited(_saving);
  }

  Widget _percent(String field, int saved, String title, String help) {
    final value = _value(field, saved);
    return ListTile(
      title: Text('$title: $value %'),
      subtitle: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text(help),
        _PercentSlider(label: title, value: value, onSaved: (n) => _set(field, n)),
      ]),
    );
  }

  Widget _members() {
    final muted = _value('muted', _saved.muted);
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 16),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Bots that take part', style: Theme.of(context).textTheme.titleSmall),
        Wrap(spacing: 6, children: [
          for (final p in widget.participants)
            FilterChip(
              label: Text(p.name),
              selected: !muted.contains(p.id),
              onSelected: (on) => _set('muted', on ? muted.where((id) => id != p.id).toList() : [...muted, p.id]),
            ),
        ]),
      ]),
    );
  }

  Widget _length() => ListTile(
    title: const Text('Reply length'),
    trailing: DropdownButton<String>(
      value: _value('reply_length', _saved.replyLength),
      items: const [
        DropdownMenuItem(value: 'brief', child: Text('Brief')),
        DropdownMenuItem(value: 'normal', child: Text('Normal')),
        DropdownMenuItem(value: 'detailed', child: Text('Detailed')),
      ],
      onChanged: (v) => _set('reply_length', v!),
    ),
  );

  Widget _maxReplies() => ListTile(
    title: const Text('Bots per message'),
    subtitle: const Text('The most bots one message is put to.'),
    trailing: DropdownButton<int>(
      value: _value('max_replies', _saved.maxReplies),
      items: [for (var n = 1; n <= 8; n++) DropdownMenuItem(value: n, child: Text('$n'))],
      onChanged: (v) => _set('max_replies', v!),
    ),
  );

  @override
  Widget build(BuildContext context) {
    return SafeArea(
      child: ListView(shrinkWrap: true, children: [
        if (_error.isNotEmpty)
          ListTile(title: Text('Not saved: $_error', style: TextStyle(color: Theme.of(context).colorScheme.error))),
        SwitchListTile(
          title: const Text('Group chat on'),
          subtitle: const Text('Off: nobody can write, no bot answers, and a turn that is running stops.'),
          value: _value('enabled', _saved.enabled),
          onChanged: (on) => _set('enabled', on),
        ),
        _percent('reply_chance', _saved.replyChance, 'Response probability',
            'How often a message that names no bot gets an answer. A bot named with @ always gets its turn.'),
        _percent('followup_chance', _saved.followupChance, 'Follow-up probability',
            'How often another bot joins in after a reply.'),
        _maxReplies(),
        _length(),
        SwitchListTile(
          title: const Text('Bots may hand over to each other'),
          subtitle: const Text('A bot that names another with @ gives it the next turn.'),
          value: _value('handoffs', _saved.handoffs),
          onChanged: (on) => _set('handoffs', on),
        ),
        _members(),
      ]),
    );
  }
}

/// A slider that saves when it is let go, not at every step.
class _PercentSlider extends StatefulWidget {
  const _PercentSlider({required this.label, required this.value, required this.onSaved});

  final String label;
  final int value;
  final ValueChanged<int> onSaved;

  @override
  State<_PercentSlider> createState() => _PercentSliderState();
}

class _PercentSliderState extends State<_PercentSlider> {
  double? _dragged;

  @override
  Widget build(BuildContext context) {
    final value = _dragged ?? widget.value.toDouble();
    return Slider(
      value: value,
      max: 100,
      divisions: 20,
      label: '${value.round()} %',
      semanticFormatterCallback: (v) => '${widget.label}: ${v.round()} %',
      onChanged: (v) => setState(() => _dragged = v),
      onChangeEnd: (v) {
        setState(() => _dragged = null);
        widget.onSaved(v.round());
      },
    );
  }
}
