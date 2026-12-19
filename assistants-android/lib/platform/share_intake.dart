/// Android's share sheet, both ways: content shared into the app (text,
/// links, images, PDFs, several files) and text or a file shared out of
/// it.
///
/// MainActivity.kt does the Android side over one method channel. The
/// shared files are copied into the app's cache there, so this side only
/// reads plain paths.
library;

import 'dart:async';
import 'dart:io';

import 'package:flutter/services.dart';

import 'pickers.dart';

/// What another app shared.
class SharedContent {
  const SharedContent({this.text = '', this.files = const []});
  final String text;
  final List<PickedFile> files;

  bool get isEmpty => text.isEmpty && files.isEmpty;
}

abstract class ShareChannel {
  /// What the app was started with, once; null when nothing was shared.
  Future<SharedContent?> initial();

  /// Shares arriving while the app runs.
  Stream<SharedContent> get incoming;

  /// Opens Android's share sheet with [text]; [subject] is for apps that
  /// have one (mail).
  Future<void> shareText(String text, {String subject = ''});

  /// Opens the share sheet with a file: an exported chat, a picture.
  Future<void> shareFile(String name, Uint8List bytes, String mime, {String subject = ''});
}

class AndroidShareChannel implements ShareChannel {
  AndroidShareChannel() {
    _channel.setMethodCallHandler((call) async {
      if (call.method == 'shared') {
        final content = await _decode(call.arguments);
        if (content != null) _incoming.add(content);
      }
    });
  }

  static const _channel = MethodChannel('org.buetow.assistants/platform');
  final _incoming = StreamController<SharedContent>.broadcast();

  @override
  Stream<SharedContent> get incoming => _incoming.stream;

  @override
  Future<SharedContent?> initial() async {
    try {
      return await _decode(await _channel.invokeMethod<Object?>('initial'));
    } on MissingPluginException {
      return null; // not on Android
    }
  }

  @override
  Future<void> shareText(String text, {String subject = ''}) =>
      _channel.invokeMethod<void>('shareText', {'text': text, 'subject': subject});

  /// The bytes go to MainActivity.kt, which writes them into the cache
  /// and hands the chosen app a content:// address.
  @override
  Future<void> shareFile(String name, Uint8List bytes, String mime, {String subject = ''}) =>
      _channel.invokeMethod<void>('shareFile', {'name': name, 'bytes': bytes, 'mime': mime, 'subject': subject});

  /// {"text": "...", "files": [{"path", "name", "mime"}]} from Kotlin.
  Future<SharedContent?> _decode(Object? raw) async {
    if (raw is! Map) return null;
    final files = <PickedFile>[];
    for (final f in (raw['files'] as List? ?? const [])) {
      if (f is! Map) continue;
      final path = f['path'] as String? ?? '';
      if (path.isEmpty) continue;
      final bytes = await File(path).readAsBytes();
      final name = f['name'] as String? ?? path.split('/').last;
      final mime = f['mime'] as String? ?? '';
      files.add(PickedFile(name, bytes, mime.isEmpty || mime == '*/*' ? mimeOf(name, bytes) : mime));
    }
    final content = SharedContent(text: raw['text'] as String? ?? '', files: files);
    return content.isEmpty ? null : content;
  }
}
