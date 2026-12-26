import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/json.dart';
import '../net/api.dart';
import '../state/providers.dart';

String _date(Json row, String key) =>
    time(row, key)?.toLocal().toString() ?? 'Never';

class SyncScreen extends ConsumerStatefulWidget {
  const SyncScreen({super.key});
  @override
  ConsumerState<SyncScreen> createState() => _SyncScreenState();
}

class _SyncScreenState extends ConsumerState<SyncScreen> {
  Json? status;
  Json? timeline;
  bool busy = false;
  String error = '';

  @override
  void initState() {
    super.initState();
    _refresh();
  }

  Future<void> _refresh({bool sync = false}) async {
    if (busy) return;
    final api = ref.read(apiProvider);
    if (api == null) return;
    setState(() {
      busy = true;
      error = '';
    });
    try {
      if (sync) await api.send('POST', '/api/sync', json: {});
      final state = await api.getJson('/api/sync');
      final data = str(state, 'origin').isEmpty
          ? null
          : await api.getJson('/api/timeline');
      if (mounted) {
        setState(() {
          status = state;
          timeline = data;
        });
      }
    } on ApiException catch (e) {
      if (mounted) setState(() => error = e.message);
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> _review(String id) async {
    final api = ref.read(apiProvider);
    if (api == null || busy) return;
    try {
      final path = '/api/sync/${Uri.encodeComponent(id)}';
      final versions = await api.getJson(path);
      if (!mounted) return;
      final decision = await Navigator.push<Json>(
        context,
        MaterialPageRoute(builder: (_) => _Review(versions)),
      );
      if (!mounted || decision == null) return;
      await api.send('POST', path, json: decision);
      if (mounted) await _refresh();
    } on ApiException catch (e) {
      if (mounted) setState(() => error = e.message);
    }
  }

  List<Widget> _status(Json s) {
    final coordinator = str(s, 'role') == 'coordinator';
    final peer = str(s, 'role') == 'peer';
    return [
      ListTile(
        title: Text(
          coordinator
              ? 'Coordinator'
              : peer
              ? 'Peer'
              : 'Replication is off',
        ),
        subtitle: Text(
          peer
              ? 'Schedules are paused. Review changes on the coordinator.'
              : str(s, 'origin'),
        ),
      ),
      if (coordinator) ...[
        if (flag(s, 'offline')) const Text('Last attempt failed'),
        Text("Last contact  ${_date(s, 'last_contact')}"),
        Text("Last completed pass  ${_date(s, 'last_sync')}"),
        Text(
          "Sent ${integer(s, 'sent')} · Received ${integer(s, 'received')} · Deferred ${integer(s, 'deferred')}",
        ),
        FilledButton(
          onPressed: busy || flag(s, 'running')
              ? null
              : () => _refresh(sync: true),
          child: Text(flag(s, 'running') ? 'Sync in progress' : 'Sync now'),
        ),
        for (final c in objects(s, 'conflicts'))
          ListTile(
            title: const Text('Review conflict'),
            subtitle: Text(str(c, 'key')),
            onTap: busy ? null : () => _review(str(c, 'id')),
          ),
      ],
    ];
  }

  @override
  Widget build(BuildContext context) {
    final s = status, t = timeline;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Sync and timeline'),
        actions: [
          IconButton(
            onPressed: busy ? null : () => _refresh(),
            icon: const Icon(Icons.refresh),
            tooltip: 'Refresh',
          ),
        ],
      ),
      body: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          if (busy) const LinearProgressIndicator(),
          if (error.isNotEmpty) Text(error),
          if (s != null) ..._status(s),
          if (t == null && !busy && s != null)
            const Text('The server journal is disabled.'),
          if (t != null) ...[
            const Divider(),
            Text(
              'Recent activity',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            if (integer(t, 'dropped') > 0)
              Text("Missing observations: ${integer(t, 'dropped')}"),
            for (final e in objects(t, 'events'))
              ListTile(
                title: Text(str(e, 'kind')),
                subtitle: Text(
                  [
                    _date(e, 'recorded_at'),
                    if (str(e, 'chat').isNotEmpty) str(e, 'chat'),
                  ].join('\n'),
                ),
                trailing: integer(e, 'duration_us') == 0
                    ? null
                    : Text("${integer(e, 'duration_us') / 1000} ms"),
              ),
          ],
        ],
      ),
    );
  }
}

class _Review extends StatefulWidget {
  const _Review(this.data);
  final Json data;
  @override
  State<_Review> createState() => _ReviewState();
}

class _ReviewState extends State<_Review> {
  late final draft = TextEditingController(text: str(widget.data, 'proposal'));

  List<String> _legacyChoices(String key, bool local, bool remote) {
    if (key.startsWith('upload/')) return [];
    final editable = ['chat/', 'profile/', 'memory/'].any(key.startsWith);
    return [
      if (local) 'local',
      if (remote) 'remote',
      if (local && remote && editable) 'edit',
    ];
  }

  @override
  void dispose() {
    draft.dispose();
    super.dispose();
  }

  Future<void> _accept(String choice) async {
    final yes = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Apply this decision on both servers?'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Apply'),
          ),
        ],
      ),
    );
    if (yes == true && mounted) {
      Navigator.pop(context, {
        'choose': choice,
        'text': choice == 'edit' ? draft.text : '',
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final v = widget.data, key = str(v, 'key');
    bool exists(String side) => str(obj(v, side), 'hash').isNotEmpty;
    final profile = key.startsWith('profile/');
    final choices = v.containsKey('choices')
        ? strings(v, 'choices')
        : _legacyChoices(key, exists('local'), exists('remote'));
    return Scaffold(
      appBar: AppBar(title: const Text('Review conflict')),
      body: ListView(
        padding: const EdgeInsets.all(16),
        children: [
          Text(key),
          if (profile)
            const Text(
              'Only personas are shown. Keeping a side selects its full portable profile.',
            ),
          if (choices.isEmpty)
            const Text('This object requires manual reconciliation.')
          else ...[
            if (!profile && !key.startsWith('chat/') && !key.startsWith('memory/'))
              const Text(
                'Check this record on both servers before choosing which copy to keep.',
              ),
            for (final side in ['local', 'remote']) ...[
              const Divider(),
              Text(side == 'local' ? 'Coordinator' : 'Peer'),
              if (!exists(side))
                const Text('Removed')
              else if (str(v, '${side}_text').isNotEmpty)
                SelectableText(str(v, '${side}_text')),
              if (choices.contains(side))
                OutlinedButton(
                  onPressed: () => _accept(side),
                  child: Text(
                    side == 'local' ? 'Keep coordinator' : 'Keep peer',
                  ),
                ),
            ],
            if (choices.contains('edit')) ...[
              Text(
                key.startsWith('chat/')
                    ? 'Append a note to the coordinator chat and keep the peer history as a branch.'
                    : profile
                    ? 'Edit the coordinator persona. Other coordinator fields are retained.'
                    : 'Replace the memory text on both servers.',
              ),
              TextField(
                controller: draft,
                minLines: 4,
                maxLines: 10,
                decoration: const InputDecoration(
                  labelText: 'Draft for review',
                ),
              ),
              FilledButton(
                onPressed: () => _accept('edit'),
                child: const Text('Apply reviewed text'),
              ),
            ],
          ],
        ],
      ),
    );
  }
}
