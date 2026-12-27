/// The composer's text and attachments. A file starts uploading as soon
/// as it is attached, so Send rarely waits for it.
library;

import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../models/catalog.dart';
import '../net/api.dart';
import '../offline/queue.dart';
import '../platform/image_prep.dart';
import '../platform/pickers.dart';
import '../ui/format.dart';

class DraftAttachment {
  DraftAttachment(this.file) : key = UniqueKey();

  /// A file the server already has (a branched message's): nothing to
  /// upload, and no bytes here to show.
  DraftAttachment.uploaded(Attachment a)
      : key = UniqueKey(),
        file = PickedFile(a.name, Uint8List(0), a.mime),
        uploaded = a,
        progress = 1;

  final Key key;
  PickedFile file;

  /// 0..1 while uploading.
  double progress = 0;
  Attachment? uploaded;
  String error = '';
  Future<void>? task;

  bool get isImage => uploaded?.isImage ?? file.isImage;
  /// The upload failed because the server could not be reached, not
  /// because it refused the file.
  bool unreachable = false;

  bool get done => uploaded != null;
  bool get failed => error.isNotEmpty;
}

/// A paste longer than this becomes a text file: the bot reads a file
/// with its tools instead of carrying it in every request. The web UI's
/// threshold.
const longPaste = 20000;
const longPasteNotice = 'The long text was attached as pasted.txt';

/// Turns one long insertion into the composer (a paste; nobody types
/// 20000 characters in one edit) into an attachment and leaves the text
/// as it was.
class LongPasteFormatter extends TextInputFormatter {
  LongPasteFormatter(this.onLongPaste);
  final void Function(String text) onLongPaste;

  @override
  TextEditingValue formatEditUpdate(TextEditingValue oldValue, TextEditingValue newValue) {
    final added = newValue.text.length - oldValue.text.length;
    if (added <= longPaste) return newValue;
    onLongPaste(insertedText(oldValue.text, newValue.text));
    return oldValue;
  }
}

/// What [after] has that [before] has not: the text between their
/// common start and common end.
String insertedText(String before, String after) {
  var start = 0;
  while (start < before.length && before.codeUnitAt(start) == after.codeUnitAt(start)) {
    start++;
  }
  var end = 0;
  while (end < before.length - start &&
      before.codeUnitAt(before.length - 1 - end) == after.codeUnitAt(after.length - 1 - end)) {
    end++;
  }
  return after.substring(start, after.length - end);
}

/// What the message box held at one moment.
typedef BoxContent = ({String text, List<DraftAttachment> files});

class ComposerController extends ChangeNotifier {
  ComposerController(this.api, {this.prepare = downscaleIfLarge});

  final ApiClient api;

  /// Files stay on the phone (Direct mode): nothing is uploaded, and the
  /// bytes are read from [directFiles].
  bool get local => _local;
  bool _local = false;

  /// Shrinks an image before upload; tests pass the file through.
  final Future<PickedFile> Function(PickedFile) prepare;

  /// The temporary chat the files are for (`?chat=` of the upload:
  /// stored with that chat, removed with it); empty for any other chat.
  String uploadChat = '';

  /// Hears what the server refused of an upload (a 404 with
  /// [uploadChat] set: that temporary chat has ended).
  void Function(ApiException e)? onRefused;

  final text = TextEditingController();

  /// The message box's focus. Taken when the app itself puts something
  /// into the box that is there to be typed on: a sent message to edit,
  /// a starter ("/research "). Without it the keyboard stayed away and
  /// keys of a hardware keyboard went nowhere.
  final focus = FocusNode();
  final attachments = <DraftAttachment>[];

  /// What the box held before a sent message was taken into it to be
  /// edited (message_edit.dart); null outside an edit.
  BoxContent? _aside;

  /// What the box holds now. A message is sent from this, so that what is
  /// typed while its files upload is not mixed up with it ([sent]).
  BoxContent get content => (text: text.text, files: [...attachments]);

  /// The chat's draft: the text of the box, or what an edit put aside.
  String get draftText => _aside?.text ?? text.text;

  /// Begins an edit: the box holds [message] and its files, which are on
  /// the server and go along by their ids.
  void putAside(String message, List<Attachment> files) {
    _aside = content;
    _hold(message, files.map(DraftAttachment.uploaded));
  }

  /// Ends an edit: the box holds what it held before.
  void giveBack() {
    final was = _aside;
    if (was == null) return;
    _aside = null;
    _hold(was.text, was.files);
  }

