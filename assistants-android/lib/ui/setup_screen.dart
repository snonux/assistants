import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../direct/settings.dart';
import '../direct/controller.dart';
import '../chat/reader.dart';
import '../editing/modal.dart';
import '../net/endpoint.dart';
import '../net/server_check.dart';
import '../platform/tts.dart';
import '../state/providers.dart';
import '../storage/store.dart';
import 'chat/temporary.dart';
import 'notify_setting.dart';
import 'queue_banner.dart';
import 'schedules_screen.dart';
import 'shares_screen.dart';
import 'sync_screen.dart';
import 'vault_screen.dart';
import 'theme_picker.dart';

/// The server's address and password; a reverse proxy's login only when
/// the server sits behind one (collapsed unless one is saved).
/// "Test" runs the three-step check; Save stores without it, so a server
/// that is down today can still be set up.
class SetupScreen extends ConsumerStatefulWidget {
  const SetupScreen({super.key, this.firstRun = false});

  /// Shown instead of the home screen: no back button, and saving shows
  /// the bots in its place.
  final bool firstRun;

  @override
  ConsumerState<SetupScreen> createState() => _SetupScreenState();
}

class _SetupScreenState extends ConsumerState<SetupScreen> {
  final _form = GlobalKey<FormState>();
  late final ServerSettings? _saved = ref.read(serverProvider);
  late final _url = TextEditingController(text: _saved?.primaryUrl);
  late final _fallback = TextEditingController(text: _saved?.fallbackUrl);
  late bool _onFallback = _saved?.onFallback ?? false;
  late final _user = TextEditingController(text: _saved?.username);
  late final _password = TextEditingController(text: _saved?.password);
  late final _token = TextEditingController(text: _saved?.token);
  late bool _showFallback = _fallback.text.isNotEmpty;
  bool _testing = false;
  bool _showSecrets = false;
  CheckResult? _result;

  @override
  void dispose() {
    for (final c in [_url, _fallback, _user, _password, _token]) {
      c.dispose();
    }
    super.dispose();
  }

  ServerSettings _settings() {
    final primary = normalizeBaseUrl(_url.text).toString();
    final fallback = _fallback.text.trim().isEmpty ? '' : normalizeBaseUrl(_fallback.text).toString();
    return ServerSettings(
      url: _onFallback ? fallback : primary,
      otherUrl: _onFallback ? primary : fallback,
      onFallback: _onFallback,
      username: _user.text.trim(),
      password: _password.text,
      token: _token.text.trim(),
    );
  }

  Future<void> _test() async {
    if (!_form.currentState!.validate()) return;
    setState(() {
      _testing = true;
      _result = null;
    });
    CheckResult result;
    try {
      result = await checkServer(_settings().endpoint, ref.read(transportProvider));
    } on Object catch (e) {
      // Never leave the form stuck on "Testing…".
      result = CheckResult(false, 'Connection error ($e)');
    }
    if (mounted) {
      setState(() {
        _testing = false;
        _result = result;
      });
    }
  }

  Future<void> _save() async {
    if (!_form.currentState!.validate()) return;
    if (_saved != null && !switchesBackend(_saved, _settings()) && _saved.endpoint.base != _settings().endpoint.base) {
      final direct = ref.read(directProvider);
      final queue = ref.read(queueProvider);
      if (!queue.isEmpty || queue.held > 0 || (direct != null && (direct.keys.enabled || direct.threads.isNotEmpty))) {
        final change = await showDialog<bool>(
          context: context,
          builder: (context) => AlertDialog(
            title: const Text('Change server?'),
            content: const Text('This clears the Direct mode keys and local conversations, including unsynced replies. Queued messages are also cleared.'),
            actions: [
              TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
              FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Change server')),
            ],
          ),
        );
        if (change != true || !mounted) return;
      }
    }
    await ref.read(serverProvider.notifier).save(_settings());
    ref.invalidate(botsProvider);
    ref.invalidate(infoProvider);
    ref.invalidate(modelsProvider);
    if (mounted && !widget.firstRun) Navigator.of(context).pop();
  }

  void _edited(String _) {
    if (_result != null) setState(() => _result = null);
  }

  Widget _secret(TextEditingController c, String label, {String? helper}) => TextFormField(
    controller: c,
    obscureText: !_showSecrets,
    autocorrect: false,
    enableSuggestions: false,
    onChanged: _edited,
    decoration: InputDecoration(
      labelText: label,
      helperText: helper,
      suffixIcon: IconButton(
        tooltip: _showSecrets ? 'Hide secrets' : 'Show secrets',
        icon: Icon(_showSecrets ? Icons.visibility_off : Icons.visibility),
        onPressed: () => setState(() => _showSecrets = !_showSecrets),
      ),
    ),
  );

