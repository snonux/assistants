import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'modal_area.dart';

void openMemory(BuildContext context, Bot bot) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => MemoryScreen(bot: bot))));

/// A bot's memory: MEMORY.md (the index) first, then the topic files.
class MemoryScreen extends ConsumerStatefulWidget {
  const MemoryScreen({super.key, required this.bot});
  final Bot bot;

  @override
  ConsumerState<MemoryScreen> createState() => _MemoryScreenState();
}

class _MemoryScreenState extends ConsumerState<MemoryScreen> {
  List<NamedText>? _files;
  String? _error;

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final files = await _api.memory(widget.bot.id);
      // The index on top, topics by name.
      files.sort(
        (a, b) => a.name == memoryIndex
            ? -1
            : b.name == memoryIndex
            ? 1
            : a.name.compareTo(b.name),
      );
      if (mounted) setState(() => _files = files);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  Future<void> _open(NamedText file) async {
    final saved = await Navigator.of(context).push(
      MaterialPageRoute<bool>(
        builder: (_) => MemoryEditor(botId: widget.bot.id, file: file),
      ),
    );
    if (saved == true) await _load();
  }

  Future<void> _newTopic() async {
    final name = await _askTopic();
    if (name == null) return;
    // "new": the save fails if the bot created the file meanwhile.
    await _open(NamedText('memory/$name.md', '', version: 'new'));
  }

  Future<String?> _askTopic() {
    final c = TextEditingController();
    return showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('New topic file'),
        content: TextField(
          controller: c,
          autofocus: true,
          decoration: const InputDecoration(hintText: 'e.g. health'),
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, topicFileName(c.text)), child: const Text('Create')),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final files = _files;
    return Scaffold(
      appBar: AppBar(title: Text('${widget.bot.name}’s memory')),
      floatingActionButton: FloatingActionButton(
        tooltip: 'New topic file',
        onPressed: _newTopic,
        child: const Icon(Icons.note_add_outlined),
      ),
      body: files == null
          ? Center(child: _error == null ? const CircularProgressIndicator() : Text(_error!))
          : ListView(
              children: [
                for (final f in files)
                  ListTile(
                    leading: Icon(f.name == memoryIndex ? Icons.list_alt : Icons.description_outlined),
                    title: Text(f.name),
                    subtitle: Text(
                      f.content.trim().isEmpty ? 'Empty' : f.content.trim(),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                    ),
                    onTap: () => _open(f),
                  ),
              ],
            ),
    );
  }
}

/// A safe file name from what the user typed: lower case, dashes, no
/// extension; null when nothing usable is left.
String? topicFileName(String typed) {
  final name = typed.trim().toLowerCase().replaceAll(RegExp(r'\.md$'), '').replaceAll(RegExp(r'[^a-z0-9_-]+'), '-');
  final clean = name.replaceAll(RegExp(r'^-+|-+$'), '');
  return clean.isEmpty ? null : clean;
}

/// One memory file as Markdown text, saved only on Save. Emptying a file
/// asks first: an empty topic file is deleted.
class MemoryEditor extends ConsumerStatefulWidget {
  const MemoryEditor({super.key, required this.botId, required this.file});
  final String botId;
  final NamedText file;

  @override
  ConsumerState<MemoryEditor> createState() => _MemoryEditorState();
}

class _MemoryEditorState extends ConsumerState<MemoryEditor> {
  late final _text = TextEditingController(text: widget.file.content);
  late String _version = widget.file.version;
  bool _busy = false;

  /// The server's text after a save found the file changed by the bot
  /// (409 conflict); null otherwise. The editor keeps the user's text.
  String? _theirs;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  Future<bool> _confirmEmpty() async {
    final topic = widget.file.name != memoryIndex;
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Empty this file?'),
        content: Text(topic ? 'An empty topic file is deleted.' : 'The bot loses its memory index.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: Text(topic ? 'Delete' : 'Empty')),
        ],
      ),
    );
    return ok ?? false;
  }

  /// Saves (an empty topic file is deleted) on the condition that the
  /// file is still the version loaded.
  Future<void> _save() async {
    final content = _text.text;
    if (content.trim().isEmpty && widget.file.content.trim().isNotEmpty && !await _confirmEmpty()) return;
    setState(() => _busy = true);
    try {
      await ref
          .read(apiProvider)!
          .putMemory(widget.botId, widget.file.name, content.trim().isEmpty ? '' : content, ifVersion: _version);
      if (mounted) Navigator.of(context).pop(true);
    } on ApiException catch (e) {
      if (!mounted) return;
      if (isConflict(e)) return _conflict();
      setState(() => _busy = false);
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  /// The bot changed the file meanwhile: load its text to show next to
  /// the user's, and take its version, so the next Save is a deliberate
  /// overwrite.
  Future<void> _conflict() async {
    try {
      final files = await ref.read(apiProvider)!.memory(widget.botId);
      final now = files.where((f) => f.name == widget.file.name).firstOrNull;
      if (!mounted) return;
      setState(() {
        _theirs = now?.content ?? '';
        _version = now?.version ?? 'new';
        _busy = false;
      });
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() => _busy = false);
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: Text(widget.file.name),
      actions: [TextButton(onPressed: _busy ? null : _save, child: const Text('Save'))],
    ),
    body: Padding(
      padding: const EdgeInsets.all(12),
      child: Column(
        children: [
          if (_theirs != null) _ConflictPanel(theirs: _theirs!, onTake: () => setState(() => _text.text = _theirs!)),
          Expanded(
            child: ModalArea(
              controller: _text,
              field: TextField(
                controller: _text,
                expands: true,
                maxLines: null,
                textAlignVertical: TextAlignVertical.top,
                style: const TextStyle(fontFamily: 'monospace'),
                decoration: const InputDecoration(border: OutlineInputBorder(), labelText: 'Your text'),
              ),
            ),
          ),
        ],
      ),
    ),
  );
}

/// The bot's current text after a conflict, above the user's: Save
/// again keeps the user's, "Use the bot's text" takes the other.
class _ConflictPanel extends StatelessWidget {
  const _ConflictPanel({required this.theirs, required this.onTake});
  final String theirs;
  final VoidCallback onTake;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Container(
      margin: const EdgeInsets.only(bottom: 12),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(border: Border.all(color: scheme.error), borderRadius: BorderRadius.circular(8)),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text('The bot changed this file while you edited it. Its text now:'),
          const SizedBox(height: 6),
          ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 160),
            child: SingleChildScrollView(
              child: SelectableText(
                theirs.isEmpty ? '(deleted)' : theirs,
                style: const TextStyle(fontFamily: 'monospace'),
              ),
            ),
          ),
          Row(
            children: [
              const Expanded(child: Text('Save again to keep your text.')),
              TextButton(onPressed: onTake, child: const Text('Use the bot\'s text')),
            ],
          ),
        ],
      ),
    );
  }
}
