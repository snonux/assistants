import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/bot.dart';
import '../../models/catalog.dart';
import '../../models/server_info.dart';
import '../../state/providers.dart';
import 'commands.dart';

/// One line of the autocomplete: what a tap puts into the composer, and
/// how it reads.
class Suggestion {
  const Suggestion({required this.insert, required this.label, this.hint = ''});
  final String insert;
  final String label;
  final String hint;
}

/// The app's own commands as entries of the autocomplete, in front of
/// the bot's ([list], from the server): the app runs them, so a
/// command of the same name in the server's list is theirs no more. A
/// command this server cannot serve is listed all the same, and says
/// why ([info]; without it nothing is held against the server).
List<CommandInfo> withLocal(List<CommandInfo> list, {ServerInfo? info}) => [
      for (final c in appCommands)
        CommandInfo(
            name: c.name,
            description: _lineOf(c, commandUnavailable(c, info)),
            argumentHint: c.args,
            source: appSource),
      for (final c in list)
        if (findAppCommand(c.name) == null) c,
    ];

/// The source of a command the app runs itself.
const appSource = 'app';

String _lineOf(AppCommand c, String unavailable) => unavailable.isEmpty ? c.does : 'Unavailable: $unavailable';

/// Reads `/tasks` and its other names (`/schedules`, `/scheduled`,
/// `/cron`): false for this bot's tasks, true for those of all bots
/// (`/tasks all`), null when [typed] is something else.
bool? tasksCommand(String typed) {
  final p = parseAppCommand(typed);
  if (p == null || p.command.name != 'tasks') return null;
  return switch (p.arg.toLowerCase()) { '' => false, 'all' => true, _ => null };
}

/// What to offer for [text], the same way as the web UI
/// (web/src/composer.ts): after "/model " the models that can answer,
/// by id or name, each with where it is hosted; after "/thinking " or
/// "/effort " the levels; for a bare "/word" the commands that contain
/// it (the exact one first, then those that start with it, and among
/// equals the memory commands first). Nothing for any other text.
List<Suggestion> suggestionsFor(String text, List<CommandInfo> commands, List<ModelInfo> models) {
  final model = RegExp(r'^/model\s+(\S*)$').firstMatch(text);
  if (model != null) {
    final q = model.group(1)!.toLowerCase();
    return [
      for (final m in models)
        if (m.available && (m.id.toLowerCase().contains(q) || m.name.toLowerCase().contains(q)))
          Suggestion(insert: '/model ${m.id}', label: m.labelWithHost, hint: m.id),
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
  // An app command is also found by its other names ("/del" for /clear).
  bool named(CommandInfo c) =>
      c.name.toLowerCase().contains(q) ||
      (c.source == appSource && (findAppCommand(c.name)?.aliases.any((a) => a.contains(q)) ?? false));
  // The exact name first (Enter then runs what was typed), then the
  // names that start with it; among equals the memory commands first.
  int rank(CommandInfo c) =>
      (c.name == q ? 0 : 4) + (c.name.startsWith(q) ? 0 : 2) + (const ['remember', 'memory'].contains(c.name) ? 0 : 1);
  final found = [
    for (final c in commands)
      if (named(c)) c,
  ];
  // List.sort is not stable: the place in the list breaks ties.
  final order = {for (var i = 0; i < found.length; i++) found[i]: i};
  found.sort((a, b) => rank(a) != rank(b) ? rank(a) - rank(b) : order[a]! - order[b]!);
  return [
    for (final c in found)
      Suggestion(insert: _insertOf(c), label: '/${c.name} ${c.argumentHint}'.trim(), hint: c.description),
  ];
}

/// What a tap on a command puts into the box. A command of the app
/// that takes nothing stands without a space after it: sending it then
/// runs it, where a space would only ask for more.
String _insertOf(CommandInfo c) =>
    c.source == appSource && c.argumentHint.isEmpty ? '/${c.name}' : '/${c.name} ';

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
    final commands =
        withLocal(ref.watch(commandsProvider(botId)).value ?? const [], info: ref.watch(infoProvider).value);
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
