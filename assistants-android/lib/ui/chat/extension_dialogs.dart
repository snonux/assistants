/// An extension's questions (extension_ui_request select, confirm, input,
/// editor) as native dialogs.
library;

import 'package:flutter/material.dart';

import '../../chat/transcript.dart';

/// The user's answer; null from [showExtensionDialog] when the dialog was
/// closed from outside (another client answered it).
class DialogAnswer {
  const DialogAnswer({this.value, this.confirmed, this.cancelled = false});
  final String? value;
  final bool? confirmed;
  final bool cancelled;
}

const _cancel = DialogAnswer(cancelled: true);

Future<DialogAnswer?> showExtensionDialog(BuildContext context, DialogRequest r) => showDialog<DialogAnswer>(
      context: context,
      barrierDismissible: false,
      builder: (_) => switch (r.method) {
        'select' => _SelectDialog(r),
        'confirm' => _ConfirmDialog(r),
        _ => _TextDialog(r, multiline: r.method == 'editor'),
      },
    );

class _SelectDialog extends StatelessWidget {
  const _SelectDialog(this.r);
  final DialogRequest r;

  @override
  Widget build(BuildContext context) => SimpleDialog(
        title: Text(r.title.isEmpty ? 'Choose' : r.title),
        children: [
          for (final o in r.options)
            SimpleDialogOption(onPressed: () => Navigator.of(context).pop(DialogAnswer(value: o)), child: Text(o)),
          SimpleDialogOption(onPressed: () => Navigator.of(context).pop(_cancel), child: const Text('Cancel')),
        ],
      );
}

class _ConfirmDialog extends StatelessWidget {
  const _ConfirmDialog(this.r);
  final DialogRequest r;

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: Text(r.title.isEmpty ? 'Confirm' : r.title),
        content: r.message.isEmpty ? null : Text(r.message),
        actions: [
          TextButton(onPressed: () => Navigator.of(context).pop(const DialogAnswer(confirmed: false)), child: const Text('No')),
          FilledButton(onPressed: () => Navigator.of(context).pop(const DialogAnswer(confirmed: true)), child: const Text('Yes')),
        ],
      );
}

class _TextDialog extends StatefulWidget {
  const _TextDialog(this.r, {required this.multiline});
  final DialogRequest r;
  final bool multiline;

  @override
  State<_TextDialog> createState() => _TextDialogState();
}

class _TextDialogState extends State<_TextDialog> {
  late final _text = TextEditingController(text: widget.r.prefill);

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: Text(widget.r.title.isEmpty ? 'Answer' : widget.r.title),
        content: TextField(
          controller: _text,
          autofocus: true,
          minLines: widget.multiline ? 6 : 1,
          maxLines: widget.multiline ? 16 : 1,
          decoration: InputDecoration(hintText: widget.r.placeholder),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.of(context).pop(_cancel), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.of(context).pop(DialogAnswer(value: _text.text)), child: const Text('OK')),
        ],
      );
}
