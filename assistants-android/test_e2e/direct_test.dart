/// Direct mode against the real OpenRouter and a real server: the web tools,
/// and the way of an exchange into the server's chat. Skipped without
/// OPENROUTER_API_KEY; one run costs about a cent.
library;

import 'dart:io';

import 'package:assistants/chat/outbox.dart' show newClientId;
import 'package:assistants/direct/conversation.dart';
import 'package:assistants/direct/database.dart';
import 'package:assistants/direct/keys.dart';
import 'package:assistants/direct/provider.dart';
import 'package:assistants/direct/sync.dart';
import 'package:assistants/models/bot.dart';
import 'package:assistants/models/json.dart';
import 'package:assistants/net/api.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/storage/store.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:sqflite_common_ffi/sqflite_ffi.dart';

import 'live_test.dart' show endpointFromEnv;

const _model = 'google/gemma-4-31b-it';

void main() {
  final key = Platform.environment['OPENROUTER_API_KEY'] ?? '';
  final skip = key.isEmpty ? 'set OPENROUTER_API_KEY to ask a model' : false;
  final api = ApiClient(endpointFromEnv(), IoTransport());
  late DirectDatabase db;
  late DirectSync sync;
  late Bot bot;

  setUp(() async {
    // ignore: invalid_use_of_visible_for_testing_member (test_e2e is a test, only not below test/)
    SharedPreferences.setMockInitialValues({});
    sqfliteFfiInit();
    final keys = DirectKeys(api, await SharedPreferences.getInstance(), MemorySecrets());
    db = await DirectDatabase.open(keys, factory: databaseFactoryFfi);
    sync = DirectSync(keys, storage: Future.value(db));
    bot = await api.createBot({'name': 'e2e-direct-${newClientId().substring(0, 8)}'});
  });
  tearDown(() async {
    final path = db.db.path;
    await db.db.close();
    await databaseFactoryFfi.deleteDatabase(path);
    await api.deleteBot(bot.id);
  });

  Future<String> say(Conversation convo, String text) async {
    await convo.send(key, _model, text, const [], (_) {}, (_) {});
    return contextFor(convo.entries).last['content'] as String;
  }

  Future<String> chatOf(String thread) async => str((await db.read(thread))!, 'chat');

  test('the bot follows links, and the chat goes on across the server', () async {
    final convo = Conversation(db, bot, 'thread:one', [], '');
    final answer = await say(convo, 'Open https://books.toscrape.com/ and follow the link to the category Travel. '
        'Which book is first there? Give its page address.');
    expect(answer, contains('Himalayas'));
    expect(answer, contains('books.toscrape.com/catalogue/'));
    await sync.sendThread('thread:one');
    final chat = await chatOf('thread:one');
    expect(await api.messages(bot.id, chat), hasLength(2));

    // Two phones in the same chat, neither knowing of the other: the
    // second one's words are added below the first one's.
    final known = await api.messages(bot.id, chat);
    for (final id in ['thread:two', 'thread:three']) {
      final next = Conversation(db, bot, id, [...known], chat);
      expect(await say(next, 'Which category was that? One word.'), contains('Travel'));
      await sync.sendThread(id);
      expect(await chatOf(id), chat);
    }
    final all = await api.messages(bot.id, chat);
    expect(all.where((e) => e['type'] == 'custom_message'), hasLength(1));
    expect(all.where((e) => e['type'] == 'message'), hasLength(6));
  }, skip: skip, timeout: const Timeout(Duration(minutes: 2)));
}
