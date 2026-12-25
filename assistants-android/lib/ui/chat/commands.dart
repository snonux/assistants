/// The slash commands the app runs itself: finding one, reading a
/// typed line, and saying why the server cannot serve one. The list is
/// command_table.dart, the same names as in the web UI and the
/// terminal client.
library;

import '../../chat/help_search.dart';
import '../../models/server_info.dart';
import 'command_table.dart';

export 'command_table.dart';

/// The command called [name], by its name or one of its other names.
AppCommand? findAppCommand(String name) {
  final n = name.toLowerCase();
  for (final c in appCommands) {
    if (c.name == n || c.aliases.contains(n)) return c;
  }
  return null;
}

/// A typed line as a command of the app and what follows it; null for
/// anything else (a message, or a command of the bot's).
({AppCommand command, String arg})? parseAppCommand(String text) {
  final m = RegExp(r'^/([a-zA-Z]+)(?:\s+([\s\S]*))?$').firstMatch(text.trim());
  final c = m == null ? null : findAppCommand(m.group(1)!);
  return c == null ? null : (command: c, arg: (m!.group(2) ?? '').trim());
}

/// The release an API level came with, for "it needs …".
const _releases = {2: '0.4.0', 3: '0.4.1', 4: '0.4.2', 5: '0.5.0', 6: '0.5.0'};

/// Why the server cannot serve [c], empty when it can. Such a command
/// is still listed, with this sentence: one that silently is not there
/// looks like a typo. Without [info] (not loaded yet) nothing is held
/// against the server.
String commandUnavailable(AppCommand c, ServerInfo? info) {
  if (info == null) return '';
  if (info.api < c.level) return tooOldFor(_releases[c.level] ?? 'a newer version');
  // The server's own sentence for a browser it does not have.
  if (c.feature == 'browser') return info.noBrowser;
  if (c.feature == 'vault') return info.noVault;
  if (c.feature == 'group' && !info.groupChat) return 'This server has no group chat.';
  if (c.feature == 'branches' && !info.branchTree) return 'This server is too old for the tree of branches.';
  if (c.feature == 'shares' && !info.shares) return 'Public links are switched off on this server.';
  if (c.feature == 'temporary' && !info.temporary) {
    return info.temporaryReason.isEmpty ? 'The server makes no temporary chats right now.' : info.temporaryReason;
  }
  return '';
}

/// One row of the list of all commands (/help).
class HelpEntry {
  const HelpEntry(this.command, this.unavailable);
  final AppCommand command;

  /// Why it cannot be used on this server; empty when it can.
  final String unavailable;
}

/// The commands that [word] finds in their names or their line, best
/// first (chat/help_search.dart); all of them in the list's order for an
/// empty one.
List<HelpEntry> helpEntries(String word, ServerInfo? info) => [
      for (final c in searchHelp(appCommands, word, (c) => ('${c.usage} ${c.aliases.join(' ')}', c.does)))
        HelpEntry(c, commandUnavailable(c, info)),
    ];
