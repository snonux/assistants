import 'dart:async';
import 'dart:convert';

import 'package:assistants/net/transport.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'harness.dart';

class GroupServer extends FakeServer {
  GroupServer() {
    info['group_chat'] = true;
  }

  final List<Json> turns = [];
  final List<Json> patches = [];
  bool refuse = false;
  Json? roomSettings = {
    'enabled': true,
    'reply_chance': 100,
    'followup_chance': 50,
    'max_replies': 4,
    'handoffs': true,
    'reply_length': 'brief',
    'muted': <String>[],
  };
  List<Json> messages = [
    {'id': 'a', 'bot_id': 'ada', 'name': 'Ada', 'text': 'Welcome to the room.'},
  ];
  List<Json> others = [];
  int groupReads = 0;
  Completer<void>? holdRead;
  bool running = false;
  bool failSend = false;

  @override
  Future<HttpReply> request(
    String method,
    Uri url, {
    Map<String, String> headers = const {},
    List<int>? body,
    Progress? onProgress,
  }) async {
    if (url.path == '/api/group-chat/settings') {
      expect(method, 'PATCH');
      final change = jsonDecode(utf8.decode(body!)) as Json;
      patches.add(change);
      if (refuse) return HttpReply(500, utf8.encode('{"error":"The disk is full."}'));
      roomSettings!.addAll(change);
      return HttpReply(200, utf8.encode(jsonEncode(roomSettings)));
    }
    if (url.path != '/api/group-chat') {
      return super.request(method, url, headers: headers, body: body, onProgress: onProgress);
    }
    // Sync: a request may come in the middle of a pump.
    expectSync(headers['X-Assistants-Token'], token);
    if (method == 'POST') {
      final turn = jsonDecode(utf8.decode(body!)) as Json;
      turns.add(turn);
      if (failSend) throw const TransportException('Cannot reach the server');
      running = true;
      return const HttpReply(202, []);
    }
    groupReads++;
    final snapshot = HttpReply(
      200,
      utf8.encode(
        jsonEncode({
          'participants': [
            {'id': 'ada', 'name': 'Ada', 'handle': 'ada'},
            ...others,
          ],
          'messages': messages,
          'settings': ?roomSettings,
          if (roomSettings?['enabled'] == false) 'off': 'The group chat is switched off.',
          'running': running,
        }),
      ),
    );
    if (holdRead != null) await holdRead!.future;
    return snapshot;
  }
}

