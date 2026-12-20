/// Optional fingerprint/device-credential gate for the chats the app
/// keeps on the phone. This is a local lock, not a server login: the
/// server password stays in the Android keystore and is still what the
/// server checks.
library;

import 'package:local_auth/local_auth.dart';

abstract class Biometric {
  /// Whether this device can ask for a fingerprint or its screen lock.
  Future<bool> available();

  /// True when the person passed. The platform may offer the device
  /// PIN/pattern instead, which is why this is not fingerprint-only.
  Future<bool> authenticate(String reason);
}

class DeviceBiometric implements Biometric {
  final _auth = LocalAuthentication();

  @override
  Future<bool> available() async {
    try {
      return await _auth.isDeviceSupported();
    } on Object {
      return false;
    }
  }

  @override
  Future<bool> authenticate(String reason) async {
    try {
      return await _auth.authenticate(
        localizedReason: reason,
        biometricOnly: false,
        persistAcrossBackgrounding: true,
      );
    } on Object {
      return false;
    }
  }
}

/// Tests, and platforms without local authentication.
class NoBiometric implements Biometric {
  const NoBiometric();

  @override
  Future<bool> available() async => false;

  @override
  Future<bool> authenticate(String reason) async => false;
}
