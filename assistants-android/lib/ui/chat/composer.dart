import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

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
    required this.onSendLater,
    required this.onAttach,
    required this.onCamera,
    this.onMic,
    this.onVoice,
    this.listening = false,
    this.keySet = EditorKeys.standard,
    this.onPickMessage,
    this.onKeyFirst,
  });

  final ComposerController controller;
  final VoidCallback onSend;

  /// "Send after this answer": the message waits for the end of the
  /// answer in flight instead of steering it (a long press on Send, or
  /// Alt+Enter on a hardware keyboard).
  final VoidCallback onSendLater;
  final VoidCallback onAttach;
  final VoidCallback onCamera;

  /// Null hides the mic (no recogniser on this phone).
  final VoidCallback? onMic;
  final VoidCallback? onVoice;
  final bool listening;

  /// The hardware Up arrow in the empty box: pick a sent message to edit
  /// (null: there is none, or the server cannot branch).
  final VoidCallback? onPickMessage;

  /// Hardware keys while one is being picked ([ModalBinding.onKeyFirst]).
  final bool Function(LogicalKeyboardKey key)? onKeyFirst;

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
                enterSends: true,
                onUpWhenEmpty: onPickMessage,
                onKeyFirst: onKeyFirst,
                onSend: ({bool followUp = false}) {
                  if (!controller.isEmpty) followUp ? onSendLater() : onSend();
                },
                builder: (context, indicator) => Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (indicator != null)
                      Padding(padding: const EdgeInsets.only(left: 12, bottom: 2), child: indicator),
                    _field(context),
                  ],
                ),
              ),
            ),
            _action(context),
            if (controller.isEmpty && onVoice != null)
              IconButton(tooltip: 'Start voice chat', icon: const Icon(Icons.record_voice_over_outlined), onPressed: onVoice),
          ],
        ),
      ),
    );
  }

  /// The on-screen keyboard's Enter types a line break and the button
  /// sends; a hardware Enter sends and Shift+Enter is the line break
  /// (see [ModalBinding.enterSends]).
  Widget _field(BuildContext context) => TextField(
    controller: controller.text,
    focusNode: controller.focus,
    minLines: 1,
    maxLines: 6,
    textCapitalization: TextCapitalization.sentences,
    keyboardType: TextInputType.multiline,
    // A very long paste becomes a file.
    inputFormatters: [LongPasteFormatter((text) => _longPaste(context, text))],
    // A picture pasted from the clipboard or sent by the keyboard (a
    // GIF, a screenshot) is attached.
    contentInsertionConfiguration: ContentInsertionConfiguration(
      allowedMimeTypes: const ['image/png', 'image/jpeg', 'image/gif', 'image/webp'],
      onContentInserted: controller.addInserted,
    ),
    decoration: InputDecoration(
      labelText: 'Message',
      hintText: listening ? 'Listening…' : null,
      border: const OutlineInputBorder(borderRadius: BorderRadius.all(Radius.circular(24))),
      contentPadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
      isDense: true,
    ),
  );

  /// Attaches a long paste as a file and says so. After the edit in
  /// progress: the formatter runs in the middle of it.
  void _longPaste(BuildContext context, String text) {
    final messenger = ScaffoldMessenger.of(context);
    scheduleMicrotask(() {
      controller.addPasted(text);
      messenger.showSnackBar(const SnackBar(content: Text(longPasteNotice)));
    });
  }

  /// Send, or the mic when the composer is empty.
  Widget _action(BuildContext context) {
    if (controller.isEmpty && onMic != null) {
      return IconButton(
        tooltip: listening ? 'Stop dictation' : 'Dictate',
        icon: Icon(listening ? Icons.mic_off : Icons.mic_none),
        onPressed: onMic,
      );
    }
    // The tooltip names the button but never pops up: a long press here
    // means "send later".
    return Tooltip(
      message: 'Send',
      triggerMode: TooltipTriggerMode.manual,
      child: Semantics(
        label: 'Send',
        button: true,
        enabled: !controller.isEmpty,
        onTap: controller.isEmpty ? null : onSend,
        child: GestureDetector(
          onLongPress: controller.isEmpty ? null : () => _sendMenu(context),
          child: IconButton(icon: const Icon(Icons.send), onPressed: controller.isEmpty ? null : onSend),
        ),
      ),
    );
  }

  void _sendMenu(BuildContext context) {
    showModalBottomSheet<void>(
      context: context,
      builder: (sheet) => SafeArea(
        child: ListTile(
          leading: const Icon(Icons.schedule_send_outlined),
          title: const Text('Send after this answer'),
          subtitle: const Text('It waits until the bot has finished, instead of being read after the current step.'),
          onTap: () {
            Navigator.pop(sheet);
            onSendLater();
          },
        ),
      ),
    );
  }
}
