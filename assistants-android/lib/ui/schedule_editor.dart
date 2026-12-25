/// The editor of one scheduled task: title, prompt, the model of its
/// runs, when it runs (the rule builder) and how many result chats are
/// kept.
library;

import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/schedule.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'schedule_model.dart';
import 'schedule_thinking.dart';
import 'unsaved_guard.dart';

/// Opens the editor for a new task of the bot [botId], or for
/// [schedule]. [list] is the answer the task came from: the server's
/// zone and clock. True when something was saved.
Future<bool> openScheduleEditor(BuildContext context,
    {required String botId, required String botName, required ScheduleList list, Schedule? schedule}) async {
  final saved = await Navigator.of(context).push(MaterialPageRoute<bool>(
      builder: (_) => ScheduleEditorScreen(botId: botId, botName: botName, list: list, schedule: schedule)));
  return saved ?? false;
}

class ScheduleEditorScreen extends ConsumerStatefulWidget {
  const ScheduleEditorScreen({super.key, required this.botId, required this.botName, required this.list, this.schedule});
  final String botId;
  final String botName;
  final ScheduleList list;

  /// Null: a new task.
  final Schedule? schedule;

  @override
  ConsumerState<ScheduleEditorScreen> createState() => _ScheduleEditorScreenState();
}

class _ScheduleEditorScreenState extends ConsumerState<ScheduleEditorScreen> {
  late final Schedule _old = widget.schedule ?? const Schedule();
  late final _title = TextEditingController(text: _old.title);
  late final _prompt = TextEditingController(text: _old.question);
  late bool _deepResearch = _old.deepResearch;
  String get _message => taskPrompt(_prompt.text, _deepResearch);
  late final _keep = TextEditingController(text: '${_old.keep}');
  late ScheduleRule _rule = _old.rule;

  /// The task's model; empty: the bot's default, which a new task has.
  late String _model = _old.model;

  /// The task's thinking level; empty: the bot's default. "off" is a level.
  late String _thinking = _old.thinking;
  bool _busy = false;
  String _error = '';

  /// What the form began with, to know whether leaving loses something.
  late final String _before = _contents();

  bool get _isNew => widget.schedule == null;

  List<TextEditingController> get _texts => [_title, _prompt, _keep];

  @override
  void initState() {
    super.initState();
    _before; // taken now, before anything is typed
    for (final c in _texts) {
      c.addListener(_edited);
    }
  }

  String _contents() => jsonEncode([_title.text, _message, _keep.text, _rule.toJson(), _model, _thinking]);

  /// A change of the form: the sentence about what was wrong with it
  /// goes, or it stood there still after the field was filled in.
  /// The next Save looks again.
  void _edited([VoidCallback? change]) {
    if (change == null && _error.isEmpty) return;
    setState(() {
      change?.call();
      _error = '';
    });
  }

  bool get _sendRule => _isNew || jsonEncode(_rule.toJson()) != jsonEncode(_old.rule.toJson());

  @override
  void dispose() {
    for (final c in _texts) {
      c.dispose();
    }
    super.dispose();
  }

  /// What is wrong, said before the server is asked; null: send it.
  String? _problem() {
    if (Schedule(prompt: _message).question.trim().isEmpty) return 'Write what the bot should be asked.';
    if (_message.runes.length > schedulePromptLimit) return 'Shorten the prompt to fit $schedulePromptLimit characters including the command.';
    final keep = int.tryParse(_keep.text.trim());
    if (keep == null || keep < 1 || keep > scheduleKeepMax) return 'Keep 1 to $scheduleKeepMax result chats.';
    // Renaming a completed task does not schedule another run.
    return _rule.problem(now: _sendRule ? widget.list.clockNow : null);
  }

  /// The fields to send. An edit sends the rule only when it changed:
  /// a new rule plans the task anew from now (an "every 6 hours" would
  /// start counting again), and nothing else should move its next run.
  /// The model goes only to a server that knows it (level 5): for a new
  /// task when one was chosen, for an edit when it changed, where an
  /// empty one means "back to the bot's default".
  Map<String, dynamic> _fields() {
    final fields = _old
        .copyWith(title: _title.text, prompt: _message, rule: _rule, keep: int.parse(_keep.text.trim()))
        .toFields();
    if (!_sendRule) fields.remove('rule');
    if (ref.read(level5Provider) && _model != (_isNew ? '' : _old.model)) fields['model'] = _model;
    if (ref.read(level7Provider) && _thinking != (_isNew ? '' : _old.thinking)) fields['thinking'] = _thinking;
    return fields;
  }

