// The offline queue without widgets: what is kept, in which order it
// goes out, what counts as "unreachable", and that no message is ever
// sent twice. The sender here is what the background job runs.
import 'dart:async';
import 'dart:io';
import 'dart:isolate';
import 'dart:typed_data';

import 'package:assistants/models/catalog.dart' show Attachment;
import 'package:assistants/net/api.dart';
import 'package:assistants/net/endpoint.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/offline/background.dart';
import 'package:assistants/offline/queue.dart';
import 'package:assistants/offline/runner.dart';
import 'package:assistants/offline/sender.dart';
import 'package:assistants/storage/store.dart';
import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'fakes.dart';

class Rig {
  Rig() {
    fake.addBot('b', 'Bot');
    fake.addChat('b', 'c1', name: 'One');
    fake.addChat('b', 'c2', name: 'Two');
  }
  final fake = FakeServer();
  final store = MemoryQueueStore();
  final files = MemoryQueueFiles();
  late PendingQueue queue = PendingQueue(store, files);
  late final api = ApiClient(Endpoint(Uri.parse('https://bots.example.org/'), token: 'tok'), fake);

  Future<SendReport> send() => sendQueue(api, queue);

  /// The user messages the chat has, as the server stored them.
  List<String> users(String chat) => [
        for (final e in fake.chat('b', chat)!.entries)
          if ((e['message'] as Map)['role'] == 'user') (((e['message'] as Map)['content'] as List).first as Map)['text'] as String,
      ];
}

// SharedPreferences caches one copy per isolate.
class CachedStore extends MemoryQueueStore {
  CachedStore(this.disk);
  final MemoryQueueStore disk;

  @override
  Future<void> reload() async => value = disk.read();

  @override
  Future<void> write(String json) async {
    await super.write(json);
    await disk.write(json);
  }
}

// A real shared store when the two queues live in different isolates.
class FileStore extends MemoryQueueStore {
  FileStore(this.file);
  final File file;

  @override
  Future<void> reload() async => value = await file.readAsString();

  @override
  Future<void> write(String json) async {
    await Future<void>.delayed(const Duration(milliseconds: 20));
    await file.writeAsString(json);
  }
}

class InterruptedStore extends MemoryQueueStore {
  @override
  Future<void> reload() async => Isolate.exit();
}

class DelayedFiles extends MemoryQueueFiles {
  final dropping = Completer<void>();
  final resume = Completer<void>();

  @override
  Future<void> drop(String id) async {
    if (!dropping.isCompleted) dropping.complete();
    await resume.future;
    await super.drop(id);
  }
}

class CountingJobs implements BackgroundJobs {
  final calls = <(bool, BackgroundRetry)>[];

  /// What the notification check was set to, call by call.
  final notifyCalls = <BackgroundRetry>[];

  @override
  Future<void> sync(
      {required bool wanted, required BackgroundRetry setting, BackgroundRetry notify = BackgroundRetry.off}) async {
    calls.add((wanted, setting));
    notifyCalls.add(notify);
  }
}

