import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../chat/memory.dart';
import '../models/bot.dart';
import '../models/catalog.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'format.dart';
import 'modal_area.dart';
import 'unsaved_guard.dart';

/// Opens the bot's memory; with [open] ("family.md", "MEMORY.md") at
/// that file's editor, as a "Remembered" chip asks.
void openMemory(BuildContext context, Bot bot, {String open = ''}) => unawaited(
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => MemoryScreen(bot: bot, open: open))));

/// A bot's memory: the index (MEMORY.md) first, with how full it is,
/// then the topic files.
class MemoryScreen extends ConsumerStatefulWidget {
  const MemoryScreen({super.key, required this.bot, this.open = ''});
  final Bot bot;
  final String open;

  @override
  ConsumerState<MemoryScreen> createState() => _MemoryScreenState();
}

class _MemoryScreenState extends ConsumerState<MemoryScreen> {
  List<NamedText>? _files;
  String? _error;

  ApiClient get _api => ref.read(apiProvider)!;
  Bot get _bot => widget.bot;

  @override
  void initState() {
    super.initState();
    unawaited(_load(first: true));
  }

  Future<void> _load({bool first = false}) async {
    try {
      final files = await _api.memory(_bot.id);
      files.sort((a, b) => a.name.compareTo(b.name));
      if (!mounted) return;
      setState(() => _files = files);
      final wanted = first && widget.open.isNotEmpty
          ? files.where((f) => f.name == widget.open || f.name == 'memory/${widget.open}').firstOrNull
          : null;
      if (wanted != null) await _open(wanted);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  Future<void> _open(NamedText file) async {
    await Navigator.of(context).push(MaterialPageRoute<bool>(builder: (_) => MemoryEditor(bot: _bot, file: file)));
    if (mounted) await _load();
  }

  void _snack(String text) => ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  /// Creates a topic file and its line in the index. Both writes carry
  /// their precondition: the file must not exist yet, and the line is
  /// added to the index as it is now ([updateIndex]), not to the copy
  /// this screen loaded, which the bot may have added to since.
  Future<void> _newTopic() async {
    final asked = await askTopic(context);
    if (asked == null || !mounted) return;
    final (name, about) = asked;
    try {
      await _api.putMemory(_bot.id, 'memory/$name.md', '# $name\n\n', ifVersion: 'new');
      await updateIndex(_api, _bot.id, (index) => withIndexLine(index, indexLine(name, about)));
    } on ApiException catch (e) {
      if (mounted) _snack(isConflict(e) ? 'There is a file $name.md already.' : e.message);
    }
    if (mounted) await _load();
  }

  @override
  Widget build(BuildContext context) {
    final files = _files;
    return Scaffold(
      appBar: AppBar(title: Text('What ${_bot.name} remembers')),
      floatingActionButton: FloatingActionButton(
        tooltip: 'New topic file',
        onPressed: _newTopic,
        child: const Icon(Icons.note_add_outlined),
      ),
      body: files == null
          ? Center(child: _error == null ? const CircularProgressIndicator() : Text(_error!))
          : _list(files),
    );
  }

  Widget _list(List<NamedText> files) {
    final index = files.where((f) => f.name == memoryIndex).firstOrNull ?? const NamedText(memoryIndex, '');
    final topics = files.where((f) => f.name != memoryIndex).toList();
    final name = _bot.name;
    return ListView(padding: const EdgeInsets.only(bottom: 88), children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
        child: Text('$name reads the index before every answer and opens the topic files when they matter. '
            'Tell it "remember that…" in a chat, or edit here.'),
      ),
      IndexCard(index: index, onTap: () => _open(index)),
      if (topics.isNotEmpty)
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
          child: Text('Topic files', style: Theme.of(context).textTheme.titleMedium),
        ),
      for (final f in topics) _topic(f, index.content),
    ]);
  }

  Widget _topic(NamedText f, String index) {
    final short = f.name.replaceFirst(RegExp(r'^memory/'), '');
    final text = f.content.trim();
    return ListTile(
      leading: const Icon(Icons.description_outlined),
      title: Text(short),
      subtitle: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        if (!inIndex(index, short))
          Text('Not in the index: ${_bot.name} will not find this file. Add a line for it to the index.',
              style: TextStyle(color: warningColor(context))),
        Text(text.isEmpty ? 'Empty' : text, maxLines: 2, overflow: TextOverflow.ellipsis),
      ]),
      onTap: () => _open(f),
    );
  }
}

