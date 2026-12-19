/// Share links (docs/API.md, "Shares"): a public, read-only snapshot of
/// a chat, or of one answer with its question, behind a link nobody can
/// guess. Only on a server that has them switched on.
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/chat.dart';
import '../../net/api.dart';
import '../../state/providers.dart';

/// Said wherever a link is made or shown.
const shareWarning = 'Anyone with this link can read it.';

/// How long a link lives, in days; 0 stays until it is revoked.
const shareExpiries = [(0, 'Never'), (1, '1 day'), (7, '7 days'), (30, '30 days')];
const shareDefaultDays = 7;

/// The sheet that makes a link to [chat], or to its [entries] alone
/// (one answer and its question). [entries] is asked for at "Create":
/// finding them may need the chat's history. Null from it: the message
/// could not be found.
Future<void> showShareLinkSheet(BuildContext context,
        {required String bot,
        required String chat,
        required String title,
        Future<List<String>?> Function()? entries}) =>
    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      builder: (_) => _ShareLinkSheet(bot: bot, chat: chat, title: title, entries: entries),
    );

class _ShareLinkSheet extends ConsumerStatefulWidget {
  const _ShareLinkSheet({required this.bot, required this.chat, required this.title, this.entries});
  final String bot;
  final String chat;
  final String title;
  final Future<List<String>?> Function()? entries;

  @override
  ConsumerState<_ShareLinkSheet> createState() => _ShareLinkSheetState();
}

class _ShareLinkSheetState extends ConsumerState<_ShareLinkSheet> {
  late final _title = TextEditingController(text: widget.title);
  int _days = shareDefaultDays;
  bool _photos = false;
  bool _working = false;
  String _error = '';

  /// The link, once it exists.
  String _link = '';

  @override
  void dispose() {
    _title.dispose();
    super.dispose();
  }

  /// Makes the link and hands it to the system's share sheet at once.
  Future<void> _create() async {
    final api = ref.read(apiProvider);
    if (api == null || _working) return;
    setState(() {
      _working = true;
      _error = '';
    });
    try {
      final entries = await widget.entries?.call();
      if (widget.entries != null && entries == null) return _failed('This message could not be found in the chat\'s history.');
      final share = await api.createShare(widget.bot, widget.chat,
          entries: entries, title: _title.text.trim(), expiresDays: _days, photos: _photos);
      if (!mounted) return;
      setState(() {
        _link = api.shareLink(share);
        _working = false;
      });
      unawaited(_send());
    } on ApiException catch (e) {
      _failed(switch (e) {
        ApiException(kind: ApiFailure.busy) => 'The chat is answering. Share it when it is done.',
        ApiException(code: 'shares_off') => 'Share links are switched off on the server.',
        ApiException(kind: ApiFailure.tooLarge) => 'Too much text for one link (over 5 MB).',
        _ => e.message,
      });
    }
  }

  void _failed(String why) {
    if (mounted) {
      setState(() {
        _working = false;
        _error = why;
      });
    }
  }

  Future<void> _send() => ref.read(shareProvider).shareText(_link, subject: _title.text.trim());

  void _copy() {
    unawaited(Clipboard.setData(ClipboardData(text: _link)));
    ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Link copied')));
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return SafeArea(
      child: Padding(
        // Above the keyboard while the title is typed.
        padding: EdgeInsets.fromLTRB(16, 16, 16, 16 + MediaQuery.viewInsetsOf(context).bottom),
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(widget.entries == null ? 'Share chat as link' : 'Share as link', style: theme.textTheme.titleMedium),
          const SizedBox(height: 12),
          if (_link.isEmpty) ..._form(theme) else ..._made(theme),
        ]),
      ),
    );
  }

  List<Widget> _form(ThemeData theme) => [
        TextField(controller: _title, decoration: const InputDecoration(labelText: 'Title', border: OutlineInputBorder())),
        const SizedBox(height: 12),
        Text('Expires', style: theme.textTheme.labelLarge),
        const SizedBox(height: 4),
        Wrap(spacing: 6, children: [
          for (final (days, label) in shareExpiries)
            ChoiceChip(label: Text(label), selected: _days == days, onSelected: (_) => setState(() => _days = days)),
        ]),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Include photos'),
          subtitle: const Text('Off: pictures appear as "[photo]".'),
          value: _photos,
          onChanged: (v) => setState(() => _photos = v),
        ),
        _Warning(theme),
        if (_error.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(_error, style: TextStyle(color: theme.colorScheme.error)),
          ),
        const SizedBox(height: 12),
        Align(
          alignment: Alignment.centerRight,
          child: FilledButton(onPressed: _working ? null : _create, child: Text(_working ? 'Creating…' : 'Create')),
        ),
      ];

  List<Widget> _made(ThemeData theme) => [
        SelectableText(_link),
        const SizedBox(height: 8),
        _Warning(theme),
        const SizedBox(height: 12),
        Row(mainAxisAlignment: MainAxisAlignment.end, children: [
          TextButton.icon(onPressed: _copy, icon: const Icon(Icons.copy, size: 18), label: const Text('Copy')),
          const SizedBox(width: 8),
          FilledButton.icon(
              onPressed: () => unawaited(_send()), icon: const Icon(Icons.share_outlined, size: 18), label: const Text('Share')),
        ]),
      ];
}

class _Warning extends StatelessWidget {
  const _Warning(this.theme);
  final ThemeData theme;

  @override
  Widget build(BuildContext context) => Row(children: [
        Icon(Icons.public, size: 16, color: theme.colorScheme.outline),
        const SizedBox(width: 6),
        Expanded(child: Text(shareWarning, style: theme.textTheme.bodySmall)),
      ]);
}

/// When a share ends, for the list: "expires 26 Dec", "no expiry".
String shareExpiry(ShareInfo s, String Function(DateTime?) format) =>
    s.expires == null ? 'no expiry' : 'expires ${format(s.expires)}';
