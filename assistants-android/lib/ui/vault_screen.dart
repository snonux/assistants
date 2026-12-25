/// "Saved logins": the sites the bots may sign in to (docs/API.md,
/// "Browser and vault"). The list never has a password, and neither
/// has the app after the request that carried one: the field's text
/// is wiped when the request has ended, nothing is written to the
/// preferences, a draft or the offline queue, and the window is hidden
/// from screenshots and the app switcher while these screens are open.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/vault.dart';
import '../net/api.dart';
import '../platform/screen_privacy.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'format.dart';
import 'unsaved_guard.dart';

/// Opens the list; on a server that keeps no logins it says why
/// instead (an older server, or one without a vault).
void openVault(BuildContext context, WidgetRef ref) {
  final why = ref.read(infoProvider).value?.noVault ?? '';
  if (why.isNotEmpty) {
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(why)));
    return;
  }
  unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const VaultScreen())));
}

/// Holds the window's FLAG_SECURE for as long as a screen lives: the
/// list and the form each hold it, and the flag drops with the last.
mixin _Hidden<T extends ConsumerStatefulWidget> on ConsumerState<T> {
  late final ScreenPrivacy _privacy = ref.read(screenPrivacyProvider);

  @override
  void initState() {
    super.initState();
    unawaited(_privacy.acquire());
  }

  @override
  void dispose() {
    unawaited(_privacy.release());
    super.dispose();
  }
}

class VaultScreen extends ConsumerStatefulWidget {
  const VaultScreen({super.key});

  @override
  ConsumerState<VaultScreen> createState() => _VaultScreenState();
}

class _VaultScreenState extends ConsumerState<VaultScreen> with _Hidden {
  List<VaultEntry>? _entries;
  String _error = '';

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final entries = await _api.vault();
      if (!mounted) return;
      setState(() {
        _entries = entries;
        _error = '';
      });
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  Future<void> _edit([VaultEntry? entry]) async {
    final saved = await Navigator.of(context)
        .push(MaterialPageRoute<bool>(builder: (_) => VaultEditorScreen(entry: entry)));
    if (saved == true && mounted) await _load();
  }

  /// Asked first, with the bots that lose the login: the server takes
  /// it off their lists, and nothing brings a deleted password back.
  Future<void> _delete(VaultEntry e) async {
    final messenger = ScaffoldMessenger.of(context);
    final bots = ref.read(botsProvider).value ?? const <Bot>[];
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete saved login?'),
        content: Text(vaultDeleteQuestion(e, bots)),
        actions: [
          // The safe answer is the one a keyboard's Enter reaches.
          FilledButton(autofocus: true, onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Delete')),
        ],
      ),
    );
    if (ok != true) return;
    try {
      await _api.deleteVaultEntry(e.id);
    } on ApiException catch (err) {
      messenger.showSnackBar(SnackBar(content: Text(err.message)));
    }
    // The bots' lists changed with it.
    unawaited(ref.read(botsProvider.notifier).refresh());
    if (mounted) await _load();
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Saved logins')),
        floatingActionButton: FloatingActionButton(
            tooltip: 'Add a login', onPressed: () => unawaited(_edit()), child: const Icon(Icons.add)),
        body: RefreshIndicator(onRefresh: _load, child: _body()),
      );

  Widget _body() {
    final entries = _entries;
    if (entries == null) {
      return _error.isEmpty
          ? const Center(child: CircularProgressIndicator())
          : ListView(padding: const EdgeInsets.all(32), children: [Text(_error, textAlign: TextAlign.center)]);
    }
    return ListView(children: [
      const Padding(
        padding: EdgeInsets.fromLTRB(16, 12, 16, 4),
        child: Text('A bot with the browser can sign in to these sites, after you said yes in the chat. '
            'It never sees a password, and neither does this list: a password can be replaced, not read.'),
      ),
      if (entries.isEmpty)
        const Padding(padding: EdgeInsets.all(32), child: Text('No saved logins yet.', textAlign: TextAlign.center)),
      for (final e in entries) _tile(e),
      const SizedBox(height: 80), // room under the last row for the button
    ]);
  }

  Widget _tile(VaultEntry e) => ListTile(
        leading: const Icon(Icons.key_outlined),
        title: Text(e.label, maxLines: 1, overflow: TextOverflow.ellipsis),
        subtitle: Text([
          e.origins.join(', '),
          [
            if (e.username.isNotEmpty) e.username,
            if (e.updated != null) 'changed ${relativeTime(e.updated)}',
            if (e.totp) 'One-time code configured',
          ].join(' · '),
        ].where((s) => s.isNotEmpty).join('\n')),
        isThreeLine: e.username.isNotEmpty || e.updated != null || e.totp,
        onTap: () => unawaited(_edit(e)),
        trailing: PopupMenuButton<String>(
          tooltip: 'Login actions',
          onSelected: (v) => unawaited(v == 'edit' ? _edit(e) : _delete(e)),
          itemBuilder: (_) => const [
            PopupMenuItem(value: 'edit', child: Text('Edit')),
            PopupMenuItem(value: 'delete', child: Text('Delete')),
          ],
        ),
      );
}