  List<Widget> _fields() => [
    TextFormField(
      controller: _url,
      keyboardType: TextInputType.url,
      autocorrect: false,
      onChanged: (v) => setState(() => _result = null),
      validator: (v) => validateServerUrl(v ?? ''),
      decoration: const InputDecoration(labelText: 'Server address', hintText: 'https://bots.example.org'),
    ),
    _secret(_token, 'Password', helper: 'The server\'s password'),
    if (_showFallback) TextFormField(
      controller: _fallback,
      keyboardType: TextInputType.url,
      autocorrect: false,
      onChanged: (_) => setState(() => _result = null),
      validator: (v) => !_onFallback && (v ?? '').trim().isEmpty ? null : validateServerUrl(v ?? ''),
      decoration: const InputDecoration(labelText: 'Fallback address (optional)'),
    ),
    if (_showFallback) SwitchListTile(
      contentPadding: EdgeInsets.zero,
      title: const Text('Use fallback server'),
      subtitle: const Text('Both servers share offline work and the app password. '
          'Queued messages and Direct conversations sync to the selected server. '
          'Only the primary gets the proxy login.'),
      value: _onFallback,
      onChanged: _testing ? null : (value) => setState(() {
        _onFallback = value;
        _result = null;
      }),
    ),
    const SizedBox(height: 8),
    ExpansionTile(
      title: const Text('Reverse proxy login (only if your server has one)'),
      initiallyExpanded: (_saved?.username ?? '').isNotEmpty,
      tilePadding: EdgeInsets.zero,
      childrenPadding: const EdgeInsets.only(bottom: 8),
      children: [
        TextFormField(
          controller: _user,
          autocorrect: false,
          enableSuggestions: false,
          onChanged: _edited,
          decoration: const InputDecoration(labelText: 'Proxy user name'),
        ),
        _secret(_password, 'Proxy password'),
      ],
    ),
  ];

  @override
  Widget build(BuildContext context) {
    final result = _result;
    return Scaffold(
      appBar: AppBar(title: Text(widget.firstRun ? 'Server' : 'Settings'), automaticallyImplyLeading: !widget.firstRun,
        actions: [
          if (!_showFallback) TextButton(
            onPressed: () => setState(() => _showFallback = true),
            child: const Text('Add fallback'),
          ),
        ],
      ),
      body: Form(
        key: _form,
        child: ListView(
          padding: const EdgeInsets.all(16),
          children: [
            if (widget.firstRun)
              const Padding(
                padding: EdgeInsets.only(bottom: 8),
                child: Text('Connect the app to your assistants server.'),
              ),
            ..._fields(),
            const SizedBox(height: 16),
            if ((_onFallback ? _fallback : _url).text.trim().toLowerCase().startsWith('http://'))
              const _Notice(Icons.lock_open, 'http:// sends your password and messages unencrypted.', warn: true),
            if (result != null)
              _Notice(result.ok ? Icons.check_circle_outline : Icons.error_outline, result.message, warn: !result.ok),
            Row(
              children: [
                OutlinedButton(onPressed: _testing ? null : _test, child: Text(_testing ? 'Testing…' : 'Test')),
                const SizedBox(width: 12),
                FilledButton(onPressed: _testing ? null : _save, child: const Text('Save')),
              ],
            ),
            if (!widget.firstRun) const EditorKeysSetting(),
            if (!widget.firstRun) const BiometricSetting(),
            if (!widget.firstRun) const ReadAloudSetting(),
            if (!widget.firstRun) const NotifySetting(),
            if (!widget.firstRun) const TemporarySetting(),
            if (!widget.firstRun) const BackgroundRetrySetting(),
            if (!widget.firstRun) const ScheduledTasksEntry(),
            if (!widget.firstRun) ListTile(leading: const Icon(Icons.sync), title: const Text("Sync and timeline"),
              onTap: () => Navigator.push(context, MaterialPageRoute(builder: (_) => const SyncScreen()))),
            if (!widget.firstRun) const SharedLinksEntry(),
            if (!widget.firstRun) const SavedLoginsEntry(),
            if (!widget.firstRun) const ThemeSetting(),
            if (!widget.firstRun)
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: const Icon(Icons.bolt_outlined),
                trailing: const Icon(Icons.chevron_right),
                title: const Text('Direct mode'),
                subtitle: const Text('OpenRouter key, model and device pairing'),
                onTap: () => Navigator.push(context, MaterialPageRoute<void>(builder: (_) => const DirectSettings())),
              ),
            if (!widget.firstRun) const SignOut(),
          ],
        ),
      ),
    );
  }
}

