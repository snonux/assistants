/// Getting files into the app: the document picker, the gallery and the
/// camera. An interface so widget tests can hand in files directly.
library;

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
      for (final f in picked) await _read(f.name, f.readAsBytes()),
    ];
  }

  /// The gallery and the camera downscale on the device (image_picker
  /// does it natively), so a 12 MP photo leaves the phone at 2000 px.
  @override
  Future<List<PickedFile>> gallery() async {
    final picked = await ImagePicker().pickMultiImage(
        maxWidth: photoMaxSide.toDouble(), maxHeight: photoMaxSide.toDouble(), imageQuality: photoQuality);
    return [for (final x in picked) await _read(x.name, x.readAsBytes())];
  }

  @override
  Future<PickedFile?> photo() async {
    final x = await ImagePicker().pickImage(
        source: ImageSource.camera,
        maxWidth: photoMaxSide.toDouble(),
        maxHeight: photoMaxSide.toDouble(),
        imageQuality: photoQuality);
    return x == null ? null : _read(x.name, x.readAsBytes());
  }

  @override
  Future<PickedFile?> avatar() async {
    final x = await ImagePicker().pickImage(source: ImageSource.gallery);
    return x == null ? null : _read(x.name, x.readAsBytes());
  }

  Future<PickedFile> _read(String name, Future<Uint8List> bytes) async {
    final data = await bytes;
    return PickedFile(name, data, mimeOf(name, data));
  }
}
