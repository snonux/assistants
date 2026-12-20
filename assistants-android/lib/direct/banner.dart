import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../chat/composer_controller.dart';
import '../models/bot.dart';
import '../models/json.dart';
import '../state/providers.dart';
import 'chat.dart';
import 'controller.dart';
import 'provider.dart';
import 'settings.dart';

class DirectBanner extends ConsumerWidget {
  const DirectBanner({super.key, this.bot, this.chat, this.composer, this.offer = false, this.offline = false});
  final Bot? bot;
  final String? chat;
  final ComposerController? composer;
  final bool offer;
  final bool offline;

  Future<void> _start(BuildContext context, WidgetRef ref) async {
    // The first request of a cold launch may still be waiting for a timeout.
    final bots = ref.read(botsProvider).value ?? ref.read(botsProvider.notifier).cachedBots() ?? <Bot>[];
    final selected = await showDialog<Bot>(
      context: context,
      builder: (ctx) => SimpleDialog(
        title: const Text('New direct chat'),
        children: [
          for (final b in byActivity(bots))
            SimpleDialogOption(onPressed: () => Navigator.pop(ctx, b), child: Text(b.label)),
          if (bots.isEmpty)
            SimpleDialogOption(
              onPressed: () => Navigator.pop(ctx, const Bot(id: '', name: 'Direct chat')),
              child: const Text('Start without a bot. Choose a bot to sync with when the server returns.'),
            ),
        ],
      ),
    );
    if (context.mounted && selected != null) await openDirect(context, ref, selected);
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = ref.watch(directProvider);
    if (c == null) return const SizedBox.shrink();
    return ListenableBuilder(
      listenable: c,
      builder: (_, _) {
        if (!c.keys.enabled) {
          if (!offline) return const SizedBox.shrink();
          return TextButton.icon(
            icon: const Icon(Icons.settings),
            onPressed: () => Navigator.push(context, MaterialPageRoute<void>(builder: (_) => const DirectSettings())),
            label: const Text('Set up Direct mode'),
          );
        }
        if (bot != null) {
          if (!offer) return const SizedBox.shrink();
          return TextButton.icon(
            icon: const Icon(Icons.phone_android),
            onPressed: () => openDirect(context, ref, bot!, chat: chat, from: composer),
            label: Text(chat == null ? 'New direct chat' : 'Continue in Direct mode'),
          );
        }
        return Column(mainAxisSize: MainAxisSize.min, children: [
          TextButton.icon(
            icon: const Icon(Icons.phone_android),
            onPressed: () => _start(context, ref),
            label: const Text('New direct chat'),
          ),
          if (c.threads.isNotEmpty || c.sync.status.isNotEmpty)
            ListTile(
              title: Text('Direct mode · ${c.threads.length} pending'),
              subtitle: c.sync.status.isEmpty ? null : Text(c.sync.status),
              trailing: const Icon(Icons.sync),
              onTap: () => Navigator.push(context, MaterialPageRoute<void>(builder: (_) => const PendingChats())),
            ),
        ]);
      },
    );
  }
}

class PendingChats extends ConsumerWidget {
  const PendingChats({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final c = ref.watch(directProvider)!;
    final bots = ref.watch(botsProvider).value ?? <Bot>[];
    return Scaffold(
      appBar: AppBar(
        title: const Text('Direct conversations'),
        actions: [IconButton(onPressed: c.update, icon: const Icon(Icons.sync))],
      ),
      body: ListenableBuilder(
        listenable: c,
        builder: (_, _) => ListView(
          children: [
            Text(c.sync.status),
            for (final thread in c.threads)
              ListTile(
                title: Text(str(thread, 'name')),
                subtitle: Text(
                  '${str(thread, "issue")} · ${objects(thread, "turns").length} replies · ${objects(thread, "turns").firstOrNull?["prompt"] ?? "Draft"}',
                  maxLines: 2,
                ),
                onTap: () => openDirect(
                  context,
                  ref,
                  bots.where((b) => b.id == thread['bot']).firstOrNull ??
                      Bot(id: str(thread, 'bot'), name: str(thread, 'name')),
                  thread: thread,
                ),
                trailing: str(thread, 'issue').isEmpty
                    ? null
                    : TextButton(onPressed: () => resolve(context, c, thread, bots), child: const Text('Resolve')),
              ),
          ],
        ),
      ),
    );
  }

  Future<void> resolve(BuildContext context, DirectController c, Json j, List<Bot> bots) async {
    final missing = j['issue'] == 'missing';
    try {
      final server = missing ? <Json>[] : await c.keys.api.messages(str(j, 'bot'), str(j, 'chat'));
      if (!context.mounted) return;
      final base = server.indexWhere((e) => e['id'] == j['base']);
      final action = await showDialog<String>(
        context: context,
        builder: (ctx) => SimpleDialog(
          title: Text(missing ? 'Save as a new chat with…' : 'Both conversations changed'),
          children: [
            if (missing)
              for (final b in bots) SimpleDialogOption(onPressed: () => Navigator.pop(ctx, b.id), child: Text(b.name))
            else ...[
              Padding(
                padding: const EdgeInsets.all(16),
                child: Text(
                  [
                    'Server',
                    for (final m in contextFor(server.skip(base + 1).toList())) m['content'],
                    'Phone',
                    for (final t in objects(j, 'turns')) ...[t['prompt'], t['answer']],
                  ].join('\n'),
                ),
              ),
              SimpleDialogOption(
                onPressed: () => Navigator.pop(ctx, 'merge'),
                child: const Text('Merge after server messages'),
              ),
              if (base >= 0)
                SimpleDialogOption(
                  onPressed: () => Navigator.pop(ctx, 'branch'),
                  child: const Text('Keep a separate branch'),
                ),
            ],
            SimpleDialogOption(onPressed: () => Navigator.pop(ctx), child: const Text('Decide later')),
          ],
        ),
      );
      if (action == null) return;
      await (await c.sync.database).change(str(j, 'id'), (row) {
        row.remove('issue');
        if (missing) {
          row['bot'] = action;
          row['chat'] = '';
          row['base'] = '';
          row.remove('resolution');
        } else {
          row['resolution'] = action;
          row['expected'] = server.last['id'];
        }
      });
      await c.update();
    } on Object {
      if (context.mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(const SnackBar(content: Text('Cannot resolve while the server is unavailable.')));
      }
    }
  }
}
