/// Tool calls in words: rows like "Searched: weather in Sofia" and the
/// one-line summary of a turn ("Searched the web · read 2 pages").
library;

import '../models/json.dart';
import 'phase.dart';

/// One tool call as a row of the expanded summary.
String toolLabel(String name, Json args) {
  switch (name) {
    case 'web_search':
      return 'Searched: ${str(args, 'query')}';
    case 'web_fetch':
      return 'Read ${shortUrl(str(args, 'url'))}';
    case 'bash':
      return 'Ran `${_firstLine(str(args, 'command'))}`';
    case 'read':
      return 'Read ${str(args, 'path')}';
    case 'write':
    case 'edit':
      final path = str(args, 'path');
      if (isMemoryPath(path)) return 'Remembered → ${_memoryFile(path)}';
      return '${name == 'write' ? 'Wrote' : 'Edited'} $path';
    case 'grep':
      return 'Searched files for ${str(args, 'pattern')}';
    case 'find':
      return 'Looked for ${str(args, 'pattern', str(args, 'path'))}';
    case 'ls':
      return 'Listed ${str(args, 'path', '.')}';
  }
  return 'Used $name';
}

/// "host/path" of a URL, without scheme, query or trailing slash.
String shortUrl(String url) {
  final uri = Uri.tryParse(url);
  if (uri == null || uri.host.isEmpty) return url;
  final path = uri.path == '/' ? '' : uri.path;
  return '${uri.host}$path';
}

String _firstLine(String command) {
  final line = command.trim().split('\n').first;
  return line.length > 80 ? '${line.substring(0, 79)}…' : line;
}

/// The memory file's name relative to the bot's directory.
String _memoryFile(String path) {
  final p = path.replaceAll('\\', '/');
  final i = p.lastIndexOf('memory/');
  if (p.endsWith('MEMORY.md')) return 'MEMORY.md';
  return i >= 0 ? p.substring(i) : p;
}

/// The collapsed line of a turn's tool calls, by kind, in the order the
/// kinds first appear: "Searched the web · read 2 pages".
String toolSummary(List<(String, Json)> calls, {int failed = 0}) {
  final counts = <String, int>{};
  for (final (name, args) in calls) {
    final kind = _kind(name, args);
    counts[kind] = (counts[kind] ?? 0) + 1;
  }
  final parts = [for (final e in counts.entries) _phrase(e.key, e.value)];
  if (failed > 0) parts.add('$failed failed');
  final line = parts.join(' · ');
  return line.isEmpty ? line : line[0].toUpperCase() + line.substring(1);
}

String _kind(String name, Json args) {
  if ((name == 'write' || name == 'edit') && isMemoryPath(str(args, 'path'))) return 'memory';
  if (name == 'write' || name == 'edit') return 'edit';
  if (name == 'grep' || name == 'find' || name == 'ls') return 'read';
  return name;
}

String _phrase(String kind, int n) {
  String plural(String one, String many) => n == 1 ? '1 $one' : '$n $many';
  switch (kind) {
    case 'web_search':
      return n == 1 ? 'searched the web' : 'searched the web $n times';
    case 'web_fetch':
      return 'read ${plural('page', 'pages')}';
    case 'bash':
      return 'ran ${plural('command', 'commands')}';
    case 'read':
      return 'looked at ${plural('file', 'files')}';
    case 'edit':
      return 'changed ${plural('file', 'files')}';
    case 'memory':
      return 'updated memory';
  }
  return n == 1 ? 'used $kind' : 'used $kind $n times';
}
