/// Running the slash commands the app owns (commands.dart): everything
/// the menus reach is reached by typing too, with the same names as in
/// the web UI and the terminal client.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/reader.dart';
import '../../editing/modal.dart';
import '../../models/bot.dart';
import '../../models/server_info.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import '../auth_image.dart';
import '../bot_editor.dart';
import '../bot_tile.dart';
import '../budget_line.dart';
import '../files_screen.dart';
import '../group_chat_screen.dart';
import '../library_screen.dart';
import '../memory_screen.dart';
import '../navigation.dart';
import '../schedules_screen.dart';
import '../setup_screen.dart';
import '../shares_screen.dart';
import '../theme_picker.dart';
import '../vault_screen.dart';
import '../themes.dart';
import 'commands.dart';

/// What a command needs of the chat it was typed in.
class ChatCommandHost {
  const ChatCommandHost({
    required this.bot,
    required this.say,
    required this.fill,
    required this.newChat,
    required this.temporary,
    required this.saved,
    required this.branches,
    required this.clear,
    required this.pickModel,
    required this.pickThinking,
    required this.rename,
    required this.search,
    required this.export,
    required this.share,
    required this.temps,
  });

  final Bot bot;

  /// A passing line under the chat.
  final void Function(String text) say;

  /// Puts text into the message box (a command chosen in /help).
  final void Function(String text) fill;
  final VoidCallback newChat;

  /// To the bot's temporary chat, or into a new one; and back to its
  /// saved chats.
  final VoidCallback temporary;
  final VoidCallback saved;

  /// The tree of the open chat's branches.
  final VoidCallback branches;
  final VoidCallback clear;
  final VoidCallback pickModel;
  final VoidCallback pickThinking;

  /// Renames the open chat; an empty name asks for one.
  final void Function(String name) rename;

  /// Opens the chat list with its search, looking for [words].
  final void Function(String words) search;
  final VoidCallback export;
  final VoidCallback share;

  /// The open temporary chats.
  final VoidCallback temps;
}

/// Runs [c] with what was typed after it. False: not the app's to run
/// with this argument (`/model <id>` and `/effort <level>` are set by
/// the server), so the line is sent as it is.
bool runAppCommand(BuildContext context, WidgetRef ref, ChatCommandHost host, AppCommand c, String arg) {
  if ((c.name == 'model' || c.name == 'effort') && arg.isNotEmpty) return false;
  final why = commandUnavailable(c, ref.read(infoProvider).value);
  if (why.isNotEmpty) {
    host.say(why);
    return true;
  }
  if (!_chatCommand(host, c.name, arg) && !_botCommand(context, ref, host, c.name, arg)) {
    _appCommand(context, ref, host, c.name, arg);
  }
  return true;
}

/// The commands of the open chat.
bool _chatCommand(ChatCommandHost host, String name, String arg) {
  switch (name) {
    case 'new':
      host.newChat();
    case 'temp':
      host.temporary();
    case 'saved':
      host.saved();
    case 'branches':
      host.branches();
    case 'clear':
      host.clear();
    case 'rename':
      host.rename(arg);
    case 'model':
      host.pickModel();
    case 'effort':
      host.pickThinking();
    case 'search':
      host.search(arg);
    case 'export':
      host.export();
    case 'share':
      host.share();
    case 'sidebar':
      host.search(''); // the phone's "sidebar" is the drawer of the chats
    case 'temps':
      host.temps();
    default:
      return false;
  }
  return true;
}

/// The commands of this bot and of all bots: each opens its screen.
bool _botCommand(BuildContext context, WidgetRef ref, ChatCommandHost host, String name, String arg) {
  switch (name) {
    case 'settings':
      openBotEditor(context, bot: host.bot);
    case 'mem':
      openMemory(context, host.bot);
    case 'tasks':
      openSchedules(context, bot: host.bot, all: arg.toLowerCase() == 'all');
    case 'browser':
      unawaited(browserCommand(context, ref, host, arg));
    case 'vault':
      openVault(context, ref);
    case 'group':
      openGroupChat(context, ref);
    case 'files':
      openFiles(context, host.bot);
    case 'bot':
      unawaited(switchBot(context, ref, host, arg));
    case 'newbot':
      openBotEditor(context, named: arg);
    case 'skills' || 'prompts':
      openLibrary(context, prompts: name == 'prompts');
    case 'shares':
      openShares(context);
    case 'usage':
      final info = ref.read(infoProvider).value;
      host.say(info == null ? 'The server did not say yet.' : BudgetLine.text(info));
    default:
      return false;
  }
  return true;
}

