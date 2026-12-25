/// Pieces of the bot editor: accent colours, skills, thinking level,
/// and the delete confirmation.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../state/providers.dart';
import 'format.dart';
import 'unsaved_guard.dart' show closeKeyboard;

class AccentPicker extends StatelessWidget {
  const AccentPicker({super.key, required this.value, required this.onChanged});
  final String value;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) => Wrap(spacing: 8, runSpacing: 8, children: [
        for (final hex in accentChoices)
          Semantics(
            label: 'Colour $hex',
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
      // The browser's two skills come with its switch and with a saved
      // login: they are not offered a second time here.
      data: (all) => _list([for (final s in all) if (!impliedSkills.contains(s.name)) s]),
      loading: () => const LinearProgressIndicator(),
      error: (e, _) => ListTile(title: Text('Skills could not be loaded ($e)')),
    );
  }

  Widget _list(List<NamedText> list) => Column(children: [
        if (list.isEmpty) const ListTile(title: Text('The server has no skills.')),
        for (final s in list)
          CheckboxListTile(
            value: selected.contains(s.name),
            title: Text(s.name),
            subtitle: Text(skillSummary(s.content), maxLines: 2, overflow: TextOverflow.ellipsis),
            onChanged: (on) => onChanged(
                on == true ? [...selected, s.name] : [for (final n in selected) if (n != s.name) n]),
          ),
      ]);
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
        subtitle: const Text('More thinking gives better answers to hard questions and longer waits.'),
        trailing: DropdownButton<String>(
          onTap: closeKeyboard,
          value: thinkingLevels.contains(value) ? value : 'off',
          items: [for (final l in thinkingLevels) DropdownMenuItem(value: l, child: Text(thinkingLabel(l)))],
          onChanged: (v) => onChanged(v ?? 'off'),
        ),
      );
}

/// "Tools": what the bot may use, as one of the presets. A set that is
/// none of them (made through the API) shows as "Custom" and stays as
/// it is unless a preset is chosen.
class ToolsPicker extends StatelessWidget {
  const ToolsPicker({super.key, required this.disabled, required this.onChanged});
  final List<String> disabled;
  final ValueChanged<List<String>> onChanged;

  @override
  Widget build(BuildContext context) {
    final preset = presetOf(disabled);
    final help = preset?.help ?? 'A set of tools chosen through the API.';
    return ListTile(
      title: const Text('Tools'),
      subtitle: Text('$help $toolsNote'),
      trailing: DropdownButton<String>(
        onTap: closeKeyboard,
        value: preset?.id ?? 'custom',
        items: [
          for (final p in toolPresets) DropdownMenuItem(value: p.id, child: Text(p.label)),
          if (preset == null) const DropdownMenuItem(value: 'custom', child: Text('Custom')),
        ],
        onChanged: (id) {
          for (final p in toolPresets) {
            if (p.id == id) onChanged(p.disabled);
          }
        },
      ),
    );
  }
}

/// What the editor says under the model, as the web UI does: whether it
/// sees images, that a simulated one is slow, and (for a bot that
/// exists) that open chats keep their model.
String modelHelp(ModelInfo? m, {required bool existing}) => [
      m == null ? '' : (m.vision ? 'Sees images.' : 'Text only: it cannot see photos.'),
      if (m?.simulated ?? false) 'Paced like a Mac Studio: answers start after 20 s or more.',
      if (existing) 'Applies to new chats; open chats keep their model until you switch them.',
    ].where((s) => s.isNotEmpty).join(' ');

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

/// "May generate pictures": the bot gets the tool that makes them
/// (`images`, level 3). Where the server makes none (no image model or
/// no key for it) the switch is shown, off and disabled, with why.
class PicturesSwitch extends StatelessWidget {
  const PicturesSwitch({super.key, required this.value, required this.available, required this.onChanged});
  final bool value;

  /// `images.enabled` of the server.
  final bool available;
  final ValueChanged<bool> onChanged;

  @override
  Widget build(BuildContext context) => SwitchListTile(
        title: const Text('May generate pictures'),
        subtitle: Text(available
            ? 'It can make a picture when you ask for one. Pictures count against the day\'s limit.'
            : 'This server makes no pictures: it has no image model set up.'),
        // What is stored stays visible; it has no effect on this server.
        value: value,
        onChanged: available ? onChanged : null,
      );
}
