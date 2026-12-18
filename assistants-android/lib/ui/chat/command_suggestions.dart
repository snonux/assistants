import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/bot.dart';
import '../../models/catalog.dart';
import '../../state/providers.dart';

/// One line of the autocomplete: what a tap puts into the composer, and
/// how it reads.
class Suggestion {
  const Suggestion({required this.insert, required this.label, this.hint = ''});
  final String insert;
  final String label;
  final String hint;
}

/// The commands the app runs itself (see the chat screen's send). The
/// server's list names them too; they are kept here so that they are
/// offered even when that list could not be loaded.
const localCommands = [
  CommandInfo(name: 'new', description: 'Start a new chat', source: 'builtin'),
  CommandInfo(
      name: 'clear', description: 'Clear this conversation and start with a fresh context', source: 'builtin'),
];

List<CommandInfo> withLocal(List<CommandInfo> list) => [
      ...localCommands.where((l) => !list.any((c) => c.name == l.name)),
      ...list,
    ];

/// What to offer for [text], the same way as the web UI
/// (web/src/composer.ts): after "/model " the models that can answer,
/// by id or name; after "/thinking " or "/effort " the levels; for a bare "/word" the commands that contain it, those
/// that start with it first, and among equals the memory commands first.
/// Nothing for any other text.
List<Suggestion> suggestionsFor(String text, List<CommandInfo> commands, List<ModelInfo> models) {
  final model = RegExp(r'^/model\s+(\S*)$').firstMatch(text);
  if (model != null) {
    final q = model.group(1)!.toLowerCase();
    return [
      for (final m in models)
        if (m.available && (m.id.toLowerCase().contains(q) || m.name.toLowerCase().contains(q)))
          Suggestion(insert: '/model ${m.id}', label: m.label, hint: m.id),
    ];
  }
  // The levels after /thinking (or /effort), like the ids after /model.
  final thinking = RegExp(r'^/(thinking|effort)\s+(\S*)$', caseSensitive: false).firstMatch(text);
  if (thinking != null) {
    final q = thinking.group(2)!.toLowerCase();
    return [
      for (final l in thinkingLevels)
        if (l.startsWith(q))
          Suggestion(insert: '/${thinking.group(1)} $l', label: l, hint: l == 'off' ? thinkingLabel(l) : ''),
    ];
  }
  if (!RegExp(r'^/[\w:-]*$').hasMatch(text)) return const [];
  final q = text.substring(1).toLowerCase();
  int rank(CommandInfo c) => (c.name.startsWith(q) ? 0 : 2) + (const ['remember', 'memory'].contains(c.name) ? 0 : 1);
  final found = [
    for (final c in commands)
      if (c.name.toLowerCase().contains(q)) c,
  ];
  // List.sort is not stable: the place in the server's list breaks ties.
  final order = {for (var i = 0; i < found.length; i++) found[i]: i};
  found.sort((a, b) => rank(a) != rank(b) ? rank(a) - rank(b) : order[a]! - order[b]!);
  return [
    for (final c in found)
      Suggestion(insert: '/${c.name} ', label: '/${c.name} ${c.argumentHint}'.trim(), hint: c.description),
  ];
}

/// The autocomplete above the composer: slash commands, and model ids
/// after "/model ". All matches, in a list that scrolls.
class CommandSuggestions extends ConsumerWidget {
  const CommandSuggestions({super.key, required this.botId, required this.text, required this.onPick});
  final String botId;
  final String text;
  final void Function(Suggestion) onPick;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (!text.startsWith('/')) return const SizedBox.shrink();
    final commands = withLocal(ref.watch(commandsProvider(botId)).value ?? const []);
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    final shown = suggestionsFor(text, commands, models);
    // Nothing left to complete: the text is the one suggestion.
    if (shown.isEmpty || (shown.length == 1 && shown.single.insert == text)) return const SizedBox.shrink();
    return Material(
      elevation: 2,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: 240),
        child: ListView(shrinkWrap: true, children: [
          for (final s in shown)
            ListTile(
              dense: true,
              title: Text(s.label),
              subtitle: s.hint.isEmpty ? null : Text(s.hint, maxLines: 2, overflow: TextOverflow.ellipsis),
              onTap: () => onPick(s),
            ),
        ]),
      ),
    );
  }
}
