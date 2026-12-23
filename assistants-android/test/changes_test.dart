// The stream of what to load again (lib/net/changes.dart).
import 'package:assistants/chat/phase.dart';
import 'package:assistants/chat/transcript.dart';
import 'package:assistants/chat/view.dart';
import 'package:assistants/state/providers.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';
import 'group_chat_test.dart' show GroupServer;
import 'harness.dart';

int reads(FakeServer server, String path) => server.requests.where((r) => r.$1 == 'GET' && r.$2.path == path).length;

void main() {
  testWidgets('a change loads the bots at once; no connection in the background', (tester) async {
    final server = FakeServer()..info['events'] = true;
    final app = await pumpApp(tester, fake: server);
    await frames(tester);
    expect(server.events, hasLength(1));
    final before = reads(server, '/api/bots');
    server.changed('group');
    await frames(tester);
    expect(reads(server, '/api/bots'), before, reason: 'the room is not on the screen');
    server.changed('chats', 'x');
    await frames(tester);
    expect(reads(server, '/api/bots'), before + 1);
    expect(server.events, hasLength(1), reason: 'reading the info again keeps the connection');

    app.container.read(foregroundProvider.notifier).set(false);
    await frames(tester);
    expect(server.events.single.isOpen, isFalse);
    app.container.read(foregroundProvider.notifier).set(true);
    await frames(tester);
    expect(server.events, hasLength(2));

    await server.events.last.drop();
    await tester.pump(const Duration(seconds: 11));
    await frames(tester);
    expect(server.events, hasLength(3), reason: 'a lost connection is made again');
    app.container.read(foregroundProvider.notifier).set(false); // its timer would outlive the test
    await frames(tester);
  });

  testWidgets('a server without the stream is not asked for it', (tester) async {
    final server = FakeServer();
    await pumpApp(tester, fake: server);
    await tester.pump(const Duration(seconds: 11));
    expect(server.events, isEmpty);
  });

  testWidgets('the group room shows a new message at once', (tester) async {
    final server = GroupServer()..info['events'] = true;
    final app = await pumpApp(tester, fake: server);
    await tapAndWait(tester, find.byTooltip('Group chat'));
    server.messages = [
      ...server.messages,
      {'id': 'b', 'bot_id': 'ada', 'name': 'Ada', 'text': 'Said from elsewhere.'},
    ];
    server.changed('group');
    await frames(tester);
    expect(find.text('Said from elsewhere.'), findsOneWidget);
    app.container.read(foregroundProvider.notifier).set(false);
    await frames(tester);
  });

  test('a command someone ran elsewhere is shown with its output', () {
    final t = Transcript();
    t.apply({'type': 'starting'});
    t.apply({
      'type': 'user_shell',
      'message': {'role': 'bashExecution', 'command': 'ls', 'output': 'a\nb\n', 'exitCode': 0},
    });
    expect(t.phase.kind, PhaseKind.idle);
    final note = buildView(t).single as NoteView;
    expect((note.text, note.output), ('Ran `ls`', 'a\nb'));
  });
}
