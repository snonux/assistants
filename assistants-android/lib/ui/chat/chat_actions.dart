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
import '../../chat/svg.dart';
import '../../models/catalog.dart';
import '../../net/api.dart';
import '../../platform/pickers.dart';
import '../../state/providers.dart';
import '../auth_image.dart' show errorText;
import '../file_viewer.dart';
import '../format.dart';
import 'svg_block.dart';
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

/// "Research in depth": many sources, a report as a file, many minutes
/// (docs/API.md, "Deep research"). Offered beside the others on a
/// level 3 server, for a bot with web access.
const deepResearchStarter = Starter('Research in depth', '/deepresearch ');

/// An empty new chat: a greeting, the starters, and the camera.
class DraftHint extends StatelessWidget {
  const DraftHint(
      {super.key,
      required this.botName,
      this.botRole = '',
      required this.onCamera,
      required this.onStarter,
      this.deepResearch = false});
  final String botName;

  /// The bot's role, named in the greeting as the web UI does ("Hi, I'm
  /// Dr. Lagos, your Nutritionist."); empty for a bot without one.
  final String botRole;

  String get _greeting => botRole.trim().isEmpty ? 'Hi, I\'m $botName.' : 'Hi, I\'m $botName, your ${botRole.trim()}.';
  final VoidCallback onCamera;
  final void Function(Starter) onStarter;

  /// Offers [deepResearchStarter] too.
  final bool deepResearch;

  @override
  Widget build(BuildContext context) => Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(32),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Text(_greeting, style: Theme.of(context).textTheme.titleLarge, textAlign: TextAlign.center),
            const SizedBox(height: 8),
            const Text('Ask me something, send me a photo or a file, or tell me what to remember.',
                textAlign: TextAlign.center),
            const SizedBox(height: 12),
            Wrap(alignment: WrapAlignment.center, spacing: 8, runSpacing: 4, children: [
              for (final s in [...starters, if (deepResearch) deepResearchStarter])
                ActionChip(label: Text(s.label), onPressed: () => onStarter(s)),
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

/// What the message sheet can do beyond copying; null hides the entry
/// (an older server, a draft, a conversation kept from before).
class MessageHandlers {
  const MessageHandlers({required this.onRetry, this.onDelete, this.onEdit, this.onAskAgain, this.onShareLink, this.subject = ''});

  /// Sends the question again at the end of the chat.
  final void Function(Msg) onRetry;
  final void Function(List<String>)? onDelete;

  /// "Edit": takes the user's message into the message box.
  final void Function(Msg)? onEdit;

  /// "Ask again" on an older answer: branches at its question and sends
  /// it again.
  final void Function(Msg)? onAskAgain;

  /// "Share as link…": the answer with its question.
  final void Function(Msg question)? onShareLink;

  /// The chat's name: the subject of what is shared.
  final String subject;
}

/// Long-press on a message: Copy, Share, and what fits it: Read aloud,
/// Share picture and Share as link for an answer, Edit for one's own
/// message, Retry or Ask again.
void showMessageActions(BuildContext context, WidgetRef ref, MessageAction a, MessageHandlers h) {
  final share = ref.read(shareProvider);
  final reader = ref.read(readerProvider);
  final speaks = a.isAnswer && a.text.trim().isNotEmpty && (ref.read(ttsAvailableProvider).value ?? false);
  final question = a.retry;
  final pictures = a.isAnswer && (svgPictures(a.text).isNotEmpty || (a.images.isNotEmpty && ref.read(level2Provider)));
  ListTile item(BuildContext sheet, IconData icon, String title, VoidCallback run) => ListTile(
        leading: Icon(icon),
        title: Text(title),
        onTap: () {
          Navigator.pop(sheet);
          run();
        },
      );
  unawaited(showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    builder: (sheet) => SafeArea(
      child: SingleChildScrollView(
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          if (h.onDelete != null && a.entries.isNotEmpty && !a.live)
            item(sheet, Icons.delete_outline, 'Delete message', () => h.onDelete!(a.entries)),
          item(sheet, Icons.copy, 'Copy', () => unawaited(Clipboard.setData(ClipboardData(text: a.text)))),
          item(sheet, Icons.share_outlined, 'Share', () => unawaited(share.shareText(a.text, subject: h.subject))),
          if (pictures)
            item(sheet, Icons.image_outlined, 'Share picture', () => unawaited(sharePicture(context, ref, a, h.subject))),
          if (speaks)
            item(sheet, Icons.volume_up_outlined, reader.isSpeaking(a.readKey!) ? 'Stop reading' : 'Read aloud',
                () => reader.toggle(a.readKey!, a.text)),
          if (a.isAnswer && !a.live && question != null && h.onShareLink != null)
            item(sheet, Icons.link, 'Share as link…', () => h.onShareLink!(question)),
          if (a.own && question != null && h.onEdit != null)
            item(sheet, Icons.edit_outlined, 'Edit', () => h.onEdit!(question)),
          if (question != null && a.older && a.isAnswer && h.onAskAgain != null)
            item(sheet, Icons.refresh, 'Ask again', () => h.onAskAgain!(question))
          else if (question != null)
            item(sheet, Icons.refresh, 'Retry', () => h.onRetry(question)),
        ]),
      ),
    ),
  ));
}

/// Shares an answer's picture as a file: its first SVG as a PNG, else
/// the first picture a tool made. (Each SVG has its own "Share PNG"
/// under it for the others.)
Future<void> sharePicture(BuildContext context, WidgetRef ref, MessageAction a, String subject) async {
  final messenger = ScaffoldMessenger.of(context);
  final channel = ref.read(shareProvider), api = ref.read(apiProvider);
  final svgs = svgPictures(a.text);
  try {
    if (svgs.isNotEmpty) {
      final png = await ref.read(svgRasterizerProvider)(svgs.first);
      return await shareBytes(channel, messenger, '${svgName(svgs.first)}.png', png, 'image/png', subject: subject);
    }
    if (a.images.isEmpty || api == null) return;
    final image = a.images.first;
    final bytes = Uint8List.fromList(await api.bytes(ApiClient.filesPath, query: ApiClient.inlineImage(image.path)));
    await shareBytes(channel, messenger, image.name, bytes, mimeOf(image.name, bytes), subject: subject);
  } on Object catch (e) {
    messenger.showSnackBar(SnackBar(content: Text('The picture could not be shared (${errorText(e)})')));
  }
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
