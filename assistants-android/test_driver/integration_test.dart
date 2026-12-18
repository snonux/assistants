/// Host side of `flutter drive`: saves the screenshots the test takes.
/// SCREENSHOT_DIR says where (default: the store listing's directory).
library;

import 'dart:io';

import 'package:integration_test/integration_test_driver_extended.dart';

Future<void> main() async {
  final dir = Platform.environment['SCREENSHOT_DIR'] ??
      'fastlane/metadata/android/en-US/images/phoneScreenshots';
  await integrationDriver(
    onScreenshot: (name, bytes, [args]) async {
      File('$dir/$name.png')
        ..createSync(recursive: true)
        ..writeAsBytesSync(bytes);
      return true;
    },
  );
}
