// The optional local lock in front of the chats cached on the phone.
import 'dart:async';
import 'dart:convert';

import 'package:assistants/platform/biometric.dart';
import 'package:assistants/storage/store.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

class FakeBiometric implements Biometric {
  FakeBiometric({this.ok = true});
  bool ok;
  int calls = 0;

  @override
  Future<bool> available() async => true;

  @override
  Future<bool> authenticate(String reason) async {
    calls++;
    return ok;
  }
}

void main() {
  testWidgets('the lock asks first and opens the cached bots after a yes', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final bio = FakeBiometric();
    await pumpApp(tester,
        fake: fake,
        prefs: {'bots_cache': jsonEncode(fake.bots), 'biometric_lock': true},
        biometric: bio);
    expect(bio.calls, greaterThanOrEqualTo(1));
    expect(find.text('Ada'), findsOneWidget);
  });

  testWidgets('the lock covers routes pushed above the home screen', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final bio = FakeBiometric(ok: false);
    await pumpApp(tester,
        fake: fake,
        prefs: {'bots_cache': jsonEncode(fake.bots), 'biometric_lock': true},
        biometric: bio);
    final nav = tester.state<NavigatorState>(find.byType(Navigator, skipOffstage: false).first);
    unawaited(nav.push(MaterialPageRoute<void>(builder: (_) => const Scaffold(body: Text('secret chat')))));
    await frames(tester);
    expect(find.text('secret chat'), findsNothing);
    expect(find.text('Unlock with your fingerprint'), findsOneWidget);
  });

  testWidgets('a keystore that cannot give the token has a way out', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final bio = FakeBiometric(ok: false);
    await pumpApp(tester,
        fake: fake,
        settings: const ServerSettings(url: 'https://bots.example.org/', token: ''),
        prefs: {'bots_cache': jsonEncode(fake.bots), 'biometric_lock': true},
        biometric: bio);
    expect(find.text('Use the server password'), findsNothing);
    await tapAndWait(tester, find.text('Forget this server'));
    await tapAndWait(tester, find.widgetWithText(FilledButton, 'Forget'));
    await frames(tester, 20);
    expect(find.text('Connect the app to your assistants server.'), findsOneWidget);
  });

  testWidgets('forgetting the server leaves no chat route on screen', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final bio = FakeBiometric(ok: false);
    await pumpApp(tester,
        fake: fake,
        prefs: {'bots_cache': jsonEncode(fake.bots), 'biometric_lock': true},
        biometric: bio);
    final nav = tester.state<NavigatorState>(find.byType(Navigator, skipOffstage: false).first);
    unawaited(nav.push(MaterialPageRoute<void>(builder: (_) => const Scaffold(body: Text('secret chat')))));
    await frames(tester);
    expect(find.text('secret chat'), findsNothing);
    await tapAndWait(tester, find.text('Forget this server'));
    await tapAndWait(tester, find.widgetWithText(FilledButton, 'Forget'));
    await frames(tester, 20);
    expect(find.text('Connect the app to your assistants server.'), findsOneWidget);
    expect(find.text('secret chat'), findsNothing);
  });

  testWidgets('the server password is the way back in when the lock refuses', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final bio = FakeBiometric(ok: false);
    await pumpApp(tester,
        fake: fake,
        prefs: {'bots_cache': jsonEncode(fake.bots), 'biometric_lock': true},
        biometric: bio);
    await tapAndWait(tester, find.text('Use the server password'));
    await tester.enterText(find.byType(TextField), 'wrong');
    await tapAndWait(tester, find.widgetWithText(FilledButton, 'Unlock'));
    expect(find.text('Wrong password.'), findsOneWidget);
    await tester.enterText(find.byType(TextField), 'tok');
    await tapAndWait(tester, find.widgetWithText(FilledButton, 'Unlock'));
    expect(find.text('Ada'), findsOneWidget);
  });

  testWidgets('a refused fingerprint leaves the cached chats shut', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.offline = true;
    final bio = FakeBiometric(ok: false);
    await pumpApp(tester,
        fake: fake,
        prefs: {'bots_cache': jsonEncode(fake.bots), 'biometric_lock': true},
        biometric: bio);
    expect(find.text('Unlock with your fingerprint'), findsOneWidget);
    expect(find.text('Ada'), findsNothing);
    await tapAndWait(tester, find.text('Try again'));
    expect(bio.calls, greaterThanOrEqualTo(2));
    expect(find.text('Ada'), findsNothing);
  });
}
