/// The saved logins (docs/API.md, "Browser and vault"): what the
/// server tells of one. Passwords and setup keys are write-only.
library;

import 'bot.dart';
import 'json.dart';

class VaultEntry {
  const VaultEntry({
    required this.id,
    required this.label,
    this.origins = const [],
    this.username = '',
    this.notes = '',
    this.totp = false,
    this.updated,
  });

  final String id;
  final String label;

  /// The sites the login is for: `https://example.org`, matched exactly.
  final List<String> origins;
  final String username;
  final String notes;
  final bool totp;
  final DateTime? updated;

  factory VaultEntry.fromJson(Json j) => VaultEntry(
        id: str(j, 'id'),
        label: str(j, 'label'),
        origins: strings(j, 'origins'),
        username: str(j, 'username'),
        notes: str(j, 'notes'),
        totp: flag(j, 'totp'),
        updated: time(j, 'updated'),
      );
}

/// The server's bounds for an entry.
const vaultLabelLimit = 60;
const vaultOriginLimit = 5;

/// What is wrong with a typed site, in a sentence; empty when the
/// server will take it. Only what can be said without the server: the
/// scheme and that there is a host. The server has the last word (it
/// may allow `http` for a host of its own choosing) and its sentence
/// is shown when it refuses.
String originProblem(String typed) {
  final t = typed.trim();
  if (t.isEmpty) return 'Give the site\'s address, like https://example.org.';
  if (t.contains('*')) return 'No wildcards: give each site\'s own address.';
  final uri = Uri.tryParse(t);
  if (uri == null || uri.host.isEmpty || (uri.scheme != 'https' && uri.scheme != 'http')) {
    return 'A site is an address like https://example.org.';
  }
  return '';
}

/// The origins typed into the form's box: one per line (or separated
/// by commas or spaces), empty ones dropped.
List<String> splitOrigins(String typed) =>
    [for (final o in typed.split(RegExp(r'[\s,]+'))) if (o.trim().isNotEmpty) o.trim()];

/// "Delete the saved login Gazette? These bots lose it: A, B." The
/// question before a delete names who is affected: the server takes
/// the entry off every bot's list.
String vaultDeleteQuestion(VaultEntry e, List<Bot> bots) {
  final users = [for (final b in bots) if (b.vault.contains(e.id)) b.name];
  final who = users.isEmpty ? 'No bot uses it.' : 'These bots lose it: ${users.join(', ')}.';
  return 'Delete the saved login ${e.label}? $who';
}
