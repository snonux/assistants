import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../net/api.dart';
import '../state/providers.dart';
import 'sync_screen.dart';

/// Inside the biometric gate, above every signed-in route.
class SyncWarning extends ConsumerStatefulWidget {
  const SyncWarning({required this.navigator, required this.child, super.key});
  final GlobalKey<NavigatorState> navigator;
  final Widget child;

  @override
  ConsumerState<SyncWarning> createState() => _SyncWarningState();
}

class _SyncWarningState extends ConsumerState<SyncWarning> {
  late final Timer timer;
  ApiClient? source;
  int count = 0;
  bool peer = false, loading = false, reviewing = false;

  @override
  void initState() {
    super.initState();
    timer = Timer.periodic(const Duration(seconds: 15), (_) {
      if (WidgetsBinding.instance.lifecycleState == AppLifecycleState.resumed) {
        unawaited(refresh());
      }
    });
  }

  @override
  void dispose() {
    timer.cancel();
    super.dispose();
  }

  Future<void> refresh() async {
    final api = ref.read(apiProvider);
    if (api == null || loading) return;
    loading = true;
    try {
      final info = await api.info();
      if (mounted && identical(api, ref.read(apiProvider))) {
        setState(() {
          source = api;
          count = info.syncConflicts ?? count;
          peer = info.syncPeer;
        });
      }
    } on ApiException {
      // An offline server has not confirmed that a conflict is resolved.
    } finally {
      loading = false;
    }
  }

  Future<void> review() async {
    if (reviewing) return;
    reviewing = true;
    await widget.navigator.currentState?.push(
      MaterialPageRoute<void>(builder: (_) => const SyncScreen()),
    );
    reviewing = false;
    if (mounted) await refresh();
  }

  @override
  Widget build(BuildContext context) {
    final api = ref.watch(apiProvider);
    final latest = ref.watch(infoProvider);
    if (!identical(api, source)) {
      source = api;
      // While the new server is asked, and when it does not answer, the
      // value is still what the old one said.
      final initial = latest.isLoading || latest.hasError ? null : latest.value;
      count = initial?.syncConflicts ?? 0;
      peer = initial?.syncPeer ?? false;
    }
    ref.listen(infoProvider, (_, next) {
      final info = next.value;
      if (info != null && !next.isLoading && !next.hasError) {
        setState(() {
          count = info.syncConflicts ?? count;
          peer = info.syncPeer;
        });
      }
    });
    final label = count == 1 ? '1 conflict' : '$count conflicts';
    return Column(
      children: [
        if (count > 0)
          Material(
            color: const Color(0xff991b1b),
            child: SafeArea(
              bottom: false,
              child: Semantics(
                liveRegion: true,
                child: InkWell(
                  onTap: review,
                  child: Padding(
                    padding: const EdgeInsets.all(12),
                    child: Row(
                      children: [
                        const Icon(Icons.warning_rounded, color: Colors.white),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Text(
                            'Sync paused for $label\n${peer ? 'Resolve on the coordinator' : 'Review now'}',
                            style: const TextStyle(
                              color: Colors.white,
                              fontSize: 17,
                              fontWeight: FontWeight.w800,
                            ),
                          ),
                        ),
                        const Icon(Icons.chevron_right, color: Colors.white),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        Expanded(child: widget.child),
      ],
    );
  }
}
