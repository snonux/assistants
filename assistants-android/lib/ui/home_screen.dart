import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../direct/banner.dart';
import '../models/bot.dart';
import '../models/server_info.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'bot_editor.dart';
import 'bot_tile.dart';
import 'budget_line.dart';
import 'group_chat_screen.dart';
import 'library_screen.dart';
import 'navigation.dart';
import 'queue_banner.dart';
import 'setup_screen.dart';

/// How often the list follows the server while the app is in front, and
/// how often a server that is still setting up is asked again.
const pollInterval = Duration(seconds: 10);
const setupPollInterval = Duration(seconds: 2);

/// The bots as a contact list, most recently active first.
class HomeScreen extends ConsumerStatefulWidget {
  const HomeScreen({super.key});

  @override
  ConsumerState<HomeScreen> createState() => _HomeScreenState();
}

class _HomeScreenState extends ConsumerState<HomeScreen> {
  Timer? _poll;
  Duration _interval = pollInterval;

  @override
  void initState() {
    super.initState();
    _schedule(pollInterval);
  }

  @override
  void dispose() {
    _poll?.cancel();
    super.dispose();
  }

  void _schedule(Duration every) {
    _poll?.cancel();
    _poll = Timer.periodic(every, (_) => _tick());
  }

  /// Polls only in the foreground; a closed app costs no requests.
  void _tick() {
    if (!ref.read(foregroundProvider)) return;
    unawaited(_refresh());
  }

  Future<void> _refresh() async {
    ref.invalidate(infoProvider);
    await ref.read(botsProvider.notifier).refresh();
    await _checkWaiting();
  }

  /// "Waiting for you" on a bot whose browser asks something: one
  /// all-chats question; a server from before that route is asked the
  /// old way (level 6).
  Future<void> _checkWaiting() async {
    final api = ref.read(apiProvider);
    final bots = ref.read(botsProvider).value;
    if (api == null || bots == null || !ref.read(level6Provider)) return;
    final notes = ref.read(confirmNotesProvider);
    if (!await notes.checkAll(api)) await notes.checkBots(api, bots);
  }

  @override
  Widget build(BuildContext context) {
    final info = ref.watch(infoProvider);
    final ready = info.value?.ready ?? true;
    // A fresh install answers "not ready" for a few seconds: ask more often.
    final every = ready ? pollInterval : setupPollInterval;
    if (every != _interval) {
      _interval = every;
      _schedule(every);
    }
    return Scaffold(
      appBar: AppBar(title: const Text('Assistants'), actions: [
        if (info.value?.groupChat == true)
          IconButton(tooltip: 'Group chat', icon: const Icon(Icons.groups_outlined), onPressed: _openGroupChat),
        IconButton(
            tooltip: 'Skills and prompts',
            icon: const Icon(Icons.menu_book_outlined),
            onPressed: () => openLibrary(context)),
        IconButton(tooltip: 'Settings', icon: const Icon(Icons.dns_outlined), onPressed: () => openSetup(context)),
      ]),
      floatingActionButton: FloatingActionButton(
        tooltip: 'New bot',
        onPressed: () => openBotEditor(context),
        child: const Icon(Icons.person_add_alt_1),
      ),
      body: Column(children: [
        // Above everything, also above "cannot reach the server".
        const QueueBanner(),
        DirectBanner(offline: info.hasError),
        Expanded(child: RefreshIndicator(onRefresh: _refresh, child: _body(info.value))),
      ]),
    );
  }

  void _openGroupChat() {
    final api = ref.read(apiProvider);
    if (api == null) return;
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => GroupChatScreen(api: api))));
  }

  Widget _body(ServerInfo? info) {
    if (info != null && !info.ready) return const _SettingUp();
    final bots = ref.watch(botsProvider);
    return bots.when(
      data: (list) => _list(byActivity(list), info),
      loading: () => const Center(child: CircularProgressIndicator()),
      error: (e, _) => _Problem(errorText(e), onRetry: _refresh),
    );
  }

  Widget _list(List<Bot> bots, ServerInfo? info) {
    final header = <Widget>[
      if (info != null && !info.canAnswer) const _NoProviderCard(),
      if (info != null) BudgetLine(info),
    ];
    if (bots.isEmpty) {
      return ListView(children: [
        ...header,
        _Empty('No bots yet.', action: 'Create a bot', onPressed: () => openBotEditor(context)),
      ]);
    }
    final queue = ref.watch(queueProvider);
    final asks = ref.watch(confirmNotesProvider);
    // The clocks follow the queue, the marks the browser's questions.
    return ListenableBuilder(
      listenable: Listenable.merge([queue, asks]),
      builder: (context, _) => ListView.builder(
        itemCount: header.length + bots.length,
        itemBuilder: (context, i) {
          if (i < header.length) return header[i];
          final bot = bots[i - header.length];
          return BotTile(
            bot: bot,
            waiting: queue.hasBot(bot.id),
            asking: asks.botWaits(bot.id),
            onTap: () => openBot(context, bot),
            onNewChat: () => openChat(context, bot.id),
            onEdit: () => openBotEditor(context, bot: bot),
          );
        },
      ),
    );
  }
}

class _SettingUp extends StatelessWidget {
  const _SettingUp();

  @override
  Widget build(BuildContext context) => ListView(children: const [
        SizedBox(height: 120),
        Center(child: CircularProgressIndicator()),
        SizedBox(height: 16),
        Center(child: Text('Setting up your first assistant…')),
      ]);
}

class _NoProviderCard extends StatelessWidget {
  const _NoProviderCard();

  @override
  Widget build(BuildContext context) => Card(
        margin: const EdgeInsets.all(12),
        child: ListTile(
          leading: Icon(Icons.key_off_outlined, color: Theme.of(context).colorScheme.error),
          title: const Text('No LLM API key on the server'),
          subtitle: const Text('The bots cannot answer until the server has a key for Ollama Cloud or '
              'OpenRouter in its configuration.'),
        ),
      );
}

/// One sentence and one action.
class _Empty extends StatelessWidget {
  const _Empty(this.text, {required this.action, required this.onPressed});
  final String text;
  final String action;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.all(32),
        child: Column(children: [
          Text(text, textAlign: TextAlign.center),
          const SizedBox(height: 12),
          FilledButton(onPressed: onPressed, child: Text(action)),
        ]),
      );
}

class _Problem extends StatelessWidget {
  const _Problem(this.message, {required this.onRetry});
  final String message;
  final Future<void> Function() onRetry;

  @override
  Widget build(BuildContext context) => ListView(padding: const EdgeInsets.all(32), children: [
        Text(message, textAlign: TextAlign.center),
        const SizedBox(height: 12),
        Wrap(alignment: WrapAlignment.center, spacing: 12, children: [
          FilledButton(onPressed: onRetry, child: const Text('Retry')),
          OutlinedButton(onPressed: () => openSetup(context), child: const Text('Server settings')),
        ]),
      ]);
}
