/// Scheduled tasks (docs/API.md, "Schedules"): a prompt a bot is sent
/// at set times; every run is a new chat. The JSON as Dart types, and
/// the words the list shows. No Flutter here.
library;

import 'package:timezone/data/latest.dart' as tzdata;
import 'package:timezone/timezone.dart' as tz;

import 'json.dart';
import 'label.dart';

/// The days of a `weekdays` rule, in the server's spelling and order.
const weekdayIds = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
const weekdayLabels = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
const workdays = ['mon', 'tue', 'wed', 'thu', 'fri'];

const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/// The limits the server checks (API.md); the editor says them first.
const scheduleTitleLimit = 80;
const schedulePromptLimit = 8000;
const scheduleKeepDefault = 30;
const scheduleKeepMax = 500;
const scheduleHoursMax = 744;

// Keep the command in the stored prompt so existing tasks and older
// clients run the same way.
final _researchCommand = RegExp(r'^\s*/deepresearch(?:\s+|$)');

String taskPrompt(String text, bool deep) {
  if (!deep || _researchCommand.hasMatch(text)) return text;
  return '/deepresearch ${text.trim()}';
}

enum RuleKind {
  daily('Daily'),
  weekdays('Weekdays'),
  hours('Every N hours'),
  once('Once');

  const RuleKind(this.label);
  final String label;

  static RuleKind named(String name) => values.where((k) => k.name == name).firstOrNull ?? daily;
}

String _two(int n) => n.toString().padLeft(2, '0');

/// When a schedule runs. Only the fields of its [kind] count; the
/// others keep what the editor last showed, so switching the kind back
/// and forth loses nothing.
class ScheduleRule {
  const ScheduleRule({
    this.kind = RuleKind.daily,
    this.time = '07:30',
    this.days = workdays,
    this.hours = 6,
    this.at = '',
  });

  final RuleKind kind;

  /// "HH:MM", a clock time of the server's zone (daily, weekdays).
  final String time;

  /// Some of [weekdayIds] (weekdays).
  final List<String> days;

  /// Every N hours, 1 to [scheduleHoursMax].
  final int hours;

  /// Once: "YYYY-MM-DDTHH:MM", a clock time of the server's zone. What
  /// the server answers (with seconds and an offset) is cut to that.
  final String at;

  int get hour => int.tryParse(time.split(':').first) ?? 0;
  int get minute => int.tryParse(time.split(':').elementAtOrNull(1) ?? '') ?? 0;

  /// The date and clock time of [at] as written; null when unset.
  DateTime? get atClock => _parseClock(utc: false);

  // Match the clock's representation. ScheduleList.clockNow uses UTC
  // fields so the phone's offset and daylight saving gaps cannot shift them.
  DateTime? _parseClock({required bool utc}) =>
      at.length < 16 ? null : DateTime.tryParse('${at.substring(0, 16)}:00${utc ? 'Z' : ''}');

  static String clock(int hour, int minute) => '${_two(hour)}:${_two(minute)}';

  /// [t]'s fields as a `once` time without a zone, which the server
  /// reads as a clock time of its own zone.
  static String clockAt(DateTime t) => '${t.year}-${_two(t.month)}-${_two(t.day)}T${_two(t.hour)}:${_two(t.minute)}';

  factory ScheduleRule.fromJson(Json j) {
    final at = str(j, 'at').replaceFirst(' ', 'T');
    final hours = integer(j, 'hours', 6);
    final days = strings(j, 'days').where(weekdayIds.contains).toList();
    return ScheduleRule(
      kind: RuleKind.named(str(j, 'kind')),
      time: str(j, 'time', '07:30'),
      days: days.isEmpty ? workdays : days,
      hours: hours < 1 ? 6 : hours,
      at: at.length >= 16 ? at.substring(0, 16) : '',
    );
  }

  /// As POST and PUT take it: the fields of the kind, no others.
  Json toJson() => switch (kind) {
        RuleKind.daily => {'kind': 'daily', 'time': time},
        // In the week's order, whatever order the chips were tapped in.
        RuleKind.weekdays => {'kind': 'weekdays', 'time': time, 'days': [for (final d in weekdayIds) if (days.contains(d)) d]},
        RuleKind.hours => {'kind': 'hours', 'hours': hours},
        RuleKind.once => {'kind': 'once', 'at': at},
      };

  /// What is wrong with the rule, for the editor; null when it can be
  /// sent. [now] is the server's clock (a `once` time must be ahead).
  String? problem({DateTime? now}) => switch (kind) {
        RuleKind.weekdays when days.isEmpty => 'Pick at least one day.',
        RuleKind.hours when hours < 1 || hours > scheduleHoursMax => 'Every 1 to $scheduleHoursMax hours.',
        RuleKind.once => _onceProblem(now),
        _ => null,
      };

  String? _onceProblem(DateTime? now) {
    final chosen = _parseClock(utc: now?.isUtc ?? true);
    if (chosen == null) return 'Pick a date and a time.';
    if (now != null && !chosen.isAfter(now)) return 'That time is already past.';
    return null;
  }

