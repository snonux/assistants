/// The thinking level of a scheduled task (docs/API.md, "Schedules",
/// level 7): the editor's field and its sheet. The first choice is the
/// bot's own level, which is not a copy: the task follows the bot when
/// the bot gets another one. "off" is a level of its own.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../state/providers.dart';
import 'unsaved_guard.dart' show closeKeyboard;

/// Said in place of the picker on a server before level 7, which would
/// drop the level without a word.
const taskThinkingTooOld = 'This server is too old to choose a thinking level for a task: update it.';

/// "Bot's default (currently high)": the first entry, worded with the
/// level [botThinking] the bot has now.
String botDefaultThinkingLabel(String botThinking) {
  if (botThinking.isEmpty) return "Bot's default";
  return "Bot's default (currently ${thinkingLabel(botThinking)})";
}

/// The editor's "Thinking" line of the task of the bot [botId]. [value]
/// is the task's level, empty for the bot's default; a tap opens the
/// sheet. On a server before level 7 it is off and says why.
class TaskThinkingField extends ConsumerWidget {
  const TaskThinkingField({super.key, required this.botId, required this.value, required this.onChanged});
  final String botId;
  final String value;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final can = ref.watch(level7Provider);
    final byDefault = botDefaultThinkingLabel(botById(ref.watch(botsProvider).value, botId)?.thinking ?? '');
    Future<void> pick() async {
      closeKeyboard();
      final picked = await pickTaskThinking(context, current: value, defaultLabel: byDefault);
      if (picked != null) onChanged(picked);
    }

    return ListTile(
      contentPadding: EdgeInsets.zero,
      enabled: can,
      leading: const Icon(Icons.psychology_outlined),
      title: Text(value.isEmpty ? byDefault : thinkingLabel(value)),
      subtitle: Text(can
          ? (value.isEmpty ? 'The runs use whatever thinking level the bot has then.' : 'The runs use this level, whatever the bot has.')
          : taskThinkingTooOld),
      trailing: const Icon(Icons.chevron_right),
      onTap: can ? pick : null,
    );
  }
}

/// Asks for a task's thinking level: the level picked, an empty string
/// for the bot's default, null when dismissed.
Future<String?> pickTaskThinking(BuildContext context, {required String current, required String defaultLabel}) =>
    showModalBottomSheet<String>(
      context: context,
      showDragHandle: true,
      builder: (_) => _TaskThinkingSheet(current: current, defaultLabel: defaultLabel),
    );

class _TaskThinkingSheet extends StatelessWidget {
  const _TaskThinkingSheet({required this.current, required this.defaultLabel});
  final String current;
  final String defaultLabel;

  Widget _radio(bool selected) => Icon(selected ? Icons.radio_button_checked : Icons.radio_button_unchecked);

  @override
  Widget build(BuildContext context) {
    return SafeArea(
      child: ListView(shrinkWrap: true, children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
          child: Text('Thinking of the task', style: Theme.of(context).textTheme.titleMedium),
        ),
        ListTile(
          selected: current.isEmpty,
          leading: _radio(current.isEmpty),
          title: Text(defaultLabel),
          subtitle: const Text('Give the bot another thinking level and the task follows.'),
          onTap: () => Navigator.of(context).pop(''),
        ),
        for (final level in thinkingLevels)
          ListTile(
            selected: current == level,
            leading: _radio(current == level),
            title: Text(thinkingLabel(level)),
            onTap: () => Navigator.of(context).pop(level),
          ),
      ]),
    );
  }
}
