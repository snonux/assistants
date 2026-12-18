/// The chat screen's smaller pieces: the connection banner, the draft's
/// hint, the vision warning, message actions and the attach menu.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/chat_session.dart';
import '../../chat/composer_controller.dart';
import '../../chat/messages.dart';
import '../../models/catalog.dart';
import '../../platform/pickers.dart';
import '../../state/providers.dart';
import '../format.dart';
import 'transcript_list.dart';

/// A thin line while the stream is down; nothing while it is up.
class LinkBanner extends StatelessWidget {
  const LinkBanner(this.session, {super.key});
  final ChatSession session;

  @override
  Widget build(BuildContext context) {
    final stop = session.stopPending ? ' Stopping as soon as the link is back.' : '';
    final text = switch (session.link) {
      LinkState.reconnecting => 'Reconnecting… ${session.error ?? ''}$stop'.trim(),
      LinkState.gone => session.error ?? 'This chat was deleted.',
      _ => '',
    };
    if (text.isEmpty) return const SizedBox.shrink();
    return Container(
      width: double.infinity,
      color: Theme.of(context).colorScheme.surfaceContainerHighest,
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
      child: Text(text, style: Theme.of(context).textTheme.bodySmall),
    );
  }
}

/// A first message to start from, as the web UI offers them
/// (web/src/chatview.ts).
class Starter {
  const Starter(this.label, this.text, {this.photo = false});
  final String label;

  /// What goes into the composer; a command ends in a space, to be
  /// completed.
  final String text;

  /// Opens the camera too.
  final bool photo;
}

const starters = [
  Starter('What can you do?', 'What can you do?'),
  Starter('Remember something', '/remember '),
  Starter('Research a question', '/research '),
  Starter('Calories of a meal', '/nutrition ', photo: true),
];

/// An empty new chat: a greeting, the starters, and the camera.
class DraftHint extends StatelessWidget {
  const DraftHint({super.key, required this.botName, required this.onCamera, required this.onStarter});
  final String botName;
  final VoidCallback onCamera;
  final void Function(Starter) onStarter;

  @override
  Widget build(BuildContext context) => Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(32),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Text('Hi, I\'m $botName.', style: Theme.of(context).textTheme.titleLarge, textAlign: TextAlign.center),
            const SizedBox(height: 8),
            const Text('Ask me something, send me a photo or a file, or tell me what to remember.',
                textAlign: TextAlign.center),
            const SizedBox(height: 12),
            Wrap(alignment: WrapAlignment.center, spacing: 8, runSpacing: 4, children: [
              for (final s in starters) ActionChip(label: Text(s.label), onPressed: () => onStarter(s)),
            ]),
            const SizedBox(height: 8),
            OutlinedButton.icon(
                onPressed: onCamera, icon: const Icon(Icons.photo_camera_outlined), label: const Text('Take a photo')),
          ]),
        ),
      );
}

/// Amber, when an image is attached but the chat's model cannot see:
/// one tap switches the chat to the first model that can.
class VisionWarning extends StatelessWidget {
  const VisionWarning({
    super.key,
    required this.composer,
    required this.models,
    required this.modelId,
    required this.onSwitch,
  });

  final ComposerController composer;
  final List<ModelInfo> models;
  final String modelId;
  final void Function(ModelInfo) onSwitch;

  @override
  Widget build(BuildContext context) {
    final current = findModel(models, modelId);
    if (!composer.hasImage || current == null || current.vision) return const SizedBox.shrink();
    // Not a simulated one: those are slow on purpose, nobody wants to be
    // switched to one by a single tap.
    final better = models.where((m) => m.vision && m.available && !m.simulated).firstOrNull;
    final amber = warningColor(context);
    return Container(
      margin: const EdgeInsets.fromLTRB(8, 4, 8, 0),
      padding: const EdgeInsets.fromLTRB(12, 6, 4, 0),
      decoration: BoxDecoration(border: Border.all(color: amber), borderRadius: BorderRadius.circular(8)),
      // The button under the text: model names are long.
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Row(children: [
          Icon(Icons.visibility_off_outlined, color: amber, size: 18),
          const SizedBox(width: 8),
          Expanded(child: Text('${current.label} cannot see images.', style: TextStyle(color: amber))),
        ]),
        if (better != null)
          Align(
            alignment: Alignment.centerRight,
            child: TextButton(onPressed: () => onSwitch(better), child: Text('Use ${better.label}')),
          )
        else
          const SizedBox(height: 6),
      ]),
    );
  }
}

/// Long-press on a message: Copy, Share, Retry.
void showMessageActions(BuildContext context, WidgetRef ref, MessageAction a, {required void Function(Msg) onRetry}) {
  final share = ref.read(shareProvider);
  unawaited(showModalBottomSheet<void>(
    context: context,
    builder: (sheet) => SafeArea(
      child: Column(mainAxisSize: MainAxisSize.min, children: [
        ListTile(
          leading: const Icon(Icons.copy),
          title: const Text('Copy'),
          onTap: () {
            unawaited(Clipboard.setData(ClipboardData(text: a.text)));
            Navigator.pop(sheet);
          },
        ),
        ListTile(
          leading: const Icon(Icons.share_outlined),
          title: const Text('Share'),
          onTap: () {
            Navigator.pop(sheet);
            unawaited(share.shareText(a.text));
          },
        ),
        if (a.retry != null)
          ListTile(
            leading: const Icon(Icons.refresh),
            title: const Text('Retry'),
            onTap: () {
              Navigator.pop(sheet);
              onRetry(a.retry!);
            },
          ),
      ]),
    ),
  ));
}

/// The attach menu: any file, or pictures from the gallery.
Future<List<PickedFile>> pickAttachments(BuildContext context, AttachmentPicker picker) async {
  final choice = await showModalBottomSheet<String>(
    context: context,
    builder: (sheet) => SafeArea(
      child: Column(mainAxisSize: MainAxisSize.min, children: [
        ListTile(
            leading: const Icon(Icons.photo_library_outlined),
            title: const Text('Pictures'),
            onTap: () => Navigator.pop(sheet, 'gallery')),
        ListTile(
            leading: const Icon(Icons.description_outlined),
            title: const Text('Files'),
            onTap: () => Navigator.pop(sheet, 'files')),
      ]),
    ),
  );
  return switch (choice) {
    'gallery' => picker.gallery(),
    'files' => picker.files(),
    _ => Future.value(const <PickedFile>[]),
  };
}
