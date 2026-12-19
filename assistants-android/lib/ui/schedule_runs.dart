/// "Past runs" of one scheduled task (`GET …/schedules/{id}/runs`,
/// level 5): when each ran and how long, how it went, with which
/// model, and the chat it made.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/catalog.dart';
import '../models/schedule.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'navigation.dart';

/// Opens the history of [schedule]. [list] is the answer the task came
/// from: the server's zone, in which the times are said.
void openScheduleRuns(BuildContext context, {required Schedule schedule, required ScheduleList list}) =>
    unawaited(Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => ScheduleRunsScreen(schedule: schedule, list: list))));

/// Opens the chat a run made. The chat of a task's last run may have
/// been deleted since (by hand, or by the task's own `keep`): said here
/// instead of opening a dead chat.
Future<void> openRunChat(BuildContext context, ApiClient api, String bot, String chat) async {
  if (chat.isEmpty) return;
  final messenger = ScaffoldMessenger.of(context);
  try {
    await api.chatInfo(bot, chat);
  } on ApiException catch (e) {
    messenger.showSnackBar(
        SnackBar(content: Text(e.kind == ApiFailure.notFound ? 'That chat was deleted.' : e.message)));
    return;
  }
  if (context.mounted) openChat(context, bot, chatId: chat);
}

class ScheduleRunsScreen extends ConsumerStatefulWidget {
  const ScheduleRunsScreen({super.key, required this.schedule, required this.list});
  final Schedule schedule;
  final ScheduleList list;

  @override
  ConsumerState<ScheduleRunsScreen> createState() => _ScheduleRunsScreenState();
}

class _ScheduleRunsScreenState extends ConsumerState<ScheduleRunsScreen> {
  ScheduleRuns? _runs;
  String _error = '';

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final s = widget.schedule;
    try {
      final runs = await ref.read(apiProvider)!.scheduleRuns(s.bot, s.id);
      if (!mounted) return;
      setState(() {
        _runs = runs;
        _error = '';
      });
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Past runs')),
        body: RefreshIndicator(onRefresh: _load, child: _body()),
      );

  Widget _body() {
    final runs = _runs, s = widget.schedule;
    if (runs == null) {
      return _error.isEmpty
          ? const Center(child: CircularProgressIndicator())
          : ListView(padding: const EdgeInsets.all(32), children: [Text(_error, textAlign: TextAlign.center)]);
    }
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    final zone = widget.list.timezone.isEmpty ? '' : ' Times are in ${widget.list.timezone}, the server\'s time zone.';
    return ListView(padding: const EdgeInsets.only(bottom: 24), children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
        child: Text(
            '“${s.name}”${s.botName.isEmpty ? '' : ' of ${s.botLabelText}'}: its last runs, newest first. '
            'The server remembers ${runs.max} of them.$zone',
            style: Theme.of(context).textTheme.bodySmall),
      ),
      if (runs.runs.isEmpty)
        const Padding(padding: EdgeInsets.all(32), child: Text('It has not run yet.', textAlign: TextAlign.center)),
      for (final run in runs.runs)
        RunTile(
          run: run,
          when: widget.list.when(run.at),
          model: run.model.isEmpty ? '' : modelLabel(models, run.model),
          onOpen: () => unawaited(openRunChat(context, ref.read(apiProvider)!, s.bot, run.chat)),
        ),
    ]);
  }
}

/// One run: when and how long, how it went (the server's sentence when
/// not well), the model, and a button to its chat, or "chat deleted".
class RunTile extends StatelessWidget {
  const RunTile({super.key, required this.run, required this.when, required this.model, required this.onOpen});
  final LastRun run;

  /// The start on the server's clock ("Sat 19 Dec 07:30").
  final String when;

  /// The model's name; empty when the run was not started.
  final String model;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.outline);
    final took = run.duration;
    return ListTile(
      leading: Icon(run.ok ? Icons.check_circle_outline : Icons.error_outline,
          color: run.ok ? theme.colorScheme.outline : theme.colorScheme.error),
      title: Text([if (when.isNotEmpty) when, if (took != null) durationLabel(took)].join(' · ')),
      subtitle: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text(run.outcome, style: run.ok ? null : TextStyle(color: theme.colorScheme.error)),
        if (model.isNotEmpty) Text('Model: $model', style: muted),
        // No link to a chat that is gone; nothing for a run that made none.
        if (run.chatDeleted) Text('chat deleted', style: muted),
      ]),
      trailing: run.chat.isEmpty ? null : TextButton(onPressed: onOpen, child: const Text('Open chat')),
    );
  }
}