/// The index, with how much of its 16 KB is used: past the cap the end
/// is cut off before the bot sees it.
class IndexCard extends StatelessWidget {
  const IndexCard({super.key, required this.index, required this.onTap});
  final NamedText index;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final size = indexBytes(index.content);
    final over = size > indexCap;
    final color = over ? theme.colorScheme.error : (size > indexCap * 0.8 ? warningColor(context) : null);
    final text = index.content.trim();
    return Card(
      margin: const EdgeInsets.fromLTRB(12, 8, 12, 4),
      child: InkWell(
        onTap: onTap,
        child: Padding(
          padding: const EdgeInsets.all(12),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text('The index', style: theme.textTheme.titleSmall),
            Text(
                '${(size / 1024).toStringAsFixed(1)} of 16 KB. '
                        '${over ? 'Too long: the end is cut off before the bot sees it.' : ''}'
                    .trim(),
                style: theme.textTheme.bodySmall?.copyWith(color: color)),
            const SizedBox(height: 6),
            LinearProgressIndicator(value: (size / indexCap).clamp(0, 1).toDouble(), color: color),
            const SizedBox(height: 8),
            Text(text.isEmpty ? 'Empty so far.' : text,
                maxLines: 6, overflow: TextOverflow.ellipsis, style: theme.textTheme.bodySmall),
          ]),
        ),
      ),
    );
  }
}

/// Asks for a new topic's name (without ".md", and one that is valid)
/// and its line in the index; null when cancelled.
Future<(String, String)?> askTopic(BuildContext context) =>
    showDialog<(String, String)>(context: context, builder: (_) => const _TopicDialog());

/// An invalid name is said under its field and keeps the dialog open:
/// it used to close, and what was typed was gone.
class _TopicDialog extends StatefulWidget {
  const _TopicDialog();

  @override
  State<_TopicDialog> createState() => _TopicDialogState();
}

class _TopicDialogState extends State<_TopicDialog> {
  final _name = TextEditingController();
  final _about = TextEditingController();
  String? _wrong;

  @override
  void dispose() {
    _name.dispose();
    _about.dispose();
    super.dispose();
  }

  void _create() {
    final typed = typedTopic(_name.text);
    if (!topicName.hasMatch(typed)) return setState(() => _wrong = 'Use letters, digits and dashes.');
    Navigator.pop(context, (typed, _about.text.trim()));
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
        title: const Text('New topic file'),
        content: Column(mainAxisSize: MainAxisSize.min, children: [
          TextField(
            controller: _name,
            autofocus: true,
            autocorrect: false,
            onChanged: (_) => _wrong == null ? null : setState(() => _wrong = null),
            decoration: InputDecoration(
                labelText: 'File name',
                helperText: 'Letters, digits, dashes, for example: family',
                helperMaxLines: 2,
                errorText: _wrong),
          ),
          TextField(
            controller: _about,
            decoration: const InputDecoration(labelText: 'One line for the index', helperText: 'What is in this file?'),
          ),
        ]),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(onPressed: _create, child: const Text('Create')),
        ],
      );
}

/// One memory file as text, saved only on Save. The bot writes these
/// files too ("remember that…" in a chat on another device), so a save
/// says which version it is based on. When the file has changed since,
/// nothing is written: the file as it is now is shown above the editor,
/// the user's text stays in the editor, and the next save is based on
/// what was shown.
class MemoryEditor extends ConsumerStatefulWidget {
  const MemoryEditor({super.key, required this.bot, required this.file});
  final Bot bot;
  final NamedText file;

  @override
  ConsumerState<MemoryEditor> createState() => _MemoryEditorState();
}

class _MemoryEditorState extends ConsumerState<MemoryEditor> {
  late final _text = TextEditingController(text: widget.file.content);
  late String _based = precondition(widget.file);
  bool _busy = false;

  /// The file as it is on the server after a save found it changed
  /// (409 conflict); null otherwise.
  NamedText? _theirs;

  ApiClient get _api => ref.read(apiProvider)!;
  String get _name => widget.file.name;
  bool get _topic => _name != memoryIndex;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  void _snack(String text) => ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  /// Saves or (with empty [content]) deletes; false: not written.
  Future<bool> _write(String content) async {
    setState(() => _busy = true);
    try {
      await _api.putMemory(widget.bot.id, _name, content, ifVersion: _based);
      return true;
    } on ApiException catch (e) {
      if (!mounted) return false;
      if (isConflict(e)) {
        await _conflict();
      } else {
        _snack(errorText(e));
      }
      if (mounted) setState(() => _busy = false);
      return false;
    }
  }

