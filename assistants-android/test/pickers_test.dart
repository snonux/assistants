// The pickers' copies in the app's cache are removed once read.
import 'dart:io';

import 'package:assistants/platform/pickers.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  test('only a file in the app\'s own cache counts as a picker\'s copy', () {
    expect(isPickerCopy('/data/user/0/org.example.app/cache/scaled_1.png'), isTrue);
    expect(isPickerCopy('/data/data/org.example.app/cache/file_picker/a.pdf'), isTrue);
    expect(isPickerCopy('/storage/emulated/0/Android/data/org.example.app/cache/a.jpg'), isTrue);
    expect(isPickerCopy('/storage/emulated/0/cache/mine.pdf'), isFalse, reason: 'the person\'s own folder');
    expect(isPickerCopy('/storage/emulated/0/Download/a.pdf'), isFalse);
    expect(isPickerCopy('/data/user/0/org.example.app/files/a.pdf'), isFalse);
  });

  test('a scaled picture goes with the copy it was scaled from; other files stay', () async {
    final cache = await Directory.systemTemp.createTemp('pickers_test');
    addTearDown(() => cache.delete(recursive: true));
    final scaled = File('${cache.path}/scaled_7.png')..writeAsBytesSync([1]);
    final original = File('${cache.path}/abc-uuid/7.png')
      ..createSync(recursive: true)
      ..writeAsBytesSync([1, 2]);
    final other = File('${cache.path}/other/8.png')
      ..createSync(recursive: true)
      ..writeAsBytesSync([3]);
    await dropPickerCopy(scaled.path, mine: (_) => true);
    expect([scaled.existsSync(), original.existsSync(), original.parent.existsSync()], [false, false, false]);
    expect(other.existsSync(), isTrue);

    // Not the app's: untouched.
    await dropPickerCopy(other.path);
    expect(other.existsSync(), isTrue);
  });
}
