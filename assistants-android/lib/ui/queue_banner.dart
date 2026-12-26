/// The offline queue on screen: the banner of the bot list and of a
/// chat, the small clock on rows with waiting messages, and the setting
/// for the background retries.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../offline/background.dart';
import '../offline/queue.dart';
import '../state/providers.dart';
import 'format.dart';

/// "Server not reachable · 2 messages waiting", or without the first
/// half when the server answers and the messages wait for another
/// reason (one was refused and blocks its chat).
String queueSummary(PendingQueue q) {
  final n = q.length;
  final waiting = '$n ${n == 1 ? 'message' : 'messages'} waiting';
  return q.unreachable ? 'Server not reachable · $waiting' : waiting;
}

/// Shown while anything is queued: what waits, "Try all again", and
/// "Delete all" in the overflow.
class QueueBanner extends ConsumerWidget {
  const QueueBanner({super.key});

  Future<void> _deleteAll(BuildContext context, PendingQueue queue) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete all waiting messages?'),
        content: Text('${queue.length} ${queue.length == 1 ? 'message was' : 'messages were'} never sent and will be gone.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Delete all')),
        ],
      ),
    );
    if (ok == true) await queue.clear();
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final queue = ref.watch(queueProvider);
    final active = ref.watch(apiProvider)?.endpoint.base.toString();
    return ListenableBuilder(
      listenable: queue,
      builder: (context, _) {
        if (queue.isEmpty) return const SizedBox.shrink();
        final amber = warningColor(context);
        return Container(
          width: double.infinity,
          color: Theme.of(context).colorScheme.surfaceContainerHighest,
          padding: const EdgeInsets.only(left: 16),
          child: Row(children: [
            Icon(queue.unreachable ? Icons.cloud_off_outlined : Icons.schedule, size: 18, color: amber),
            const SizedBox(width: 8),
            // Room above and below: on a narrow screen the text wraps
            // and would touch the banner's edges.
            Expanded(
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 8),
                child: Text(active != null && queue.items.any((m) => m.needsOriginal(active))
                    ? 'Switch back to finish messages awaiting receipt or files on the other server.'
                    : queueSummary(queue), style: Theme.of(context).textTheme.bodySmall),
              ),
            ),
            TextButton(
              onPressed: () async {
                await queue.retryAll();
                await ref.read(queueRunnerProvider).tryNow();
              },
              child: const Text('Try all again'),
            ),
            PopupMenuButton<String>(
              tooltip: 'More about waiting messages',
              onSelected: (_) => unawaited(_deleteAll(context, queue)),
              itemBuilder: (_) => const [PopupMenuItem(value: 'delete', child: Text('Delete all'))],
            ),
          ]),
        );
      },
    );
  }
}

/// A small clock on a bot or chat that has messages waiting.
class WaitingClock extends StatelessWidget {
  const WaitingClock({super.key});

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(right: 6),
        child: Icon(Icons.schedule, size: 16, color: warningColor(context), semanticLabel: 'Messages waiting to be sent'),
      );
}

/// "Retry queued messages in the background": Off, every 15 min, hourly
/// (the default) or every 6 hours.
class BackgroundRetrySetting extends ConsumerWidget {
  const BackgroundRetrySetting({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final now = ref.watch(backgroundRetryProvider);
    return Padding(
      padding: const EdgeInsets.only(top: 32),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Offline', style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 4),
        const Text('A message sent while the server cannot be reached waits on this phone and is sent when the '
            'server answers again: at once while the app is open, and in the background as chosen here.'),
        const SizedBox(height: 8),
        const Text('Retry queued messages in the background'),
        const SizedBox(height: 4),
        Wrap(spacing: 6, children: [
          for (final v in BackgroundRetry.values)
            ChoiceChip(
              label: Text(v.label),
              selected: v == now,
              onSelected: (_) => unawaited(ref.read(backgroundRetryProvider.notifier).set(v)),
            ),
        ]),
        const SizedBox(height: 4),
        Text('Android may delay background work to save battery, so a retry can come later than chosen.',
            style: Theme.of(context).textTheme.bodySmall),
      ]),
    );
  }
}
