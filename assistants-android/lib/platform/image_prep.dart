/// Downscaling images before upload, for files that did not come through
/// the camera or gallery (which scale natively): shared images and
/// images picked as files.
library;


import 'package:flutter/foundation.dart';
import 'package:image/image.dart' as img;

import 'pickers.dart';

/// [file] at most [photoMaxSide] px on its longest side, as JPEG at
/// [photoQuality]. Smaller images, animations and anything that does not
/// decode are passed on unchanged: the server takes them as they are.
Future<PickedFile> downscaleIfLarge(PickedFile file) async {
  if (!file.isImage || file.mime == 'image/gif' || file.mime == 'image/svg+xml') return file;
  final scaled = await compute(_downscale, file.bytes);
  if (scaled == null) return file;
  final base = file.name.contains('.') ? file.name.substring(0, file.name.lastIndexOf('.')) : file.name;
  return PickedFile('$base.jpg', scaled, 'image/jpeg');
}

/// Runs in an isolate: decoding a 12 MP photo takes a while in Dart.
Uint8List? _downscale(Uint8List bytes) {
  final image = img.decodeImage(bytes);
  if (image == null) return null;
  if (image.width <= photoMaxSide && image.height <= photoMaxSide) return null;
  final resized = image.width >= image.height
      ? img.copyResize(image, width: photoMaxSide, interpolation: img.Interpolation.average)
      : img.copyResize(image, height: photoMaxSide, interpolation: img.Interpolation.average);
  return img.encodeJpg(resized, quality: photoQuality);
}

/// The avatar crop as PNG bytes for PUT …/avatar (the server re-encodes
/// it to 256×256 anyway; PNG keeps the crop lossless until then).
Future<Uint8List> squarePng(Uint8List bytes) => compute(_squarePng, bytes);

Uint8List _squarePng(Uint8List bytes) {
  final image = img.decodeImage(bytes);
  if (image == null) return bytes;
  final side = image.width < image.height ? image.width : image.height;
  final square = img.copyCrop(image,
      x: (image.width - side) ~/ 2, y: (image.height - side) ~/ 2, width: side, height: side);
  final small = side > 512 ? img.copyResize(square, width: 512, height: 512) : square;
  return img.encodePng(small);
}
