/// Pieces of the bot editor: accent colours, skills, thinking level,
/// and the delete confirmation.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../state/providers.dart';
import 'format.dart';

/// Accent colours to choose from: mid tones that carry white text.
const accentChoices = [
  '#5b8def', '#4f6bed', '#7c5cdb', '#c2185b', '#d84343', '#e07b1a', //
  '#b8860b', '#2e8b57', '#0f8a8a', '#3a7ca5', '#6d6d6d', '#8d6e63',
];

class AccentPicker extends StatelessWidget {
  const AccentPicker({super.key, required this.value, required this.onChanged});
  final String value;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) => Wrap(spacing: 8, runSpacing: 8, children: [
        for (final hex in accentChoices)
          Semantics(
            label: 'Accent $hex',
            selected: hex == value.toLowerCase(),
            button: true,
            child: InkWell(
              customBorder: const CircleBorder(),
              onTap: () => onChanged(hex),
              child: CircleAvatar(
                radius: 18,
                backgroundColor: parseAccent(hex),
                child: hex == value.toLowerCase() ? const Icon(Icons.check, color: Colors.white, size: 18) : null,
              ),
            ),
          ),
      ]);
}

/// One checkbox per skill on the server.
class SkillsList extends ConsumerWidget {
  const SkillsList({super.key, required this.selected, required this.onChanged});
  final List<String> selected;
  final ValueChanged<List<String>> onChanged;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final skills = ref.watch(skillsProvider);
    return skills.when(
      data: (list) => Column(children: [
        if (list.isEmpty) const ListTile(title: Text('The server has no skills.')),
        for (final s in list)
          CheckboxListTile(
            value: selected.contains(s.name),
            title: Text(s.name),
            subtitle: Text(skillSummary(s.content), maxLines: 2, overflow: TextOverflow.ellipsis),
            onChanged: (on) => onChanged(
                on == true ? [...selected, s.name] : [for (final n in selected) if (n != s.name) n]),
          ),
      ]),
      loading: () => const LinearProgressIndicator(),
      error: (e, _) => ListTile(title: Text('Skills could not be loaded ($e)')),
    );
  }
}

/// A skill's description from its front matter, else its first line.
String skillSummary(String content) {
  final m = RegExp(r'^description:\s*(.+)$', multiLine: true).firstMatch(content);
  if (m != null) return m.group(1)!.trim().replaceAll(RegExp(r'''^["']|["']$'''), '');
  return content.split('\n').firstWhere((l) => l.trim().isNotEmpty && l.trim() != '---', orElse: () => '');
}

class ThinkingPicker extends StatelessWidget {
  const ThinkingPicker({super.key, required this.value, required this.onChanged});
  final String value;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) => ListTile(
        title: const Text('Thinking'),
        trailing: DropdownButton<String>(
          value: thinkingLevels.contains(value) ? value : 'off',
          items: [for (final l in thinkingLevels) DropdownMenuItem(value: l, child: Text(l))],
          onChanged: (v) => onChanged(v ?? 'off'),
        ),
      );
}

/// Deleting asks for the bot's name, typed: it takes its chats and memory
/// along (to the server's trash).
Future<bool> confirmDelete(BuildContext context, Bot bot) async {
  final typed = TextEditingController();
  final ok = await showDialog<bool>(
    context: context,
    builder: (context) => StatefulBuilder(
      builder: (context, setState) => AlertDialog(
        title: Text('Delete ${bot.name}?'),
        content: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          const Text('Its chats and memory go to the trash on the server. Type the bot\'s name to confirm.'),
          TextField(controller: typed, autofocus: true, onChanged: (_) => setState(() {})),
        ]),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(
            onPressed: typed.text.trim() == bot.name.trim() ? () => Navigator.pop(context, true) : null,
            child: const Text('Delete'),
          ),
        ],
      ),
    ),
  );
  // Not disposed here: the dialog's closing animation still uses it, and
  // without listeners it is simply collected.
  return ok ?? false;
}
