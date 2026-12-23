/// Messages the user sent that the chat has not shown as its own yet.
library;

import 'dart:math';

import 'package:clock/clock.dart';

import '../models/catalog.dart';

enum SendState {
  /// On its way, or waiting for the connection; resent with the same
  /// client_id after a reconnect (the server acks a repeat, never runs it
  /// twice).
  sending,

  /// Acked "started": a run began with it.
  sent,

  /// Acked "queued": it waits behind the run in flight.
  queued,

  /// The server refused it; the bubble offers Retry.
  failed,
}

class Outgoing {
  Outgoing(this.text, {this.attachments = const [], this.followUp = false, String? clientId, DateTime? at})
      : clientId = clientId ?? newClientId(),
        at = at ?? clock.now();

  final String clientId;
  final String text;
  final List<Attachment> attachments;

  /// While a run is in flight: wait for its end instead of steering it
  /// (docs/API.md, "follow_up").
  final bool followUp;
  final DateTime at;
  SendState state = SendState.sending;

  /// Written to a connection at least once: the server may have it, so
  /// nobody else may answer it.
  bool transmitted = false;

  String error = '';

  Map<String, Object> toPrompt() => {
        'type': 'prompt',
        'client_id': clientId,
        'text': text,
        'attachments': [for (final a in attachments) a.id],
        'follow_up': followUp,
      };
}

/// A random UUID (version 4) for a prompt's client_id.
String newClientId() {
  final r = Random.secure();
  final b = List<int>.generate(16, (_) => r.nextInt(256));
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  final h = b.map((x) => x.toRadixString(16).padLeft(2, '0')).join();
  return '${h.substring(0, 8)}-${h.substring(8, 12)}-${h.substring(12, 16)}-${h.substring(16, 20)}-${h.substring(20)}';
}

/// The pending bubble a user message of the chat stands for. The server
/// echoes the sender's client_id in the event: that decides, and a
/// client_id that is not in the outbox is another client's message.
/// Without one (an older server) the text decides, and when a prompt
/// template changed it ("/nutrition" arrives expanded) the oldest started
/// one, then the oldest queued one.
Outgoing? matchArrived(List<Outgoing> outbox, String text, {String clientId = ''}) {
  if (clientId.isNotEmpty) {
    for (final o in outbox) {
      if (o.clientId == clientId) return o;
    }
    return null;
  }
  final t = text.trim();
  final live = outbox.where((o) => o.state != SendState.failed);
  for (final o in live) {
    if (o.text.trim() == t) return o;
  }
  for (final state in [SendState.sent, SendState.queued]) {
    for (final o in live) {
      if (o.state == state) return o;
    }
  }
  return null;
}
