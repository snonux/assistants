/// Export from the chat menu. The server writes the file
/// (GET …/export), the app shares it or saves it.
library;

import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/chat.dart';
import '../../net/api.dart';
import '../../state/providers.dart';
import '../file_viewer.dart';

/// Asks whether the tools' details go along, and where the file goes.
/// [onError] hears what the server refused, after it was shown (a 404
/// on a temporary chat is its end).
Future<void> showExportSheet(BuildContext context, WidgetRef ref,
        {required String bot, required String chat, bool html = false, void Function(ApiException)? onError}) =>
    showModalBottomSheet<void>(context: context, builder: (_) => _ExportSheet(bot: bot, chat: chat, html: html, onError: onError));

class _ExportSheet extends ConsumerStatefulWidget {
  const _ExportSheet({required this.bot, required this.chat, required this.html, this.onError});
  final String bot;
  final String chat;
  final bool html;
  final void Function(ApiException)? onError;

  @override
  ConsumerState<_ExportSheet> createState() => _ExportSheetState();
}

class _ExportSheetState extends ConsumerState<_ExportSheet> {
  bool _tools = false;
  bool _working = false;

  /// Loads the export and hands it to the share sheet or to "save as".
  /// The sheet closes first: both open a system screen over the app.
  Future<void> _export({required bool share}) async {
    final api = ref.read(apiProvider);
    if (api == null || _working) return;
    final messenger = ScaffoldMessenger.of(context), nav = Navigator.of(context);
    final route = ModalRoute.of(context);
    final saver = ref.read(saverProvider), channel = ref.read(shareProvider);
    setState(() => _working = true);
    final Download file;
    try {
      file = await api.export(widget.bot, widget.chat, tools: _tools, html: widget.html);
    } on ApiException catch (e) {
      if (!mounted || route?.isCurrent != true) return;
      nav.pop();
      messenger.showSnackBar(SnackBar(content: Text(e.message)));
      widget.onError?.call(e);
      return;
    }
    // The route stops being current as soon as its exit animation starts.
    if (!mounted || route?.isCurrent != true) return;
    nav.pop();
    final bytes = Uint8List.fromList(file.bytes);
    final mime = widget.html ? 'text/html' : 'text/markdown';
    if (share) return shareBytes(channel, messenger, file.name, bytes, mime, subject: file.name);
    await saveFile(saver, messenger, file.name, bytes, mime);
  }

  @override
  Widget build(BuildContext context) => SafeArea(
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          ListTile(title: Text(widget.html ? 'Export as HTML' : 'Export as Markdown')),
          SwitchListTile(
            title: const Text('With tool details'),
            subtitle: const Text('What the bot searched, read and ran.'),
            value: _tools,
            onChanged: _working ? null : (v) => setState(() => _tools = v),
          ),
          ListTile(
            leading: const Icon(Icons.share_outlined),
            title: const Text('Share'),
            enabled: !_working,
            onTap: () => unawaited(_export(share: true)),
          ),
          ListTile(
            leading: const Icon(Icons.download_outlined),
            title: const Text('Save to…'),
            enabled: !_working,
            onTap: () => unawaited(_export(share: false)),
          ),
        ]),
      );
}
