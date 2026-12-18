/// The composer's text and attachments. A file starts uploading as soon
/// as it is attached, so Send rarely waits for it.
library;

import 'dart:async';

import 'package:flutter/widgets.dart';

import '../models/catalog.dart';
import '../net/api.dart';
import '../platform/image_prep.dart';
import '../platform/pickers.dart';
import '../ui/format.dart';

class DraftAttachment {
  DraftAttachment(this.file) : key = UniqueKey();

  final Key key;
  PickedFile file;

  /// 0..1 while uploading.
  double progress = 0;
  Attachment? uploaded;
  String error = '';
  Future<void>? task;

  bool get isImage => file.isImage;
  bool get done => uploaded != null;
  bool get failed => error.isNotEmpty;
}

class ComposerController extends ChangeNotifier {
  ComposerController(this.api, {this.prepare = downscaleIfLarge});

  final ApiClient api;

  /// Shrinks an image before upload; tests pass the file through.
  final Future<PickedFile> Function(PickedFile) prepare;

  final text = TextEditingController();
  final attachments = <DraftAttachment>[];
  bool _disposed = false;

  bool get hasImage => attachments.any((a) => a.isImage);
  bool get isEmpty => text.text.trim().isEmpty && attachments.isEmpty;

  /// Attaches [file] and starts its upload.
  void add(PickedFile file) {
    final a = DraftAttachment(file);
    attachments.add(a);
    a.task = _upload(a);
    _changed();
  }

  Future<void> _upload(DraftAttachment a) async {
    try {
      a.file = await prepare(a.file);
    } on Object {
      // A photo that does not decode goes as it is.
    }
    if (a.file.bytes.length > uploadLimit) {
      a.error = 'Larger than ${fileSize(uploadLimit)}';
      return _changed();
    }
    try {
      a.uploaded = await api.upload(a.file.name, a.file.bytes, a.file.mime, onProgress: (sent, total) {
        a.progress = total == 0 ? 1 : sent / total;
        _changed();
      });
    } on ApiException catch (e) {
      a.error = e.message;
    }
    _changed();
  }

  void retry(DraftAttachment a) {
    a.error = '';
    a.progress = 0;
    a.task = _upload(a);
    _changed();
  }

  void remove(DraftAttachment a) {
    attachments.remove(a);
    _changed();
  }

  /// The uploaded attachments once every upload has finished; null when
  /// one failed (the chip says why and offers a retry).
  Future<List<Attachment>?> uploads() async {
    await Future.wait([for (final a in attachments) a.task ?? Future<void>.value()]);
    if (attachments.any((a) => !a.done)) return null;
    return [for (final a in attachments) a.uploaded!];
  }

  void clear() {
    text.clear();
    attachments.clear();
    _changed();
  }

  /// Puts [restored] back (a stopped or cleared message), before what is
  /// typed now.
  void restore(String restored) {
    final now = text.text.trim();
    text.text = now.isEmpty ? restored : '$restored\n\n$now';
    text.selection = TextSelection.collapsed(offset: text.text.length);
    _changed();
  }

  void _changed() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    text.dispose();
    super.dispose();
  }
}
