import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../platform/share_intake.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'bot_tile.dart';
import 'navigation.dart';

/// Content shared from another app: pick the bot (recent first) and
/// whether it starts a new chat or continues the last one. It lands in
/// the composer; nothing is sent until the user sends it.
Future<void> showShareSheet(BuildContext context, SharedContent content) => showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (_) => _ShareSheet(content, outer: context),
    );

/// "a photo", "3 files and text", for the sheet's title.
String describeShared(SharedContent c) {
  final n = c.files.length;
  final images = c.files.every((f) => f.isImage);
  final files = n == 0 ? '' : n == 1 ? (images ? 'a picture' : 'a file') : '$n ${images ? 'pictures' : 'files'}';
  final text = c.text.isEmpty ? '' : (Uri.tryParse(c.text.trim())?.hasScheme == true ? 'a link' : 'text');
  return [files, text].where((s) => s.isNotEmpty).join(' and ');
}

class _ShareSheet extends ConsumerWidget {
  const _ShareSheet(this.content, {required this.outer});
  final SharedContent content;

  /// The navigator's context: the sheet's own is gone once it closes.
  final BuildContext outer;

  void _open(BuildContext sheet, Bot bot, {required bool continueLast}) {
    Navigator.pop(sheet);
    openChat(outer, bot.id, chatId: continueLast ? bot.lastChat : null, shared: content);
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final bots = ref.watch(botsProvider);
    return SafeArea(
      child: SizedBox(
        height: MediaQuery.sizeOf(context).height * 0.6,
        child: Column(children: [
          Text('Send ${describeShared(content)} to…', style: Theme.of(context).textTheme.titleMedium),
          const SizedBox(height: 8),
          Expanded(
            child: bots.when(
              data: (list) => ListView(children: [for (final b in byActivity(list)) _tile(context, b)]),
              loading: () => const Center(child: CircularProgressIndicator()),
              error: (e, _) => Center(child: Text(errorText(e))),
            ),
          ),
        ]),
      ),
    );
  }

  Widget _tile(BuildContext context, Bot b) => ListTile(
        leading: BotAvatar(b, named: false),
        title: BotName(b), // with its role, as everywhere
        subtitle: Wrap(spacing: 8, children: [
          TextButton(onPressed: () => _open(context, b, continueLast: false), child: const Text('New chat')),
          if (b.lastChat.isNotEmpty)
            TextButton(onPressed: () => _open(context, b, continueLast: true), child: const Text('Continue last')),
        ]),
      );
}
