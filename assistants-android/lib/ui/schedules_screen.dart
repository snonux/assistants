/// "Scheduled tasks": the prompts a bot is sent at set times
/// (docs/API.md, "Schedules"), for one bot (from its menu) or for all
/// of them (from Settings). Each row says when it runs next, how its
/// last run went (a tap opens that run's chat), and can be switched
/// off, run now, edited or deleted.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/schedule.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'format.dart';
import 'navigation.dart';
import 'schedule_editor.dart';

/// How often the list is asked again while a run is in flight.
const schedulePoll = Duration(seconds: 2);

/// Opens the tasks of [bot], or of all bots without one.
void openSchedules(BuildContext context, {Bot? bot}) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => SchedulesScreen(bot: bot))));

class SchedulesScreen extends ConsumerStatefulWidget {
  const SchedulesScreen({super.key, this.bot});

  /// Null: the tasks of all bots, each named with its bot.
  final Bot? bot;

  @override
  ConsumerState<SchedulesScreen> createState() => _SchedulesScreenState();
}

class _SchedulesScreenState extends ConsumerState<SchedulesScreen> {
  ScheduleList? _list;
  String _error = '';
  Timer? _poll;

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void dispose() {
    _poll?.cancel();
    super.dispose();
  }

  /// Loads the list, and asks again soon while any task is running:
  /// "Run now" answers before the run is over, and the row follows it
  /// until `running` is false and `last_run` says how it went.
  Future<void> _load() async {
    _poll?.cancel();
    try {
      final list = await _api.schedules(widget.bot?.id);
      if (!mounted) return;
      setState(() {
        _list = list;
        _error = '';
      });
      if (list.schedules.any((s) => s.running)) _poll = Timer(schedulePoll, () => unawaited(_load()));
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  void _snack(String text) => ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  /// Runs a change and reloads; the server's sentence when it fails.
  Future<void> _change(Future<void> Function() change) async {
    try {
      await change();
    } on ApiException catch (e) {
      if (mounted) _snack(e.kind == ApiFailure.busy ? 'It is running already.' : e.message);
    }
    if (mounted) await _load();
  }

  Future<void> _delete(Schedule s) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete this scheduled task?'),
        content: Text('“${s.name}” will not run again. The chats its runs made stay.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Delete')),
        ],
      ),
    );
    if (ok == true) await _change(() => _api.deleteSchedule(s.bot, s.id));
  }

  Future<void> _edit(Schedule s) async {
    final saved = await openScheduleEditor(context, botId: s.bot, botName: s.botName, list: _list!, schedule: s);
    if (saved && mounted) await _load();
  }

  /// A new task: for this screen's bot, or for one picked first.
  Future<void> _add() async {
    final list = _list;
    if (list == null) return;
    final bot = widget.bot ?? await _pickBot();
    if (bot == null || !mounted) return;
    final saved = await openScheduleEditor(context, botId: bot.id, botName: bot.name, list: list);
    if (saved && mounted) await _load();
  }

  Future<Bot?> _pickBot() {
    final bots = ref.read(botsProvider).value ?? const <Bot>[];
    return showModalBottomSheet<Bot>(
      context: context,
      builder: (sheet) => SafeArea(
        child: ListView(shrinkWrap: true, children: [
          const ListTile(title: Text('A task for which bot?')),
          for (final b in bots) ListTile(title: Text(b.name), onTap: () => Navigator.pop(sheet, b)),
        ]),
      ),
    );
  }

  /// The chat a run made. It may have been deleted since (by hand, or
  /// by the task's own `keep`): said here instead of opening a dead chat.
  Future<void> _openRun(Schedule s) async {
    final chat = s.lastRun?.chat ?? '';
    if (chat.isEmpty) return;
    try {
      await _api.chatInfo(s.bot, chat);
    } on ApiException catch (e) {
      if (mounted) _snack(e.kind == ApiFailure.notFound ? 'That chat was deleted.' : e.message);
      return;
    }
    if (mounted) openChat(context, s.bot, chatId: chat);
  }

  void _act(String what, Schedule s) {
    switch (what) {
      case 'run':
        unawaited(_change(() => _api.runSchedule(s.bot, s.id)));
      case 'edit':
        unawaited(_edit(s));
      case 'delete':
        unawaited(_delete(s));
    }
  }

  @override
  Widget build(BuildContext context) {
    final bot = widget.bot;
    return Scaffold(
      appBar: AppBar(title: Text(bot == null ? 'Scheduled tasks' : '${bot.name}\'s scheduled tasks')),
      floatingActionButton: _list == null
          ? null
          : FloatingActionButton(tooltip: 'New scheduled task', onPressed: _add, child: const Icon(Icons.add)),
      body: RefreshIndicator(onRefresh: _load, child: _body()),
    );
  }

  Widget _body() {
    final list = _list;
    if (list == null) {
      return _error.isEmpty
          ? const Center(child: CircularProgressIndicator())
          : ListView(padding: const EdgeInsets.all(32), children: [Text(_error, textAlign: TextAlign.center)]);
    }
    final small = Theme.of(context).textTheme.bodySmall;
    final zone = list.timezone.isEmpty ? '' : ' Times are in ${list.timezone}, the server\'s time zone.';
    return ListView(padding: const EdgeInsets.only(bottom: 88), children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
        child: Text('A task sends a bot a prompt at set times. Every run is a new chat, which shows up as unread.$zone',
            style: small),
      ),
      if (list.schedules.isEmpty)
        const Padding(
          padding: EdgeInsets.all(32),
          child: Text('No scheduled tasks yet. Add one with the + button.', textAlign: TextAlign.center),
        ),
      for (final s in list.schedules)
        ScheduleTile(
          schedule: s,
          list: list,
          showBot: widget.bot == null,
          onToggle: (on) => unawaited(_change(() => _api.updateSchedule(s.bot, s.id, {'enabled': on}))),
          onAction: (what) => _act(what, s),
          onOpenRun: () => unawaited(_openRun(s)),
        ),
    ]);
  }
}