/// The commands of the app itself.
void _appCommand(BuildContext context, WidgetRef ref, ChatCommandHost host, String name, String arg) {
  switch (name) {
    case 'keys':
      unawaited(keysCommand(context, ref, host, arg));
    case 'theme':
      unawaited(themeCommand(context, ref, host, arg));
    case 'speak':
      unawaited(speakCommand(ref, host, arg));
    case 'server':
      openSetup(context);
    case 'logout':
      unawaited(askSignOut(context, ref));
    case 'about':
      unawaited(_sayAbout(context, host, ref.read(infoProvider).value));
    case 'help':
      unawaited(showHelp(context, ref, host, arg));
  }
}

Future<void> _sayAbout(BuildContext context, ChatCommandHost host, ServerInfo? info) async {
  // The installed package's versionName includes any build-time override.
  const channel = MethodChannel('org.buetow.assistants/platform');
  String? version;
  try {
    version = await channel.invokeMethod<String>('appVersion');
  } on PlatformException {
    // Server diagnostics can still be shown if package metadata is unavailable.
  } on MissingPluginException {
    // There may be no Android activity behind this widget.
  }
  if (!context.mounted) return;
  host.say([
    if (version == null || version.isEmpty) 'Assistants for Android' else 'Assistants $version for Android',
    if (info != null) 'server ${info.version.isEmpty ? '(no version)' : info.version}, API level ${info.api}',
  ].join(' · '));
}

/// The bot called [name]: by its exact name, else the one bot whose
/// name or role starts with it, else the one that contains it. Null
/// when none or several fit.
Bot? findBot(List<Bot> bots, String name) {
  final q = name.trim().toLowerCase();
  if (q.isEmpty) return null;
  bool Function(Bot) by(bool Function(String) test) =>
      (b) => test(b.name.toLowerCase()) || test(b.role.toLowerCase());
  for (final test in [by((s) => s == q), by((s) => s.startsWith(q)), by((s) => s.contains(q))]) {
    final found = bots.where(test).toList();
    if (found.length == 1) return found.single;
    if (found.length > 1) return null;
  }
  return null;
}

/// `/bot [name]`: the bot of that name (or role), or the list of them.
Future<void> switchBot(BuildContext context, WidgetRef ref, ChatCommandHost host, String name) async {
  final bots = byActivity(ref.read(botsProvider).value ?? const <Bot>[]);
  var bot = findBot(bots, name);
  if (bot == null && name.isNotEmpty) host.say('No bot, or more than one, is called "$name": pick one.');
  bot ??= await showModalBottomSheet<Bot>(
    context: context,
    showDragHandle: true,
    builder: (sheet) => SafeArea(
      child: ListView(shrinkWrap: true, children: [
        for (final b in bots)
          ListTile(
            leading: BotAvatar(b, named: false),
            title: BotName(b),
            selected: b.id == host.bot.id,
            onTap: () => Navigator.pop(sheet, b),
          ),
      ]),
    ),
  );
  if (bot == null || bot.id == host.bot.id || !context.mounted) return;
  openChat(context, bot.id, chatId: chatToContinue(bot), replace: true);
}

/// `/browser [on|off]`: switches this bot's browser, or without a word
/// opens its settings at the browser's part (what it may send without
/// asking, its saved logins).
Future<void> browserCommand(BuildContext context, WidgetRef ref, ChatCommandHost host, String arg) async {
  final on = switch (arg.toLowerCase()) { 'on' => true, 'off' => false, _ => null };
  if (arg.isEmpty) return openBotEditor(context, bot: host.bot, browser: true);
  if (on == null) return host.say('Usage: /browser [on|off]');
  try {
    await ref.read(apiProvider)!.updateBot(host.bot.id, {'browser': on});
  } on ApiException catch (e) {
    return host.say(e.message);
  }
  await ref.read(botsProvider.notifier).refresh();
  host.say(on
      ? 'The browser is on for ${host.bot.name}. It applies from the next message.'
      : 'The browser is off for ${host.bot.name}.');
}

/// `/keys [standard|vi|helix]`: sets them, or asks which.
Future<void> keysCommand(BuildContext context, WidgetRef ref, ChatCommandHost host, String arg) async {
  final now = ref.read(editorKeysProvider);
  var keys = EditorKeys.values.where((k) => k.name == arg.toLowerCase()).firstOrNull;
  if (keys == null && arg.isNotEmpty) return host.say('Usage: /keys [standard|vi|helix]');
  keys ??= await showDialog<EditorKeys>(
    context: context,
    builder: (context) => SimpleDialog(title: const Text('Editor keys'), children: [
      for (final k in EditorKeys.values)
        ListTile(
          title: Text('${k.name[0].toUpperCase()}${k.name.substring(1)}'),
          trailing: k == now ? const Icon(Icons.check) : null,
          onTap: () => Navigator.pop(context, k),
        ),
    ]),
  );
  if (keys == null) return;
  final error = await ref.read(editorKeysProvider.notifier).set(keys);
  host.say(error == null ? 'Editor keys: ${keys.name}' : 'Not saved on the server ($error). It applies on this phone only.');
}

