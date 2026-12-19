/// Opening a file of the server: a sent attachment, or a file of the
/// agent's home. A picture is shown full screen, text is shown as text
/// (a Markdown file rendered, with its source one tap away),
/// all with "Share" and "Save"; anything else goes straight to the system's "save
/// as". The bytes come through the API client, since they need the
/// password.
library;

import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../net/api.dart';
import '../platform/pickers.dart';
import '../platform/share_intake.dart';
import '../state/providers.dart';
import 'auth_image.dart';
import 'chat/markdown_view.dart';

/// Text files larger than this are saved, not shown.
const textViewLimit = 1024 * 1024;

/// The text of [bytes] when it is text worth showing: valid UTF-8,
/// without NUL bytes, and not huge. Null otherwise.
String? viewableText(List<int> bytes) {
  if (bytes.length > textViewLimit || bytes.contains(0)) return null;
  try {
    return utf8.decode(bytes);
  } on FormatException {
    return null;
  }
}

/// Loads the file at [path] (with [query]) and opens it. [image] says
/// it is a picture; otherwise the name and the content decide.
Future<void> openServerFile(BuildContext context, WidgetRef ref,
    {required String path, Map<String, String>? query, required String name, bool image = false}) async {
  final api = ref.read(apiProvider);
  if (api == null) return;
  final messenger = ScaffoldMessenger.of(context);
  final nav = Navigator.of(context);
  final saver = ref.read(saverProvider);
  final Uint8List bytes;
  try {
    bytes = Uint8List.fromList(await api.bytes(path, query: query));
  } on ApiException catch (e) {
    messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    return;
  }
  final mime = mimeOf(name, bytes);
  final text = image || mime.startsWith('image/') ? null : viewableText(bytes);
  if (!image && !mime.startsWith('image/') && text == null) {
    return saveFile(saver, messenger, name, bytes, mime);
  }
  unawaited(nav.push(MaterialPageRoute<void>(builder: (_) => FileView(name: name, bytes: bytes, mime: mime, text: text))));
}

/// "Save as" for [bytes]; says when it is done or why it failed.
Future<void> saveFile(FileSaver saver, ScaffoldMessengerState messenger, String name, Uint8List bytes, String mime) async {
  try {
    if (await saver.save(name, bytes, mime)) messenger.showSnackBar(SnackBar(content: Text('Saved $name')));
  } on Exception catch (e) {
    messenger.showSnackBar(SnackBar(content: Text('$name could not be saved ($e)')));
  }
}

/// The system's share sheet with a file; says why when it fails.
Future<void> shareBytes(ShareChannel channel, ScaffoldMessengerState messenger, String name, Uint8List bytes, String mime,
    {String subject = ''}) async {
  try {
    await channel.shareFile(name, bytes, mime, subject: subject);
  } on Exception catch (e) {
    messenger.showSnackBar(SnackBar(content: Text('$name could not be shared ($e)')));
  }
}

/// Whether [name] is a Markdown file by its ending.
bool isMarkdownName(String name) => RegExp(r'\.(md|markdown)$', caseSensitive: false).hasMatch(name);

/// One file on screen: a picture to zoom, or text to read and select.
/// A Markdown file (a bot's report) is rendered like an answer; the
/// button in the bar switches to its source and back.
class FileView extends ConsumerStatefulWidget {
  const FileView({super.key, required this.name, required this.bytes, required this.mime, this.text});
  final String name;
  final Uint8List bytes;
  final String mime;

  /// Null for a picture.
  final String? text;

  @override
  ConsumerState<FileView> createState() => _FileViewState();
}

class _FileViewState extends ConsumerState<FileView> {
  late final bool _markdown = widget.text != null && isMarkdownName(widget.name);
  bool _source = false;

  @override
  Widget build(BuildContext context) {
    final name = widget.name, bytes = widget.bytes, mime = widget.mime;
    return Scaffold(
      appBar: AppBar(title: Text(name), actions: [
        if (_markdown)
          IconButton(
            tooltip: _source ? 'Show rendered' : 'Show source',
            icon: Icon(_source ? Icons.article_outlined : Icons.code),
            onPressed: () => setState(() => _source = !_source),
          ),
        IconButton(
          tooltip: 'Share',
          icon: const Icon(Icons.share_outlined),
          onPressed: () =>
              unawaited(shareBytes(ref.read(shareProvider), ScaffoldMessenger.of(context), name, bytes, mime)),
        ),
        IconButton(
          tooltip: 'Save',
          icon: const Icon(Icons.download_outlined),
          onPressed: () =>
              unawaited(saveFile(ref.read(saverProvider), ScaffoldMessenger.of(context), name, bytes, mime)),
        ),
      ]),
      body: _body(),
    );
  }

  Widget _body() {
    final text = widget.text;
    if (text == null) {
      return InteractiveViewer(
        maxScale: 8,
        child: Center(
          child: Image.memory(widget.bytes,
              semanticLabel: widget.name,
              errorBuilder: (_, _, _) => const Text('This picture cannot be shown. Save it to open it elsewhere.')),
        ),
      );
    }
    return SingleChildScrollView(
      padding: const EdgeInsets.all(12),
      child: _markdown && !_source && text.isNotEmpty
          // Selectable as a whole, like the plain text below.
          ? SelectionArea(child: MarkdownView(text))
          : SelectableText(text.isEmpty ? '(empty)' : text, style: const TextStyle(fontFamily: 'monospace')),
    );
  }
}
