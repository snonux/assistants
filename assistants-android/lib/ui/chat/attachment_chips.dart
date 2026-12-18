import 'package:flutter/material.dart';

import '../../chat/composer_controller.dart';
import '../format.dart';

/// The composer's attachments: thumbnail or icon, name, upload progress,
/// and a remove button. A failed upload says why and offers a retry.
class AttachmentChips extends StatelessWidget {
  const AttachmentChips({super.key, required this.controller, this.onEstimateCalories});
  final ComposerController controller;

  /// Shown as a quick action while a photo is attached.
  final VoidCallback? onEstimateCalories;

  @override
  Widget build(BuildContext context) {
    final items = controller.attachments;
    if (items.isEmpty) return const SizedBox.shrink();
    return SizedBox(
      height: 64,
      child: ListView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.symmetric(horizontal: 8),
        children: [
          if (controller.hasImage && onEstimateCalories != null)
            Padding(
              padding: const EdgeInsets.all(4),
              child: ActionChip(
                avatar: const Icon(Icons.restaurant_outlined, size: 18),
                label: const Text('Estimate calories'),
                onPressed: onEstimateCalories,
              ),
            ),
          for (final a in items) _chip(context, a),
        ],
      ),
    );
  }

  Widget _chip(BuildContext context, DraftAttachment a) {
    final theme = Theme.of(context);
    final status = a.failed
        ? a.error
        : a.done
            // A document without text (a scan): the bot gets no words from it.
            ? '${fileSize(a.file.bytes.length)}${a.uploaded!.extracted ? '' : ' (no text found)'}'
            : 'Uploading ${(a.progress * 100).round()} %';
    return Padding(
      key: a.key,
      padding: const EdgeInsets.all(4),
      child: InputChip(
        avatar: _thumb(a),
        label: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 140),
            child: Text(a.file.name, maxLines: 1, overflow: TextOverflow.ellipsis),
          ),
          Text(status,
              style: theme.textTheme.labelSmall?.copyWith(color: a.failed ? theme.colorScheme.error : null)),
        ]),
        onPressed: a.failed ? () => controller.retry(a) : null,
        deleteButtonTooltipMessage: 'Remove ${a.file.name}',
        onDeleted: () => controller.remove(a),
      ),
    );
  }

  Widget _thumb(DraftAttachment a) {
    if (a.isImage) {
      return ClipRRect(
        borderRadius: BorderRadius.circular(4),
        child: Image.memory(a.file.bytes, width: 28, height: 28, fit: BoxFit.cover,
            errorBuilder: (_, _, _) => const Icon(Icons.image_outlined)),
      );
    }
    if (!a.done && !a.failed) {
      return SizedBox.square(dimension: 18, child: CircularProgressIndicator(strokeWidth: 2, value: a.progress));
    }
    return const Icon(Icons.description_outlined);
  }
}
