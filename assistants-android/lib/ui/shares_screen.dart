/// Settings → "Shared links": every link that is still valid, to open,
/// share again or revoke (GET /api/shares, DELETE /api/shares/{id}).
library;

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/chat.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'chat/markdown_view.dart';
import 'chat/share_link.dart';

const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/// "26 Dec 2026", in the phone's time; empty without a date.
String shareDate(DateTime? t) {
  if (t == null) return '';
  final l = t.toLocal();
  return '${l.day} ${_months[l.month - 1]} ${l.year}';
}

void openShares(BuildContext context) =>
    unawaited(Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => const SharesScreen())));

class SharesScreen extends ConsumerStatefulWidget {
  const SharesScreen({super.key});

  @override
  ConsumerState<SharesScreen> createState() => _SharesScreenState();
}

class _SharesScreenState extends ConsumerState<SharesScreen> {
  List<ShareInfo>? _shares;
  String _error = '';

  ApiClient get _api => ref.read(apiProvider)!;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final shares = await _api.shares();
      if (mounted) setState(() => _shares = shares);
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    }
  }

  /// Asked first: a revoked link is dead for everyone who has it.
  Future<void> _revoke(ShareInfo s) async {
    final messenger = ScaffoldMessenger.of(context);
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Revoke this link?'),
        content: Text('“${s.title}” can no longer be opened by anyone who has the link.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          FilledButton(onPressed: () => Navigator.pop(context, true), child: const Text('Revoke')),
        ],
      ),
    );
    if (ok != true) return;
    try {
      await _api.revokeShare(s.id);
    } on ApiException catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(e.message)));
      return;
    }
    if (mounted) setState(() => _shares = [for (final x in _shares ?? <ShareInfo>[]) if (x.id != s.id) x]);
  }

  void _act(String what, ShareInfo s) {
    final link = _api.shareLink(s);
    switch (what) {
      case 'open':
        openLink(link);
      case 'share':
        unawaited(ref.read(shareProvider).shareText(link, subject: s.title));
      case 'revoke':
        unawaited(_revoke(s));
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Shared links')),
        body: RefreshIndicator(onRefresh: _load, child: _body()),
      );

  Widget _body() {
    final shares = _shares;
    if (shares == null) {
      return _error.isEmpty ? const Center(child: CircularProgressIndicator()) : ListView(padding: const EdgeInsets.all(32), children: [Text(_error, textAlign: TextAlign.center)]);
    }
    if (shares.isEmpty) {
      return ListView(padding: const EdgeInsets.all(32), children: const [
        Text('No shared links. Make one from a chat\'s menu or from an answer.', textAlign: TextAlign.center),
      ]);
    }
    return ListView(children: [
      const Padding(padding: EdgeInsets.fromLTRB(16, 12, 16, 4), child: Text(shareWarning)),
      for (final s in shares) _tile(s),
    ]);
  }

  Widget _tile(ShareInfo s) => ListTile(
        title: Text(s.title.isEmpty ? 'Shared chat' : s.title, maxLines: 1, overflow: TextOverflow.ellipsis),
        subtitle: Text([
          // Whose chat it is, from a server that says (level 3).
          if (s.botName.isNotEmpty) s.botLabelText,
          'made ${shareDate(s.created)}',
          shareExpiry(s, shareDate),
          if (s.messages > 0) '${s.messages} ${s.messages == 1 ? 'message' : 'messages'}',
          if (s.photos) 'with photos',
        ].join(' · ')),
        onTap: () => _act('open', s),
        trailing: PopupMenuButton<String>(
          tooltip: 'Link actions',
          onSelected: (v) => _act(v, s),
          itemBuilder: (_) => const [
            PopupMenuItem(value: 'open', child: Text('Open')),
            PopupMenuItem(value: 'share', child: Text('Share again')),
            PopupMenuItem(value: 'revoke', child: Text('Revoke')),
          ],
        ),
      );
}