  ScheduleRule copyWith({RuleKind? kind, String? time, List<String>? days, int? hours, String? at}) => ScheduleRule(
        kind: kind ?? this.kind,
        time: time ?? this.time,
        days: days ?? this.days,
        hours: hours ?? this.hours,
        at: at ?? this.at,
      );
}

/// One run of a schedule: its `last_run`, and an entry of its history
/// (`GET …/runs`, level 5).
class LastRun {
  const LastRun(
      {this.at, this.finished, this.status = '', this.chat = '', this.chatDeleted = false, this.error = '', this.model = ''});
  final DateTime? at;

  /// When the run ended (level 5). Absent for a skipped run, for one
  /// the server died in, and from an older server.
  final DateTime? finished;

  /// ok, failed, timeout or skipped.
  final String status;

  /// The chat the run made; empty when it did not get that far. The
  /// chat of a `last_run` may have been deleted since; a history entry
  /// says so itself ([chatDeleted]).
  final String chat;

  /// History only: the run made a chat that is not there any more
  /// (deleted, or removed by the task's `keep`). [chat] is then empty.
  final bool chatDeleted;

  /// Why, in the server's words, for every status but ok.
  final String error;

  /// The model the run's chat was started with (level 5): the task's,
  /// or the bot's at that moment. Empty for a run that was not started.
  final String model;

  bool get ok => status == 'ok';

  /// The status as the list says it.
  String get label => switch (status) {
        'ok' => 'ok',
        'failed' => 'failed',
        'timeout' => 'timed out',
        'skipped' => 'skipped',
        _ => status,
      };

  /// How it went, in one line: "ok", or the status with the server's
  /// sentence ("failed: The model … cannot be used.").
  String get outcome => ok || error.isEmpty ? label : '$label: $error';

  /// How long the run took; null when the server did not say when it
  /// ended (or said a time before its start).
  Duration? get duration {
    final a = at, f = finished;
    if (a == null || f == null || f.isBefore(a)) return null;
    return f.difference(a);
  }

  factory LastRun.fromJson(Json j) => LastRun(
        at: time(j, 'at'),
        finished: time(j, 'finished'),
        status: str(j, 'status'),
        chat: str(j, 'chat'),
        chatDeleted: flag(j, 'chat_deleted'),
        error: str(j, 'error'),
        model: str(j, 'model'),
      );
}

/// "41 s", "2 min 5 s", "1 h 3 min": how long a run took.
String durationLabel(Duration d) {
  final s = d.inSeconds;
  if (s < 60) return '$s s';
  if (s < 3600) return s % 60 == 0 ? '${s ~/ 60} min' : '${s ~/ 60} min ${s % 60} s';
  final min = (s % 3600) ~/ 60;
  return min == 0 ? '${s ~/ 3600} h' : '${s ~/ 3600} h $min min';
}

/// `GET …/schedules/{id}/runs` (level 5): the runs the server
/// remembers of one schedule, newest first, and how many it keeps.
class ScheduleRuns {
  const ScheduleRuns({this.runs = const [], this.max = 50});
  final List<LastRun> runs;
  final int max;

  factory ScheduleRuns.fromJson(Json j) =>
      ScheduleRuns(runs: objects(j, 'runs').map(LastRun.fromJson).toList(), max: integer(j, 'max', 50));
}

class Schedule {
  const Schedule({
    this.id = '',
    this.bot = '',
    this.botName = '',
    this.botRole = '',
    this.title = '',
    this.prompt = '',
    this.rule = const ScheduleRule(),
    this.summary = '',
    this.model = '',
    this.thinking = '',
    this.enabled = true,
    this.disabledBy = '',
    this.keep = scheduleKeepDefault,
    this.nextRun,
    this.lastRun,
    this.failures = 0,
    this.running = false,
    this.runningChat = '',
  });

  final String id;
  final String bot;
  final String botName;

  /// The bot's role, empty without one (level 5).
  final String botRole;

  /// Name and role of the bot, as every list names it.
  String get botLabelText => botLabel(botName, botRole);
  final String title;
  final String prompt;
  bool get deepResearch => _researchCommand.hasMatch(prompt);
  String get question => prompt.replaceFirst(_researchCommand, '');
  final ScheduleRule rule;

  /// The rule in words, made by the server ("Daily at 07:30").
  final String summary;

  /// The model the chats of the runs use, "provider/id" (level 5).
  /// Empty: the bot's model, as it is when a run starts.
  final String model;

  /// The thinking level the chats of the runs use (level 7). Empty: the
  /// bot's level, as it is when a run starts. "off" is a level of its own.
  final String thinking;
  final bool enabled;

  /// Why the server switched it off itself: "failures" or "done".
  final String disabledBy;
  final int keep;

  /// Absent while the schedule is off.
  final DateTime? nextRun;
  final LastRun? lastRun;
  final int failures;

  /// A run is in flight or waits for its turn.
  final bool running;

  /// The chat that run works in, where it can be watched. Empty while
  /// the run waits, and from an older server.
  final String runningChat;