void main() {
  test('a fresh worker keeps a pending creation separate from another queued draft', () async {
    final r = Rig();
    await r.queue.add(bot: 'b', text: 'other');
    await r.queue.hold(id: 'draft', bot: 'b', text: 'first', source: r.api.endpoint.base.toString());
    await r.queue.adopt(ids: {'draft'});
    final worker = PendingQueue(r.store, r.files);
    await worker.adopt(olderThan: orphanAge);
    expect((await sendQueue(r.api, worker)).sent, 1);
    expect(r.users('c3-b'), ['other']);
    expect(worker.byId('draft')!.chat, isEmpty);
    await r.queue.bindHeld({'draft'}, 'c1');
    expect((await sendQueue(r.api, worker)).sent, 1);
    expect(r.users('c1'), ['first']);
  });

  for (final failed in [false, true]) {
    test('another draft of the same bot can go when primary creation ${failed ? 'failed' : 'is pending'}', () async {
      final r = Rig();
      const source = 'https://other.example.org/';
      const ids = {'text', 'sent'};
      await r.queue.hold(id: 'text', bot: 'b', text: 'first', source: source);
      await r.queue.hold(id: 'sent', bot: 'b', text: 'second', source: source, transmitted: true);
      await r.queue.adopt(ids: ids);
      if (failed) await r.queue.bindHeld(ids, null);
      await r.queue.add(bot: 'b', text: 'other');
      expect((await r.send()).sent, 1);
      expect(r.users('c3-b'), ['other']);
      expect(r.queue.items.map((m) => m.chat), ['', '']);
      if (!failed) await r.queue.bindHeld(ids, 'c1');
      final api = ApiClient(Endpoint(Uri.parse(source), token: 'tok'), r.fake);
      expect((await sendQueue(api, r.queue)).sent, 2);
      expect(r.users(failed ? 'c4-b' : 'c1'), ['first', 'second']);
    });
  }

  for (final restart in [false, true]) {
    test('a mixed draft stays together after ${restart ? 'restart' : 'worker timeout'}', () async {
      final r = Rig();
      const primary = 'https://other.example.org/';
      await r.queue.hold(id: 'text', bot: 'b', text: 'first', source: primary);
      if (!restart) await Future<void>.delayed(const Duration(milliseconds: 20));
      await r.queue.hold(id: 'file', bot: 'b', text: 'second', source: primary,
          attachments: [QueuedFile.uploaded(const Attachment(id: 'up1', name: 'a.txt'))]);
      await r.queue.adopt(ids: {'text', 'file'});
      if (!restart) {
        await r.queue.adopt(olderThan: orphanAge, now: r.queue.items.first.created.add(requestTimeout));
        expect((await r.send()).sent, 0);
      }
      await r.queue.add(bot: 'b', text: 'other');
      r.queue = PendingQueue(r.store, r.files);
      if (restart) {
        await r.queue.adopt();
      } else {
        await r.queue.adopt(olderThan: orphanAge, now: r.queue.byId('file')!.created.add(requestTimeout));
      }
      expect((await r.send()).sent, 1);
      expect(r.users('c3-b'), ['other']);
      expect(r.queue.items.map((m) => m.id), ['text', 'file']);
      final api = ApiClient(Endpoint(Uri.parse(primary), token: 'tok'), r.fake);
      expect((await sendQueue(api, r.queue)).sent, 2);
      expect(r.users('c4-b'), ['first', 'second']);
    });
  }

  test('a worker waits for the youngest message then adopts the whole draft', () async {
    final r = Rig();
    const primary = 'https://other.example.org/';
    await r.queue.hold(id: 'text', bot: 'b', text: 'first', source: primary);
    final now = DateTime.now().add(orphanAge);
    await Future<void>.delayed(const Duration(milliseconds: 20));
    await r.queue.hold(id: 'sent', bot: 'b', text: 'second', source: primary, transmitted: true);
    await r.queue.adopt(olderThan: orphanAge, now: now);
    expect((await r.send()).sent, 0);
    expect(r.queue.held, 2);

    final expired = DateTime.now().add(requestTimeout).add(orphanAge);
    await r.queue.adopt(olderThan: orphanAge, now: expired);
    expect(r.queue.held, 0);
    expect(r.queue.items.map((m) => m.id), ['text', 'sent']);
    expect((await r.send()).sent, 0);
    final api = ApiClient(Endpoint(Uri.parse(primary), token: 'tok'), r.fake);
    expect((await sendQueue(api, r.queue)).sent, 2);
    expect((await sendQueue(api, r.queue)).sent, 0);
    expect(r.users('c3-b'), ['first', 'second']);
    expect(r.fake.prompts.map((p) => p['client_id']), ['text', 'sent']);
  });

  test('a plain draft can still move to a secondary after restart', () async {
    final r = Rig();
    await r.queue.hold(id: 'plain', bot: 'b', text: 'first', source: 'https://other.example.org/');
    r.queue = PendingQueue(r.store, r.files);
    await r.queue.adopt();
    expect((await r.send()).sent, 1);
    expect(r.users('c3-b'), ['first']);
  });

  test('an existing chat can retry its first message while a later one needs the other server', () async {
    final r = Rig();
    const other = 'https://other.example.org/';
    await r.queue.add(bot: 'b', chat: 'c1', text: 'first', source: r.api.endpoint.base.toString(), transmitted: true);
    await r.queue.add(bot: 'b', chat: 'c1', text: 'second', source: other, transmitted: true);
    expect((await r.send()).sent, 1);
    expect(r.users('c1'), ['first']);
    final api = ApiClient(Endpoint(Uri.parse(other), token: 'tok'), r.fake);
    expect((await sendQueue(api, r.queue)).sent, 1);
    expect(r.users('c1'), ['first', 'second']);
  });

  test('both a restart and an orphaned creation let the queue create a chat again', () async {
    for (final age in [null, orphanAge]) {
      final r = Rig();
      await r.queue.hold(id: 'draft', bot: 'b', text: 'first', source: r.api.endpoint.base.toString());
      await r.queue.adopt(ids: {'draft'});
      final fresh = PendingQueue(r.store, r.files);
      await fresh.adopt(olderThan: age, now: DateTime.now().add(age == null ? Duration.zero : const Duration(hours: 1)));
      expect((await sendQueue(r.api, fresh)).sent, 1);
      expect(r.users('c3-b'), ['first']);
    }
  });

  group('unreachable or refused', () {
    ApiException status(int code) => ApiException(ApiFailure.server, 'x', status: code);

    test('no answer, a timeout and a gateway without a server are "unreachable"', () {
      expect(classify(const ApiException(ApiFailure.network, 'Cannot reach the server')), Failure.unreachable);
      expect(classify(const TransportException('TLS handshake failed')), Failure.unreachable);
      for (final code in [408, 429, 502, 503, 504]) {
        expect(classify(status(code)), Failure.unreachable, reason: '$code');
      }
    });

    test('the server\'s own no is "refused"', () {
      for (final code in [400, 401, 403, 404, 409, 413, 500]) {
        expect(classify(status(code)), Failure.refused, reason: '$code');
      }
      expect(classify(const ApiException(ApiFailure.tokenAuth, 'Wrong password', status: 401)), Failure.refused);
    });
  });

  group('background worker', () {
    const primary = '{"url":"https://bots.example.org/","otherUrl":"https://other.example.org/"}';
    const secondary = '{"url":"https://other.example.org/","otherUrl":"https://bots.example.org/","onSecondary":true}';
    const replacement = '{"url":"https://new.example.org/"}';
    const newPartner = '{"url":"https://bots.example.org/","otherUrl":"https://new.example.org/"}';
    late Rig r;
    late PendingQueue worker;
    late SettingsStore settings;
    late QueueSender sender;

    // Replace the platform store without changing the worker's cached preferences.
    void select(String? server, {Rig? app}) => SharedPreferences.setMockInitialValues({
      'server': ?server,
      'offline_queue': (app ?? r).store.read(),
    });

    setUp(() async {
      r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'queued');
      select(primary);
      final prefs = await SharedPreferences.getInstance();
      settings = SettingsStore(prefs, MemorySecrets());
      final server = (await settings.load())!;
      worker = PendingQueue(PrefsQueueStore(prefs, worker: true), r.files, ownsQueue: () => settings.sharesQueue(server));
      sender = QueueSender(r.api, worker, current: () => settings.selected(r.api.endpoint.base));
    });

    Future<void> expectNoDelivery() async {
      expect((await sender.run()).sent, 0);
      expect(r.fake.requests, isEmpty);
      expect(worker.waiting, 1);
      expect(worker.items.single.awaitingAck, isEmpty);
      expect((await SharedPreferences.getInstance()).getString('offline_queue'), r.store.read());
    }

    void switchAfterReload(void Function() change) {
      void afterFirstReload() {
        worker.removeListener(afterFirstReload);
        change();
      }

      worker.addListener(afterFirstReload);
    }

    test('a replacement server and its queue arrive together at adoption', () async {
      await r.queue.clear();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'only for the new server');
      select(replacement);
      await worker.adopt();
      expect(worker.items.single.text, 'only for the new server');
      expect(settings.selected(r.api.endpoint.base), isFalse);
      await expectNoDelivery();
    });

    test('a switch to the secondary after adoption stops the old sender', () async {
      await worker.adopt();
      select(secondary);
      await expectNoDelivery();
    });

    test('sign-out after adoption stops the old sender', () async {
      await worker.adopt();
      select(null);
      await expectNoDelivery();
    });

    test('a switch seen while saving an upload stops the remaining files', () async {
      await r.queue.clear();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'files', attachments: [
        QueuedFile.local('a.txt', 'text/plain', Uint8List(1)),
        QueuedFile.local('b.txt', 'text/plain', Uint8List(1)),
      ]);
      select(primary);
      await worker.adopt();
      switchAfterReload(() => select(secondary));
      expect((await sender.run()).sent, 0);
      expect(r.fake.uploads, hasLength(1));
      expect(r.fake.sockets, isEmpty);
      expect(worker.waiting, 1);
    });

    test('replacing just the partner after adoption stops the old sender', () async {
      await worker.adopt();
      select(newPartner);
      await expectNoDelivery();
    });

    test('a worker cannot adopt held messages belonging to a new pair', () async {
      await r.queue.hold(id: 'held', bot: 'b', text: 'still sending');
      select(newPartner);
      expect(await worker.adopt(olderThan: Duration.zero), isFalse);
      expect(worker.store.read(), r.store.read());
    });

    test('a handoff during an ack accepts it but leaves the next prompt for the secondary', () async {
      final first = r.queue.items.single.id;
      final next = await r.queue.add(bot: 'b', chat: 'c1', text: 'next');
      select(primary);
      r.fake.silent = true;
      final sending = sender.run();
      await settle();
      expect(r.fake.prompts.single['client_id'], first);
      select(secondary);
      r.fake.silent = false;
      r.fake.sockets.single.push({'type': 'ack', 'client_id': first});
      expect((await sending).sent, 1);
      expect(r.fake.prompts, hasLength(1));
      final remaining = PendingQueue(worker.store, r.files).items.single;
      expect(remaining.id, next.id);
      expect(remaining.awaitingAck, isEmpty);
    });

    test('an ack after a partner change cannot remove a message or its files', () async {
      final id = r.queue.items.single.id;
      final path = await r.files.put(id, 'test.txt', Uint8List(1));
      r.fake.silent = true;
      final sending = sender.run();
      await settle();
      select(newPartner);
      r.fake.sockets.single.push({'type': 'ack', 'client_id': id});
      await sending;
      expect(worker.store.read(), r.store.read());
      expect(r.files.files, contains(path));
    });

    Future<void> expectLateCreateIgnored(String server, {required bool replaceDraft}) async {
      await r.queue.clear();
      await r.queue.add(bot: 'b', text: 'old draft', thinking: 'high');
      select(primary);
      await worker.adopt();
      final app = replaceDraft ? Rig() : r;
      if (replaceDraft) await app.queue.add(bot: 'b', text: 'new draft');
      final created = <(String, String)>[];
      worker.created.stream.listen(created.add);
      switchAfterReload(() => select(server, app: app));
      expect((await sender.run()).sent, 0);
      expect(worker.items.single.text, app.queue.items.single.text);
      expect(worker.items.single.chat, isEmpty);
      expect(worker.store.read(), app.store.read());
      expect(created, isEmpty);
      expect(r.fake.requests, hasLength(1), reason: 'only the original chat creation');
    }

    test('a late create cannot claim a replacement queue on a new server', () async {
      await expectLateCreateIgnored(replacement, replaceDraft: true);
    });

    test('a late create cannot claim a replacement draft after only the partner changed', () async {
      await expectLateCreateIgnored(newPartner, replaceDraft: true);
    });

    test('a late create cannot claim the original draft after only the partner changed', () async {
      await expectLateCreateIgnored(newPartner, replaceDraft: false);
    });

    test('a late create cannot claim a replacement draft on the same pair', () async {
      await expectLateCreateIgnored(primary, replaceDraft: true);
    });

    test('a late create rechecks the whole draft before assignment', () async {
      await r.queue.clear();
      const source = 'https://other.example.org/';
      await r.queue.hold(id: 'text', bot: 'b', text: 'first', source: source);
      await r.queue.hold(id: 'sent', bot: 'b', text: 'second', source: source);
      await r.queue.adopt(ids: {'text', 'sent'});
      select(primary);
      await r.queue.hold(id: 'sent', bot: 'b', text: 'second', source: source, transmitted: true);
      switchAfterReload(() => select(primary));
      expect((await sender.run()).sent, 0);
      expect(worker.items.map((m) => m.chat), ['', '']);
      expect(r.fake.requests, hasLength(1), reason: 'only the chat creation');
    });

    test('the selected server can still send', () async {
      await worker.adopt();
      select('{"url":"bots.example.org","otherUrl":"other.example.org"}');
      expect((await sender.run()).sent, 1);
      expect(r.users('c1'), ['queued']);
      expect(worker.isEmpty, isTrue);
    });
  });

  group('the queue', () {
    test('a queue reload leaves a concurrent editor preference change cached', () async {
      SharedPreferences.setMockInitialValues({'editor_keys': 'vi'});
      final prefs = await SharedPreferences.getInstance();
      final store = PrefsQueueStore(prefs);
      final reload = store.reload();
      await prefs.setString('editor_keys', 'helix');
      await reload;
      expect(prefs.getString('editor_keys'), 'helix');
    });

    test('a queue reload sees worker writes and removals despite a stale app cache', () async {
      SharedPreferences.setMockInitialValues({'offline_queue': '[]'});
      final store = PrefsQueueStore(await SharedPreferences.getInstance());
      expect(store.read(), '[]');
      // Replacing the platform store leaves the app's preferences snapshot intact.
      SharedPreferences.setMockInitialValues({'offline_queue': '[{"id":"worker"}]'});
      await store.reload();
      expect(store.read(), '[{"id":"worker"}]');
      SharedPreferences.setMockInitialValues({});
      await store.reload();
      expect(store.read(), isEmpty);
      await store.write('[{"id":"app"}]');
      expect(store.read(), '[{"id":"app"}]');
      await store.reload();
      expect(store.read(), '[{"id":"app"}]');
    });

    test('clearing while copying a file discards the late addition and its bytes', () async {
      final r = Rig();
      final copying = r.queue.add(
        bot: 'b',
        text: 'old message',
        attachments: [QueuedFile.local('a.txt', 'text/plain', Uint8List(4))],
      );
      await r.queue.clear();
      await copying;
      expect(r.queue.items, isEmpty);
      expect(r.files.files, isEmpty);
    });

    test('a worker stopped during reload does not keep the write lock forever', () async {
      final exit = ReceivePort();
      await Isolate.spawn((_) async {
        await PendingQueue(InterruptedStore(), MemoryQueueFiles()).reload();
      }, null, onExit: exit.sendPort);
      await exit.first;
      exit.close();
      fakeAsync((clock) {
        final r = Rig();
        r.queue.add(bot: 'b', text: 'still here');
        clock.elapse(const Duration(seconds: 6));
        expect(r.queue.waiting, 1);
      });
    });

    test('separate isolates serialize the whole read-modify-write', () async {
      final dir = Directory.systemTemp.createTempSync('queue-write');
      addTearDown(() => dir.deleteSync(recursive: true));
      final file = File('${dir.path}/queue')..writeAsStringSync('[]');
      await Future.wait([
        for (final text in ['one', 'two'])
          Isolate.run(() async {
            final queue = PendingQueue(FileStore(file), MemoryQueueFiles());
            await queue.add(bot: 'b', text: text);
          }),
      ]);
      final app = PendingQueue(FileStore(file), MemoryQueueFiles());
      await app.reload();
      expect(app.items.map((m) => m.text), unorderedEquals(['one', 'two']));
    });

    test('concurrent app and worker writes both survive', () async {
      final r = Rig();
      final app = PendingQueue(CachedStore(r.store), r.files);
      final worker = PendingQueue(CachedStore(r.store), r.files);
      await Future.wait([
        app.add(bot: 'b', text: 'one'),
        worker.add(bot: 'b', text: 'two'),
      ]);
      await app.reload();
      expect(app.items.map((m) => m.text), unorderedEquals(['one', 'two']));
    });

    test('survives a restart: text, command, follow-up, files and marks', () async {
      final r = Rig();
      final m = await r.queue.add(
        bot: 'b',
        chat: 'c1',
        text: '/nutrition lunch',
        followUp: true,
        attachments: [QueuedFile.local('meal.jpg', 'image/jpeg', Uint8List.fromList([1, 2, 3]))],
        model: 'ollama-cloud/text-model',
        thinking: 'high',
      );
      await r.queue.add(bot: 'b', text: 'into a new chat');
      final again = PendingQueue(r.store, r.files); // the app starts again
      expect(again.items.map((m) => m.text), ['/nutrition lunch', 'into a new chat']);
      final back = again.items.first;
      expect(back.id, m.id);
      expect(back.followUp, isTrue);
      expect(back.model, 'ollama-cloud/text-model');
      expect(back.thinking, 'high');
      expect(back.files.single.name, 'meal.jpg');
      expect(await r.files.read(back.files.single.path), [1, 2, 3], reason: 'the file is a copy of its own');
      expect(again.items.last.chat, '');
      expect(again.items.last.chatKey, 'new:b');
    });

    test('an unreadable store is an empty queue', () {
      final store = MemoryQueueStore()..value = '{not json';
      expect(PendingQueue(store, MemoryQueueFiles()).isEmpty, isTrue);
    });

    test('deleting a message deletes its files', () async {
      final r = Rig();
      final m = await r.queue.add(bot: 'b', chat: 'c1', text: 'x', attachments: [QueuedFile.local('a.txt', 'text/plain', Uint8List(4))]);
      await r.queue.remove(m.id);
      expect(r.files.files, isEmpty);
      expect(r.store.value, '[]');
    });

    test('finishing cleanup preserves a message added by another writer', () async {
      final files = DelayedFiles();
      final store = MemoryQueueStore();
      final queue = PendingQueue(store, files);
      final old = await queue.add(bot: 'b', text: 'old', attachments: [QueuedFile.local('a.txt', 'text/plain', Uint8List(4))]);
      final removing = queue.remove(old.id);
      await files.dropping.future;
      await PendingQueue(store, files).add(bot: 'b', text: 'new');
      files.resume.complete();
      await removing;
      expect(PendingQueue(store, files).items.map((m) => m.text), ['new']);
    });
  });

  group('sending', () {
    test('a background ack preserves a message queued while the worker was sending', () async {
      final r = Rig();
      final app = PendingQueue(CachedStore(r.store), r.files);
      final worker = PendingQueue(CachedStore(r.store), r.files);
      final one = await app.add(bot: 'b', chat: 'c1', text: 'one');
      r.fake.silent = true;
      final sending = sendQueue(r.api, worker);
      await settle();
      expect(r.fake.prompts.single['client_id'], one.id);
      await app.add(bot: 'b', chat: 'c1', text: 'two');
      r.fake.sockets.single.push({'type': 'ack', 'client_id': one.id});
      expect((await sending).sent, 1);
      await app.reload();
      expect(app.items.map((m) => m.text), ['two']);
      expect(app.waiting, 1);
    });

    test('a stale app holding a prompt does not restore a message the worker already sent', () async {
      final r = Rig();
      final app = PendingQueue(CachedStore(r.store), r.files);
      await app.add(bot: 'b', chat: 'c1', text: 'one');
      expect((await r.send()).sent, 1);
      await app.hold(id: 'held', bot: 'b', chat: 'c1', text: 'two');
      await r.queue.reload();
      expect(r.queue.items, isEmpty);
      expect(r.queue.held, 1);
    });

    test('a reload during file cleanup cannot send a deleted prompt', () async {
      final r = Rig();
      final files = DelayedFiles();
      r.queue = PendingQueue(r.store, files);
      final one = await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      final bytes = Uint8List(4);
      final two = await r.queue.add(
        bot: 'b',
        chat: 'c1',
        text: 'two',
        attachments: [QueuedFile.local('a.txt', 'text/plain', bytes)],
      );
      // A previous attempt uploaded the file but kept the bytes until ack.
      final file = two.files.single;
      final uploaded = await r.api.upload(file.name, bytes, file.mime);
      await r.queue.update(two, () => two.files = [
        PendingFile(
          name: file.name,
          mime: file.mime,
          path: file.path,
          uploadHost: r.api.endpoint.base.toString(),
          uploaded: uploaded,
        ),
      ]);
      await r.queue.add(bot: 'b', chat: 'c1', text: 'three');
      r.fake.silent = true;
      final sending = r.send();
      await settle();
      expect(r.fake.prompts.single['client_id'], one.id);
      final removing = r.queue.remove(two.id);
      await files.dropping.future;
      await r.queue.reload();
      await PendingQueue(r.store, files).add(bot: 'b', chat: 'c1', text: 'new');
      files.resume.complete();
      await removing;
      expect(files.files, isEmpty);
      r.fake.silent = false;
      r.fake.sockets.single.push({'type': 'ack', 'client_id': one.id});
      await sending;
      expect(r.fake.prompts.map((p) => p['text']), ['one', 'three']);
      expect(PendingQueue(r.store, files).items.map((m) => m.text), ['new']);
    });

    test('a message removed while the first ack waits is skipped', () async {
      final r = Rig();
      final one = await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      final two = await r.queue.add(bot: 'b', chat: 'c1', text: 'two');
      r.fake.silent = true;
      final sending = r.send();
      await settle();
      expect(r.fake.prompts.single['client_id'], one.id);
      await r.queue.remove(two.id); // Delete and Edit both take it out.
      r.fake.silent = false;
      r.fake.sockets.single.push({'type': 'ack', 'client_id': one.id});
      final report = await sending;
      expect(r.fake.prompts.map((p) => p['text']), ['one']);
      expect(report.sent, 1);
    });

    test('a message removed while saving its attempt leaves the next one free to go', () async {
      final r = Rig();
      final one = await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      await r.queue.add(bot: 'b', chat: 'c1', text: 'two');
      Future<void>? removing;
      r.queue.addListener(() {
        if (r.queue.items.any((m) => m.id == one.id && m.awaitingAck.isNotEmpty)) {
          removing = r.queue.remove(one.id);
        }
      });
      final report = await r.send();
      await removing;
      expect(r.fake.prompts.map((p) => p['text']), ['two']);
      expect(report.sent, 1);
    });

    test('a reload during a run preserves the next attempt and its refusal', () async {
      final r = Rig();
      final one = await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      final two = await r.queue.add(bot: 'b', chat: 'c1', text: 'two');
      r.fake.silent = true;
      final sending = r.send();
      await settle();
      await r.queue.reload();
      final socket = r.fake.sockets.single;
      socket.push({'type': 'ack', 'client_id': one.id});
      await settle();
      expect(r.fake.prompts.last['client_id'], two.id);
      final attempted = PendingQueue(r.store, r.files).items.single;
      await r.queue.reload();
      socket.push({'type': 'error', 'client_id': two.id, 'message': 'Refused'});
      expect((await sending).refused, 1);
      final stored = PendingQueue(r.store, r.files).items.single;
      expect(stored.state, PendingState.refused);
      expect(stored.error, 'Refused');
      expect(stored.awaitingAck, isEmpty);
      expect(attempted.awaitingAck, r.api.endpoint.base.toString());
    });

    test('every chat in its order; nothing is left', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      await r.queue.add(bot: 'b', chat: 'c2', text: 'other chat');
      await r.queue.add(bot: 'b', chat: 'c1', text: 'two');
      await r.queue.add(bot: 'b', chat: 'c1', text: 'three');
      final report = await r.send();
      expect(report.sent, 4);
      expect(r.users('c1'), ['one', 'two', 'three'], reason: 'a later message never overtakes an earlier one');
      expect(r.users('c2'), ['other chat']);
      expect(r.queue.isEmpty, isTrue);
      expect(r.fake.sockets.every((s) => !s.isOpen), isTrue, reason: 'the sender waits for acks, not answers, and leaves');
    });

    test('no server: everything stays, and goes out in order when it is back', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      await r.queue.add(bot: 'b', chat: 'c1', text: 'two');
      r.fake.offline = true;
      final report = await r.send();
      expect(report.unreachable, isTrue);
      expect(r.queue.unreachable, isTrue);
      expect(r.queue.length, 2);
      expect(r.queue.items.every((m) => m.state == PendingState.waiting), isTrue);
      r.fake.offline = false;
      expect((await r.send()).sent, 2);
      expect(r.queue.unreachable, isFalse);
      expect(r.users('c1'), ['one', 'two']);
    });

    test('a gateway\'s 503 is no refusal', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', text: 'hello');
      r.fake.failNext = 503;
      final report = await r.send();
      expect(report.unreachable, isTrue);
      expect(r.queue.items.single.state, PendingState.waiting);
    });

    test('a refused message blocks its own chat only, and says why', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'gone', text: 'into a deleted chat');
      await r.queue.add(bot: 'b', chat: 'gone', text: 'behind it');
      await r.queue.add(bot: 'b', chat: 'c2', text: 'fine');
      final report = await r.send();
      expect(report.refused, 1);
      expect(report.sent, 1);
      expect(report.unreachable, isFalse);
      expect(r.users('c2'), ['fine']);
      final left = r.queue.items;
      expect(left.map((m) => m.text), ['into a deleted chat', 'behind it']);
      expect(left.first.state, PendingState.refused);
      expect(left.first.error, isNotEmpty);
      expect(left.last.state, PendingState.waiting, reason: 'it waits behind the refused one');
      // Another run does not try the refused one again by itself.
      final before = r.fake.requests.length;
      await r.send();
      expect(r.fake.requests.length, before);
    });

    test('an error record for the prompt is a refusal with the server\'s words', () async {
      final r = Rig();
      r.fake.refuses = 'bad';
      await r.queue.add(bot: 'b', chat: 'c1', text: 'bad');
      await r.send();
      final m = r.queue.items.single;
      expect(m.state, PendingState.refused);
      expect(m.error, 'The bot has no model');
      // "Try again" after the reason is gone.
      r.fake.refuses = null;
      await r.queue.retry(m.id);
      expect((await r.send()).sent, 1);
    });

    test('retry after Stop sends a fresh client id even after a restart', () async {
      final r = Rig();
      final id = (await r.queue.add(bot: 'b', chat: 'c1', text: 'again')).id;
      r.fake.silent = true;
      final sending = r.send();
      await settle();
      r.fake.sockets.single.push({'type': 'error', 'client_id': id, 'code': 'stopped'});
      expect((await sending).refused, 1);

      r.queue = PendingQueue(r.store, r.files);
      final retry = r.queue.items.single;
      expect(retry.state, PendingState.refused);
      expect(retry.id, isNot(id));
      r.fake.silent = false;
      await r.queue.retry(retry.id);
      expect((await r.send()).sent, 1);
      expect(r.fake.prompts.map((p) => p['client_id']), [id, retry.id]);
    });

    test('a new chat is created once, and takes all its messages, model and thinking', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', text: 'first', model: 'ollama-cloud/text-model', thinking: 'high');
      await r.queue.add(bot: 'b', text: 'second');
      final created = <(String, String)>[];
      r.queue.created.stream.listen(created.add);
      await r.send();
      final chat = r.fake.chats['b']!.last;
      expect(r.fake.chats['b']!.length, 3, reason: 'one new chat, not one per message');
      expect(r.users(chat.id), ['first', 'second']);
      expect(chat.model, 'ollama-cloud/text-model');
      expect(chat.thinking, 'high');
      expect(created, [('b', chat.id)]);
    });

    test('files are uploaded first and go with the prompt by id', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'look', attachments: [
        QueuedFile.local('a.jpg', 'image/jpeg', Uint8List.fromList([9, 9])),
        QueuedFile.local('b.txt', 'text/plain', Uint8List.fromList([7])),
      ]);
      r.fake.offline = true;
      await r.send();
      expect(r.fake.uploads, isEmpty);
      r.fake.offline = false;
      await r.send();
      expect(r.fake.uploads.length, 2);
      expect(r.fake.prompts.single['attachments'], ['up1', 'up2']);
      expect(r.files.files, isEmpty, reason: 'the copies go with the message');
    });

    test('a partial upload is copied again when the next attempt uses a peer', () async {
      final r = Rig();
      final m = await r.queue.add(bot: 'b', chat: 'later', text: 'file',
          attachments: [QueuedFile.local('a.txt', 'text/plain', Uint8List.fromList([7]))]);
      await r.send(); // The first host has the file but not this chat.
      final peer = Rig();
      peer.fake.addChat('b', 'later');
      final api = ApiClient(Endpoint(Uri.parse('https://peer.example.org/'), token: 'tok'), peer.fake);
      final queue = PendingQueue(r.store, r.files);
      await queue.retry(m.id);
      expect((await sendQueue(api, queue)).sent, 1);
      expect(peer.fake.uploads, hasLength(1));
      expect(peer.fake.prompts.single['client_id'], m.id);
      expect(r.files.files, isEmpty);
    });

    test('an upload is not repeated when the run breaks after it', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'gone', text: 'look', attachments: [QueuedFile.local('a.txt', 'text/plain', Uint8List(1))]);
      await r.send(); // uploaded, then the chat is refused
      expect(r.fake.uploads.length, 1);
      final again = PendingQueue(r.store, r.files);
      expect(again.items.single.files.single.uploaded?.id, 'up1', reason: 'stored with the message');
    });
  });

  group('never twice', () {
    /// A message went out, the server ran it, and the ack was lost.
    Future<Rig> lostAck(String text) async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: text);
      r.fake.loseAcks = true;
      final sending = r.send();
      await settle();
      await r.fake.setOffline(true); // the link breaks before any ack
      expect((await sending).unreachable, isTrue);
      expect(r.queue.items.single.state, PendingState.waiting, reason: 'it stays queued until its ack');
      r.fake
        ..loseAcks = false
        ..offline = false;
      return r;
    }

    test('a different server cannot safely retry a prompt whose ack was lost', () async {
      final r = await lostAck('only once');
      final peer = Rig();
      final api = ApiClient(Endpoint(Uri.parse('https://peer.example.org/'), token: 'tok'), peer.fake);
      final queue = PendingQueue(r.store, r.files);
      await queue.add(bot: 'b', chat: 'c2', text: 'unsent');
      expect((await sendQueue(api, queue)).sent, 1);
      expect(peer.users('c1'), isEmpty);
      expect(peer.users('c2'), ['unsent']);
      expect(queue.items.single.text, 'only once');
      expect((await r.send()).sent, 1);
      expect(r.users('c1'), ['only once']);
    });

    test('the server still knows the client_id: the resend is acked, not run', () async {
      final r = await lostAck('only once');
      final report = await r.send();
      expect(report.sent, 1);
      expect(r.fake.prompts.length, 2, reason: 'sent again with the same id');
      expect(r.fake.prompts.map((p) => p['client_id']).toSet().length, 1);
      expect(r.users('c1'), ['only once']);
      expect(r.queue.isEmpty, isTrue);
    });

    test('the server and the app restarted: the server kept the id, the resend is acked, not run', () async {
      final r = await lostAck('only once');
      await r.fake.restart();
      r.queue = PendingQueue(r.store, r.files);
      expect((await r.send()).sent, 1);
      expect(r.users('c1'), ['only once']);
      expect(r.queue.isEmpty, isTrue);
    });

    test('a command, which comes back expanded, is resent like any other message: by its id, not its text', () async {
      final r = await lostAck('/nutrition');
      await r.fake.restart();
      expect((await r.send()).sent, 1);
      expect(r.users('c1').length, 1);
      expect(r.queue.isEmpty, isTrue, reason: 'nothing is left for the person to decide');
    });

    test('the same words as an earlier message are a message of their own', () async {
      final r = Rig();
      r.fake.startRun(r.fake.chat('b', 'c1')!, 'yes');
      r.fake.answer(r.fake.chat('b', 'c1')!, 'ok');
      await r.queue.add(bot: 'b', chat: 'c1', text: 'yes');
      expect((await r.send()).sent, 1);
      expect(r.users('c1'), ['yes', 'yes']);
    });

    test('a queue stored by an earlier build (its "unsure" state and attempt marks) is read as waiting', () {
      final store = MemoryQueueStore()
        ..value = '[{"id":"i1","bot":"b","chat":"c1","text":"x","state":"unsure","attempted":true,"users_before":3}]';
      final m = PendingQueue(store, MemoryQueueFiles()).items.single;
      expect(m.state, PendingState.waiting);
      expect(m.toJson().containsKey('attempted'), isFalse);
    });

    test('what the background job sent is not sent again by the app that was asleep', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      final job = PendingQueue(r.store, r.files); // the worker's isolate
      expect((await sendQueue(r.api, job)).sent, 1);
      expect(r.queue.length, 1, reason: 'the app has not looked yet');
      final prompts = r.fake.prompts.length;
      final report = await r.send();
      expect(report.sent, 0);
      expect(r.fake.prompts.length, prompts, reason: 'the stored queue is read before anything goes out');
      expect(r.queue.isEmpty, isTrue);
      expect(r.users('c1'), ['one']);
    });

    test('two runs at once are one', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      final sender = QueueSender(r.api, r.queue);
      final both = await Future.wait([sender.run(), sender.run()]);
      expect(identical(both[0], both[1]), isTrue);
      expect(r.users('c1'), ['one']);
    });
  });

  group('the lock between the app and the worker', () {
    late Directory dir;
    setUp(() => dir = Directory.systemTemp.createTempSync('queue-lock'));
    tearDown(() => dir.deleteSync(recursive: true));
    File file() => File('${dir.path}/queue.lock');

    test('one holder at a time in this process; free again after release', () async {
      final app = QueueLock(file()), worker = QueueLock(file());
      expect(await app.take(), isTrue);
      expect(await worker.take(), isFalse);
      await app.release();
      expect(await worker.take(), isTrue);
    });

    test('a lock left by a process that died is taken at once, not after it aged', () async {
      // The app was killed in the middle of a try: its lock stayed.
      expect(await QueueLock(file(), owner: 4711).take(), isTrue);
      expect(await QueueLock(file(), owner: 4712).take(), isTrue, reason: 'the queue must not wait minutes after a restart');
      expect(file().readAsStringSync(), '4712');
    });

    test('a lock of this process that is too old is from a stopped isolate', () async {
      final lock = QueueLock(file());
      expect(await lock.take(), isTrue);
      file().setLastModifiedSync(DateTime.now().subtract(const Duration(minutes: 6)));
      expect(await QueueLock(file()).take(), isTrue);
    });
  });

  group('the runner', () {
    test('retries after 5 s, 15 s, 60 s, then every 5 min; the job exists while something waits', () {
      fakeAsync((clock) {
        final r = Rig();
        final jobs = CountingJobs();
        r.fake.offline = true;
        final runner = QueueRunner(queue: r.queue, api: () => r.api, jobs: jobs, setting: () => BackgroundRetry.hourly);
        expect(jobs.calls.last.$1, isFalse);
        r.queue.add(bot: 'b', chat: 'c1', text: 'one');
        clock.flushMicrotasks();
        expect(jobs.calls.last, (true, BackgroundRetry.hourly));
        int tries() => r.fake.requests.where((q) => q.$1 == 'WS').length;
        expect(tries(), 0);
        final at = <int>[];
        for (final wait in [5, 15, 60, 300, 300]) {
          clock.elapse(Duration(seconds: wait - 1));
          final before = tries();
          clock.elapse(const Duration(seconds: 1));
          clock.flushMicrotasks();
          at.add(tries() - before);
        }
        expect(at, [1, 1, 1, 1, 1]);
        r.fake.offline = false;
        clock.elapse(const Duration(minutes: 5));
        clock.flushMicrotasks();
        expect(r.queue.isEmpty, isTrue);
        expect(r.users('c1'), ['one']);
        expect(jobs.calls.last.$1, isFalse, reason: 'cancelled when the queue empties');
        final settled = tries();
        clock.elapse(const Duration(hours: 1));
        expect(tries(), settled, reason: 'nothing waits: no timer');
        runner.dispose();
      });
    });

    test('in the background the app itself does not retry', () async {
      final r = Rig();
      await r.queue.add(bot: 'b', chat: 'c1', text: 'one');
      final runner = QueueRunner(
          queue: r.queue, api: () => r.api, jobs: NoBackgroundJobs(), setting: () => BackgroundRetry.off, foreground: () => false);
      expect(await runner.tryNow(), isNull);
      expect(r.queue.length, 1);
      runner.dispose();
    });

    test('the setting: hourly unless chosen, and Off schedules nothing', () {
      expect(BackgroundRetry.named(null), BackgroundRetry.hourly);
      expect(BackgroundRetry.named('sixHours').every, const Duration(hours: 6));
      expect(BackgroundRetry.named('quarterHour').every, const Duration(minutes: 15));
      expect(BackgroundRetry.off.every, isNull);
    });
  });
}
