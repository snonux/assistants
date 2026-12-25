/// What the editors (a bot, its persona, a memory file, a skill, a
/// scheduled task, a saved login) share: leaving one with changes asks
/// first, and a picker opened from a form closes the keyboard.
library;

import 'dart:async';

import 'package:flutter/material.dart';

/// Asks before Back (the button, the arrow in the bar, the gesture)
/// throws away what was changed. Saving pops the route itself, which is
/// never held up.
class UnsavedGuard extends StatelessWidget {
  const UnsavedGuard({super.key, required this.changed, this.fields = const [], required this.child});

  /// Whether there is something to lose. Asked again when one of
  /// [fields] changes and when the editor is rebuilt.
  final bool Function() changed;

  /// The text fields of the editor, which do not rebuild it.
  final List<Listenable> fields;
  final Widget child;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
        listenable: Listenable.merge(fields),
        child: child,
        builder: (context, child) => PopScope(
          canPop: !changed(),
          onPopInvokedWithResult: (popped, _) {
            if (!popped) unawaited(_ask(context));
          },
          child: child!,
        ),
      );

  Future<void> _ask(BuildContext context) async {
    final nav = Navigator.of(context);
    final discard = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Discard your changes?'),
        content: const Text('They are not saved yet.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Discard')),
          FilledButton(onPressed: () => Navigator.pop(context, false), child: const Text('Keep editing')),
        ],
      ),
    );
    if (discard == true && nav.mounted) nav.pop();
  }
}

/// Takes the focus from the text field that has it. Called before a
/// form opens a picker: the field would get the focus back when the
/// picker closes, and the keyboard then covered half of the form and
/// moved it under the finger.
void closeKeyboard() => FocusManager.instance.primaryFocus?.unfocus();
