import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'auth_image.dart';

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
      files.sort((a, b) => a.name == memoryIndex ? -1 : b.name == memoryIndex ? 1 : a.name.compareTo(b.name));
      if (mounted) setState(() => _files = files);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  Future<void> _open(NamedText file) async {
    final saved = await Navigator.of(context).push(MaterialPageRoute<bool>(
        builder: (_) => MemoryEditor(botId: widget.bot.id, file: file)));
    if (saved == true) await _load();
  }

  Future<void> _newTopic() async {
    final name = await _askTopic();
    if (name == null) return;
    await _open(NamedText('memory/$name.md', ''));
  }

  Future<String?> _askTopic() {
    final c = TextEditingController();
    return showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('New topic file'),
        content: TextField(controller: c, autofocus: true, decoration: const InputDecoration(hintText: 'e.g. health')),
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
          tooltip: 'New topic file', onPressed: _newTopic, child: const Icon(Icons.note_add_outlined)),
      body: files == null
          ? Center(child: _error == null ? const CircularProgressIndicator() : Text(_error!))
          : ListView(children: [
              for (final f in files)
                ListTile(
                  leading: Icon(f.name == memoryIndex ? Icons.list_alt : Icons.description_outlined),
                  title: Text(f.name),
                  subtitle: Text(f.content.trim().isEmpty ? 'Empty' : f.content.trim(),
                      maxLines: 2, overflow: TextOverflow.ellipsis),
                  onTap: () => _open(f),
                ),
            ]),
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
  bool _busy = false;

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

  Future<void> _save() async {
    final content = _text.text;
    if (content.trim().isEmpty && widget.file.content.trim().isNotEmpty && !await _confirmEmpty()) return;
    setState(() => _busy = true);
    try {
      await ref.read(apiProvider)!.putMemory(widget.botId, widget.file.name, content.trim().isEmpty ? '' : content);
      if (mounted) Navigator.of(context).pop(true);
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() => _busy = false);
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(errorText(e))));
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: Text(widget.file.name), actions: [
          TextButton(onPressed: _busy ? null : _save, child: const Text('Save')),
        ]),
        body: Padding(
          padding: const EdgeInsets.all(12),
          child: TextField(
            controller: _text,
            expands: true,
            maxLines: null,
            textAlignVertical: TextAlignVertical.top,
            style: const TextStyle(fontFamily: 'monospace'),
            decoration: const InputDecoration(border: OutlineInputBorder()),
          ),
        ),
      );
}
