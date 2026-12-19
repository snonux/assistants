import 'dart:convert';
import 'dart:io';

import 'package:assistants/chat/speech_text.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  // The cases the web UI and the terminal client run too (repo root).
  final cases = (jsonDecode(File('../testdata/speech_cases.json').readAsStringSync()) as List).cast<Map<String, dynamic>>();

  test('the shared fixture is there', () => expect(cases.length, greaterThan(20)));

  for (final c in cases) {
    test('speechText: ${c['name']}', () {
      expect(speechText(c['markdown'] as String), (c['speech'] as List).cast<String>());
    });
  }
}
