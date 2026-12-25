/// Getting files into the app: the document picker, the gallery and the
/// camera. An interface so widget tests can hand in files directly.
library;

import 'dart:io';
import 'dart:typed_data';

import 'package:file_picker/file_picker.dart';
import 'package:image_picker/image_picker.dart';
import 'package:mime/mime.dart';

/// A file on its way to an upload.
class PickedFile {
  const PickedFile(this.name, this.bytes, this.mime);
  final String name;
  final Uint8List bytes;
  final String mime;

  bool get isImage => mime.startsWith('image/');
}

/// The content type from the name and the first bytes; a generic one
/// when neither says.
String mimeOf(String name, List<int> bytes) =>
    lookupMimeType(name, headerBytes: bytes.length > 32 ? bytes.sublist(0, 32) : bytes) ??
    'application/octet-stream';

abstract class AttachmentPicker {
  Future<List<PickedFile>> files();
  Future<List<PickedFile>> gallery();
  Future<PickedFile?> photo();

  /// One image for a bot's avatar, unscaled (it is cropped first).
  Future<PickedFile?> avatar();
}

/// Saving a file of the server on the phone: the system's "save as".
/// An interface so widget tests need no system dialog.
abstract class FileSaver {
  /// False when the user gave up.
  Future<bool> save(String name, Uint8List bytes, String mime);
}

class DeviceSaver implements FileSaver {
  const DeviceSaver();

  @override
  Future<bool> save(String name, Uint8List bytes, String mime) async =>
      await FilePicker.saveFile(fileName: name, bytes: bytes, mimeType: mime) != null;
}

/// Largest side of a photo before upload, and its JPEG quality.
const photoMaxSide = 2000;
const photoQuality = 85;

class DevicePicker implements AttachmentPicker {
  const DevicePicker();

  @override
  Future<List<PickedFile>> files() async {
    final picked = await FilePicker.pickFiles();
    return [
      for (final f in picked) await _read(f.name, f.readAsBytes(), f.path),
    ];
  }

  /// The gallery and the camera downscale on the device (image_picker
  /// does it natively), so a 12 MP photo leaves the phone at 2000 px.
  @override
  Future<List<PickedFile>> gallery() async {
    final picked = await ImagePicker().pickMultiImage(
        maxWidth: photoMaxSide.toDouble(), maxHeight: photoMaxSide.toDouble(), imageQuality: photoQuality);
    return [for (final x in picked) await _read(x.name, x.readAsBytes(), x.path)];
  }

  @override
  Future<PickedFile?> photo() async {
    final x = await ImagePicker().pickImage(
        source: ImageSource.camera,
        maxWidth: photoMaxSide.toDouble(),
        maxHeight: photoMaxSide.toDouble(),
        imageQuality: photoQuality);
    return x == null ? null : _read(x.name, x.readAsBytes(), x.path);
  }

  @override
  Future<PickedFile?> avatar() async {
    final x = await ImagePicker().pickImage(source: ImageSource.gallery);
    return x == null ? null : _read(x.name, x.readAsBytes(), x.path);
  }

  /// The file's bytes, in memory from here on. The pickers hand out
  /// copies in the app's cache directory; those are removed once read,
  /// so that a picked file (a temporary chat's, above all) does not
  /// stay on the phone a second time.
  Future<PickedFile> _read(String name, Future<Uint8List> bytes, String? path) async {
    final data = await bytes;
    if (path != null) await dropPickerCopy(path);
    return PickedFile(pickedName(name), data, mimeOf(name, data));
  }
}

/// image_picker's name for the downscaled copy it writes beside the
/// original's own copy.
const _scaled = 'scaled_';

/// A name made of nothing but a random id, as the camera's files have.
final _random = RegExp(r'^[0-9a-f]{8}-[0-9a-f-]{20,}\.', caseSensitive: false);

/// The name a picked file is shown and sent with: without the mark of
/// the downscaled copy, and "photo.jpg" for a camera picture, whose own
/// name is a random id.
String pickedName(String name) {
  final own = name.startsWith(_scaled) ? name.substring(_scaled.length) : name;
  return _random.hasMatch(own) ? 'photo.${own.split('.').last}' : own;
}

/// Whether [path] is a copy in this app's own cache directory (the
/// internal one, or the one under `Android/data` on shared storage):
/// the only files the app may remove after reading them. Anything
/// else is the person's own file.
bool isPickerCopy(String path) {
  final own = path.startsWith('/data/user/') || path.startsWith('/data/data/') || path.contains('/Android/data/');
  return own && path.split('/').contains('cache');
}

/// Removes a picker's copy at [path], and only that ([mine] decides;
/// tests pass their own directory). image_picker also keeps the
/// picture it scaled, in a directory of its own next to the `scaled_`
/// file; that goes too. Best effort: a file that cannot be removed is
/// Android's to clear with the cache.
Future<void> dropPickerCopy(String path, {bool Function(String path) mine = isPickerCopy}) async {
  if (!mine(path)) return;
  try {
    final file = File(path);
    final name = path.split('/').last;
    if (await file.exists()) await file.delete();
    if (!name.startsWith(_scaled)) return;
    final original = name.substring(_scaled.length);
    await for (final dir in file.parent.list()) {
      final copy = File('${dir.path}/$original');
      if (dir is! Directory || !await copy.exists()) continue;
      await copy.delete();
      if (await dir.list().isEmpty) await dir.delete();
    }
  } on FileSystemException {
    // Left for the system's cache cleaning.
  }
}
