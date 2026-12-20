import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:isolate';

import 'package:archive/archive.dart';
import 'package:xml/xml.dart';

import '../chat/messages.dart';
import '../models/json.dart';
import '../platform/pickers.dart';

String officeText(List<int> bytes, String extension) {
  final files = ZipDecoder().decodeBytes(bytes);
  final pattern = switch (extension) {
    'docx' => RegExp(r'^word/document\.xml$'),
    'pptx' => RegExp(r'^ppt/slides/slide\d+\.xml$'),
    'xlsx' => RegExp(r'^xl/worksheets/sheet\d+\.xml$'),
    _ => throw const FormatException('Unsupported document.'),
  };
  var budget = 12 << 20;
  XmlDocument parse(ArchiveFile f) {
    budget -= f.size;
    if (budget < 0) throw const FormatException('Document too large.');
    final text = utf8.decode(f.content);
    if (text.contains('<!DOCTYPE')) throw const FormatException();
    return XmlDocument.parse(text);
  }

  final shared = files.findFile('xl/sharedStrings.xml');
  final strings = extension == 'xlsx' && shared != null
      ? [for (final e in parse(shared).descendantElements.where((e) => e.name.local == 'si')) e.innerText]
      : <String>[];
  final out = StringBuffer();
  final parts = files.where((f) => pattern.hasMatch(f.name)).toList()
    ..sort(
      (a, b) => a.name.length.compareTo(b.name.length) != 0
          ? a.name.length.compareTo(b.name.length)
          : a.name.compareTo(b.name),
    );
  for (final f in parts) {
    for (final e in parse(f).descendantElements) {
      if (extension == 'xlsx' && e.name.local == 'c') {
        final value = e.getAttribute('t') == 's' ? strings[int.parse(e.innerText)] : e.innerText;
        out.writeln('${e.getAttribute("r")} $value');
      } else if (extension != 'xlsx' && e.name.local == 'p') {
        out.writeln(e.innerText);
      }
      if (out.length > 500000) {
        throw const FormatException('Too much document text.');
      }
    }
    out.writeln();
  }
  return out.toString().trim();
}

Future<Json> filePart(PickedFile file) async {
  final ext = file.name.split('.').last.toLowerCase();
  String data(String mime) => 'data:$mime;base64,${base64Encode(file.bytes)}';
  if (file.isImage) {
    return {
      'type': 'image_url',
      'image_url': {'url': data(file.mime)},
    };
  }
  if (ext == 'pdf') {
    return {
      'type': 'file',
      'file': {'filename': file.name, 'file_data': data('application/pdf')},
    };
  }
  String text = '';
  if (['docx', 'pptx', 'xlsx'].contains(ext)) {
    text = await Isolate.run(() => officeText(file.bytes, ext));
  } else if (file.mime.startsWith('text/') || ['txt', 'csv', 'json', 'md', 'xml'].contains(ext)) {
    text = utf8.decode(file.bytes);
  }
  if (text.trim().isEmpty || text.length > 500000) {
    throw const FormatException('Unreadable file');
  }
  return {'type': 'text', 'text': 'Attachment ${file.name}\n$text'};
}

List<Json> contextFor(List<Json> entries) {
  final result = <Json>[];
  for (final entry in entries) {
    final m = entryMessage(entry);
    if (m == null || !['user', 'assistant'].contains(m.role)) continue;
    final content = obj(entry, 'message')['content'];
    final text = content is String
        ? content
        : objects(
            obj(entry, 'message'),
            'content',
          ).where((b) => b['type'] == 'text').map((b) => str(b, 'text')).join('\n');
    if (text.isNotEmpty) result.add({'role': m.role, 'content': text});
  }
  return result;
}

Stream<String> parseStream(Stream<String> lines) async* {
  await for (final line in lines) {
    if (!line.startsWith('data:')) continue;
    final data = line.substring(5).trim();
    if (data == '[DONE]') return;
    final event = jsonDecode(data) as Json;
    if (event.containsKey('error')) {
      throw const FormatException('Provider error');
    }
    for (final choice in objects(event, 'choices')) {
      if (choice['finish_reason'] == 'error') throw const FormatException();
      final text = str(obj(choice, 'delta'), 'content');
      if (text.isNotEmpty) yield text;
    }
  }
  throw const FormatException('Interrupted answer');
}

class OpenRouter {
  final client = HttpClient()..connectionTimeout = const Duration(seconds: 15);
  Future<HttpClientResponse> _request(String key, String path, [Json? body]) async {
    final req = await client.openUrl(body == null ? 'GET' : 'POST', Uri.https('openrouter.ai', '/api/v1/$path'));
    req.followRedirects = false;
    req.headers.set(HttpHeaders.authorizationHeader, 'Bearer $key');
    if (body != null) {
      req.headers.contentType = ContentType.json;
      req.add(utf8.encode(jsonEncode(body)));
    }
    final response = await req.close().timeout(const Duration(minutes: 2));
    if (response.statusCode != 200) {
      throw HttpException('OpenRouter HTTP ${response.statusCode}');
    }
    return response;
  }

  Future<void> validate(String key) async {
    await (await _request(key, 'key')).drain<void>();
  }

  Stream<String> complete(String key, String model, List<Json> messages) async* {
    final response = await _request(key, 'chat/completions', {'model': model, 'messages': messages, 'stream': true});
    yield* parseStream(
      response.timeout(const Duration(minutes: 2)).transform(utf8.decoder).transform(const LineSplitter()),
    );
  }

  void close() => client.close(force: true);
}
