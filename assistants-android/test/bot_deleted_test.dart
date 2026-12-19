// The bot of an open chat is deleted: the chat screen leaves, instead of
// showing the old conversation under a bot that no longer exists.
import 'package:assistants/state/providers.dart';
import 'package:assistants/ui/chat/composer.dart';
import 'package:flutter_test/flutter_test.dart';

import 'harness.dart';
import 'level6_browser_test.dart' show server, openAda;

void main() {
  testWidgets('deleting the bot whose chat is open leaves that chat', (tester) async {
    final fake = server();
    final app = await openAda(tester, fake);
    await frames(tester);
    expect(find.byType(Composer), findsOneWidget);
    expect(find.text('Bob'), findsNothing, reason: 'the chat of Ada is open, not the list of bots');

    // The bot goes from the server (deleted in its editor, or on another
    // device) and the app learns it with the next list.
    fake.bots.removeWhere((b) => b['id'] == 'ada');
    await app.container.read(botsProvider.notifier).refresh();
    await tester.pumpAndSettle(); // the chat screen closes with an animation

    expect(find.byType(Composer), findsNothing, reason: 'the chat of a bot that is gone');
    expect(find.text('Bob'), findsWidgets, reason: 'the list of the bots that remain');
  });
}
