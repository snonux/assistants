import 'dart:async';
import 'dart:convert';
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
import 'bot_browser_fields.dart';
import 'bot_editor_fields.dart';
import 'files_screen.dart';
import 'model_picker.dart';
import 'persona_editor.dart';
import 'unsaved_guard.dart';

/// Opens the editor; without [bot] it creates one.
/// Opens the form: of [bot], or of a new one, which may come with a
/// name already ([named], from `/newbot <name>`).
/// [browser] opens it at the browser's settings (`/browser`).
void openBotEditor(BuildContext context, {Bot? bot, String named = '', bool browser = false}) =>
    unawaited(Navigator.of(context).push(
        MaterialPageRoute<void>(builder: (_) => BotEditorScreen(bot: bot, named: named, atBrowser: browser))));

/// Create, edit, duplicate or delete a bot. One form for both, so a
/// new bot can be given everything an existing one can be changed to,
/// its picture included. What needs the bot itself (its files,
/// duplicate, delete) is only there for an edit.
class BotEditorScreen extends ConsumerStatefulWidget {
  const BotEditorScreen({super.key, this.bot, this.named = '', this.atBrowser = false});
  final Bot? bot;

  /// The form opens scrolled to the browser's settings.
  final bool atBrowser;

  /// The name a new bot's form starts with.
  final String named;

  @override
  ConsumerState<BotEditorScreen> createState() => _BotEditorScreenState();
}

class _BotEditorScreenState extends ConsumerState<BotEditorScreen> {
  late Bot _draft = widget.bot ?? newBot.copyWith(name: widget.named);
  late final _name = TextEditingController(text: _draft.name);
  late final _role = TextEditingController(text: _draft.role);
  Uint8List? _avatar;

  /// [_avatar] is on the server already: it was generated for a bot
  /// that exists. A new bot's picture (picked or generated) is only
  /// here until the bot is created.
  bool _avatarStored = false;
  bool _busy = false;

  /// What the form began with, to know whether leaving loses something.
  late final String _before = _form();

  bool get _isNew => widget.bot == null;
  ApiClient get _api => ref.read(apiProvider)!;

  /// Where `/browser` scrolls to.
  final _browserKey = GlobalKey();