/// `/theme [name]`: wears and keeps the theme, or shows the list with
/// its preview. "system paper midnight" names the two themes of System.
Future<void> themeCommand(BuildContext context, WidgetRef ref, ChatCommandHost host, String arg) async {
  if (arg.isEmpty) return pickTheme(context, ref);
  final choice = parseThemeChoice(arg, ref.read(themeProvider));
  if (choice == null) return host.say('There is no theme "$arg". /theme lists them.');
  final error = await setTheme(ref, choice);
  host.say(error == null ? 'Theme: ${choice.label}' : 'Not saved on the server ($error). It applies on this phone only.');
}

/// `/speak [on|off]`: reading new answers aloud. Without a word it says
/// which it is: the voice and the speed are in the settings.
Future<void> speakCommand(WidgetRef ref, ChatCommandHost host, String arg) async {
  final now = ref.read(readSettingsProvider);
  final on = switch (arg.toLowerCase()) { 'on' => true, 'off' => false, '' => !now.auto, _ => null };
  if (on == null) return host.say('Usage: /speak [on|off]');
  if (on && !await ref.read(ttsProvider).available()) return host.say('This phone has no text-to-speech engine.');
  await ref.read(readSettingsProvider.notifier).set(ReadSettings(auto: on, voice: now.voice, rate: now.rate));
  host.say(on ? 'New answers are read aloud. Voice and speed: Settings.' : 'Answers are not read aloud.');
}

/// `/help [word]`: every command of the app with one line, under its
/// group's heading or, for a word, the best match first; the ones this server cannot serve with the reason.
/// A tap puts the command into the message box.
Future<void> showHelp(BuildContext context, WidgetRef ref, ChatCommandHost host, String word) async {
  final picked = await showModalBottomSheet<AppCommand>(
    context: context,
    isScrollControlled: true,
    showDragHandle: true,
    builder: (_) => HelpSheet(word: word, info: ref.read(infoProvider).value),
  );
  if (picked != null) host.fill(picked.args.isEmpty ? '/${picked.name}' : '/${picked.name} ');
}

/// The list of /help, with a box to search it.
class HelpSheet extends StatefulWidget {
  const HelpSheet({super.key, this.word = '', this.info});
  final String word;
  final ServerInfo? info;

  @override
  State<HelpSheet> createState() => _HelpSheetState();
}

class _HelpSheetState extends State<HelpSheet> {
  late final _filter = TextEditingController(text: widget.word);

  @override
  void dispose() {
    _filter.dispose();
    super.dispose();
  }

  Widget _row(HelpEntry e) {
    final c = e.command;
    final also = c.aliases.isEmpty ? '' : ' (also /${c.aliases.join(', /')})';
    return ListTile(
      dense: true,
      enabled: e.unavailable.isEmpty,
      title: Text(c.usage),
      subtitle: Text(e.unavailable.isEmpty ? '${c.does}$also' : 'Unavailable: ${e.unavailable}'),
      onTap: () => Navigator.pop(context, c),
    );
  }

  @override
  Widget build(BuildContext context) {
    final entries = helpEntries(_filter.text, widget.info);
    final heading = Theme.of(context).textTheme.titleSmall;
    return SafeArea(
      child: Padding(
        // Above the keyboard, which the filter brings up.
        padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(context).bottom),
        child: SizedBox(
          height: MediaQuery.sizeOf(context).height * 0.8,
          child: Column(children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
              child: TextField(
                controller: _filter,
                onChanged: (_) => setState(() {}),
                decoration: const InputDecoration(
                    prefixIcon: Icon(Icons.search), hintText: 'Search the help', border: OutlineInputBorder(), isDense: true),
              ),
            ),
            Expanded(
              child: ListView(children: [
                // What was searched for comes best first, across the groups.
                if (_filter.text.trim().isNotEmpty)
                  for (final e in entries) _row(e)
                else
                  for (final g in commandGroups.entries) ...[
                    if (entries.any((e) => e.command.group == g.key))
                      Padding(padding: const EdgeInsets.fromLTRB(16, 12, 16, 0), child: Text(g.value, style: heading)),
                    for (final e in entries.where((e) => e.command.group == g.key)) _row(e),
                  ],
                if (entries.isEmpty) const ListTile(title: Text('Nothing matches.')),
              ]),
            ),
          ]),
        ),
      ),
    );
  }
}
