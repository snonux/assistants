/// Whether a chat is saved or temporary is said in every chat, with the
/// way to the other kind; and the tree of a chat's branches.
library;

import 'package:assistants/models/chat.dart';
import 'package:assistants/ui/chat/branch_tree.dart';
import 'package:assistants/ui/chat/chat_screen.dart';
import 'package:assistants/ui/chat/kind_switch.dart';
import 'package:assistants/ui/chat/temporary.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';
import 'level2_test.dart' show assistant, entry, inDrawer, user;
import 'temporary_widget_test.dart' show openAda, server;

Finder kind(String name) => find.byKey(ValueKey('kind-$name'));

KindSwitch switchOf(WidgetTester tester) => tester.widget<KindSwitch>(find.byType(KindSwitch));

ChatScreen screenOf(WidgetTester tester) => tester.widget<ChatScreen>(find.byType(ChatScreen));

void main() {
  group('saved or temporary', () {
    testWidgets('every chat says its kind, and the switch goes there and back', (tester) async {
      final app = await openAda(tester, server());
      expect(switchOf(tester).temporary, isFalse);
      await tapAndWait(tester, kind('saved'));
      expect(screenOf(tester).chatId, 'c1', reason: 'what the chat is already does nothing');

      await tapAndWait(tester, kind('temporary'));
      await frames(tester);
      final temp = app.fake.temps['ada']!.single;
      expect([switchOf(tester).temporary, screenOf(tester).chatId], [true, temp.id]);

      await tapAndWait(tester, kind('saved'));
      await frames(tester);
      expect([switchOf(tester).temporary, screenOf(tester).chatId], [false, 'c1']);
      expect(find.text(temporaryLeft), findsOneWidget, reason: 'it was not ended, and that is said');
      expect(app.fake.temps['ada'], [temp]);

      await tapAndWait(tester, kind('temporary'));
      await frames(tester);
      expect(screenOf(tester).chatId, temp.id, reason: 'the open one, not another');
      expect(app.fake.chatCreates, hasLength(1));
    });

    testWidgets('one that ended meanwhile is not gone back to, nor a saved chat that was deleted', (tester) async {
      final app = await openAda(tester, server());
      await tapAndWait(tester, kind('temporary'));
      await frames(tester);
      final first = app.fake.temps['ada']!.single;
      app.fake.chats['ada']!.clear();
      await tapAndWait(tester, kind('saved'));
      await frames(tester);
      expect(screenOf(tester).chatId, isNull, reason: 'a new chat');

      await app.fake.endTemp(first, 'expired');
      await tapAndWait(tester, kind('temporary'));
      await frames(tester);
      expect(screenOf(tester).chatId, app.fake.temps['ada']!.single.id);
      expect(screenOf(tester).chatId, isNot(first.id));
    });

    testWidgets('off with the server\'s reason; not there on a server without the kind', (tester) async {
      await openAda(tester, server(temporary: false));
      expect(switchOf(tester).off, isNotEmpty);
      await tapAndWait(tester, kind('temporary'));
      expect(screenOf(tester).chatId, 'c1');
    });

    testWidgets('is not shown by an old server', (tester) async {
      await openAda(tester, server(api: 3));
      expect(find.byType(KindSwitch), findsNothing);
    });

    testWidgets('the drawer lists the open one with its mark, above the saved chats', (tester) async {
      final app = await openAda(tester, server());
      await tapAndWait(tester, kind('temporary'));
      await frames(tester);
      final id = app.fake.temps['ada']!.single.id;
      await tapAndWait(tester, kind('saved'));
      await frames(tester);
      await tapAndWait(tester, find.byTooltip('Chats'));
      await frames(tester);
      final row = find.byKey(ValueKey('open-temp-$id'));
      expect(find.descendant(of: row, matching: find.byIcon(temporaryIcon)), findsOneWidget);
      expect(find.descendant(of: row, matching: find.textContaining('Not saved · Ends in')), findsOneWidget);
      expect(tester.getTopLeft(row).dy, lessThan(tester.getTopLeft(inDrawer('Trip')).dy));
      await tapAndWait(tester, row);
      await frames(tester);
      expect(screenOf(tester).chatId, id);
    });
  });

  group('the tree of branches', () {
    FakeServer branched() {
      final fake = server()..info['branch_tree'] = true;
      fake.chat('ada', 'c1')!.entries.addAll([entry(0, user('Where to?')), entry(1, assistant('To Sofia.'))]);
      fake.addChat('ada', 'c2', name: 'Trip (branch)');
      fake.tree['c1'] = [
        {'id': 'c1', 'depth': 0, 'name': 'Trip', 'question': 'Where to?', 'at': 1, 'messages': 2},
        {'id': 'x', 'depth': 1, 'gone': true},
        {'id': 'c2', 'depth': 2, 'name': 'Trip (branch)', 'question': 'Where to in spring?', 'at': 1, 'messages': 1},
      ];
      return fake;
    }

    testWidgets('a chat that has branches says so, and the tree opens one', (tester) async {
      await openAda(tester, branched());
      await frames(tester);
      await tapAndWait(tester, find.text('2 branches'));
      await frames(tester);
      expect(find.text('You are here · Trip · the first chat · 2 messages'), findsOneWidget);
      expect(find.text('from your message 1 · 1 message'), findsOneWidget);
      await tapAndWait(tester, find.text('A deleted chat'));
      expect(find.byType(BranchTree), findsOneWidget, reason: 'nothing to open');
      await tapAndWait(tester, find.text('Where to in spring?'));
      await frames(tester);
      expect(screenOf(tester).chatId, 'c2');
      expect(find.byType(BranchTree), findsNothing);
    });

    testWidgets('a chat without branches says how to make one', (tester) async {
      await openAda(tester, branched()..tree.clear());
      await tapAndWait(tester, find.byTooltip('More'));
      await tapAndWait(tester, find.text('Branches of this chat…'));
      expect(find.text(noBranches), findsOneWidget);
    });

    test('a row tells where the branch left the chat above it', () {
      expect(branchRow(const TreeChat(id: 'a', depth: 1, name: 'Trip (branch)'), 'Trip'), 'nothing said yet · 0 messages');
      expect(branchRow(const TreeChat(id: 'a', depth: 1, name: 'By boat', question: 'And then?', at: 2, messages: 2), 'Trip'),
          'By boat · from your message 2 · 2 messages');
      expect([branchCount(2), branchCount(4)], ['1 branch', '3 branches']);
    });
  });
}