  Future<void> _save() async {
    final problem = _problem();
    if (problem != null) return setState(() => _error = problem);
    setState(() {
      _busy = true;
      _error = '';
    });
    final api = ref.read(apiProvider)!;
    try {
      if (_isNew) {
        await api.createSchedule(widget.botId, _fields());
      } else {
        await api.updateSchedule(widget.botId, _old.id, _fields());
      }
    } on ApiException catch (e) {
      // The server's sentence names the fix (a rule it cannot read, the
      // 21st task of a bot, a model it does not have).
      if (mounted) {
        setState(() {
          _busy = false;
          _error = e.message;
        });
      }
      return;
    }
    if (mounted) Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return UnsavedGuard(changed: () => _contents() != _before, fields: _texts, child: _scaffold(theme));
  }

  Widget _scaffold(ThemeData theme) {
    return Scaffold(
      appBar: AppBar(title: Text(_isNew ? 'New scheduled task' : 'Edit scheduled task'), actions: [
        TextButton(onPressed: _busy ? null : _save, child: const Text('Save')),
      ]),
      // What is wrong stays in sight under the form, which is longer
      // than a screen: at its end it would be said where nobody looks.
      body: Column(children: [
        Expanded(child: _form(theme)),
        if (_error.isNotEmpty)
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 12),
            child: Text(_error, style: TextStyle(color: theme.colorScheme.error)),
          ),
      ]),
    );
  }

  /// Not a lazy list: a field that scrolled out of sight keeps its
  /// state, and the few there are cost nothing to build.
  Widget _form(ThemeData theme) => SingleChildScrollView(
      padding: const EdgeInsets.all(16),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('${widget.botName} is asked this at the times below. Every run is a new chat, which shows up as unread.',
            style: theme.textTheme.bodySmall),
        const SizedBox(height: 12),
        TextField(
          controller: _title,
          maxLength: scheduleTitleLimit,
          decoration: const InputDecoration(labelText: 'Title (optional)', helperText: 'Names the chats of the runs.'),
        ),
        TextField(
          controller: _prompt,
          minLines: 3,
          maxLines: 8,
          maxLength: schedulePromptLimit,
          decoration: const InputDecoration(
              labelText: 'Prompt',
              helperText: 'Sent like a typed message; a slash command works too.',
              helperMaxLines: 2,
              alignLabelWithHint: true),
        ),
        const SizedBox(height: 16),
        Text('Model', style: theme.textTheme.titleSmall),
        TaskModelField(botId: widget.botId, value: _model, onChanged: (m) => _edited(() => _model = m)),
        const SizedBox(height: 8),
        Text('Thinking', style: theme.textTheme.titleSmall),
        TaskThinkingField(botId: widget.botId, value: _thinking, onChanged: (t) => _edited(() => _thinking = t)),
        const SizedBox(height: 8),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Deep research'),
          subtitle: const Text('Write a report with sources. Requires web access.'),
          value: _deepResearch,
          onChanged: (value) => _edited(() => _deepResearch = value),
        ),
        Text('When', style: theme.textTheme.titleSmall),
        const SizedBox(height: 4),
        RuleBuilder(
            rule: _rule,
            timezone: widget.list.timezone,
            clockNow: widget.list.clockNow,
            onChanged: (r) => _edited(() => _rule = r)),
        const SizedBox(height: 16),
        TextField(
          controller: _keep,
          keyboardType: TextInputType.number,
          inputFormatters: [FilteringTextInputFormatter.digitsOnly],
          decoration: const InputDecoration(
              labelText: 'Result chats to keep',
              helperText: 'Older ones go to the trash after a run. A chat you wrote in is never removed.',
              helperMaxLines: 2),
        ),
      ]));
}

/// When a task runs: Daily at a time, Weekdays (day chips) at a time,
/// Every N hours, or Once at a date and time. Clock times are the
/// server's ([timezone]), which is said under the controls.
class RuleBuilder extends StatefulWidget {
  const RuleBuilder(
      {super.key, required this.rule, required this.onChanged, required this.timezone, required this.clockNow});
  final ScheduleRule rule;
  final ValueChanged<ScheduleRule> onChanged;
  final String timezone;

  /// The server's clock: a `once` date starts from its today.
  final DateTime clockNow;

  @override
  State<RuleBuilder> createState() => _RuleBuilderState();
}

class _RuleBuilderState extends State<RuleBuilder> {
  late final _hours = TextEditingController(text: '${widget.rule.hours}');

  ScheduleRule get _rule => widget.rule;

  @override
  void dispose() {
    _hours.dispose();
    super.dispose();
  }

