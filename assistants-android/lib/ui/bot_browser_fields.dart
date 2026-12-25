/// The bot form's part about the headless browser (docs/API.md,
/// "Browser and vault"): the switch, what may be sent without asking,
/// the hosts that rule trusts, and which saved logins the bot may use.
library;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../models/vault.dart';
import '../state/providers.dart';
import 'unsaved_guard.dart' show closeKeyboard;
import 'vault_screen.dart';

class BrowserSection extends ConsumerWidget {
  const BrowserSection({super.key, required this.bot, required this.onChanged});
  final Bot bot;
  final ValueChanged<Bot> onChanged;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final info = ref.watch(infoProvider).value;
    // Until the server has said what it has, nothing is held against it.
    final why = info?.noBrowser ?? '';
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      SwitchListTile(
        title: const Text('Browser'),
        subtitle: Text(why.isEmpty
            ? 'It can open pages that need JavaScript, click, fill forms and download files. '
                'Sending a form asks you first, unless you allow more below.'
            : why),
        // What is stored stays visible; it has no effect on this server.
        value: bot.browser,
        onChanged: why.isEmpty ? (v) => onChanged(bot.copyWith(browser: v)) : null,
      ),
      if (bot.browser && why.isEmpty) ...[
        SubmitPolicyPicker(value: bot.browserSubmit, onChanged: (v) => onChanged(bot.copyWith(browserSubmit: v))),
        if (bot.browserSubmit == submitAllowDomains)
          DomainsEditor(domains: bot.browserDomains, onChanged: (d) => onChanged(bot.copyWith(browserDomains: d))),
        VaultPicker(
            selected: bot.vault, reason: info?.noVault ?? '', onChanged: (v) => onChanged(bot.copyWith(vault: v))),
      ],
    ]);
  }
}

/// "Sending forms": ask, allow the listed domains, or allow all, the
/// last with a plain warning.
class SubmitPolicyPicker extends StatelessWidget {
  const SubmitPolicyPicker({super.key, required this.value, required this.onChanged});
  final String value;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final known = submitLabels.containsKey(value) ? value : submitAsk;
    final help = switch (known) {
      submitAllowDomains => 'Sends to the sites below go through; every other send asks you in the chat.',
      submitAllowAll => allowAllWarning,
      _ => 'Every form and every request with data asks you in the chat first.',
    };
    final theme = Theme.of(context);
    // Under each other, not side by side: the longest choice needs the
    // whole width of a phone.
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Sending forms', style: theme.textTheme.bodyLarge),
        DropdownButton<String>(
          onTap: closeKeyboard,
          isExpanded: true,
          value: known,
          items: [for (final e in submitLabels.entries) DropdownMenuItem(value: e.key, child: Text(e.value))],
          onChanged: (v) => onChanged(v ?? submitAsk),
        ),
        Text(help,
            key: const ValueKey('submit-help'),
            style: known == submitAllowAll
                ? theme.textTheme.bodyMedium?.copyWith(color: scheme.error, fontWeight: FontWeight.w600)
                : theme.textTheme.bodySmall),
      ]),
    );
  }
}

/// The hosts "Allow the listed domains" trusts: chips to remove, a box
/// to add. What is typed is cut down to a host name, as the server
/// wants it; what is none is refused here, with why.
class DomainsEditor extends StatefulWidget {
  const DomainsEditor({super.key, required this.domains, required this.onChanged});
  final List<String> domains;
  final ValueChanged<List<String>> onChanged;

  @override
  State<DomainsEditor> createState() => _DomainsEditorState();
}

class _DomainsEditorState extends State<DomainsEditor> {
  final _box = TextEditingController();
  String _error = '';

  @override
  void dispose() {
    _box.dispose();
    super.dispose();
  }

  void _add() {
    final host = cleanDomain(_box.text);
    final error = host == null
        ? 'A domain is a host name like example.org: no path, no wildcard.'
        : widget.domains.length >= maxBrowserDomains
            ? 'At most $maxBrowserDomains domains.'
            : '';
    setState(() => _error = error);
    if (error.isNotEmpty) return;
    _box.clear();
    if (!widget.domains.contains(host)) widget.onChanged([...widget.domains, host!]);
  }

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          if (widget.domains.isEmpty)
            Text('No domain listed yet: every send still asks.', style: Theme.of(context).textTheme.bodySmall),
          Wrap(spacing: 6, children: [
            for (final d in widget.domains)
              InputChip(
                label: Text(d),
                deleteButtonTooltipMessage: 'Remove $d',
                onDeleted: () => widget.onChanged([for (final x in widget.domains) if (x != d) x]),
              ),
          ]),
          Row(children: [
            Expanded(
              child: TextField(
                controller: _box,
                autocorrect: false,
                keyboardType: TextInputType.url,
                onSubmitted: (_) => _add(),
                decoration: InputDecoration(
                    labelText: 'Add a domain',
                    hintText: 'example.org',
                    helperText: 'Its subdomains are allowed with it.',
                    errorText: _error.isEmpty ? null : _error),
              ),
            ),
            IconButton(tooltip: 'Add domain', icon: const Icon(Icons.add), onPressed: _add),
          ]),
        ]),
      );
}

/// The saved logins, read anew whenever the form opens: never a password.
final vaultProvider = FutureProvider.autoDispose<List<VaultEntry>>((ref) => requireApi(ref).vault());

/// Which saved logins the bot may use: one checkbox per login. Off,
/// with the reason, where the server keeps none.
class VaultPicker extends ConsumerWidget {
  const VaultPicker({super.key, required this.selected, required this.reason, required this.onChanged});
  final List<String> selected;

  /// Why the server keeps no logins; empty when it does.
  final String reason;
  final ValueChanged<List<String>> onChanged;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final head = Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
      child: Text('Saved logins it may use', style: Theme.of(context).textTheme.titleSmall),
    );
    if (reason.isNotEmpty) {
      return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        head,
        ListTile(enabled: false, title: Text(reason)),
      ]);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
      head,
      ...ref.watch(vaultProvider).when(
            data: (list) => _rows(context, ref, list),
            loading: () => const [LinearProgressIndicator()],
            error: (e, _) => [ListTile(title: Text('The saved logins could not be loaded ($e)'))],
          ),
    ]);
  }

  List<Widget> _rows(BuildContext context, WidgetRef ref, List<VaultEntry> list) => [
        if (list.isEmpty) const ListTile(title: Text('No saved logins yet.')),
        for (final e in list)
          CheckboxListTile(
            value: selected.contains(e.id),
            title: Text(e.label),
            subtitle: Text(e.origins.join(', '), maxLines: 2, overflow: TextOverflow.ellipsis),
            onChanged: (on) =>
                onChanged(on == true ? [...selected, e.id] : [for (final id in selected) if (id != e.id) id]),
          ),
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(
            icon: const Icon(Icons.key_outlined),
            label: const Text('Manage saved logins…'),
            // Back from there the list is read again.
            onPressed: () => openVault(context, ref),
          ),
        ),
      ];
}
