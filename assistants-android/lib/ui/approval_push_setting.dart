import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'notify_setting.dart' show notifyRefused;

class ApprovalPushSetting extends ConsumerStatefulWidget {
  const ApprovalPushSetting({super.key});

  @override
  ConsumerState<ApprovalPushSetting> createState() => _ApprovalPushSettingState();
}

class _ApprovalPushSettingState extends ConsumerState<ApprovalPushSetting> {
  bool _busy = false;
  bool _refused = false;

  Future<void> _set(bool on) async {
    final api = ref.read(apiProvider);
    if (api == null) return;
    final push = ref.read(approvalPushProvider);
    setState(() {
      _busy = true;
      _refused = false;
    });
    try {
      if (!on) {
        await push.disable(api);
      } else if (await ref.read(notificationGateProvider).request()) {
        await push.enable(api);
      } else {
        _refused = true;
      }
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final push = ref.watch(approvalPushProvider);
    return ListenableBuilder(
      listenable: push,
      builder: (context, _) => Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Browser approval alerts'),
            subtitle: Text(
              push.registered
                  ? 'Push is registered on this device.'
                  : push.enabled
                  ? 'Waiting for the distributor to register this device.'
                  : 'Use a UnifiedPush distributor such as ntfy to get alerts while Assistants is closed.',
            ),
            value: push.enabled,
            onChanged: _busy ? null : _set,
          ),
          if (_refused || push.error != null)
            Text(_refused ? notifyRefused : push.error!, style: TextStyle(color: Theme.of(context).colorScheme.error)),
        ],
      ),
    );
  }
}
