import 'dart:async';

import 'package:clock/clock.dart';
import 'package:flutter/material.dart';

import '../../chat/chat_session.dart';
import '../../chat/phase.dart';

/// Elapsed time shows only once a phase lasts this long: a quick answer
/// should not tick.
const elapsedAfter = Duration(seconds: 3);

/// Under the pending answer: what is happening, how long it takes, and
/// Stop, from the moment a message is sent until the run ends.
class StatusLine extends StatefulWidget {
  const StatusLine({super.key, required this.session, required this.botName, required this.onStop});
  final ChatSession session;
  final String botName;
  final VoidCallback onStop;

  @override
  State<StatusLine> createState() => _StatusLineState();
}

class _StatusLineState extends State<StatusLine> {
  Timer? _tick;

  @override
  void dispose() {
    _tick?.cancel();
    super.dispose();
  }

  /// Ticks once a second while busy, for the elapsed time.
  void _keepTicking(bool busy) {
    if (busy && _tick == null) {
      _tick = Timer.periodic(const Duration(seconds: 1), (_) => setState(() {}));
    } else if (!busy) {
      _tick?.cancel();
      _tick = null;
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.session;
    final busy = s.busy;
    _keepTicking(busy);
    if (!busy) return const SizedBox.shrink();
    final phase = s.phase;
    // What a tool says about its own progress is more exact than the
    // phase's words ("Searching source 3 of 25: …" for "Searching the
    // web…"); it stands while a tool runs and the server reports it.
    final reported = s.transcript.running ? s.transcript.toolStatus : '';
    final label = reported.isNotEmpty ? reported : phase.label(widget.botName);
    final elapsed = clock.now().difference(s.phaseSince);
    final time = elapsed >= elapsedAfter ? ' · ${elapsed.inSeconds} s' : '';
    final style = Theme.of(context).textTheme.bodySmall;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 0, 8, 0),
      child: Row(children: [
        if (phase.kind != PhaseKind.streaming)
          const SizedBox.square(dimension: 12, child: CircularProgressIndicator(strokeWidth: 2)),
        const SizedBox(width: 8),
        Expanded(
          child: Semantics(
            liveRegion: true,
            child: Text(label.isEmpty ? '' : '$label$time', style: style, maxLines: 1, overflow: TextOverflow.ellipsis),
          ),
        ),
        TextButton.icon(onPressed: widget.onStop, icon: const Icon(Icons.stop_circle_outlined), label: const Text('Stop')),
      ]),
    );
  }
}
