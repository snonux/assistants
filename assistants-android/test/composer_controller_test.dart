import 'package:assistants/chat/chat_session.dart';
import 'package:assistants/chat/composer_controller.dart';
import 'package:assistants/chat/message_edit.dart';
import 'package:assistants/chat/messages.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fakes.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  late FakeServer fake;
  late ComposerController composer;
  setUp(() {
    fake = FakeServer();
    final api = ApiClient(Endpoint(Uri.parse('https://example.test/'), token: 'tok'), fake);
    composer = ComposerController(api);
    addTearDown(composer.dispose);
  });

  test('a failed upload becomes usable in Direct mode and uploads on return', () async {
    await fake.setOffline(true);
    composer.addPasted('notes');
    expect(await composer.uploads(), isNull);
    expect(composer.stranded, isTrue);

    composer.setLocal(true);
    expect((await composer.uploads())?.single.id, '');
    expect(composer.stranded, isFalse);
    expect(fake.uploads, isEmpty);

    await fake.setOffline(false);
    composer.setLocal(false);
    expect((await composer.uploads())?.single.id, isNotEmpty);
    expect(fake.uploads, hasLength(1));
  });

  test('a send finishing during an edit leaves only the later text in the draft', () {
    composer.text.text = 'sending';
    final sending = composer.content;
    composer.text.text = 'sending  next';
    composer.putAside('editing', []);
    composer.sent(sending);
    expect(composer.text.text, 'editing');
    composer.giveBack();
    expect(composer.text.text, 'next');
  });

  test('an edit of a live message follows its resolved entry through a history reload', () async {
    final session = ChatSession(api: composer.api, botId: 'b', chatId: 'c');
    addTearDown(session.dispose);
    final edit = MessageEdit(session: session, composer: composer, allowed: () => true, locate: (_) async => 'e2');
    addTearDown(edit.dispose);
    final live = Msg.note('user', 'again');
    session.transcript.messages.add(live);
    edit.begin(live);
    await settle();
    session.transcript.loadHistory([
      for (final id in ['e1', 'e2'])
        {'id': id, 'type': 'message', 'message': {'role': 'user', 'content': 'again'}},
    ]);
    expect(edit.place, (2, 2));
  });
}
