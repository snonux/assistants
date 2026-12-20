import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';

/// The lock in front of the chats cached on this phone. It is shown
/// only when the owner switched it on; the server still checks its own
/// password for every request once the app is open.
class BiometricGate extends ConsumerStatefulWidget {
  const BiometricGate({super.key, required this.child});
  final Widget child;

  @override
  ConsumerState<BiometricGate> createState() => _BiometricGateState();
}

class _BiometricGateState extends ConsumerState<BiometricGate> {
  bool _ready = false;
  bool _unlocked = false;

  @override
  void initState() {
    super.initState();
    unawaited(_open());
  }

  Future<void> _open() async {
    final locked = ref.read(biometricLockProvider);
    final ok = !locked || await ref.read(biometricProvider).authenticate('Unlock your chats');
    if (mounted) {
      setState(() {
        _ready = true;
        _unlocked = ok;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final canPassword = (ref.watch(serverProvider)?.token ?? '').isNotEmpty;
    if (!_ready) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    if (_unlocked) return widget.child;
    return Scaffold(
      appBar: AppBar(title: const Text('Assistants')),
      body: Center(
        child: Padding(
          padding: const EdgeInsets.all(32),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            Icon(Icons.fingerprint, size: 64, color: Theme.of(context).colorScheme.primary),
            const SizedBox(height: 16),
            Text('Unlock with your fingerprint', style: Theme.of(context).textTheme.titleLarge),
            const SizedBox(height: 8),
            const Text(
              'Your chats are kept on this phone so you can read and write them without a server. '
              'Confirm it is you to open them.',
              textAlign: TextAlign.center,
            ),
            const SizedBox(height: 24),
            FilledButton(onPressed: () => unawaited(_retry()), child: const Text('Try again')),
            if (canPassword)
              TextButton(onPressed: () => unawaited(_password()), child: const Text('Use the server password')),
          ]),
        ),
      ),
    );
  }

  /// The way back in when the phone's lock is gone or refuses: the
  /// password of the server is already on this phone (its keystore),
  /// so typing it is a local check. It never replaces the server's own
  /// authentication when the app is online.
  Future<void> _password() async {
    final token = ref.read(serverProvider)?.token ?? '';
    if (token.isEmpty) return;
    final controller = TextEditingController();
    final entered = await showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Server password'),
        content: TextField(
          controller: controller,
          obscureText: true,
          autofocus: true,
          decoration: const InputDecoration(labelText: 'Password'),
          onSubmitted: (v) => Navigator.pop(context, v),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, controller.text), child: const Text('Unlock')),
        ],
      ),
    );
    if (entered == token) {
      if (mounted) setState(() => _unlocked = true);
      return;
    }
    if (entered != null && mounted) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Wrong password.')));
    }
  }

  Future<void> _retry() async {
    setState(() => _ready = false);
    await _open();
  }
}
