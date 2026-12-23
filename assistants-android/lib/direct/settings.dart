import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../state/providers.dart';
import 'keys.dart';
import '../ui/format.dart';
import 'controller.dart';
import 'provider.dart';

class DirectSettings extends ConsumerStatefulWidget {
  const DirectSettings({super.key});
  @override
  ConsumerState<DirectSettings> createState() => _Settings();
}

class _Settings extends ConsumerState<DirectSettings> {
  late final c = ref.read(directProvider)!;
  final manual = TextEditingController(), code = TextEditingController();
  late final model = TextEditingController(text: c.keys.model);
  bool busy = false;
  String note = '';
  @override
  void dispose() {
    manual.dispose();
    code.dispose();
    model.dispose();
    super.dispose();
  }

  Future<void> act(Future<void> Function() task) async {
    if (busy) return;
    setState(() {
      busy = true;
      note = '';
    });
    try {
      await task();
      note = 'Saved';
      c.changed();
    } on Object {
      note = 'Could not save. Check the key, pairing code and HTTPS connection.';
    }
    if (mounted) setState(() => busy = false);
  }

  Future<void> useManual() async {
    final router = OpenRouter();
    try {
      final key = manual.text.trim();
      if (key.isEmpty) throw const FormatException();
      await router.validate(key);
      await c.keys.manual(key);
      if (!c.keys.enabled) await c.enable(true);
      manual.clear();
    } finally {
      router.close();
    }
  }

  @override
  Widget build(BuildContext context) {
    final k = c.keys;
    final models = ref.watch(modelsProvider).value ?? [];
    return Scaffold(
      appBar: AppBar(title: const Text('Direct mode')),
      body: ListenableBuilder(
        listenable: c,
        builder: (_, _) => ListView(
          padding: const EdgeInsets.all(16),
          children: [
            SwitchListTile(
              title: const Text('Enable Direct mode'),
              value: k.enabled,
              onChanged: (v) => act(() => c.enable(v)),
            ),
            const Text(
              'When the server does not answer, an open chat goes on by itself with OpenRouter: the bot persona, recent messages and your files are sent there, and the model can search the web and open pages through it. What was said is saved in the same chat when the server is back. Server spending limits do not apply. Revoking a phone stops future downloads. Rotate the key at OpenRouter to invalidate existing copies.',
            ),
            ...pairing(k),
            ...keySelection(k),
            ...modelSelection(k, models.map((m) => m.id)),
            Text('${c.threads.length} conversations waiting for the server'),
            if (k.enabled)
              FutureBuilder(
                future: c.sync.database.then((db) => db.usage()),
                builder: (_, snapshot) {
                  final sizes = snapshot.data;
                  if (sizes == null) return const SizedBox.shrink();
                  return Text('${sizes.$1} cached chats · ${fileSize(sizes.$2)} encrypted data');
                },
              ),
            const Text(
              'Signing out or changing servers clears this phone’s Direct mode history and keys, including unsynced conversations.',
            ),
            if (busy) const LinearProgressIndicator(),
            Text(note),
          ],
        ),
      ),
    );
  }

  List<Widget> pairing(DirectKeys k) => [
    const Divider(),
    Text(
      k.device.isEmpty ? 'Not paired' : 'Paired device · ${k.device.length >= 8 ? k.device.substring(0, 8) : k.device}',
    ),
    if (k.device.isEmpty) ...[
      const Text('Run assistantsd pair-device on the server. Enter the code within five minutes. HTTPS is required.'),
      TextField(
        controller: code,
        obscureText: true,
        autocorrect: false,
        enableSuggestions: false,
        decoration: const InputDecoration(labelText: 'Pairing code'),
      ),
      FilledButton(
        onPressed: () => act(() async {
          await k.pair(code.text.trim());
          if (!k.enabled) await c.enable(true);
          code.clear();
        }),
        child: const Text('Pair phone'),
      ),
    ] else ...[
      Text('Last key sync · ${k.updated}'),
      Wrap(
        children: [
          TextButton(onPressed: () => act(k.refresh), child: const Text('Refresh key')),
          TextButton(onPressed: () => act(k.unpair), child: const Text('Unpair device')),
        ],
      ),
    ],
  ];

  List<Widget> keySelection(DirectKeys k) => [
    Text(k.custom ? 'Using custom key' : 'Using server key'),
    FutureBuilder(
      future: k.key(),
      builder: (_, s) {
        final v = s.data ?? '';
        return Text(v.length > 4 ? '••••••••${v.substring(v.length - 4)}' : 'No key available');
      },
    ),
    if (k.custom) TextButton(onPressed: () => act(() => k.manual('')), child: const Text('Use server key')),
    TextField(
      controller: manual,
      obscureText: true,
      enableSuggestions: false,
      autocorrect: false,
      decoration: const InputDecoration(labelText: 'Custom OpenRouter key'),
    ),
    OutlinedButton(onPressed: () => act(useManual), child: const Text('Validate and use custom key')),
  ];

  List<Widget> modelSelection(DirectKeys k, Iterable<String> models) => [
    TextField(
      controller: model,
      decoration: const InputDecoration(labelText: 'Fallback OpenRouter model', hintText: 'provider/model'),
    ),
    for (final m in models.where((m) => m.startsWith('openrouter/')))
      ListTile(title: Text(m.substring(11)), onTap: () => model.text = m.substring(11)),
    OutlinedButton(
      onPressed: () => act(() async {
        final value = model.text.trim();
        if (value.isNotEmpty && !RegExp(r'^[A-Za-z0-9_.-]+/[A-Za-z0-9_.:/-]+$').hasMatch(value)) {
          throw const FormatException();
        }
        await k.prefs.setString('${k.prefix}model', value);
      }),
      child: const Text('Save model'),
    ),
  ];
}
