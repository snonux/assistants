/// Tool calls in words, the same words as the web UI
/// (web/src/transcript.ts): a row like "Searched the web  weather in
/// Sofia" and the one-line summary of a turn ("Searched the web · read 2
/// pages").
library;

import '../models/json.dart';

/// How one tool call reads to a person.
class ToolLabel {
  const ToolLabel(this.verb, this.detail, this.group, {this.url = '', this.host = '', this.memory = ''});

  /// "Searched the web".
  final String verb;

  /// The query, the path, the command.
  final String detail;

  /// For the one-line summary of a turn.
  final String group;

  /// web_fetch: the address, and its site; [host] is empty when the
  /// address is not a web address (the model chose it), and then
  /// nothing links to it.
  final String url;
  final String host;

  /// The memory file written ("MEMORY.md", "family.md"), else empty.
  final String memory;
}

final _botsCommand = RegExp(r'^\s*assistants\s+bots\s+(list|memory|search|show)\b\s*(.*)$', dotAll: true);

ToolLabel toolLabel(String name, Json args) {
  final path = str(args, 'path', str(args, 'file_path'));
  switch (name) {
    case 'local_read':
    case 'local_write':
    case 'local_edit':
    case 'local_list':
    case 'local_search':
      return ToolLabel('Laptop ${name.substring(6)}', path, 'file');
    case 'web_search':
      return ToolLabel('Searched the web', str(args, 'query'), 'search');
    case 'web_fetch':
      final url = str(args, 'url');
      return ToolLabel('Read', shortUrl(url), 'page', url: url, host: urlHost(url));
    case 'generate_image':
      return ToolLabel('Made a picture', str(args, 'prompt'), 'picture');
    case 'browser':
      return ToolLabel('Browser', browserStep(args), 'browser');
    case 'research_note':
      // The bot's own note on the page it just read (/deepresearch).
      return ToolLabel('Took a note', str(args, 'text'), 'note');
    case 'bash':
      final command = str(args, 'command');
      final bots = _botsCommand.firstMatch(command);
      if (bots != null) return ToolLabel('Asked the other bots', '${bots.group(1)} ${bots.group(2)}'.trim(), 'bots');
      return ToolLabel('Ran', command, 'command');
    case 'read':
      return ToolLabel('Read', path, 'file');
    case 'write':
    case 'edit':
      final memory = memoryFile(path);
      if (memory.isNotEmpty) return ToolLabel('Remembered', memory, 'memory', memory: memory);
      return ToolLabel(name == 'write' ? 'Wrote' : 'Edited', path, 'file');
    case 'grep':
    case 'find':
    case 'ls':
      final pattern = str(args, 'pattern');
      return ToolLabel('Looked through files', pattern.isEmpty ? path : pattern, 'file');
  }
  return ToolLabel(name, '', 'other');
}

/// One step of the `browser` tool at a glance: "open example.org/news",
/// "fill 3 fields", "click 'Sign in'". The arguments are the model's:
/// anything it wrote is cut to one short line.
String browserStep(Json args) {
  String short(Object? v) {
    final s = '${v ?? ''}'.replaceAll(RegExp(r'\s+'), ' ').trim();
    return s.length > 60 ? '${s.substring(0, 59)}…' : s;
  }

  // An element is named by its label, or by its number in the list.
  String ref(Object? v) => v is num || int.tryParse('${v ?? ''}'.trim()) != null ? short(v) : "'${short(v)}'";
  final target = args['ref'];
  switch (str(args, 'action').trim().toLowerCase()) {
    case 'open':
      return 'open ${short(shortUrl(str(args, 'url')))}'.trim();
    case 'read':
      return 'read the page';
    case 'outline':
      return 'list the elements';
    case 'find':
      return "find '${short(args['text'])}'";
    case 'click':
      return target == null ? 'click' : 'click ${ref(target)}';
    case 'fill':
      final fields = args['fields'];
      if (fields is Map && fields.isNotEmpty) return 'fill ${fields.length} field${fields.length == 1 ? '' : 's'}';
      return target == null ? 'fill the form' : 'fill ${ref(target)}';
    case 'back':
      return 'go back';
    case 'screenshot':
      return 'take a screenshot';
    case 'login':
      return "sign in with the saved login '${short(args['login'])}'";
  }
  return short(str(args, 'action'));
}

Uri? _web(String url) {
  final uri = Uri.tryParse(url);
  return uri != null && uri.host.isNotEmpty ? uri : null;
}

String _site(Uri uri) => uri.host.replaceFirst(RegExp(r'^www\.'), '') + (uri.hasPort ? ':${uri.port}' : '');

/// "host/path" of an address, without scheme and query; the text as it
/// is when it is no address.
String shortUrl(String url) {
  final uri = _web(url);
  if (uri == null) return url;
  return _site(uri) + (uri.path.length > 1 ? uri.path : '');
}

/// The site of a web address, empty for anything else.
String urlHost(String url) {
  final uri = _web(url);
  return uri != null && (uri.scheme == 'http' || uri.scheme == 'https') ? _site(uri) : '';
}

/// The memory file a path names ("MEMORY.md", or "family.md" for
/// memory/family.md), or empty.
String memoryFile(String path) {
  final m = RegExp(r'(?:^|/)(MEMORY\.md|memory/[^/]+)$').firstMatch(path);
  return m == null ? '' : m.group(1)!.replaceFirst(RegExp(r'^memory/'), '');
}

/// What a turn's tools did, in one line.
String toolSummary(List<(String, Json)> calls) {
  final count = <String, int>{};
  for (final (name, args) in calls) {
    final g = toolLabel(name, args).group;
    count[g] = (count[g] ?? 0) + 1;
  }
  int n(String g) => count[g] ?? 0;
  String s(String g) => n(g) > 1 ? 's' : '';
  final parts = [
    if (n('search') > 0) n('search') > 1 ? 'Searched the web ${n('search')} times' : 'Searched the web',
    if (n('page') > 0) 'read ${n('page')} page${s('page')}',
    if (n('note') > 0) 'took ${n('note')} note${s('note')}',
    if (n('browser') > 0) n('browser') > 1 ? 'used the browser ${n('browser')} times' : 'used the browser',
    if (n('picture') > 0) n('picture') > 1 ? 'made ${n('picture')} pictures' : 'made a picture',
    if (n('memory') > 0) 'updated its memory',
    if (n('bots') > 0) 'asked the other bots',
    if (n('file') > 0) 'used ${n('file')} file${s('file')}',
    if (n('command') > 0) 'ran ${n('command')} command${s('command')}',
    if (n('other') > 0) 'used ${n('other')} tool${s('other')}',
  ];
  final line = parts.join(' · ');
  return line.isEmpty ? line : line[0].toUpperCase() + line.substring(1);
}