/// The form of one login: a new one, or [entry] to change. Pops true
/// when something was saved.
class VaultEditorScreen extends ConsumerStatefulWidget {
  const VaultEditorScreen({super.key, this.entry});
  final VaultEntry? entry;

  @override
  ConsumerState<VaultEditorScreen> createState() => _VaultEditorScreenState();
}

class _VaultEditorScreenState extends ConsumerState<VaultEditorScreen> with _Hidden {
  late final _label = TextEditingController(text: widget.entry?.label ?? '');
  late final _origins = TextEditingController(text: (widget.entry?.origins ?? const []).join('\n'));
  late final _username = TextEditingController(text: widget.entry?.username ?? '');
  late final _notes = TextEditingController(text: widget.entry?.notes ?? '');
  final _password = TextEditingController();
  final _totp = TextEditingController();

  /// The password box is open: always for a new login; for a stored
  /// one only after "Replace password" (an empty box keeps what is stored).
  late bool _replacing = widget.entry == null;
  bool _removeTotp = false;
  bool _busy = false;
  String _error = '';

  bool get _isNew => widget.entry == null;

  @override
  void dispose() {
    // Neither secret outlives the form.
    _password.clear();
    _totp.clear();
    for (final c in [_label, _origins, _username, _notes, _password, _totp]) {
      c.dispose();
    }
    super.dispose();
  }

  /// Something was typed that Back would lose.
  bool get _changed {
    final e = widget.entry;
    return _label.text != (e?.label ?? '') ||
        _origins.text != (e?.origins ?? const []).join('\n') ||
        _username.text != (e?.username ?? '') ||
        _notes.text != (e?.notes ?? '') ||
        _password.text.isNotEmpty ||
        _totp.text.isNotEmpty ||
        _removeTotp;
  }

  /// What can be said before the server is asked; empty when the form
  /// may go. The server checks everything again and has the last word.
  String _problem() {
    if (_label.text.trim().isEmpty) return 'Give the login a label, like the site\'s name.';
    final origins = splitOrigins(_origins.text);
    if (origins.isEmpty) return 'Give at least one site, like https://example.org.';
    if (origins.length > vaultOriginLimit) return 'At most $vaultOriginLimit sites for one login.';
    for (final o in origins) {
      final p = originProblem(o);
      if (p.isNotEmpty) return '$o: $p';
    }
    if (_isNew && _password.text.isEmpty) return 'Give the password.';
    return '';
  }

  Future<void> _save() async {
    final problem = _problem();
    if (problem.isNotEmpty) return setState(() => _error = problem);
    setState(() {
      _busy = true;
      _error = '';
    });
    final api = ref.read(apiProvider)!;
    final fields = <String, dynamic>{
      'label': _label.text.trim(),
      'origins': splitOrigins(_origins.text),
      'username': _username.text.trim(),
      'notes': _notes.text.trim(),
      // Absent keeps the stored one; the box's text goes nowhere else.
      if (_replacing && _password.text.isNotEmpty) 'password': _password.text,
      if (_removeTotp || _totp.text.trim().isNotEmpty) 'totp_secret': _removeTotp ? '' : _totp.text.trim(),
    };
    try {
      _isNew ? await api.createVaultEntry(fields) : await api.updateVaultEntry(widget.entry!.id, fields);
    } on ApiException catch (e) {
      // The server's sentence, as it is ("Use https for …").
      if (mounted) {
        setState(() {
          _busy = false;
          _error = errorText(e);
        });
      }
      return;
    } finally {
      // Sent or refused: a retry asks for the secrets again.
      fields.remove('password');
      fields.remove('totp_secret');
      if (mounted) {
        _password.clear();
        _totp.clear();
      }
    }
    if (mounted) Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return UnsavedGuard(
        changed: () => _changed,
        fields: [_label, _origins, _username, _notes, _password, _totp],
        child: _scaffold(theme));
  }

