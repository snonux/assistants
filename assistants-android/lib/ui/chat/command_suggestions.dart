import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/catalog.dart';
import '../../state/providers.dart';

/// Slash commands matching what is typed, while the text is a bare
/// "/word": the name, the argument hint and what it does.
class CommandSuggestions extends ConsumerWidget {
  const CommandSuggestions({super.key, required this.botId, required this.text, required this.onPick});
  final String botId;
  final String text;
  final void Function(CommandInfo) onPick;

  /// The commands for [typed], or none when it is not a bare "/word".
  static List<CommandInfo> matching(List<CommandInfo> all, String typed) {
    if (!typed.startsWith('/') || typed.contains(RegExp(r'\s'))) return const [];
    final prefix = typed.substring(1).toLowerCase();
    return all.where((c) => c.name.toLowerCase().startsWith(prefix)).take(6).toList();
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (!text.startsWith('/')) return const SizedBox.shrink();
    final all = ref.watch(commandsProvider(botId)).value ?? const [];
    final shown = matching(all, text);
    if (shown.isEmpty) return const SizedBox.shrink();
    return Material(
      elevation: 2,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: 240),
        child: ListView(shrinkWrap: true, children: [
          for (final c in shown)
            ListTile(
              dense: true,
              title: Text('/${c.name} ${c.argumentHint}'.trim()),
              subtitle: Text(c.description, maxLines: 2, overflow: TextOverflow.ellipsis),
              onTap: () => onPick(c),
            ),
        ]),
      ),
    );
  }
}