  @override
  void initState() {
    super.initState();
    _before; // taken now, before anything is typed
    if (!widget.atBrowser) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final at = _browserKey.currentContext;
      if (at != null) unawaited(Scrollable.ensureVisible(at));
    });
  }

  @override
  void dispose() {
    _name.dispose();
    _role.dispose();
    super.dispose();
  }

  /// Everything Save would send, to compare. Not with the model a new
  /// bot is given by itself: nobody chose that one.
  String _form() =>
      jsonEncode(_draft.copyWith(name: _name.text, role: _role.text).toProfile(withRole: true, withBrowser: true));

  /// A picture that is on the server already is not lost.
  bool get _changed => _form() != _before || (_avatar != null && !_avatarStored);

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
    // The role goes only to a server that keeps one (level 5): the
    // field is off on an older one, which would drop it without a word.
    final roles = ref.read(level5Provider);
    // Nor the browser's fields to one before level 6.
    final profile = _draft
        .copyWith(name: name, role: _role.text.trim(), model: _model)
        .toProfile(withRole: roles, withBrowser: ref.read(level6Provider));
    // A server before level 3 does not know the field.
    if (!ref.read(level3Provider)) profile.remove('images');
    if (_model.isEmpty) profile.remove('model'); // the models did not load: the server picks its default
    if (_isNew) return _create(profile);
    await _run(() async {
      final saved = await _api.updateBot(_draft.id, profile);
      // A generated picture is stored already ("Use"); a picked one goes now.
      final avatar = _avatar;
      if (avatar != null && !_avatarStored) await _api.putAvatar(saved.id, avatar, 'image/png');
    });
  }

  /// Creates the bot, then gives it its picture: two requests. When the
  /// second fails the bot exists all the same, so the editor closes and
  /// says that the picture is missing; staying open would make a second
  /// bot with the next tap on Create.
  Future<void> _create(Map<String, dynamic> profile) async {
    setState(() => _busy = true);
    final Bot made;
    try {
      made = await _api.createBot(profile);
    } on ApiException catch (e) {
      if (mounted) setState(() => _busy = false);
      return _snack(e.message);
    }
    String? failed;
    final avatar = _avatar;
    if (avatar != null) {
      try {
        await _api.putAvatar(made.id, avatar, 'image/png');
      } on ApiException catch (e) {
        failed = e.message;
      }
    }
    await ref.read(botsProvider.notifier).refresh();
    if (!mounted) return;
    if (failed != null) {
      _snack('${made.name} was created, but its picture was not saved: $failed Set it under "Edit bot".');
    }
    Navigator.of(context).pop();
  }

  Future<void> _duplicate() async {
    await _run(() => _api.duplicateBot(_draft.id));
  }

  Future<void> _delete() async {
    if (!await confirmDelete(context, _draft)) return;
    final id = _draft.id;
    if (!await _run(() => _api.deleteBot(id))) return;
    // Its cached chat list and histories are the server's no more.
    unawaited(ref.read(storeProvider).forgetBot(id));
  }

  /// Runs a change, refreshes the list and closes the editor; an error
  /// keeps it open with what was typed. False: nothing was changed.
  Future<bool> _run(Future<void> Function() change) async {
    setState(() => _busy = true);
    try {
      await change();
    } on ApiException catch (e) {
      if (mounted) setState(() => _busy = false);
      _snack(e.message);
      return false;
    }
    await ref.read(botsProvider.notifier).refresh();
    if (mounted) Navigator.of(context).pop();
    return true;
  }

  void _snack(String text) => ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  Future<void> _pickAvatar() async {
    closeKeyboard();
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

  /// "Generate picture…". For a bot that exists the sheet stores the
  /// picture itself, so it is the bot's avatar at once, whether or not
  /// the editor is saved. For a new bot the sheet works from the name
  /// and persona typed so far and only hands the picture back: it is
  /// sent when the bot is created.
  Future<void> _generateAvatar() async {
    closeKeyboard();
    final made = await generateAvatar(context, _draft.copyWith(name: _name.text.trim(), role: _role.text.trim()),
        exists: !_isNew);
    if (made == null || !mounted) return;
    final stored = made.bot;
    setState(() {
      _avatar = made.png;
      _avatarStored = stored != null;
      if (stored != null) _draft = _draft.copyWith(avatarVersion: stored.avatarVersion);
    });
    if (stored != null) unawaited(ref.read(botsProvider.notifier).refresh());
  }

  Future<void> _pickModel() async {
    closeKeyboard();
    final m = await pickModel(context, current: _model);
    if (m != null) _set(_draft.copyWith(model: m.id, thinking: m.reasoning ? _draft.thinking : 'off'));
  }

  Future<void> _editPersona() async {
    closeKeyboard();
    final text = await editPersona(context, _draft.persona);
    if (text != null) _set(_draft.copyWith(persona: text));
  }

  @override
  Widget build(BuildContext context) {
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    final model = findModel(models, _model);
    return UnsavedGuard(changed: () => _changed, fields: [_name, _role], child: _scaffold(model));
  }

  Widget _scaffold(ModelInfo? model) => Scaffold(
      appBar: AppBar(title: Text(_isNew ? 'New bot' : 'Edit ${_draft.name}'), actions: [
        if (!_isNew)
          IconButton(
              tooltip: 'Files', icon: const Icon(Icons.folder_outlined), onPressed: () => openFiles(context, widget.bot!)),
        if (!_isNew) IconButton(tooltip: 'Duplicate', icon: const Icon(Icons.copy_all_outlined), onPressed: _busy ? null : _duplicate),
        if (!_isNew) IconButton(tooltip: 'Delete', icon: const Icon(Icons.delete_outline), onPressed: _busy ? null : _delete),
        TextButton(onPressed: _busy ? null : _save, child: Text(_isNew ? 'Create' : 'Save')),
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
        // Shown on every server: where there is no browser the switch
        // is off and says why, instead of not being there.
        BrowserSection(key: _browserKey, bot: _draft, onChanged: _set),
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
        title: Text(model?.labelWithHost ?? (_model.isEmpty ? 'Server default' : _model)),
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
          child: Column(children: [
            TextField(
              controller: _name,
              onChanged: (_) => setState(() {}),
              decoration: const InputDecoration(labelText: 'Name'),
            ),
            _roleField(),
          ]),
        ),
      ]),
    );
  }

  /// "Role (optional)": what the bot is to its person, shown beside
  /// the name everywhere. Off, with the reason, on a server before
  /// level 5: it would take the bot and drop the role.
  Widget _roleField() {
    final can = ref.watch(level5Provider);
    return TextField(
      controller: _role,
      enabled: can,
      maxLength: roleLimit,
      textCapitalization: TextCapitalization.sentences,
      decoration: InputDecoration(
        labelText: 'Role (optional)',
        hintText: roleExample,
        counterText: '',
        helperText: can ? 'Shown beside the name, and told to the bot.' : 'This server is too old for roles: update it.',
      ),
    );
  }

  /// Under the avatar: a profile picture from a prompt, where the
  /// server makes pictures. Before the bot exists that needs API level
  /// 5; an older server stores a generated picture on a bot only, and
  /// the row says so.
  Widget _generateRow() {
    if (!ref.watch(picturesProvider)) return const SizedBox.shrink();
    final tooOld = _isNew && !ref.watch(level5Provider);
    return Padding(
      padding: const EdgeInsets.fromLTRB(8, 0, 16, 0),
      child: Row(children: [
        TextButton.icon(
          onPressed: tooOld || _busy ? null : _generateAvatar,
          icon: const Icon(Icons.auto_awesome_outlined),
          label: const Text('Generate picture…'),
        ),
        if (tooOld)
          Expanded(child: Text('Create the bot first: this server is older.', style: Theme.of(context).textTheme.bodySmall)),
      ]),
    );
  }
}
