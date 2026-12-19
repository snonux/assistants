import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'avatar_crop.dart';
import 'avatar_generate.dart';
import 'bot_editor_fields.dart';
import 'files_screen.dart';
import 'model_picker.dart';
import 'persona_editor.dart';

/// Opens the editor; without [bot] it creates one.
void openBotEditor(BuildContext context, {Bot? bot}) => unawaited(
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => BotEditorScreen(bot: bot))));

/// Create, edit, duplicate or delete a bot.
class BotEditorScreen extends ConsumerStatefulWidget {
  const BotEditorScreen({super.key, this.bot});
  final Bot? bot;

  @override
  ConsumerState<BotEditorScreen> createState() => _BotEditorScreenState();
}

class _BotEditorScreenState extends ConsumerState<BotEditorScreen> {
  late Bot _draft = widget.bot ?? newBot;
  late final _name = TextEditingController(text: _draft.name);
  Uint8List? _avatar;

  /// [_avatar] is on the server already: it was generated there.
  bool _avatarStored = false;
  bool _busy = false;

  bool get _isNew => widget.bot == null;
  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  void _set(Bot b) => setState(() => _draft = b);

  /// The bot's model; for a new bot none is chosen yet, and it gets the
  /// first one that can answer and is not a simulated (slow) one, as in
  /// the web UI.
  String get _model {
    if (_draft.model.isNotEmpty) return _draft.model;
    final models = ref.read(modelsProvider).value ?? const <ModelInfo>[];
    return models.where((m) => m.available && !m.simulated).firstOrNull?.id ?? '';
  }

  Future<void> _save() async {
    final name = _name.text.trim();
    if (name.isEmpty) return _snack('Give the bot a name');
    final profile = _draft.copyWith(name: name, model: _model).toProfile();
    // A server before level 3 does not know the field.
    if (!ref.read(level3Provider)) profile.remove('images');
    if (_model.isEmpty) profile.remove('model'); // the models did not load: the server picks its default
    await _run(() async {
      final saved = _isNew ? await _api.createBot(profile) : await _api.updateBot(_draft.id, profile);
      // A generated picture is stored already ("Use"); a picked one goes now.
      final avatar = _avatar;
      if (avatar != null && !_avatarStored) await _api.putAvatar(saved.id, avatar, 'image/png');
    });
  }

  Future<void> _duplicate() => _run(() => _api.duplicateBot(_draft.id));

  Future<void> _delete() async {
    if (!await confirmDelete(context, _draft)) return;
    await _run(() => _api.deleteBot(_draft.id));
  }

  /// Runs a change, refreshes the list and closes the editor; an error
  /// keeps it open with what was typed.
  Future<void> _run(Future<void> Function() change) async {
    setState(() => _busy = true);
    try {
      await change();
    } on ApiException catch (e) {
      if (mounted) setState(() => _busy = false);
      return _snack(e.message);
    }
    await ref.read(botsProvider.notifier).refresh();
    if (mounted) Navigator.of(context).pop();
  }

  void _snack(String text) => ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  Future<void> _pickAvatar() async {
    final picked = await ref.read(pickerProvider).avatar();
    if (picked == null || !mounted) return;
    final png = await cropAvatar(context, picked.bytes);
    if (png != null) {
      setState(() {
        _avatar = png;
        _avatarStored = false;
      });
    }
  }

  /// "Generate picture…": the sheet stores the picture itself, so it is
  /// the bot's avatar at once, whether or not the editor is saved.
  Future<void> _generateAvatar() async {
    final made = await generateAvatar(context, widget.bot!);
    if (made == null || !mounted) return;
    setState(() {
      _avatar = made.png;
      _avatarStored = true;
      _draft = _draft.copyWith(avatarVersion: made.bot.avatarVersion);
    });
    unawaited(ref.read(botsProvider.notifier).refresh());
  }

  Future<void> _pickModel() async {
    final m = await pickModel(context, current: _model);
    if (m != null) _set(_draft.copyWith(model: m.id, thinking: m.reasoning ? _draft.thinking : 'off'));
  }

  Future<void> _editPersona() async {
    final text = await editPersona(context, _draft.persona);
    if (text != null) _set(_draft.copyWith(persona: text));
  }

