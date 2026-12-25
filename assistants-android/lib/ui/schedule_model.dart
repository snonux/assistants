/// The model of a scheduled task (docs/API.md, "Schedules", level 5):
/// the editor's field and its sheet. The first choice is the bot's own
/// model, which is not a copy: the task follows the bot when the bot
/// gets another one.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/catalog.dart';
import '../state/providers.dart';
import 'auth_image.dart' show errorText;
import 'model_picker.dart';
import 'unsaved_guard.dart' show closeKeyboard;

/// Said in place of the picker on a server before level 5, which would
/// drop the model without a word.
const taskModelTooOld = 'This server is too old to choose a model for a task: update it.';

/// "Bot's default (currently Kimi K3)": the first entry, worded with
/// the model [botModel] the bot has now (its name where the server
/// lists it, else its id).
String botDefaultLabel(List<ModelInfo> models, String botModel) =>
    'Bot\'s default (currently ${botModel.isEmpty ? 'the server\'s default' : modelLabel(models, botModel)})';

/// What to call the task's own model [id]: its name, or the id marked
/// as gone when the server does not list it any more.
String taskModelLabel(List<ModelInfo> models, String id) =>
    findModel(models, id)?.labelWithHost ?? '$id (not available)';

/// The editor's "Model" line of the task of the bot [botId]. [value]
/// is the task's model, empty for the bot's default; a tap opens the
/// sheet. On a server before level 5 it is off and says why.
class TaskModelField extends ConsumerWidget {
  const TaskModelField({super.key, required this.botId, required this.value, required this.onChanged});
  final String botId;
  final String value;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final can = ref.watch(level5Provider);
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    final byDefault = botDefaultLabel(models, botById(ref.watch(botsProvider).value, botId)?.model ?? '');
    Future<void> pick() async {
      closeKeyboard();
      final picked = await pickTaskModel(context, current: value, defaultLabel: byDefault);
      if (picked != null) onChanged(picked);
    }

    return ListTile(
      contentPadding: EdgeInsets.zero,
      enabled: can,
      leading: const Icon(Icons.memory_outlined),
      title: Text(value.isEmpty ? byDefault : taskModelLabel(models, value)),
      subtitle: Text(can
          ? (value.isEmpty ? 'The runs use whatever model the bot has then.' : 'The runs use this model, whatever the bot has.')
          : taskModelTooOld),
      trailing: const Icon(Icons.chevron_right),
      onTap: can ? pick : null,
    );
  }
}

/// Asks for a task's model: the id picked, an empty string for the
/// bot's default, null when dismissed.
Future<String?> pickTaskModel(BuildContext context, {required String current, required String defaultLabel}) async {
  final picked = await showModalBottomSheet<Object>(
    context: context,
    isScrollControlled: true,
    showDragHandle: true,
    builder: (_) => _TaskModelSheet(current: current, defaultLabel: defaultLabel),
  );
  // A [ModelTile] answers with its model, the two entries above the
  // list with an id (empty: the default).
  return switch (picked) { ModelInfo m => m.id, String id => id, _ => null };
}

/// The bot's default first, then the models as every model picker
/// lists them (the unavailable ones greyed, with the reason).
class _TaskModelSheet extends ConsumerWidget {
  const _TaskModelSheet({required this.current, required this.defaultLabel});
  final String current;
  final String defaultLabel;

  Widget _radio(bool selected) => Icon(selected ? Icons.radio_button_checked : Icons.radio_button_unchecked);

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
              child: Text('Model of the task', style: Theme.of(context).textTheme.titleMedium),
            ),
            ListTile(
              selected: current.isEmpty,
              leading: _radio(current.isEmpty),
              title: Text(defaultLabel),
              subtitle: const Text('Give the bot another model and the task follows.'),
              onTap: () => Navigator.of(context).pop(''),
            ),
            // A model the server lost stays the task's until another is
            // picked: shown, so that looking at the list changes nothing.
            if (current.isNotEmpty && findModel(list, current) == null)
              ListTile(
                selected: true,
                leading: _radio(true),
                title: Text(taskModelLabel(list, current)),
                subtitle: const Text('The server no longer has this model: the runs fail until another is chosen.'),
                onTap: () => Navigator.of(context).pop(current),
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