  Widget _scaffold(ThemeData theme) {
    return Scaffold(
      appBar: AppBar(title: Text(_isNew ? 'New saved login' : 'Edit saved login'), actions: [
        TextButton(onPressed: _busy ? null : _save, child: const Text('Save')),
      ]),
      body: ListView(padding: const EdgeInsets.all(16), children: [
        TextField(
          controller: _label,
          maxLength: vaultLabelLimit,
          decoration: const InputDecoration(labelText: 'Label', hintText: 'Gazette', counterText: ''),
        ),
        TextField(
          controller: _origins,
          minLines: 1,
          maxLines: vaultOriginLimit,
          keyboardType: TextInputType.url,
          autocorrect: false,
          decoration: const InputDecoration(
            labelText: 'Sites',
            hintText: 'https://example.org',
            helperText: 'One address per line, with http:// or https://. The login is typed only into a page of exactly these sites. If the site redirects to another host, add that host too.',
            helperMaxLines: 3,
          ),
        ),
        TextField(
          controller: _username,
          autocorrect: false,
          enableSuggestions: false,
          decoration: const InputDecoration(labelText: 'User name'),
        ),
        _passwordField(theme),
        ..._totpFields(),
        TextField(
          controller: _notes,
          minLines: 1,
          maxLines: 4,
          decoration: const InputDecoration(labelText: 'Notes (optional)'),
        ),
        if (_error.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 12),
            child: Semantics(
              liveRegion: true,
              child: Text(_error, key: const ValueKey('vault-error'), style: TextStyle(color: theme.colorScheme.error)),
            ),
          ),
      ]),
    );
  }

  List<Widget> _totpFields() {
    final configured = widget.entry?.totp == true;
    return [
      TextField(
        key: const ValueKey('vault-totp-secret'),
        controller: _totp,
        enabled: !_removeTotp,
        obscureText: true,
        autocorrect: false,
        enableSuggestions: false,
        enableIMEPersonalizedLearning: false,
        keyboardType: TextInputType.visiblePassword,
        decoration: InputDecoration(
          labelText: configured ? 'New one-time-code setup key' : 'One-time-code setup key (optional)',
          helperText: configured ? 'One-time code configured. Leave empty to keep it.' : 'Use the base32 setup key from the site.',
        ),
      ),
      if (configured)
        CheckboxListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Remove one-time code'),
          value: _removeTotp,
          onChanged: (value) => setState(() {
            _removeTotp = value == true;
            if (_removeTotp) _totp.clear();
          }),
        ),
    ];
  }

  /// A stored password is never shown and never loaded: there is only
  /// "Replace password", which opens an empty box.
  Widget _passwordField(ThemeData theme) {
    if (!_replacing) {
      return ListTile(
        contentPadding: EdgeInsets.zero,
        title: const Text('Password'),
        subtitle: const Text('Stored on the server. It cannot be shown, only replaced.'),
        trailing: TextButton(onPressed: () => setState(() => _replacing = true), child: const Text('Replace password')),
      );
    }
    return TextField(
      key: const ValueKey('vault-password'),
      controller: _password,
      // A password to every keyboard and autofill service: not learned,
      // not suggested, not shown.
      obscureText: true,
      autocorrect: false,
      enableSuggestions: false,
      enableIMEPersonalizedLearning: false,
      keyboardType: TextInputType.visiblePassword,
      autofillHints: const [AutofillHints.password],
      decoration: InputDecoration(
        labelText: _isNew ? 'Password' : 'New password',
        helperText: _isNew ? 'Sent to the server once and kept only there.' : 'Left empty, the stored password stays.',
      ),
    );
  }
}