  @override
  Widget build(BuildContext context) {
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    final model = findModel(models, _model);
    return Scaffold(
      appBar: AppBar(title: Text(_isNew ? 'New bot' : 'Edit ${_draft.name}'), actions: [
        if (!_isNew)
          IconButton(
              tooltip: 'Files', icon: const Icon(Icons.folder_outlined), onPressed: () => openFiles(context, widget.bot!)),
        if (!_isNew) IconButton(tooltip: 'Duplicate', icon: const Icon(Icons.copy_all_outlined), onPressed: _busy ? null : _duplicate),
        if (!_isNew) IconButton(tooltip: 'Delete', icon: const Icon(Icons.delete_outline), onPressed: _busy ? null : _delete),
        TextButton(onPressed: _busy ? null : _save, child: const Text('Save')),
      ]),
      // A column, not a lazy list: the form is short, and all of it is
      // there for a screen reader and for a jump to any field.
      body: SingleChildScrollView(
          padding: const EdgeInsets.symmetric(vertical: 8),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        _avatarRow(),
        _generateRow(),
        ..._personaAndModel(model),
        if (model?.reasoning ?? false)
          ThinkingPicker(value: _draft.thinking, onChanged: (v) => _set(_draft.copyWith(thinking: v))),
        SwitchListTile(
          title: const Text('Web access'),
          subtitle: const Text('It can search the web and read pages.'),
          value: _draft.web,
          onChanged: (v) => _set(_draft.copyWith(web: v)),
        ),
        if (ref.watch(level3Provider))
          PicturesSwitch(
              value: _draft.images,
              available: ref.watch(picturesProvider),
              onChanged: (v) => _set(_draft.copyWith(images: v))),
        ToolsPicker(disabled: _draft.disabledTools, onChanged: (d) => _set(_draft.copyWith(disabledTools: d))),
        _section('Skills'),
        SkillsList(selected: _draft.skills, onChanged: (s) => _set(_draft.copyWith(skills: s))),
        _section('Colour'),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16),
          child: AccentPicker(value: _draft.accent, onChanged: (c) => _set(_draft.copyWith(accent: c))),
        ),
        const SizedBox(height: 24),
      ])),
    );
  }

  /// Who the bot is, and which model answers for it.
  List<Widget> _personaAndModel(ModelInfo? model) {
    final help = modelHelp(model, existing: !_isNew);
    return [
      _section('Persona'),
      ListTile(
        title: Text(_draft.persona.isEmpty ? 'Not set' : _draft.persona, maxLines: 3, overflow: TextOverflow.ellipsis),
        subtitle: Text('${_draft.persona.length} of $personaLimit characters. Who the bot is and how it talks.'),
        trailing: const Icon(Icons.edit_outlined),
        onTap: _editPersona,
      ),
      _section('Model'),
      ListTile(
        title: Text(model?.label ?? (_model.isEmpty ? 'Server default' : _model)),
        subtitle: help.isEmpty ? null : Text(help),
        trailing: const Icon(Icons.chevron_right),
        onTap: _pickModel,
      ),
    ];
  }

  Widget _section(String title) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
        child: Text(title, style: Theme.of(context).textTheme.titleSmall),
      );

  Widget _avatarRow() {
    final avatar = _avatar;
    final face = avatar != null
        ? CircleAvatar(radius: 32, backgroundImage: MemoryImage(avatar))
        : BotAvatar(_draft.copyWith(name: _name.text), radius: 32);
    return Padding(
      padding: const EdgeInsets.all(16),
      child: Row(children: [
        Semantics(
          button: true,
          label: 'Change avatar',
          child: InkWell(customBorder: const CircleBorder(), onTap: _pickAvatar, child: face),
        ),
        const SizedBox(width: 16),
        Expanded(
          child: TextField(
            controller: _name,
            onChanged: (_) => setState(() {}),
            decoration: const InputDecoration(labelText: 'Name'),
          ),
        ),
      ]),
    );
  }

  /// Under the avatar: a profile picture from a prompt, where the
  /// server makes pictures. Only for a bot that exists (the server
  /// stores the picture on the bot).
  Widget _generateRow() {
    if (!ref.watch(picturesProvider)) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.fromLTRB(8, 0, 16, 0),
      child: Row(children: [
        TextButton.icon(
          onPressed: _isNew || _busy ? null : _generateAvatar,
          icon: const Icon(Icons.auto_awesome_outlined),
          label: const Text('Generate picture…'),
        ),
        if (_isNew) Expanded(child: Text('Save the bot first.', style: Theme.of(context).textTheme.bodySmall)),
      ]),
    );
  }
}
