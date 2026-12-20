import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';

/// The lock in front of the chats cached on this phone. It is shown
/// only when the owner switched it on; the server still checks its own
/// password for every request once the app is open.
class BiometricGate extends ConsumerStatefulWidget {
  const BiometricGate({super.key, required this.onUnlocked, required this.child});
  final VoidCallback onUnlocked;
  final Widget child;

  @override
  ConsumerState<BiometricGate> createState() => _BiometricGateState();
}

enum _LockPage { ask, password, recover }

class _BiometricGateState extends ConsumerState<BiometricGate> {
  final _password = TextEditingController();
  bool _ready = false;
  bool _unlocked = false;
  _LockPage _page = _LockPage.ask;

  @override
  void initState() {
    super.initState();
    unawaited(_open());
  }

  @override
  void dispose() {
    _password.dispose();
    super.dispose();
  }

  Future<void> _open() async {
    final locked = ref.read(biometricLockProvider);
    final ok = !locked || await ref.read(biometricProvider).authenticate('Unlock your chats');
    if (mounted) {
      setState(() {
        _ready = true;
        _unlocked = ok;
      });
      if (ok) widget.onUnlocked();
    }
  }

  @override
  Widget build(BuildContext context) {
    final canPassword = (ref.watch(serverProvider)?.token ?? '').isNotEmpty;
    if (!_ready) {
      return const Scaffold(body: Center(child: CircularProgressIndicator()));
    }
    if (_unlocked) return widget.child;
    return Stack(children: [
      // Keep the navigator offscreen so the lock covers every route.
      Offstage(offstage: true, child: widget.child),
      Positioned.fill(child: Overlay.wrap(child: _lockScreen(canPassword))),
    ]);
  }

  Widget _lockScreen(bool canPassword) {
    final theme = Theme.of(context);
    final title = switch (_page) {
      _LockPage.ask => 'Unlock with your fingerprint',
      _LockPage.password => 'Server password',
      _LockPage.recover => 'Forget this server?',
    };
    return Scaffold(
      appBar: AppBar(title: const Text('Assistants')),
      body: Center(
        child: Padding(
          padding: const EdgeInsets.all(32),
          child: Column(mainAxisSize: MainAxisSize.min, children: [
            if (_page == _LockPage.ask) ...[              Icon(Icons.fingerprint, size: 64, color: theme.colorScheme.primary),
              const SizedBox(height: 16),
            ],
            Text(title, style: theme.textTheme.titleLarge, textAlign: TextAlign.center),
            const SizedBox(height: 8),
            if (_page == _LockPage.ask)
              const Text(
                'Your chats are kept on this phone so you can read and write them without a server. '
                'Confirm it is you to open them.',
                textAlign: TextAlign.center,
              ),
            if (_page == _LockPage.password) ...[                const Text('The password of the server, as a fallback for the phone\'s lock.'),
                const SizedBox(height: 12),
                TextField(
                  controller: _password,
                  obscureText: true,
                  autofocus: true,
                  decoration: const InputDecoration(labelText: 'Password'),
                  onSubmitted: (_) => unawaited(_unlockWithPassword()),
                ),
              ],
            if (_page == _LockPage.recover)
              const Text(
                'This removes the server address and password, the cached chats and the queued messages '
                'from this phone. You can set the server up again. Nothing on the server is deleted.',
                textAlign: TextAlign.center,
              ),
            const SizedBox(height: 24),
            if (_page == _LockPage.ask) ...[
              FilledButton(onPressed: () => unawaited(_retry()), child: const Text('Try again')),
              if (canPassword)
                TextButton(
                    onPressed: () => setState(() => _page = _LockPage.password),
                    child: const Text('Use the server password')),
              // A phone whose keystore cannot be read, or whose lock was
              // removed, must not become a brick with chats on it.
              TextButton(
                  onPressed: () => setState(() => _page = _LockPage.recover),
                  child: const Text('Forget this server')),
            ],
            if (_page == _LockPage.password) ...[
              FilledButton(onPressed: () => unawaited(_unlockWithPassword()), child: const Text('Unlock')),
              TextButton(onPressed: () => setState(() => _page = _LockPage.ask), child: const Text('Back')),
            ],
            if (_page == _LockPage.recover) ...[
              FilledButton(onPressed: () => unawaited(_recover()), child: const Text('Forget')),
              TextButton(onPressed: () => setState(() => _page = _LockPage.ask), child: const Text('Cancel')),
            ],
          ]),
        ),
      ),
    );
  }

  /// The way back in when the phone's lock is gone or refuses: the
  /// password of the server is already on this phone (its keystore),
  /// so typing it is a local check. It never replaces the server's own
  /// authentication when the app is online.
  Future<void> _unlockWithPassword() async {
    final token = ref.read(serverProvider)?.token ?? '';
    if (_password.text == token && token.isNotEmpty) {
      setState(() => _unlocked = true);
      widget.onUnlocked();
      return;
    }
    ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Wrong password.')));
  }

  /// The last way out: forget the server and its password, the cached
  /// chats and the queue, and set the app up again. It erases what is
  /// on this phone only; the server is untouched.
  Future<void> _recover() async {
    await ref.read(serverProvider.notifier).forget();
    if (mounted) setState(() => _unlocked = true);
  }

  Future<void> _retry() async {
    setState(() {
      _ready = false;
      _page = _LockPage.ask;
    });
    await _open();
  }
}
