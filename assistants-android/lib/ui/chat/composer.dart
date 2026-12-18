import 'package:flutter/material.dart';

import '../../chat/composer_controller.dart';
import '../../editing/modal.dart';
import '../modal_binding.dart';

/// The message field and its buttons. Never disabled: a message typed
/// while the bot answers is queued. The mic takes Send's place while
/// there is nothing to send, if the phone has a speech recogniser.
class Composer extends StatelessWidget {
  const Composer({
    super.key,
    required this.controller,
    required this.onSend,
    required this.onAttach,
    required this.onCamera,
    this.onMic,
    this.listening = false,
    this.keySet = EditorKeys.standard,
  });

  final ComposerController controller;
  final VoidCallback onSend;
  final VoidCallback onAttach;
  final VoidCallback onCamera;

  /// Null hides the mic (no recogniser on this phone).
  final VoidCallback? onMic;
  final bool listening;

  /// Vi or Helix keys with a hardware keyboard ("Editor keys").
  final EditorKeys keySet;

  @override
  Widget build(BuildContext context) {
    return SafeArea(
      top: false,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(4, 4, 4, 8),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            IconButton(tooltip: 'Attach a file or picture', icon: const Icon(Icons.attach_file), onPressed: onAttach),
            IconButton(tooltip: 'Take a photo', icon: const Icon(Icons.photo_camera_outlined), onPressed: onCamera),
            Expanded(
              child: ModalBinding(
                controller: controller.text,
                keySet: keySet,
                onSend: () {
                  if (!controller.isEmpty) onSend();
                },
                builder: (context, indicator) => Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (indicator != null)
                      Padding(padding: const EdgeInsets.only(left: 12, bottom: 2), child: indicator),
                    _field(),
                  ],
                ),
              ),
            ),
            _action(),
          ],
        ),
      ),
    );
  }

  /// A hardware Enter types a line break, as it always did; Send is the
  /// button (or Enter in the Vi/Helix normal mode).
  Widget _field() => TextField(
    controller: controller.text,
    minLines: 1,
    maxLines: 6,
    textCapitalization: TextCapitalization.sentences,
    keyboardType: TextInputType.multiline,
    decoration: InputDecoration(
      hintText: listening ? 'Listening…' : 'Message',
      border: const OutlineInputBorder(borderRadius: BorderRadius.all(Radius.circular(24))),
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
      isDense: true,
    ),
  );

  /// Send, or the mic when the composer is empty.
  Widget _action() {
    if (controller.isEmpty && onMic != null) {
      return IconButton(
        tooltip: listening ? 'Stop dictation' : 'Dictate',
        icon: Icon(listening ? Icons.mic_off : Icons.mic_none),
        onPressed: onMic,
      );
    }
    return IconButton(tooltip: 'Send', icon: const Icon(Icons.send), onPressed: controller.isEmpty ? null : onSend);
  }
}