  /// What names it in a list: the title, else the start of the prompt.
  String get name {
    if (title.trim().isNotEmpty) return title.trim();
    final line = prompt.trim().split('\n').first;
    return line.length > 60 ? '${line.substring(0, 60)}…' : line;
  }

  /// Why it is off, when the server switched it off; empty otherwise.
  String get disabledReason => switch (disabledBy) {
        _ when enabled => '',
        'failures' => 'Switched off after three failed runs in a row.',
        'done' => rule.kind == RuleKind.once && lastRun == null ? 'Its time was missed.' : 'It has run.',
        _ => '',
      };

  factory Schedule.fromJson(Json j) => Schedule(
        id: str(j, 'id'),
        bot: str(j, 'bot'),
        botName: str(j, 'bot_name'),
        botRole: str(j, 'bot_role'),
        title: str(j, 'title'),
        prompt: str(j, 'prompt'),
        rule: ScheduleRule.fromJson(obj(j, 'rule')),
        summary: str(j, 'summary'),
        model: str(j, 'model'),
        thinking: str(j, 'thinking'),
        enabled: flag(j, 'enabled', true),
        disabledBy: str(j, 'disabled_by'),
        keep: integer(j, 'keep', scheduleKeepDefault),
        nextRun: time(j, 'next_run'),
        lastRun: j['last_run'] is Json ? LastRun.fromJson(obj(j, 'last_run')) : null,
        failures: integer(j, 'failures'),
        running: flag(j, 'running'),
        runningChat: str(j, 'running_chat'),
      );

  /// What the editor sends: POST takes all of it, PUT the same names.
  /// Not the model: the editor adds it itself, only where the server
  /// knows it (level 5) and only when it was chosen or changed.
  Json toFields() => {'title': title.trim(), 'prompt': prompt.trim(), 'rule': rule.toJson(), 'keep': keep};

  Schedule copyWith({String? bot, String? botName, String? title, String? prompt, ScheduleRule? rule, int? keep, bool? enabled}) =>
      Schedule(
        id: id,
        bot: bot ?? this.bot,
        botName: botName ?? this.botName,
        botRole: botRole,
        title: title ?? this.title,
        prompt: prompt ?? this.prompt,
        rule: rule ?? this.rule,
        summary: summary,
        model: model,
        thinking: thinking,
        enabled: enabled ?? this.enabled,
        disabledBy: disabledBy,
        keep: keep ?? this.keep,
        nextRun: nextRun,
        lastRun: lastRun,
        failures: failures,
        running: running,
        runningChat: runningChat,
      );
}

/// A list answer: the schedules, and the server's clock and zone, in
/// which the rules' times are meant.
class ScheduleList {
  const ScheduleList({this.schedules = const [], this.timezone = '', this.offset = Duration.zero, this.now, this.maxPerBot = 20});
  final List<Schedule> schedules;

  /// The IANA name of the server's zone, shown beside every time.
  final String timezone;

  /// That zone's distance from UTC right now, read from `now`.
  final Duration offset;

  /// The server's time, as an instant.
  final DateTime? now;
  final int maxPerBot;

  /// [t] on the server's clock: a DateTime whose fields are the date
  /// and time a clock there shows (its own zone means nothing).
  DateTime clock(DateTime t) {
    // The offset in now is only a fallback. A run can be on the other
    // side of a daylight saving change, including in the run history.
    if (timezone.isEmpty) return t.toUtc().add(offset);
    if (!tz.timeZoneDatabase.isInitialized) tzdata.initializeTimeZones();
    final location = tz.timeZoneDatabase.locations[timezone];
    return t.toUtc().add(location?.timeZone(t.millisecondsSinceEpoch).offset ?? offset);
  }

  /// The server's clock now; the phone's (moved to that zone) when the
  /// answer named none.
  DateTime get clockNow => clock(now ?? DateTime.now());

  /// "Sat 20 Dec 07:30", on the server's clock.
  String when(DateTime? t) {
    if (t == null) return '';
    final c = clock(t);
    return '${weekdayLabels[c.weekday - 1]} ${c.day} ${_months[c.month - 1]} ${_two(c.hour)}:${_two(c.minute)}';
  }

  factory ScheduleList.fromJson(Json j) => ScheduleList(
        schedules: objects(j, 'schedules').map(Schedule.fromJson).toList(),
        timezone: str(j, 'timezone'),
        offset: zoneOffset(str(j, 'now')),
        now: time(j, 'now'),
        maxPerBot: integer(j, 'max_per_bot', 20),
      );
}

/// The offset an RFC 3339 time ends in ("+02:00", "-0330", "Z").
Duration zoneOffset(String rfc3339) {
  final m = RegExp(r'([+-])(\d{2}):?(\d{2})$').firstMatch(rfc3339);
  if (m == null) return Duration.zero;
  final d = Duration(hours: int.parse(m.group(2)!), minutes: int.parse(m.group(3)!));
  return m.group(1) == '-' ? -d : d;
}
