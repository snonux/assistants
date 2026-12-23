/// What Direct mode shows outside the transcript: its mark in a chat's
/// bar, the way to set it up, and what still waits for the server.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/json.dart';
import '../state/providers.dart';
import '../ui/chat/chat_screen.dart';
import 'controller.dart';
import 'settings.dart';
import 'sync.dart';

Future<void> openDirectSettings(BuildContext context) =>
    Navigator.push(context, MaterialPageRoute<void>(builder: (_) => const DirectSettings()));

/// "Direct" beside the bot's name while the chat is in Direct mode.
class DirectMark extends StatelessWidget {
  const DirectMark({super.key, required this.onOff});
  final Future<void> Function() onOff;

  Future<void> _ask(BuildContext context) async {
    final choice = await showDialog<String>(
      context: context,
      builder: (ctx) => SimpleDialog(title: const Text('Direct mode'), children: [
        const Padding(
          padding: EdgeInsets.fromLTRB(24, 0, 24, 8),
          child: Text('Messages in this chat go to OpenRouter and are saved here when the server is back.'),
        ),
        SimpleDialogOption(onPressed: () => Navigator.pop(ctx, 'settings'), child: const Text('Direct mode settings')),
        SimpleDialogOption(onPressed: () => Navigator.pop(ctx, 'off'), child: const Text('Turn Direct mode off')),
      ]),
    );
    if (choice == 'off') await onOff();
    if (choice == 'settings' && context.mounted) await openDirectSettings(context);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(right: 6),
      child: Tooltip(
        message: 'Direct mode is active',
        child: InkWell(
          borderRadius: BorderRadius.circular(8),
          onTap: () => unawaited(_ask(context)),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 6),
            decoration: BoxDecoration(
              color: theme.colorScheme.tertiaryContainer,
              borderRadius: BorderRadius.circular(8),
            ),
            child: Text('Direct',
                style: theme.textTheme.labelSmall?.copyWith(color: theme.colorScheme.onTertiaryContainer)),
          ),
        ),
      ),
    );
  }
}

/// Shown while the server is away and Direct mode could help but is not
/// switched on.
class DirectSetup extends ConsumerWidget {
  const DirectSetup({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (ref.watch(directProvider) == null) return const SizedBox.shrink();
    return TextButton.icon(
      icon: const Icon(Icons.settings),
      onPressed: () => unawaited(openDirectSettings(context)),
      label: const Text('Set up Direct mode'),
    );
  }
}

/// On the bot list: one small line, only when something waits or when the
/// server is away and Direct mode is off.
class DirectWaiting extends ConsumerWidget {
  const DirectWaiting({super.key, required this.offline});
  final bool offline;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = ref.watch(directProvider);
    if (c == null) return const SizedBox.shrink();
    return ListenableBuilder(
      listenable: c,
      builder: (_, _) {
        if (!c.keys.enabled) return offline ? const DirectSetup() : const SizedBox.shrink();
        final n = c.threads.length;
        if (n == 0) return const SizedBox.shrink();
        final what = n == 1 ? '1 Direct mode conversation' : '$n Direct mode conversations';
        return ListTile(
          dense: true,
          leading: const Icon(Icons.sync, size: 18),
          title: Text(offline ? '$what to save when the server is back' : '$what to save on the server'),
          subtitle: c.sync.status.isEmpty ? null : Text(c.sync.status),
          onTap: () => Navigator.push(context, MaterialPageRoute<void>(builder: (_) => const PendingChats())),
        );
      },
    );
  }
}

/// The conversations the server does not have yet. They go there by
/// themselves; only one without a bot has to be told where it belongs.
class PendingChats extends ConsumerWidget {
  const PendingChats({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = ref.watch(directProvider);
    if (c == null) return const SizedBox.shrink();
    final bots = ref.watch(botsProvider).value ?? const <Bot>[];
    return Scaffold(
      appBar: AppBar(
        title: const Text('Direct conversations'),
        actions: [IconButton(tooltip: 'Save now', onPressed: c.update, icon: const Icon(Icons.sync))],
      ),
      body: ListenableBuilder(
        listenable: c,
        builder: (_, _) => ListView(children: [
          if (c.sync.status.isNotEmpty) ListTile(dense: true, title: Text(c.sync.status)),
          for (final thread in c.threads) _tile(context, c, thread, bots),
        ]),
      ),
    );
  }

  Widget _tile(BuildContext context, DirectController c, Json thread, List<Bot> bots) {
    final turns = objects(thread, 'turns');
    final homeless = needsBot(thread);
    return ListTile(
      title: Text(str(thread, 'name')),
      subtitle: Text('${turns.length} ${turns.length == 1 ? 'reply' : 'replies'} · ${turns.firstOrNull?['prompt'] ?? 'Draft'}',
          maxLines: 2, overflow: TextOverflow.ellipsis),
      trailing: homeless ? const Text('Choose a bot') : null,
      onTap: () => homeless ? unawaited(_chooseBot(context, c, thread, bots)) : _open(context, thread),
    );
  }

  void _open(BuildContext context, Json thread) {
    final chat = str(thread, 'chat');
    unawaited(Navigator.pushReplacement(
        context,
        MaterialPageRoute<void>(
            builder: (_) => ChatScreen(
                botId: str(thread, 'bot'), chatId: chat.isEmpty ? null : chat, directThread: str(thread, 'id')))));
  }

  Future<void> _chooseBot(BuildContext context, DirectController c, Json thread, List<Bot> bots) async {
    final bot = await showDialog<String>(
      context: context,
      builder: (ctx) => SimpleDialog(title: const Text('Save as a new chat with…'), children: [
        for (final b in bots) SimpleDialogOption(onPressed: () => Navigator.pop(ctx, b.id), child: Text(b.name)),
        SimpleDialogOption(onPressed: () => Navigator.pop(ctx), child: const Text('Decide later')),
      ]),
    );
    if (bot == null) return;
    await (await c.sync.database).change(str(thread, 'id'), (row) {
      row
        ..remove('issue')
        ..addAll({'bot': bot, 'chat': '', 'base': ''});
    });
    await c.update();
  }
}
