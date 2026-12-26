import 'dart:convert';
import 'dart:typed_data';

import 'package:assistants/direct/controller.dart';
import 'package:assistants/direct/keys.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/state/providers.dart';
import 'package:assistants/storage/store.dart';
import 'package:assistants/ui/setup_screen.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'direct_fakes.dart';
import 'fakes.dart';
import 'harness.dart';

void main() {
  Future<void> settings(WidgetTester tester) async {
    final context = tester.element(find.byType(Scaffold).first);
    Navigator.of(context)
        .push(MaterialPageRoute<void>(builder: (_) => const SetupScreen()));
    await frames(tester);
  }

  testWidgets(
    'manual secondary persists the active URL and keeps proxy credentials on primary',
    (tester) async {
      final app = await pumpApp(
        tester,
        settings: const ServerSettings(
          url: 'https://primary.example.org/',
          token: 'tok',
          username: 'me',
          password: 'proxy',
        ),
      );
      final store = app.container.read(storeProvider);
      app.container.read(tempChatsProvider).saved['bot'] = 'previous';
      await store.setDraft('draft:c', 'unfinished');
      await settings(tester);
      expect(find.text('Use secondary server'), findsNothing);
      await tester.enterText(
        find.widgetWithText(TextFormField, 'Secondary server (optional)'),
        'backup.example.org',
      );
      await tester.pump();
      await tapAndWait(tester, find.text('Use secondary server'));
      expect(app.container.read(serverProvider)!.onSecondary, isFalse);
      await tapAndWait(tester, find.text('Save'));
      expect(app.container.read(tempChatsProvider).saved, isEmpty);
      expect(store.draft('draft:c'), 'unfinished');
      final saved = (await store.load())!;
      expect(saved.url, 'https://backup.example.org/');
      expect(saved.endpoint.headers, {'X-Assistants-Token': 'tok'});
      expect(app.container.read(serverProvider)!.url, saved.url);
      await settings(tester);
      await tapAndWait(tester, find.text('Use secondary server'));
      await tapAndWait(tester, find.text('Save'));
      expect(find.text('Change server?'), findsNothing);
      expect(store.draft('draft:c'), 'unfinished');
      final back = (await store.load())!;
      expect(back.url, 'https://primary.example.org/');
      expect(back.secondaryUrl, saved.url);
      expect(back.endpoint.headers, contains('Authorization'));
    },
  );

  const primary = ServerSettings(
    url: 'https://primary.example.org/',
    otherUrl: 'https://backup.example.org/',
    token: 'tok',
  );
  const backup = ServerSettings(
    url: 'https://backup.example.org/',
    otherUrl: 'https://primary.example.org/',
    onSecondary: true,
    token: 'tok',
  );

  testWidgets('a draft alone prompts before replacing the inactive secondary', (tester) async {
    final app = await pumpApp(tester, settings: primary);
    final store = app.container.read(storeProvider);
    await store.setDraft('draft:c', 'unfinished');
    await settings(tester);
    await tester.enterText(
      find.widgetWithText(TextFormField, 'Secondary server (optional)'),
      'new.example.org',
    );
    await tester.pump();
    await tapAndWait(tester, find.text('Save'));
    expect(find.text('Change server?'), findsOneWidget);
    expect(find.textContaining('drafts'), findsOneWidget);
    await tapAndWait(tester, find.text('Cancel'));
    expect((await store.load())!.secondaryUrl, backup.url);
    expect(store.draft('draft:c'), 'unfinished');

    await tapAndWait(tester, find.text('Save'));
    await tapAndWait(tester, find.text('Change server'));
    expect((await store.load())!.secondaryUrl, 'https://new.example.org/');
    expect(store.draft('draft:c'), isEmpty);
  });

  testWidgets('replacing the primary while on secondary asks before a later switch', (tester) async {
    final app = await pumpApp(tester, settings: primary);
    final store = app.container.read(storeProvider);
    await app.container.read(serverProvider.notifier).save(backup);
    await frames(tester);
    app.fake.offline = true;
    final queue = app.container.read(queueProvider);
    await queue.add(bot: 'b', chat: 'c', text: 'old message');
    await store.setDraft('draft:c', 'old draft');
    await settings(tester);
    await tester.enterText(find.widgetWithText(TextFormField, 'Primary server'), 'new.example.org');
    await tester.pump();
    await tapAndWait(tester, find.text('Save'));
    expect(find.text('Change server?'), findsOneWidget);
    await tapAndWait(tester, find.text('Cancel'));
    expect((await store.load())!.primaryUrl, primary.url);
    expect(queue.items.single.text, 'old message');
    expect(store.draft('draft:c'), 'old draft');

    await tapAndWait(tester, find.text('Save'));
    await tapAndWait(tester, find.text('Change server'));
    expect((await store.load())!.url, backup.url);
    expect(queue.isEmpty, isTrue);
    expect(store.draft('draft:c'), isEmpty);
    expect(store.offlineHome, 'https://new.example.org/');
    app.fake.offline = false;
    await settings(tester);
    await tapAndWait(tester, find.text('Use secondary server'));
    await tapAndWait(tester, find.text('Save'));
    expect((await store.load())!.url, store.offlineHome);
    expect(app.container.read(directProvider)!.keys.canPair, isTrue);
    expect(app.fake.prompts, isEmpty);
  });

  testWidgets('only a different secondary clears work while on primary', (tester) async {
    final app = await pumpApp(tester, settings: primary);
    final notifier = app.container.read(serverProvider.notifier);
    final queue = app.container.read(queueProvider);
    await queue.add(bot: 'b', chat: 'c', text: 'old message');
    await notifier.save(ServerSettings(url: primary.url, otherUrl: 'https://backup.example.org'));
    expect(queue.items.single.text, 'old message');
    await notifier.save(ServerSettings(url: primary.url, otherUrl: 'https://new.example.org/'));
    expect(queue.isEmpty, isTrue);
  });

  testWidgets('a switch retries the same queued prompt and local file on the selected backend', (tester) async {
    final fake = FakeServer()
      ..addBot('b', 'Bot')
      ..addChat('b', 'c');
    final app = await pumpApp(tester, fake: fake, settings: primary);
    final queue = app.container.read(queueProvider);
    final store = app.container.read(storeProvider);
    final notifier = app.container.read(serverProvider.notifier);
    await store.writeHistory('b', 'c', 'cached');
    await store.setDraft('draft:c', 'still typing');
    for (final selected in [backup, primary]) {
      fake.offline = true;
      final m = await queue.add(
        bot: 'b',
        chat: 'c',
        text: 'for ${selected.url}',
        attachments: [
          QueuedFile.local('a.txt', 'text/plain', Uint8List.fromList([42])),
        ],
      );
      await notifier.save(selected);
      await frames(tester);
      expect(queue.items.single.id, m.id);
      expect(await queue.files.read(queue.items.single.files.single.path), [42]);
      expect(store.readHistory('b', 'c'), 'cached');
      expect(store.draft('draft:c'), 'still typing');
      fake.offline = false;
      await app.container.read(queueRunnerProvider).tryNow();
      expect(fake.sockets.last.url.host, selected.endpoint.base.host);
      expect(fake.prompts.last['client_id'], m.id);
      expect(queue.isEmpty, isTrue);
    }
    expect(fake.prompts, hasLength(2));
  });

  testWidgets('a saved Direct exchange follows the switch but its pairing credential stays home', (tester) async {
    final direct = FakeDirect();
    final fake = FakeServer()..addBot('b', 'Bot');
    final app = await pumpApp(tester, fake: fake, settings: primary, direct: direct);
    final store = app.container.read(storeProvider);
    final original = app.container.read(directProvider)!.keys;
    await store.prefs.setString('${original.prefix}device', 'device');
    await store.secrets.write('${original.prefix}credential', 'device-only');
    fake.info['device_pairing'] = true;
    await direct.db.save('thread:x', {
      'id': 'thread:x',
      'bot': 'b',
      'chat': '',
      'turns': [
        {'id': 'turn', 'prompt': 'offline', 'answer': 'local answer'},
      ],
    });
    await app.container.read(serverProvider.notifier).save(backup);
    await frames(tester, 12);
    final saved = (await store.load())!;
    final worker = DirectKeys.forStore(ApiClient(saved.endpoint, fake), store);
    expect(worker.scope, original.scope);
    expect(worker.canPair, isFalse);
    expect(await worker.key(), 'fixture-key');
    expect(fake.imports.single['id'], 'turn');
    expect(fake.requests.singleWhere((r) => r.$2.path.endsWith('/chats/import')).$2.host, backup.endpoint.base.host);
    expect(fake.requests.where((r) => r.$3.containsKey('X-Assistants-Device')), isEmpty);
    expect(await direct.db.pending(), isEmpty);
    await app.container.read(serverProvider.notifier).save(primary);
    await frames(tester);
    expect(app.container.read(directProvider)!.keys.canPair, isTrue);
    expect(fake.imports, hasLength(1));
    await tester.pumpWidget(const SizedBox());
    app.container.dispose();
  });

  testWidgets('a saved switch sends pending work immediately, even after upgrading on secondary', (tester) async {
    final fake = FakeServer()..addBot('b', 'Bot')..addChat('b', 'c');
    final app = await pumpApp(tester, fake: fake, settings: backup);
    final store = app.container.read(storeProvider);
    final keys = app.container.read(directProvider)!.keys;
    await keys.manual('fixture-key');
    final queue = app.container.read(queueProvider);
    final m = await queue.add(bot: 'b', chat: 'c', text: 'from secondary');
    await app.container.read(serverProvider.notifier).save(primary);
    await frames(tester, 12);
    expect(fake.sockets.single.url.host, primary.endpoint.base.host);
    expect(fake.prompts.single['client_id'], m.id);
    expect(queue.isEmpty, isTrue);
    final worker = DirectKeys.forStore(ApiClient((await store.load())!.endpoint, fake), store);
    expect(worker.scope, keys.scope);
    expect(await worker.key(), 'fixture-key');
    expect(worker.canPair, isFalse);
  });

  testWidgets('a prompt written to one backend waits for that one after a switch', (tester) async {
    final fake = FakeServer()
      ..addBot('b', 'Bot', lastActive: DateTime.now(), lastChat: 'c')
      ..addChat('b', 'c')
      ..silent = true; // it arrives, but no acknowledgement comes back
    final app = await pumpApp(tester, fake: fake, settings: primary);
    await tapAndWait(tester, find.text('Bot'));
    await sendMessage(tester, 'only once');
    expect(fake.prompts, hasLength(1));
    final queue = app.container.read(queueProvider);
    await tester.pageBack(); // the queue takes it over
    await frames(tester, 30);
    expect(queue.items.single.text, 'only once');
    fake.silent = false;
    await app.container.read(serverProvider.notifier).save(backup);
    await app.container.read(queueRunnerProvider).tryNow();
    await frames(tester, 12);
    expect(fake.prompts, hasLength(1), reason: 'the primary may have answered it');
    expect(queue.items.single.text, 'only once');
    await queue.clear();
  });

  testWidgets('a Direct import with no receipt waits for the backend that received it', (tester) async {
    final direct = FakeDirect();
    final fake = FakeServer()..addBot('b', 'Bot');
    final app = await pumpApp(tester, fake: fake, settings: primary, direct: direct);
    await direct.db.save('thread:x', {
      'id': 'thread:x', 'bot': 'b', 'chat': '',
      'turns': [{'id': 'turn', 'prompt': 'offline', 'answer': 'local answer'}],
    });
    fake.beforeImport = () => throw const TransportException('connection dropped');
    await app.container.read(directProvider)!.update();
    fake.beforeImport = null;
    final notifier = app.container.read(serverProvider.notifier);
    await notifier.save(backup);
    await frames(tester, 12);
    expect(fake.imports, isEmpty);
    expect(await direct.db.pending(), ['thread:x']);
    expect(app.container.read(directProvider)!.sync.status, contains('Switch back'));
    await notifier.save(primary);
    await frames(tester, 12);
    expect(fake.imports.single['id'], 'turn');
    expect(await direct.db.pending(), isEmpty);
    await tester.pumpWidget(const SizedBox());
    app.container.dispose();
  });

  test('a server saved under the old name is still the selected secondary', () async {
    SharedPreferences.setMockInitialValues({
      'server': jsonEncode({'url': backup.url, 'otherUrl': primary.url, 'onFallback': true}),
    });
    final prefs = await SharedPreferences.getInstance();
    final store = SettingsStore(prefs, MemorySecrets());
    final old = (await store.load())!;
    expect((old.onSecondary, old.primaryUrl, old.secondaryUrl), (true, primary.url, backup.url));
    await store.save(old);
    expect(prefs.getString('server'), allOf(contains('onSecondary'), isNot(contains('onFallback'))));
  });

  test('editing a configured target during a switch is not a trusted handoff', () {
    expect(
      switchesBackend(
        primary,
        const ServerSettings(
          url: 'https://different.example.org/',
          otherUrl: 'https://primary.example.org/',
          onSecondary: true,
        ),
      ),
      isFalse,
    );
    expect(switchesBackend(backup, testServer), isFalse);
  });
}