  /// The file changed meanwhile: load it as it is now to show next to
  /// the user's text, and base the next save on it, so that save is a
  /// deliberate overwrite.
  Future<void> _conflict() async {
    try {
      final files = await _api.memory(widget.bot.id);
      final now = files.where((f) => f.name == _name).firstOrNull ?? NamedText(_name, '');
      if (!mounted) return;
      setState(() {
        _theirs = now;
        _based = precondition(now);
      });
    } on ApiException {
      if (mounted) _snack('The file changed, and its new text could not be loaded. Try again.');
    }
  }

  Future<void> _save() async {
    // An emptied topic file is a deleted one: asked first, and its
    // index line goes with it.
    if (_topic && _text.text.trim().isEmpty) return _delete();
    final messenger = ScaffoldMessenger.of(context);
    if (!await _write(_text.text)) return;
    messenger.showSnackBar(const SnackBar(content: Text('Saved')));
    if (mounted) Navigator.of(context).pop(true);
  }

  /// Deletes a topic file, and its line in the index: a line that
  /// points nowhere misleads the bot.
  Future<void> _delete() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Delete $_name?'),
        content: Text('${widget.bot.name} forgets what is in it.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Delete')),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    if (!await _write('')) return;
    final short = _name.replaceFirst(RegExp(r'^memory/'), '');
    try {
      await updateIndex(_api, widget.bot.id, (index) => withoutIndexLine(index, short));
    } on ApiException catch (e) {
      messenger.showSnackBar(
          SnackBar(content: Text('The file is deleted, but its line is still in the index: ${e.message}')));
    }
    if (mounted) Navigator.of(context).pop(true);
  }

  void _copyMine() {
    unawaited(Clipboard.setData(ClipboardData(text: _text.text)));
    ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Your text was copied')));
  }

  @override
  Widget build(BuildContext context) => UnsavedGuard(
      // Text that is the file's own again (taken over in a conflict) is
      // nothing to lose.
      changed: () => _text.text != (_theirs ?? widget.file).content,
      fields: [_text],
      child: _scaffold());

  Widget _scaffold() {
    final theirs = _theirs;
    return Scaffold(
      appBar: AppBar(title: Text(_name), actions: [
        if (_topic)
          IconButton(tooltip: 'Delete file', icon: const Icon(Icons.delete_outline), onPressed: _busy ? null : _delete),
        TextButton(onPressed: _busy ? null : _save, child: const Text('Save')),
      ]),
      body: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(children: [
          if (theirs != null)
            ConflictPanel(
              botName: widget.bot.name,
              now: theirs,
              onCopyMine: _copyMine,
              onTake: () => setState(() => _text.text = theirs.content),
            ),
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
        ]),
      ),
    );
  }
}

/// The file as it is on the server, above the editor, whose text is the
/// user's and is not touched unless they ask. Worded as in the web UI.
class ConflictPanel extends StatelessWidget {
  const ConflictPanel(
      {super.key, required this.botName, required this.now, required this.onCopyMine, required this.onTake});
  final String botName;
  final NamedText now;
  final VoidCallback onCopyMine;
  final VoidCallback onTake;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final gone = now.version.isEmpty;
    return Container(
      margin: const EdgeInsets.only(bottom: 12),
      padding: const EdgeInsets.all(8),
      decoration:
          BoxDecoration(border: Border.all(color: theme.colorScheme.error), borderRadius: BorderRadius.circular(8)),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text(gone ? 'This file was deleted while you were editing.' : 'This file changed while you were editing.',
            style: theme.textTheme.titleSmall),
        Text(
            gone
                ? 'Nothing was saved. Your text is still in the editor below: Save writes it as a new file.'
                : 'Nothing was saved. $botName (or another window) wrote to it meanwhile. Its text now is shown '
                    'here, yours is still in the editor below: bring over what you want to keep, then save again. '
                    'Save then replaces the text shown here.',
            style: theme.textTheme.bodySmall),
        if (!gone) ...[
          const SizedBox(height: 6),
          ConstrainedBox(
            constraints: const BoxConstraints(maxHeight: 140),
            child: SingleChildScrollView(
              child: SelectableText(now.content, style: const TextStyle(fontFamily: 'monospace')),
            ),
          ),
          Wrap(spacing: 8, children: [
            TextButton(onPressed: onCopyMine, child: const Text('Copy my text')),
            TextButton(onPressed: onTake, child: const Text('Use the text shown here')),
          ]),
        ],
      ]),
    );
  }
}
