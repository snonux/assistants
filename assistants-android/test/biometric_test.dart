// The optional local lock in front of the chats cached on the phone.
import 'dart:async';
import 'dart:convert';

import 'package:assistants/platform/biometric.dart';
import 'package:assistants/platform/notification_gate.dart';
import 'package:assistants/platform/share_intake.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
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

/// A phone whose screen lock was removed.
class LostBiometric extends FakeBiometric {
  LostBiometric() : super(ok: false);

  @override
  Future<bool> available() async => false;
}

class PendingBiometric extends FakeBiometric {
  PendingBiometric(this.result);
  final Future<bool> result;

  @override
  Future<bool> authenticate(String reason) => result;
}

void main() {
  testWidgets('without a screen lock the switch is not offered, but one that is on can be switched off', (tester) async {
    final fake = FakeServer()..addBot('ada', 'Ada');
    final app = await pumpApp(tester, fake: fake, biometric: LostBiometric(), prefs: {'biometric_lock': true});
    await tapAndWait(tester, find.text('Use the server password'));
    await tester.enterText(find.byType(TextField), testServer.token);
    await tapAndWait(tester, find.text('Unlock'));
    await tapAndWait(tester, find.byTooltip('Settings'));
    final lock = find.widgetWithText(SwitchListTile, 'Unlock with fingerprint');
    await tester.scrollUntilVisible(lock, 300, scrollable: find.byType(Scrollable).first);
    expect(find.textContaining('This phone has no screen lock now'), findsOneWidget);
    await tapAndWait(tester, lock);
    expect(app.container.read(storeProvider).biometricLock(), isFalse);
    expect(lock, findsNothing, reason: 'nothing to offer on this phone');
  });

  testWidgets('a cold notification waits for authentication and warm taps still open chats', (tester) async {
    final auth = Completer<bool>();
    final gate = FakeGate(FakeNotes())..start = const ChatTarget('ada', 'cold');
    final fake = FakeServer()..addBot('ada', 'Ada');
    fake.addChat('ada', 'cold', name: 'Cold chat');
    fake.addChat('ada', 'warm', name: 'Warm chat');
    await pumpApp(tester, fake: fake, gate: gate, biometric: PendingBiometric(auth.future),
        prefs: {'biometric_lock': true});
    expect(find.byType(ChatScreen, skipOffstage: false), findsNothing);

    auth.complete(true);
    await frames(tester);
    final chats = find.byType(ChatScreen);
    expect(chats, findsOneWidget);
    expect(tester.widget<ChatScreen>(chats).chatId, 'cold');

    gate.controller.add(const ChatTarget('ada', 'warm'));
    await frames(tester);
    final openChat = tester.widgetList<ChatScreen>(chats).singleWhere(
        (chat) => ModalRoute.of(tester.element(find.byWidget(chat)))!.isCurrent);
    expect(openChat.chatId, 'warm');
  });

  testWidgets('a cold share waits for authentication and warm shares still open the picker', (tester) async {
    final auth = Completer<bool>();
    final share = FakeShare()..start = const SharedContent(text: 'cold share');
    final fake = FakeServer()..addBot('ada', 'Ada');
    await pumpApp(tester, fake: fake, share: share, biometric: PendingBiometric(auth.future),
        prefs: {'biometric_lock': true});
    final sheet = find.text('Send text to…');
    expect(sheet, findsNothing);

    auth.complete(true);
    await frames(tester);
    expect(sheet, findsOneWidget);

    await tester.tapAt(const Offset(20, 20));
    await frames(tester);
    expect(sheet, findsNothing);
    share.controller.add(const SharedContent(text: 'warm share'));
    await frames(tester);
    expect(sheet, findsOneWidget);
  });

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
