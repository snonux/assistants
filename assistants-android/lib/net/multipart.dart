/// A multipart/form-data body with one file, built in memory so its
/// length is known up front and upload progress can be counted.
library;

import 'dart:convert';
import 'dart:math';

class MultipartFile {
  MultipartFile(this.name, this.bytes, this.mime, {this.field = 'file'})
      : boundary = 'assistants-${_random()}';

  final String name;
  final List<int> bytes;
  final String mime;
  final String field;
  final String boundary;

  String get contentType => 'multipart/form-data; boundary=$boundary';

  List<int> get body {
    final head = '--$boundary\r\n'
        'Content-Disposition: form-data; name="$field"; filename="${_quoted(name)}"\r\n'
        'Content-Type: $mime\r\n\r\n';
    return [...utf8.encode(head), ...bytes, ...utf8.encode('\r\n--$boundary--\r\n')];
  }

  /// Quotes and line breaks would end the header early.
  static String _quoted(String name) => name.replaceAll(RegExp(r'["\r\n]'), '_');

  static String _random() {
    final r = Random.secure();
    return List.generate(16, (_) => r.nextInt(16).toRadixString(16)).join();
  }
}
