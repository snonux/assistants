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
  int groupReads = 0;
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
    if (url.path != '/api/group-chat') {
      return super.request(method, url, headers: headers, body: body, onProgress: onProgress);
    }
    expect(headers['X-Assistants-Token'], token);
    if (method == 'POST') {
      final turn = jsonDecode(utf8.decode(body!)) as Json;
      turns.add(turn);
      if (failSend) throw const TransportException('Cannot reach the server');
      running = true;
      return const HttpReply(202, []);
    }
    groupReads++;
    return HttpReply(
      200,
      utf8.encode(
        jsonEncode({
          'participants': [
            {'id': 'ada', 'name': 'Ada', 'handle': 'ada'},
          ],
          'messages': [
            {'id': 'a', 'bot_id': 'ada', 'name': 'Ada', 'text': 'Welcome to the room.'},
          ],
          'running': running,
        }),
      ),
    );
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
}
