/// Opening a file of the server: a sent attachment, or a file of the
/// agent's home. A picture is shown full screen, text is shown as text,
/// both with "Share" and "Save"; anything else goes straight to the system's "save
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

/// One file on screen: a picture to zoom, or text to read and select.
class FileView extends ConsumerWidget {
  const FileView({super.key, required this.name, required this.bytes, required this.mime, this.text});
  final String name;
  final Uint8List bytes;
  final String mime;

  /// Null for a picture.
  final String? text;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = this.text;
    return Scaffold(
      appBar: AppBar(title: Text(name), actions: [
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
      body: text == null
          ? InteractiveViewer(
              maxScale: 8,
              child: Center(
                child: Image.memory(bytes,
                    semanticLabel: name,
                    errorBuilder: (_, _, _) => const Text('This picture cannot be shown. Save it to open it elsewhere.')),
              ),
            )
          : SingleChildScrollView(
              padding: const EdgeInsets.all(12),
              child: SelectableText(text.isEmpty ? '(empty)' : text, style: const TextStyle(fontFamily: 'monospace')),
            ),
    );
  }
}