  /// The clock as the rules write it: 24 hours, whatever the phone uses.
  Future<TimeOfDay?> _askTime(TimeOfDay initial) {
    closeKeyboard();
    return showTimePicker(
      context: context,
      initialTime: initial,
      builder: (context, child) =>
          MediaQuery(data: MediaQuery.of(context).copyWith(alwaysUse24HourFormat: true), child: child!),
    );
  }

  Future<void> _pickTime() async {
    final t = await _askTime(TimeOfDay(hour: _rule.hour, minute: _rule.minute));
    if (t != null) widget.onChanged(_rule.copyWith(time: ScheduleRule.clock(t.hour, t.minute)));
  }

  /// A `once` time that is not set yet starts an hour from now.
  DateTime get _at => _rule.atClock ?? widget.clockNow.add(const Duration(hours: 1));

  void _setAt(DateTime t) => widget.onChanged(_rule.copyWith(at: ScheduleRule.clockAt(t)));

  Future<void> _pickDate() async {
    closeKeyboard();
    final at = _at, today = widget.clockNow;
    final first = DateTime(today.year, today.month, today.day);
    final d = await showDatePicker(
        context: context,
        initialDate: at.isBefore(first) ? first : DateTime(at.year, at.month, at.day),
        firstDate: first,
        lastDate: DateTime(today.year + 5));
    if (d != null) _setAt(DateTime(d.year, d.month, d.day, at.hour, at.minute));
  }

  Future<void> _pickAtTime() async {
    final at = _at;
    final t = await _askTime(TimeOfDay(hour: at.hour, minute: at.minute));
    if (t != null) _setAt(DateTime(at.year, at.month, at.day, t.hour, t.minute));
  }

  void _toggleDay(String day, bool on) =>
      widget.onChanged(_rule.copyWith(days: on ? [..._rule.days, day] : [for (final d in _rule.days) if (d != day) d]));

  Widget _timeButton(String label, VoidCallback onPressed, {IconData icon = Icons.access_time}) =>
      OutlinedButton.icon(onPressed: onPressed, icon: Icon(icon, size: 18), label: Text(label));

  List<Widget> _controls() {
    final at = _rule.atClock;
    return switch (_rule.kind) {
      RuleKind.daily => [_word('at'), _timeButton(_rule.time, _pickTime)],
      RuleKind.weekdays => [
          for (var i = 0; i < weekdayIds.length; i++)
            FilterChip(
              label: Text(weekdayLabels[i]),
              selected: _rule.days.contains(weekdayIds[i]),
              onSelected: (on) => _toggleDay(weekdayIds[i], on),
            ),
          _word('at'),
          _timeButton(_rule.time, _pickTime),
        ],
      RuleKind.hours => [
          _word('Every'),
          SizedBox(
            width: 72,
            child: TextField(
              controller: _hours,
              keyboardType: TextInputType.number,
              textAlign: TextAlign.center,
              inputFormatters: [FilteringTextInputFormatter.digitsOnly, LengthLimitingTextInputFormatter(3)],
              decoration: const InputDecoration(isDense: true, border: OutlineInputBorder()),
              // Empty counts as 0, which the editor refuses with the range.
              onChanged: (v) => widget.onChanged(_rule.copyWith(hours: int.tryParse(v) ?? 0)),
            ),
          ),
          _word('hours, counted from now'),
        ],
      RuleKind.once => [
          _word('on'),
          _timeButton(at == null ? 'Pick a date' : dateLabel(at), _pickDate, icon: Icons.event),
          _word('at'),
          _timeButton(at == null ? 'Pick a time' : ScheduleRule.clock(at.hour, at.minute), _pickAtTime),
        ],
    };
  }

  /// A word between the controls.
  Widget _word(String word) => Padding(padding: const EdgeInsets.symmetric(vertical: 10), child: Text(word));

  @override
  Widget build(BuildContext context) {
    final zone = widget.timezone.isEmpty ? 'the server\'s time zone' : '${widget.timezone}, the server\'s time zone';
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      Wrap(spacing: 6, children: [
        for (final k in RuleKind.values)
          ChoiceChip(
              label: Text(k.label), selected: k == _rule.kind, onSelected: (_) => widget.onChanged(_rule.copyWith(kind: k))),
      ]),
      const SizedBox(height: 8),
      Wrap(spacing: 8, runSpacing: 4, crossAxisAlignment: WrapCrossAlignment.center, children: _controls()),
      if (_rule.kind != RuleKind.hours)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text('Clock times are in $zone.', style: Theme.of(context).textTheme.bodySmall),
        ),
    ]);
  }
}

const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/// "24 Dec 2026".
String dateLabel(DateTime d) => '${d.day} ${_months[d.month - 1]} ${d.year}';