class _Notice extends StatelessWidget {
  const _Notice(this.icon, this.text, {this.warn = false});
  final IconData icon;
  final String text;
  final bool warn;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Padding(
      padding: const EdgeInsets.only(bottom: 16),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(icon, color: warn ? scheme.error : scheme.primary),
          const SizedBox(width: 12),
          Expanded(child: Text(text)),
        ],
      ),
    );
  }
}

/// "Editor keys": Vi or Helix modal editing in the multi-line fields
/// with a hardware keyboard. Stored and applied at once, without Save,
/// on the phone and on the server (so the other clients follow).
class EditorKeysSetting extends ConsumerWidget {
  const EditorKeysSetting({super.key});

  /// A server that did not take the change is said once; the choice
  /// still applies on this phone.
  Future<void> _choose(BuildContext context, WidgetRef ref, EditorKeys keys) async {
    final messenger = ScaffoldMessenger.of(context);
    final error = await ref.read(editorKeysProvider.notifier).set(keys);
    if (error == null) return;
    messenger.showSnackBar(SnackBar(content: Text('Not saved on the server ($error). It applies on this phone only.')));
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final keys = ref.watch(editorKeysProvider);
    return Padding(
      padding: const EdgeInsets.only(top: 32),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Editor keys', style: Theme.of(context).textTheme.titleMedium),
          const SizedBox(height: 4),
          const Text(
            'With a hardware keyboard, the message box and the other long text fields can use '
            'Vi or Helix keys. Esc leaves insert mode.',
          ),
          const SizedBox(height: 12),
          SegmentedButton<EditorKeys>(
            segments: const [
              ButtonSegment(value: EditorKeys.standard, label: Text('Standard')),
              ButtonSegment(value: EditorKeys.vi, label: Text('Vi')),
              ButtonSegment(value: EditorKeys.helix, label: Text('Helix')),
            ],
            selected: {keys},
            onSelectionChanged: (s) => unawaited(_choose(context, ref, s.single)),
          ),
        ],
      ),
    );
  }
}

/// "Unlock with fingerprint": a local lock in front of the chats and
/// drafts kept on this phone. It does not replace the server password.
class BiometricSetting extends ConsumerWidget {
  const BiometricSetting({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final can = ref.watch(biometricAvailableProvider).value;
    final on = ref.watch(biometricLockProvider);
    // Not offered without a screen lock on the phone; but one that is on
    // can always be switched off. When the phone's lock was removed, the
    // app asked for the server's password at every start, and the switch
    // that ends it was hidden.
    if (!on && can != true) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 24),
      child: SwitchListTile(
        contentPadding: EdgeInsets.zero,
        title: const Text('Unlock with fingerprint'),
        subtitle: Text(can == false
            ? 'This phone has no screen lock now, so each start asks for the server password. '
                'Switch this off, or set a screen lock again.'
            : "Ask for your fingerprint or the phone's screen lock before showing the chats kept on this phone."),
        value: on,
        onChanged: (v) async {
          final messenger = ScaffoldMessenger.of(context);
          if (!await ref.read(biometricLockProvider.notifier).set(v)) {
            messenger.showSnackBar(const SnackBar(content: Text('The phone could not confirm it is you.')));
          }
        },
      ),
    );
  }
}

/// "Read aloud": whether live answers are spoken, with which voice and
/// how fast. Kept on the phone (the engine and its voices are the
/// phone's). Not shown at all on a phone without a text-to-speech engine.
class ReadAloudSetting extends ConsumerWidget {
  const ReadAloudSetting({super.key});

