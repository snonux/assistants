import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/catalog.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'bot_editor_fields.dart';
import 'modal_area.dart';
import 'unsaved_guard.dart';

/// Opens the library; with [prompts] scrolled to the prompts, which are
/// below all the skills (`/prompts`).
void openLibrary(BuildContext context, {bool prompts = false}) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => LibraryScreen(atPrompts: prompts))));

/// A name of a skill, a prompt or a memory topic: lower-case letters,
/// digits and dashes, as the web UI asks. Invalid names are refused, not
/// rewritten.
final resourceName = RegExp(r'^[a-z0-9][a-z0-9-]*$');
const resourceNameHelp = 'Use letters, digits and dashes.';

/// What a new skill or prompt starts with.
String resourceTemplate(String kind, String name) => kind == 'skills'
    ? '---\nname: $name\ndescription: When to use this skill.\n---\n\n# $name\n\n'
    : '---\ndescription: What this command does\n---\n';

/// The library: the skills (turned on per bot) and the prompts (the
/// slash commands), to read, change, add and delete.
class LibraryScreen extends ConsumerStatefulWidget {
  const LibraryScreen({super.key, this.atPrompts = false});

  /// Open scrolled to the prompts.
  final bool atPrompts;

  @override
  ConsumerState<LibraryScreen> createState() => _LibraryScreenState();
}

class _LibraryScreenState extends ConsumerState<LibraryScreen> {
  Map<String, List<NamedText>>? _lists;
  String? _error;
  final _promptsKey = GlobalKey();

  /// Scrolled to the prompts already: only the first time.
  late bool _scrolled = !widget.atPrompts;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    final api = ref.read(apiProvider)!;
    try {
      final lists = {'skills': await api.resources('skills'), 'prompts': await api.resources('prompts')};
      if (!mounted) return;
      setState(() => _lists = lists);
      WidgetsBinding.instance.addPostFrameCallback((_) => _toPrompts());
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  void _toPrompts() {
    final at = _promptsKey.currentContext;
    if (_scrolled || at == null) return;
    _scrolled = true;
    unawaited(Scrollable.ensureVisible(at));
  }

  Future<void> _edit(String kind, NamedText r) async {
    final changed = await Navigator.of(context)
        .push(MaterialPageRoute<bool>(builder: (_) => ResourceEditor(kind: kind, resource: r)));
    if (changed != true) return;
    // The bot editor's skills and the composer's commands read these.
    ref.invalidate(skillsProvider);
    ref.invalidate(commandsProvider);
    await _load();
  }

  Future<void> _create(String kind) async {
    final name = await _askName();
    if (name == null || !mounted) return;
    if (!resourceName.hasMatch(name)) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text(resourceNameHelp)));
      return;
    }
    await _edit(kind, NamedText(name, resourceTemplate(kind, name)));
  }

  Future<String?> _askName() async {
    final c = TextEditingController();
    final name = await showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Name (letters, digits, dashes)'),
        content: TextField(controller: c, autofocus: true, autocorrect: false),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, c.text), child: const Text('Create')),
        ],
      ),
    );
    final clean = name?.trim().toLowerCase() ?? '';
    return clean.isEmpty ? null : clean;
  }

  List<Widget> _section(String kind, List<NamedText> list) => [
        Padding(
          key: kind == 'prompts' ? _promptsKey : null,
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
          child: Text(kind == 'skills' ? 'Skills' : 'Prompts', style: Theme.of(context).textTheme.titleMedium),
        ),
        for (final r in list)
          ListTile(
            title: Text(kind == 'prompts' ? '/${r.name}' : r.name),
            subtitle: Text(skillSummary(r.content), maxLines: 2, overflow: TextOverflow.ellipsis),
            onTap: () => unawaited(_edit(kind, r)),
          ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16),
          child: Align(
            alignment: Alignment.centerLeft,
            child: OutlinedButton(
                onPressed: () => unawaited(_create(kind)), child: Text(kind == 'skills' ? 'New skill' : 'New prompt')),
          ),
        ),
      ];

  @override
  Widget build(BuildContext context) {
    final lists = _lists;
    return Scaffold(
      appBar: AppBar(title: const Text('Skills and prompts')),
      body: lists == null
          ? Center(child: _error == null ? const CircularProgressIndicator() : Text(_error!))
          // Not a lazy list: the prompts have to be there to be scrolled to.
          : SingleChildScrollView(
              padding: const EdgeInsets.only(bottom: 24),
              child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              const Padding(
                padding: EdgeInsets.fromLTRB(16, 12, 16, 0),
                child: Text('Skills teach a bot how to do something; turn them on per bot. Prompts are the slash '
                    'commands. Saving restarts idle assistants, so save when you are done.'),
              ),
              for (final kind in const ['skills', 'prompts']) ..._section(kind, lists[kind]!),
              ])),
    );
  }
}

/// One skill or prompt as text, with the "Editor keys". Pops true when
/// it was saved or deleted.
class ResourceEditor extends ConsumerStatefulWidget {
  const ResourceEditor({super.key, required this.kind, required this.resource});
  final String kind;
  final NamedText resource;

  @override
  ConsumerState<ResourceEditor> createState() => _ResourceEditorState();
}

class _ResourceEditorState extends ConsumerState<ResourceEditor> {
  late final _text = TextEditingController(text: widget.resource.content);
  bool _busy = false;

  String get _name => widget.resource.name;

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  /// Runs a change; closes the editor when it worked, says why when not.
  Future<void> _run(Future<void> Function(ApiClient) change, {String? done}) async {
    final messenger = ScaffoldMessenger.of(context);
    setState(() => _busy = true);
    try {
      await change(ref.read(apiProvider)!);
    } on ApiException catch (e) {
      if (mounted) setState(() => _busy = false);
      messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
      return;
    }
    if (done != null) messenger.showSnackBar(SnackBar(content: Text(done)));
    if (mounted) Navigator.of(context).pop(true);
  }

  Future<void> _delete() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Delete $_name?'),
        content: const Text('Bots that use it lose it.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Delete')),
        ],
      ),
    );
    if (ok == true) await _run((api) => api.deleteResource(widget.kind, _name));
  }

  @override
  Widget build(BuildContext context) =>
      UnsavedGuard(changed: () => _text.text != widget.resource.content, fields: [_text], child: _scaffold());

  Widget _scaffold() => Scaffold(
        appBar: AppBar(title: Text(widget.kind == 'prompts' ? '/$_name' : _name), actions: [
          IconButton(tooltip: 'Delete', icon: const Icon(Icons.delete_outline), onPressed: _busy ? null : _delete),
          TextButton(
            onPressed: _busy ? null : () => _run((api) => api.putResource(widget.kind, _name, _text.text), done: 'Saved'),
            child: const Text('Save'),
          ),
        ]),
        body: Padding(
          padding: const EdgeInsets.all(12),
          child: ModalArea(
            controller: _text,
            field: TextField(
              controller: _text,
              expands: true,
              maxLines: null,
              autocorrect: false,
              textAlignVertical: TextAlignVertical.top,
              style: const TextStyle(fontFamily: 'monospace'),
              decoration: const InputDecoration(border: OutlineInputBorder()),
            ),
          ),
        ),
      );
}
