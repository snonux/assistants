import 'package:flutter/material.dart';

import '../models/bot.dart';
import 'modal_area.dart';
import 'unsaved_guard.dart';

/// The persona, full screen, with a x/8000 counter. Returns the text on
/// Done, null on back (asked first when it was changed).
Future<String?> editPersona(BuildContext context, String persona) =>
    Navigator.of(context)
        .push(MaterialPageRoute<String>(builder: (_) => PersonaEditor(persona: persona), fullscreenDialog: true));

class PersonaEditor extends StatefulWidget {
  const PersonaEditor({super.key, required this.persona});
  final String persona;

  @override
  State<PersonaEditor> createState() => _PersonaEditorState();
}

class _PersonaEditorState extends State<PersonaEditor> {
  late final _text = TextEditingController(text: widget.persona);

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      UnsavedGuard(changed: () => _text.text != widget.persona, fields: [_text], child: _scaffold(context));

  Widget _scaffold(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: const Text('Persona'),
      actions: [TextButton(onPressed: () => Navigator.of(context).pop(_text.text), child: const Text('Done'))],
    ),
    body: Padding(
      padding: const EdgeInsets.all(12),
      child: ModalArea(
        controller: _text,
        field: TextField(
          controller: _text,
          expands: true,
          maxLines: null,
          maxLength: personaLimit,
          textAlignVertical: TextAlignVertical.top,
          textCapitalization: TextCapitalization.sentences,
          decoration: const InputDecoration(
            border: OutlineInputBorder(),
            hintText: 'Who the bot is and how it answers, e.g. "You are Ada, a patient maths tutor…"',
          ),
        ),
      ),
    ),
  );
}
