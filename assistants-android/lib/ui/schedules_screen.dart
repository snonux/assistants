/// "Scheduled tasks": the prompts a bot is sent at set times
/// (docs/API.md, "Schedules"), for one bot (from its menu, or `/tasks`
/// in its chat) or for all of them (from Settings, or `/tasks all`);
/// opened for a bot, a switch on top goes to all bots and back. Each
/// row says when it runs next, with which model when it has one of its
/// own, how its last run went (a tap opens that run's chat), and can be
/// switched off, run now, edited, deleted, and asked for its past runs.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../models/schedule.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'bot_tile.dart';
import 'format.dart';
import 'navigation.dart';
import 'schedule_editor.dart';
import 'schedule_runs.dart';

/// How often the list is asked again while a run is in flight.
const schedulePoll = Duration(seconds: 2);

/// Opens the tasks of [bot], or of all bots without one. With [all]
/// it starts on all bots, and the switch on top leads back to [bot].
void openSchedules(BuildContext context, {Bot? bot, bool all = false}) => unawaited(
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => SchedulesScreen(bot: bot, all: all))));

class SchedulesScreen extends ConsumerStatefulWidget {
  const SchedulesScreen({super.key, this.bot, this.all = false});

  /// The bot the screen was opened from. Null: only the tasks of all
  /// bots, each named with its bot, and no switch.
  final Bot? bot;

  /// Start on the tasks of all bots although there is a [bot].
  final bool all;

  @override
  ConsumerState<SchedulesScreen> createState() => _SchedulesScreenState();
}

class _SchedulesScreenState extends ConsumerState<SchedulesScreen> {
  ScheduleList? _list;
  String _error = '';
  Timer? _poll;

  /// This is the screen on top. Coming back to it asks for the list
  /// again: from a run's chat the same tasks can be opened once more and
  /// changed there, and a deleted one stood here still.
  bool _onTop = true;

  /// The scope switch: all bots instead of the screen's own.
  late bool _all = widget.all || widget.bot == null;

  /// The bot whose tasks are listed; null: those of all bots.
  Bot? get _bot => _all ? null : widget.bot;

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final was = _onTop;
    _onTop = ModalRoute.isCurrentOf(context) ?? true;
    if (_onTop && !was) unawaited(_load());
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
    final all = _all;
    try {
      final list = await _api.schedules(_bot?.id);
      // The scope was switched while this was on its way: not its list.
      if (!mounted || all != _all) return;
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
      if (mounted) _snack(e.kind == ApiFailure.busy && e.code != 'conflict' ? 'It is running already.' : e.message);
    }
    if (mounted) await _load();
  }

  /// "This bot" or "All bots": the other list, loaded anew.
  void _setScope(bool all) {
    if (all == _all) return;
    setState(() {
      _all = all;
      _list = null;
      _error = '';
    });
    unawaited(_load());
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

  /// A new task: for the bot that is listed, or for one picked first.
  Future<void> _add() async {
    final list = _list;
    if (list == null) return;
    final bot = _bot ?? await _pickBot();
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
          for (final b in bots) ListTile(title: BotName(b), onTap: () => Navigator.pop(sheet, b)),
        ]),
      ),
    );
  }

  void _act(String what, Schedule s) {
    switch (what) {
      case 'run':
        unawaited(_change(() => _api.runSchedule(s.bot, s.id)));
      case 'edit':
        unawaited(_edit(s));
      case 'delete':
        unawaited(_delete(s));
      case 'runs':
        openScheduleRuns(context, schedule: s, list: _list!);
    }
  }

  @override
  Widget build(BuildContext context) {
    final bot = _bot;
    return Scaffold(
      appBar: AppBar(title: Text(bot == null ? 'Scheduled tasks' : '${bot.name}\'s scheduled tasks')),
      floatingActionButton: _list == null
          ? null
          : FloatingActionButton(tooltip: 'New scheduled task', onPressed: _add, child: const Icon(Icons.add)),
      body: Column(children: [
        // Only with a bot to go back to: from Settings there is one list.
        if (widget.bot != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
            child: SegmentedButton<bool>(
              showSelectedIcon: false,
              segments: const [
                ButtonSegment(value: false, label: Text('This bot')),
                ButtonSegment(value: true, label: Text('All bots')),
              ],
              selected: {_all},
              onSelectionChanged: (v) => _setScope(v.single),
            ),
          ),
        Expanded(child: RefreshIndicator(onRefresh: _load, child: _body())),
      ]),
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
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    // Past runs are kept from level 5 on: not offered before.
    final history = ref.watch(level5Provider);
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
          showBot: _bot == null,
          model: s.model.isEmpty ? '' : modelLabel(models, s.model),
          thinking: s.thinking,
          history: history,
          onToggle: (on) => unawaited(_change(() => _api.updateSchedule(s.bot, s.id, {'enabled': on}))),
          onAction: (what) => _act(what, s),
          onOpenRun: () => unawaited(openRunChat(context, _api, s.bot, s.lastRun?.chat ?? '')),
          // Not openRunChat: a run that has just begun has no file yet,
          // and the server's info would call its chat deleted.
          onWatch: () => openChat(context, s.bot, chatId: s.runningChat),
        ),
    ]);
  }
}