  void _hold(String message, Iterable<DraftAttachment> files) {
    attachments
      ..clear()
      ..addAll(files);
    text.value = TextEditingValue(text: message, selection: TextSelection.collapsed(offset: message.length));
    _changed();
  }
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

  /// Goes to Direct mode and back with what is attached. A file whose
  /// upload failed for want of a server is fine for Direct mode; one that
  /// was only kept here is uploaded when the server is there again.
  void setLocal(bool on) {
    if (_local == on) return;
    _local = on;
    for (final a in attachments) {
      if (on ? !a.done : a.uploaded?.id == '') {
        a.uploaded = null;
        retry(a);
      }
    }
    _changed();
  }

  /// The attached files with their bytes; null when one is only on the
  /// server (an edited message's).
  List<PickedFile>? directFiles(List<DraftAttachment> files) =>
      files.any((a) => a.file.bytes.isEmpty) ? null : [for (final a in files) a.file];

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
    if (local) {
      // The encrypted direct draft owns the bytes until import.
      a.uploaded = Attachment(id: '', name: a.file.name, mime: a.file.mime, kind: a.file.isImage ? 'image' : 'file');
      return _changed();
    }
    try {
      final sent = await api.upload(a.file.name, a.file.bytes, a.file.mime, chat: uploadChat, onProgress: (sent, total) {
        a.progress = total == 0 ? 1 : sent / total;
        _changed();
      });
      // Direct mode began while the upload hung: the file is kept here now.
      if (!_local) a.uploaded = sent;
    } on ApiException catch (e) {
      if (_local) return;
      a.error = e.message;
      a.unreachable = classify(e) == Failure.unreachable;
      if (!_disposed) onRefused?.call(e);
    }
    _changed();
  }

  /// The attachments for the offline queue, as they are right now: what
  /// is uploaded by its id, the rest as bytes to upload later. Does not
  /// wait for uploads in flight: without a server they only time out.
  List<QueuedFile> forQueue(List<DraftAttachment> files) => [
        for (final a in files)
          // Direct mode marks a local file ready with an empty id.
          if (a.uploaded case final sent? when sent.id.isNotEmpty)
            QueuedFile.uploaded(sent)
          else
            QueuedFile.local(a.file.name, a.file.mime, a.file.bytes),
      ];

  /// An upload failed for want of a server (and none was refused).
  bool get stranded => attachments.any((a) => a.unreachable) && !attachments.any((a) => a.failed && !a.unreachable);

  /// Attaches a file that is on the server already, by its id: what an
  /// edited message was sent with.
  void addUploaded(Attachment a) {
    attachments.add(DraftAttachment.uploaded(a));
    _changed();
  }

  /// A long paste, as the file "pasted.txt".
  void addPasted(String text) =>
      add(PickedFile('pasted.txt', Uint8List.fromList(utf8.encode(text)), 'text/plain'));

  /// A picture from the keyboard or the clipboard (Android's content
  /// insertion): attached like a picked one. False for anything else.
  bool addInserted(KeyboardInsertedContent content) {
    final data = content.data;
    if (data == null || !content.mimeType.startsWith('image/')) return false;
    final type = content.mimeType.substring('image/'.length).split(RegExp(r'[;+]')).first;
    add(PickedFile('pasted.${type == 'jpeg' ? 'jpg' : type}', data, content.mimeType));
    return true;
  }

  void retry(DraftAttachment a) {
    a.error = '';
    a.unreachable = false;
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
  /// Of [only], else of all that are attached when it is asked: a file added
  /// meanwhile is the next message's.
  Future<List<Attachment>?> uploads([List<DraftAttachment>? only]) async {
    final files = only ?? [...attachments];
    await Future.wait([for (final a in files) a.task ?? Future<void>.value()]);
    if (files.any((a) => !a.done)) return null;
    return [for (final a in files) a.uploaded!];
  }

  /// Takes a message that was sent out of the box. What was written or
  /// attached during the upload stays, also when an edit has put it aside
  /// meanwhile.
  void sent(BoxContent message) {
    final was = _aside;
    if (was != null) {
      _aside = (
        text: _after(message.text, was.text),
        files: [...was.files.where((a) => !message.files.contains(a))],
      );
      return;
    }
    attachments.removeWhere(message.files.contains);
    final rest = _after(message.text, text.text);
    if (rest != text.text) {
      text.value = TextEditingValue(text: rest, selection: TextSelection.collapsed(offset: rest.length));
    }
    _changed();
  }

  String _after(String typed, String now) => now.startsWith(typed) ? now.substring(typed.length).trimLeft() : now;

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
    focus.dispose();
    super.dispose();
  }
}