void main() {
  testWidgets('group chat stays hidden when the server omits the capability', (tester) async {
    await pumpApp(tester);
    expect(find.byTooltip('Group chat'), findsNothing);
  });

  testWidgets('group chat shows replies and mentions, and retries with the same id', (tester) async {
    final server = GroupServer()..failSend = true;
    await pumpApp(tester, fake: server);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    expect(find.text('Welcome to the room.'), findsOneWidget);
    final field = find.byType(TextField);
    await tapAndWait(tester, find.text('@ada'));
    expect(tester.widget<TextField>(field).controller!.text, '@ada ');
    await tester.enterText(field, '@ada Hello');
    await tapAndWait(tester, find.byTooltip('Send'));
    expect(find.text('Cannot reach the server'), findsOneWidget);
    expect(tester.widget<TextField>(field).controller!.text, '@ada Hello');

    server.failSend = false;
    await tapAndWait(tester, find.byTooltip('Send'));
    expect(server.turns, hasLength(2));
    expect(server.turns.first['id'], isNotEmpty);
    expect(server.turns.last, server.turns.first);
    expect(tester.widget<TextField>(field).controller!.text, isEmpty);
    expect(find.text('Waiting for replies…'), findsOneWidget);

    final groupReads = server.groupReads;
    server.running = false;
    await tester.pump(const Duration(seconds: 2));
    await frames(tester);
    expect(server.groupReads, greaterThan(groupReads));
    expect(find.text('Waiting for replies…'), findsNothing);
  });

  testWidgets('a late poll cannot replace the room refreshed after sending', (tester) async {
    final server = GroupServer();
    await pumpApp(tester, fake: server);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    final reads = server.groupReads;
    final stale = server.holdRead = Completer<void>();
    await tester.pump(const Duration(seconds: 8));
    expect(server.groupReads, reads + 1);
    server.holdRead = null;
    server.messages.add({'id': 'b', 'name': 'Me', 'text': 'New message'});
    await tester.enterText(find.byType(TextField), 'New message');
    await tester.pump();
    await tapAndWait(tester, find.byTooltip('Send'));
    expect(server.turns, hasLength(1));
    expect(find.text('Waiting for replies…'), findsOneWidget);
    stale.complete();
    await frames(tester);
    expect(find.text('New message'), findsOneWidget);
    expect(find.text('Waiting for replies…'), findsOneWidget);
  });

  testWidgets('a name that is being typed narrows the row and is completed', (tester) async {
    final server = GroupServer()
      ..others = [
        {'id': 'bob', 'name': 'Bob', 'handle': 'bob'},
        {'id': 'cy', 'name': 'Cyber', 'handle': 'cy'},
      ];
    await pumpApp(tester, fake: server);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    final field = find.byType(TextField);
    await tester.enterText(field, 'Hello @cYb');
    await tester.pump();
    expect(find.text('@ada'), findsNothing);
    await tapAndWait(tester, find.text('@cy'));
    expect(tester.widget<TextField>(field).controller!.text, 'Hello @cy ');
    expect(find.text('@bob'), findsOneWidget, reason: 'the name is finished: all are offered again');
    // An address is not a name.
    await tester.enterText(field, 'ada@x');
    await tester.pump();
    expect(find.text('@bob'), findsOneWidget);
  });

  testWidgets('one sender\'s messages stand under one name', (tester) async {
    Json said(String id, String bot, int minute) => {
      'id': id,
      'bot_id': bot,
      'name': bot == 'ada' ? 'Ada' : 'Bob',
      'text': 'text $id',
      'at': DateTime.utc(2026, 1, 1, 10, minute).toIso8601String(),
    };
    final server = GroupServer()
      ..messages = [said('1', 'ada', 0), said('2', 'ada', 2), said('3', 'bob', 3), said('4', 'bob', 20)];
    await pumpApp(tester, fake: server);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    for (final n in ['1', '2', '3', '4']) {
      expect(find.text('text $n'), findsOneWidget);
    }
    expect(find.text('Ada'), findsOneWidget);
    expect(find.text('Bob'), findsNWidgets(2), reason: 'seventeen minutes later the name stands again');
  });

  testWidgets('the settings save one field each and go back when refused', (tester) async {
    final server = GroupServer();
    await pumpApp(tester, fake: server);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    await tapAndWait(tester, find.byTooltip('Group chat settings'));
    expect(find.text('Response probability: 100 %'), findsOneWidget);
    await tester.tap(find.byType(Slider).first); // its middle
    await frames(tester);
    expect(find.text('Response probability: 50 %'), findsOneWidget);
    server.refuse = true;
    await tapAndWait(tester, find.text('Group chat on'));
    expect(find.text('Not saved: The disk is full.'), findsOneWidget);
    expect(tester.widget<SwitchListTile>(find.byType(SwitchListTile).first).value, isTrue);
    server.refuse = false;
    await tapAndWait(tester, find.text('Group chat on'));
    expect(server.patches, [
      {'reply_chance': 50},
      {'enabled': false},
      {'enabled': false},
    ]);
    await tester.tapAt(const Offset(20, 20)); // closes the sheet
    await frames(tester);
    await tester.pump(const Duration(milliseconds: 500));
    await frames(tester);
    expect(find.text('The group chat is switched off.'), findsOneWidget);
  });

  testWidgets('a server without settings gets no button for them', (tester) async {
    await pumpApp(tester, fake: GroupServer()..roomSettings = null);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    expect(find.byTooltip('Group chat settings'), findsNothing);
  });
}
