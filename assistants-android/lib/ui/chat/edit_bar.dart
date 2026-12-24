import 'package:flutter/material.dart';

import '../../chat/message_edit.dart';

/// The line over the message box while one of the person's messages is
/// picked or edited: what is going on, the way to the message before or
/// after it, and the way out. Nothing without an edit.
class EditBar extends StatelessWidget {
  const EditBar(this.edit, {super.key});
  final MessageEdit edit;

  @override
  Widget build(BuildContext context) {
    if (!edit.active) return const SizedBox.shrink();
    final theme = Theme.of(context);
    final (at, all) = edit.place;
    final title = edit.picking ? 'Edit your message $at of $all?' : 'Editing a sent message';
    return Material(
      color: theme.colorScheme.surfaceContainerHigh,
      child: Padding(
        padding: const EdgeInsets.only(left: 12),
        child: Row(children: [
          Icon(Icons.edit_outlined, size: 18, color: theme.colorScheme.primary),
          const SizedBox(width: 8),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: [
              Text(title, style: theme.textTheme.labelLarge),
              if (edit.editing) Text('Goes on in a branch; this chat stays', style: theme.textTheme.bodySmall),
            ]),
          ),
          if (edit.canStep(-1) || edit.canStep(1)) ...[
            _button('Earlier message', Icons.keyboard_arrow_up, edit.canStep(-1) ? () => edit.step(-1) : null),
            _button('Later message', Icons.keyboard_arrow_down, edit.canStep(1) ? () => edit.step(1) : null),
          ],
          if (edit.picking) _button('Edit this message', Icons.check, () => edit.begin(edit.current!)),
          _button('Cancel edit', Icons.close, edit.end),
        ]),
      ),
    );
  }

  Widget _button(String tooltip, IconData icon, VoidCallback? onPressed) =>
      IconButton(tooltip: tooltip, icon: Icon(icon), onPressed: onPressed);
}
