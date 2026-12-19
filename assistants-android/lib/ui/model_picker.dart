import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../state/providers.dart';
import 'auth_image.dart';

/// Lets the user pick a model: badges for what each can do, and the
/// unavailable ones greyed with the reason. Null when dismissed.
Future<ModelInfo?> pickModel(BuildContext context, {required String current}) =>
    showModalBottomSheet<ModelInfo>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (_) => _ModelSheet(current: current),
    );

class _ModelSheet extends ConsumerWidget {
  const _ModelSheet({required this.current});
  final String current;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final models = ref.watch(modelsProvider);
    return SafeArea(
      child: SizedBox(
        height: MediaQuery.sizeOf(context).height * 0.7,
        child: models.when(
          data: (list) => ListView(children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
              child: Text('Model', style: Theme.of(context).textTheme.titleMedium),
            ),
            for (final m in list) ModelTile(model: m, selected: m.id == current),
          ]),
          loading: () => const Center(child: CircularProgressIndicator()),
          error: (e, _) => Center(child: Text(errorText(e))),
        ),
      ),
    );
  }
}

class ModelTile extends StatelessWidget {
  const ModelTile({super.key, required this.model, this.selected = false});
  final ModelInfo model;
  final bool selected;

  @override
  Widget build(BuildContext context) {
    final m = model;
    return ListTile(
      enabled: m.available,
      selected: selected,
      leading: Icon(selected ? Icons.radio_button_checked : Icons.radio_button_unchecked),
      title: Text(m.label),
      subtitle: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        // Where it is hosted, in the row itself: what one asks before
        // picking. The server's words; the icon tells cloud from local.
        if (m.where.isNotEmpty)
          Row(children: [
            Icon(m.hostKind == 'local' ? Icons.computer_outlined : Icons.cloud_outlined, size: 14),
            const SizedBox(width: 4),
            Flexible(child: Text(m.where)),
          ]),
        Text(m.available ? m.id : '${m.id} · ${m.reason.isEmpty ? 'not available' : m.reason}'),
        Wrap(spacing: 4, children: [for (final b in badges(m)) _Badge(b)]),
      ]),
      onTap: m.available ? () => Navigator.of(context).pop(m) : null,
    );
  }

  /// What a model can do, in the web UI's words.
  static List<String> badges(ModelInfo m) => [
        m.vision ? 'sees images' : 'text only',
        if (m.webBuiltin) 'web built in',
        if (m.simulated) 'slow on purpose',
      ];
}

class _Badge extends StatelessWidget {
  const _Badge(this.text);
  final String text;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Container(
      margin: const EdgeInsets.only(top: 4),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        border: Border.all(color: scheme.outlineVariant),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Text(text, style: Theme.of(context).textTheme.labelSmall),
    );
  }
}

/// Asks how much the model should reason in this chat; null when
/// dismissed. The levels read as in the bot editor.
Future<String?> pickThinking(BuildContext context, {required String current}) => showDialog<String>(
      context: context,
      builder: (context) => SimpleDialog(
        title: const Text('Thinking level'),
        children: [
          for (final level in thinkingLevels)
            ListTile(
              title: Text(thinkingLabel(level)),
              trailing: level == current ? const Icon(Icons.check) : null,
              onTap: () => Navigator.pop(context, level),
            ),
          const Padding(
            padding: EdgeInsets.fromLTRB(24, 8, 24, 0),
            child: Text('For this chat, from the next message on. New chats start with the bot\'s level.'),
          ),
        ],
      ),
    );