/// One task: its title, the server's summary of the rule, the next run
/// on the server's clock (or why it is off), how the last run went, the
/// switch and the menu.
class ScheduleTile extends StatelessWidget {
  const ScheduleTile({
    super.key,
    required this.schedule,
    required this.list,
    required this.onToggle,
    required this.onAction,
    required this.onOpenRun,
    this.showBot = false,
  });

  final Schedule schedule;
  final ScheduleList list;
  final bool showBot;
  final ValueChanged<bool> onToggle;

  /// "run", "edit" or "delete".
  final ValueChanged<String> onAction;
  final VoidCallback onOpenRun;

  /// "Next: Sat 20 Dec 07:30", or why there is none.
  String get _next {
    final s = schedule;
    if (!s.enabled) return s.disabledReason.isEmpty ? 'Off' : 'Off. ${s.disabledReason}';
    return s.nextRun == null ? '' : 'Next: ${list.when(s.nextRun)}';
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final s = schedule;
    final muted = theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.outline);
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 4, 8),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(s.name, style: theme.textTheme.titleMedium, maxLines: 2, overflow: TextOverflow.ellipsis),
            Text([if (showBot && s.botName.isNotEmpty) s.botName, s.summary].join(' · '), style: theme.textTheme.bodyMedium),
            if (_next.isNotEmpty)
              Text(_next, style: s.enabled || s.disabledBy != 'failures' ? muted : muted?.copyWith(color: theme.colorScheme.error)),
            _lastRun(theme, muted),
          ]),
        ),
        Switch(value: s.enabled, onChanged: onToggle),
        PopupMenuButton<String>(
          tooltip: 'Task actions',
          onSelected: onAction,
          itemBuilder: (_) => [
            PopupMenuItem(value: 'run', enabled: !s.running, child: const Text('Run now')),
            const PopupMenuItem(value: 'edit', child: Text('Edit')),
            const PopupMenuItem(value: 'delete', child: Text('Delete')),
          ],
        ),
      ]),
    );
  }

  /// "Running now…" while a run is in flight; else how the last one
  /// went, with the server's reason when it did not go well, as a link
  /// to its chat when it made one.
  Widget _lastRun(ThemeData theme, TextStyle? muted) {
    final s = schedule, run = s.lastRun;
    if (s.running) {
      return Padding(
        padding: const EdgeInsets.only(top: 4),
        child: Row(children: [
          const SizedBox.square(dimension: 12, child: CircularProgressIndicator(strokeWidth: 2)),
          const SizedBox(width: 8),
          Text('Running now…', style: muted),
        ]),
      );
    }
    if (run == null) return Text('Has not run yet', style: muted);
    final text = [
      ['Last run: ${run.label}', _ago(run.at)].where((s) => s.isNotEmpty).join(' · '),
      if (!run.ok && run.error.isNotEmpty) run.error,
    ].join(': ');
    final line = Text.rich(
      TextSpan(children: [
        TextSpan(text: text, style: run.ok ? muted : muted?.copyWith(color: theme.colorScheme.error)),
        if (run.chat.isNotEmpty) const TextSpan(text: '  '),
        if (run.chat.isNotEmpty)
          TextSpan(
              text: 'Open chat',
              style: theme.textTheme.bodySmall
                  ?.copyWith(color: theme.colorScheme.primary, decoration: TextDecoration.underline)),
      ]),
    );
    if (run.chat.isEmpty) return line;
    return InkWell(onTap: onOpenRun, child: Padding(padding: const EdgeInsets.symmetric(vertical: 4), child: line));
  }

  /// "5 min ago", "yesterday", "just now": against the server's clock, so a
  /// phone whose own clock is off does not say "in the future".
  String _ago(DateTime? at) {
    if (at == null) return '';
    final r = relativeTime(at, now: (list.now ?? DateTime.now()).toLocal());
    if (r == 'now') return 'just now';
    return RegExp(r'^\d').hasMatch(r) && (r.endsWith('min') || r.endsWith('h')) ? '$r ago' : r;
  }
}
