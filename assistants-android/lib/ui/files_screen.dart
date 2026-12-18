import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'file_viewer.dart';

void openFiles(BuildContext context, Bot bot) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => FilesScreen(bot: bot))));

/// Folders first, then by name, as the web UI lists them.
List<FileEntry> sortedEntries(List<FileEntry> entries) => [...entries]..sort((a, b) {
    if (a.dir != b.dir) return a.dir ? -1 : 1;
    return a.name.compareTo(b.name);
  });

/// What a bot has written in the agent's home (memory, notes, research),
/// read-only: folders open, a file is shown or saved.
class FilesScreen extends ConsumerStatefulWidget {
  const FilesScreen({super.key, required this.bot});
  final Bot bot;

  @override
  ConsumerState<FilesScreen> createState() => _FilesScreenState();
}

class _FilesScreenState extends ConsumerState<FilesScreen> {
  late final String _root = 'bots/${widget.bot.id}';
  late String _path = _root;
  List<FileEntry>? _entries;
  String? _error;

  @override
  void initState() {
    super.initState();
    unawaited(_show(_root));
  }

  Future<void> _show(String path) async {
    setState(() {
      _path = path;
      _entries = null;
      _error = null;
    });
    try {
      final entries = sortedEntries(await ref.read(apiProvider)!.files(path));
      if (mounted && _path == path) setState(() => _entries = entries);
    } on ApiException catch (e) {
      if (mounted && _path == path) setState(() => _error = e.message);
    }
  }

  void _up() => unawaited(_show(_path.substring(0, _path.lastIndexOf('/'))));

  Widget _tile(FileEntry e) {
    final full = '$_path/${e.name}';
    if (e.dir) {
      return ListTile(leading: const Icon(Icons.folder_outlined), title: Text(e.name), onTap: () => unawaited(_show(full)));
    }
    return ListTile(
      leading: const Icon(Icons.insert_drive_file_outlined),
      title: Text(e.name),
      trailing: Text('${(e.size / 1024).ceil()} KB', style: Theme.of(context).textTheme.bodySmall),
      onTap: () => unawaited(openServerFile(context, ref, path: ApiClient.filesPath, query: {'path': full}, name: e.name)),
    );
  }

  @override
  Widget build(BuildContext context) {
    final name = widget.bot.name;
    final entries = _entries;
    final rel = _path == _root ? '/' : _path.substring(_root.length);
    return Scaffold(
      appBar: AppBar(title: Text('$name\'s files')),
      // Back goes up a folder first, and leaves at the top.
      body: PopScope(
        canPop: _path == _root,
        onPopInvokedWithResult: (popped, _) {
          if (!popped) _up();
        },
        child: ListView(children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
            child: Text('Everything $name has written: memory, notes, research. Read-only here. $rel',
                style: Theme.of(context).textTheme.bodySmall),
          ),
          if (_path != _root) ListTile(leading: const Icon(Icons.arrow_upward), title: const Text('..'), onTap: _up),
          if (_error != null) ListTile(title: Text(_error!)),
          if (entries == null && _error == null) const LinearProgressIndicator(),
          if (entries != null && entries.isEmpty) const ListTile(title: Text('Nothing here yet.')),
          for (final e in entries ?? const <FileEntry>[]) _tile(e),
        ]),
      ),
    );
  }
}
