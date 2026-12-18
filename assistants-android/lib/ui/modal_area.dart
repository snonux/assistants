import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'modal_binding.dart';

/// A full-screen text field (persona, memory file) with the "Editor
/// keys" setting: the mode indicator above it while Vi or Helix keys are
/// in use. Enter in normal mode does nothing here; Save is the button.
class ModalArea extends ConsumerWidget {
  const ModalArea({super.key, required this.controller, required this.field});

  final TextEditingController controller;
  final Widget field;

  @override
  Widget build(BuildContext context, WidgetRef ref) => ModalBinding(
        controller: controller,
        keySet: ref.watch(editorKeysProvider),
        builder: (context, indicator) => Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (indicator != null) Padding(padding: const EdgeInsets.only(bottom: 4), child: indicator),
          Expanded(child: field),
        ]),
      );
}