/// One task: its title, the server's summary of the rule, the next run
/// on the server's clock (or why it is off), its model when it has one
/// of its own, how the last run went, the switch and the menu.
class ScheduleTile extends StatelessWidget {
  const ScheduleTile({
    super.key,
    required this.schedule,
    required this.list,
    required this.onToggle,
    required this.onAction,
    required this.onOpenRun,
    this.onWatch,
    this.showBot = false,
    this.model = '',
    this.thinking = '',
    this.history = false,
  });

  final Schedule schedule;
  final ScheduleList list;
  final bool showBot;

  /// The name of the task's own model; empty when it runs with the
  /// bot's, which the row then does not mention.
  final String model;

  /// The task's own thinking level; empty when it runs with the bot's.
  /// "off" is shown, because it is a level.
  final String thinking;

  /// Offer "Past runs" (the server keeps them: level 5).
  final bool history;
  final ValueChanged<bool> onToggle;

  /// "run", "edit", "runs" or "delete".
  final ValueChanged<String> onAction;
  final VoidCallback onOpenRun;

  /// Opens the chat of the run in flight.
  final VoidCallback? onWatch;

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
            Text([if (showBot && s.botName.isNotEmpty) s.botLabelText, s.summary].join(' · '), style: theme.textTheme.bodyMedium),
            if (_next.isNotEmpty)
              Text(_next, style: s.enabled || s.disabledBy != 'failures' ? muted : muted?.copyWith(color: theme.colorScheme.error)),
            if (model.isNotEmpty) Text('Model: $model', style: muted),
            if (s.deepResearch) Text('Deep research', style: muted),
            if (thinking.isNotEmpty) Text('Thinking: ${thinkingLabel(thinking)}', style: muted),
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
            if (history) const PopupMenuItem(value: 'runs', child: Text('Past runs')),
            const PopupMenuItem(value: 'delete', child: Text('Delete')),
          ],
        ),
      ]),
    );
  }

  /// "Running now…" while a run is in flight, as a link to its chat,
  /// which fills while it works; else how the last one
  /// went, with the server's reason when it did not go well, as a link
  /// to its chat when it made one.
  Widget _lastRun(ThemeData theme, TextStyle? muted) {
    final s = schedule, run = s.lastRun;
    if (s.running) {
      final row = Padding(
        padding: const EdgeInsets.only(top: 4),
        child: Row(children: [
          const SizedBox.square(dimension: 12, child: CircularProgressIndicator(strokeWidth: 2)),
          const SizedBox(width: 8),
          // A narrow phone puts the link under the words.
          Flexible(
            child: Wrap(spacing: 8, children: [
              Text('Running now…', style: muted),
              if (s.runningChat.isNotEmpty)
                Text('Watch it work',
                    style: theme.textTheme.bodySmall
                        ?.copyWith(color: theme.colorScheme.primary, decoration: TextDecoration.underline)),
            ]),
          ),
        ]),
      );
      return s.runningChat.isEmpty ? row : InkWell(onTap: onWatch, child: row);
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
