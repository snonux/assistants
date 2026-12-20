/// Settings → "Notifications": whether the app looks for new answers
/// while it is closed, how often, and whether a notification may show
/// the words of an answer.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../offline/background.dart';
import '../state/providers.dart';
import 'approval_push_setting.dart';

/// Said when the person (or the system, after two refusals) did not
/// give the permission: the setting is Off again, and this is why.
const notifyRefused = 'Notifications are not allowed for this app, so the check stays off. '
    'Allow them in Android\'s settings (Apps → Assistants → Notifications) and choose again.';

class NotifySetting extends ConsumerStatefulWidget {
  const NotifySetting({super.key});

  @override
  ConsumerState<NotifySetting> createState() => _NotifySettingState();
}

class _NotifySettingState extends ConsumerState<NotifySetting> {
  bool _refused = false;

  /// Switching it on asks for the permission (Android 13 and later).
  Future<void> _choose(BackgroundRetry value) async {
    final granted = await ref.read(notifySettingsProvider.notifier).setEvery(value);
    if (mounted) setState(() => _refused = !granted);
  }

  @override
  Widget build(BuildContext context) {
    final s = ref.watch(notifySettingsProvider);
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: 32),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Notifications', style: theme.textTheme.titleMedium),
        const SizedBox(height: 4),
        const Text('An answer that arrives while the app is closed (the result of a scheduled task, or an answer '
            'that finished after you left) can be announced with a notification, one per bot.'),
        const SizedBox(height: 8),
        const Text('Check for new answers in the background'),
        const SizedBox(height: 4),
        Wrap(spacing: 6, children: [
          for (final v in BackgroundRetry.values)
            ChoiceChip(label: Text(v.label), selected: v == s.every, onSelected: (_) => unawaited(_choose(v))),
        ]),
        const SizedBox(height: 4),
        Text(
            'The app asks the server at about this interval. Android may delay '
            'background work to save battery, so a notification can come later than chosen.',
            style: theme.textTheme.bodySmall),
        if (_refused)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(notifyRefused, style: TextStyle(color: theme.colorScheme.error)),
          ),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Show message text in notifications'),
          subtitle: const Text('Off: a notification only says which bot has how many new answers. '
              'On the lock screen the text is never shown.'),
          value: s.showText,
          onChanged: (v) => unawaited(ref.read(notifySettingsProvider.notifier).setShowText(v)),
        ),
        const ApprovalPushSetting(),
      ]),
    );
  }
}