  /// The voices by language, Automatic first.
  Future<void> _pickVoice(BuildContext context, WidgetRef ref, ReadSettings now) async {
    final voices = await ref.read(ttsProvider).voices();
    if (!context.mounted) return;
    final picked = await showModalBottomSheet<String>(
      context: context,
      builder: (sheet) => SafeArea(
        child: ListView(children: [
          ListTile(
            title: const Text('Automatic'),
            subtitle: const Text('The answer\'s language when the phone has a voice for it, else the phone\'s.'),
            selected: now.voice.isEmpty,
            onTap: () => Navigator.pop(sheet, ''),
          ),
          for (final v in voices)
            ListTile(
              title: Text(v.locale),
              subtitle: Text(v.name),
              selected: now.voice == v.id,
              onTap: () => Navigator.pop(sheet, v.id),
            ),
        ]),
      ),
    );
    if (picked != null) await ref.read(readSettingsProvider.notifier).set(now.copyWith(voice: picked));
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (!(ref.watch(ttsAvailableProvider).value ?? false)) return const SizedBox.shrink();
    final s = ref.watch(readSettingsProvider);
    final voice = TtsVoice.parse(s.voice);
    Future<void> set(ReadSettings next) => ref.read(readSettingsProvider.notifier).set(next);
    return Padding(
      padding: const EdgeInsets.only(top: 32),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Read aloud', style: Theme.of(context).textTheme.titleMedium),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Read answers aloud'),
          subtitle: const Text('An answer is spoken as it arrives. The speaker under an answer reads it either way.'),
          value: s.auto,
          onChanged: (v) => unawaited(set(s.copyWith(auto: v))),
        ),
        ListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Voice'),
          subtitle: Text(voice == null ? 'Automatic' : '${voice.locale} · ${voice.name}'),
          trailing: const Icon(Icons.chevron_right),
          onTap: () => unawaited(_pickVoice(context, ref, s)),
        ),
        Text('Speech rate: ${s.rate.toStringAsFixed(1)}×'),
        Slider(
          value: s.rate.clamp(ttsMinRate, ttsMaxRate),
          min: ttsMinRate,
          max: ttsMaxRate,
          divisions: 15,
          label: '${s.rate.toStringAsFixed(1)}×',
          onChanged: (v) => unawaited(set(s.copyWith(rate: (v * 10).round() / 10))),
        ),
      ]),
    );
  }
}

/// "Scheduled tasks": the tasks of all bots (each bot's own are in its
/// menu). Only on a server that has them (API level 3).
class ScheduledTasksEntry extends ConsumerWidget {
  const ScheduledTasksEntry({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (!ref.watch(level3Provider)) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 24),
      child: ListTile(
        contentPadding: EdgeInsets.zero,
        leading: const Icon(Icons.schedule),
        title: const Text('Scheduled tasks'),
        subtitle: const Text('Prompts your bots are sent at set times, for all bots.'),
        trailing: const Icon(Icons.chevron_right),
        onTap: () => openSchedules(context),
      ),
    );
  }
}

/// "Shared links": the public links made from chats, to open, share
/// again or revoke. Only on a server that has share links switched on.
class SharedLinksEntry extends ConsumerWidget {
  const SharedLinksEntry({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (!ref.watch(sharesProvider)) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(top: 24),
      child: ListTile(
        contentPadding: EdgeInsets.zero,
        leading: const Icon(Icons.link),
        title: const Text('Shared links'),
        subtitle: const Text('Open, share again or revoke the links you made.'),
        trailing: const Icon(Icons.chevron_right),
        onTap: () => openShares(context),
      ),
    );
  }
}

/// "Saved logins": the sites the bots' browser may sign in to. Shown
/// on every server; where it keeps none (an older one, or one without
/// a vault) the entry is disabled and says why.
class SavedLoginsEntry extends ConsumerWidget {
  const SavedLoginsEntry({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final info = ref.watch(infoProvider).value;
    if (info == null) return const SizedBox.shrink();
    final why = info.noVault;
    return Padding(
      padding: const EdgeInsets.only(top: 24),
      child: ListTile(
        contentPadding: EdgeInsets.zero,
        enabled: why.isEmpty,
        leading: const Icon(Icons.key_outlined),
        title: const Text('Saved logins'),
        subtitle: Text(why.isEmpty ? 'The sites your bots may sign in to. No password is ever shown.' : why),
        trailing: const Icon(Icons.chevron_right),
        onTap: () => openVault(context, ref),
      ),
    );
  }
}

/// "Sign out": the app forgets the server and its password and shows
/// the setup screen again. Asked first: the password is not kept
/// anywhere else on the phone.
class SignOut extends ConsumerWidget {
  const SignOut({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) => Padding(
        padding: const EdgeInsets.only(top: 32),
        child: Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(
            onPressed: () => unawaited(askSignOut(context, ref)),
            icon: const Icon(Icons.logout),
            label: const Text('Sign out'),
          ),
        ),
      );
}

/// Asks, then signs out (the settings' button and /logout).
Future<void> askSignOut(BuildContext context, WidgetRef ref) async {
  final nav = Navigator.of(context);
  final ok = await showDialog<bool>(
    context: context,
    builder: (context) => AlertDialog(
      title: const Text('Sign out?'),
      content: const Text('The app forgets this server and its password. Your bots and chats stay on the server. '
          'Direct mode keys and unsynced phone conversations will be erased.'),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
        FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Sign out')),
      ],
    ),
  );
  if (ok != true) return;
  // Every screen above the home goes first: they belong to the server.
  nav.popUntil((r) => r.isFirst);
  await ref.read(serverProvider.notifier).forget();
}

/// Opens the setup screen from the home screen's menu.
void openSetup(BuildContext context) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const SetupScreen())));
