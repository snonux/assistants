/// Which of the two kinds a chat is, saved or temporary, and the way to
/// the other: a line under the app bar of every chat. The icon a
/// temporary chat has in the bar did not say what the others are, nor
/// how to get from one to the other.
library;

import 'package:flutter/material.dart';

import 'temporary.dart';

/// The mark of a chat that is kept, beside [temporaryIcon].
const savedIcon = Icons.bookmark_outline;

/// Said after "Saved" left a temporary chat that lives.
const temporaryLeft = 'The temporary chat stays open until its time is up. “Temporary” goes back to it.';

class KindSwitch extends StatelessWidget {
  const KindSwitch({super.key, required this.temporary, required this.onSaved, required this.onTemporary, this.off = ''});

  /// What the chat on screen is.
  final bool temporary;
  final VoidCallback onSaved;
  final VoidCallback onTemporary;

  /// Why no temporary chat can be opened; empty when one can.
  final String off;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(12, 2, 12, 2),
        child: Row(children: [
          _half(context, 'Saved', savedIcon, chosen: !temporary, hint: 'Go to the saved chats of this bot', onTap: onSaved),
          const SizedBox(width: 8),
          _half(context, 'Temporary', temporaryIcon,
              chosen: temporary,
              hint: off.isEmpty ? 'Go to the temporary chat of this bot, or start one: it is not saved' : off,
              onTap: off.isEmpty ? onTemporary : null),
        ]),
      );

  /// One kind. The chosen one is filled and does nothing: it says what
  /// this chat is.
  Widget _half(BuildContext context, String name, IconData icon,
      {required bool chosen, required String hint, VoidCallback? onTap}) {
    final scheme = Theme.of(context).colorScheme;
    final color = chosen ? scheme.onSecondaryContainer : (onTap == null ? Theme.of(context).disabledColor : scheme.onSurfaceVariant);
    return Expanded(
      child: Semantics(
        button: true,
        selected: chosen,
        child: Tooltip(
          message: chosen ? 'This chat is ${name.toLowerCase()}' : hint,
          child: InkWell(
            key: ValueKey('kind-${name.toLowerCase()}'),
            borderRadius: BorderRadius.circular(20),
            onTap: chosen ? null : onTap,
            child: Container(
              constraints: const BoxConstraints(minHeight: 36),
              decoration: BoxDecoration(
                color: chosen ? scheme.secondaryContainer : null,
                border: Border.all(color: chosen ? Colors.transparent : scheme.outlineVariant),
                borderRadius: BorderRadius.circular(20),
              ),
              padding: const EdgeInsets.symmetric(horizontal: 8),
              child: Row(mainAxisAlignment: MainAxisAlignment.center, children: [
                Icon(icon, size: 16, color: color),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: Theme.of(context).textTheme.labelLarge?.copyWith(color: color)),
                ),
              ]),
            ),
          ),
        ),
      ),
    );
  }
}
