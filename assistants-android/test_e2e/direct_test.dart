/// Direct mode against the real OpenRouter and a real server: the web tools,
/// and the way of an exchange into the server's chat. Skipped without
/// OPENROUTER_API_KEY; one run costs about a cent.
library;

import 'dart:convert';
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

/// The title of Wikipedia's featured article of today, as in its address.
Future<String> todaysArticle() async {
  final day = DateTime.now().toUtc().toIso8601String().split('T').first.replaceAll('-', '/');
  final client = HttpClient()..userAgent = 'direct-mode-test/1.0';
  try {
    final reply = await (await client.getUrl(Uri.https('en.wikipedia.org', '/api/rest_v1/feed/featured/$day'))).close();
    final feed = jsonDecode(await reply.transform(utf8.decoder).join()) as Json;
    return str(obj(obj(feed, 'tfa'), 'titles'), 'canonical');
  } finally {
    client.close();
  }
}

// Negation must refer to browsing, not to what the model claims it found.
const _webTarget = r'(?:(?:the|this|that|any|a) )?(?:(?:live|external) )?'
    r'(?:web|internet|(?:web ?)?(?:sites?|pages?)|links?|urls?|https?://)';
final _noWeb = RegExp(
  r'\b(?:'
  "(?:cannot|can['’]t|unable to) (?:directly )?(?:browse|(?:access|open|visit|search) $_webTarget)"
  r"|(?:no|(?:do not|don['’]t) have) (?:direct |live )?"
  r'(?:(?:web|internet) access|(?:web )?browsing (?:access|capabilit(?:y|ies))'
  '|access to $_webTarget)'
  r')\b',
  caseSensitive: false,
);

void main() {
  test('explicit missing web access', () {
    for (final answer in [
      'I cannot browse the web.',
      'I can’t access that website.',
      'I am unable to open the page.',
      "I don't have access to the internet.",
      'I have no web access.',
      "I can't directly access external websites.",
      'I have no web browsing capabilities.',
      "I don't have browsing access.",
    ]) {
      expect(answer, matches(_noWeb));
    }
  });
  test('unrelated negation', () {
    for (final answer in [
      'I looked at the site and it does not have a Travel category.',
      'I opened the site. There are no browsing options for Travel.',
      'The site offers no web browsing options.',
      "I don't have browsing history.",
      'I searched the web but cannot find the book.',
      'I’m unable to identify it.',
      "I don't have the title.",
      'I cannot open the book.',
    ]) {
      expect(answer, isNot(matches(_noWeb)));
    }
  });
  group('live', _liveTests);
}

void _liveTests() {
  final key = Platform.environment['OPENROUTER_API_KEY'] ?? '';
  final skip = key.isEmpty ? 'set OPENROUTER_API_KEY to ask a model' : false;
  late final api = ApiClient(endpointFromEnv(), IoTransport());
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
    // The API's default is a bot without the web: with that, this test
    // passed whenever the model knew the site by heart.
    bot = await api.createBot({'name': 'e2e-direct-${newClientId().substring(0, 8)}', 'web': true});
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

  test('the bot reads a page of today and follows its link', () async {
    // What changes every day is in no model's memory.
    final article = await todaysArticle();
    final answer = await say(Conversation(db, bot, 'thread:today', [], ''),
        'Open https://en.wikipedia.org/wiki/Main_Page and follow the link to today\'s featured article. Give the address of the article.');
    expect(Uri.decodeFull(answer), contains('en.wikipedia.org/wiki/$article'));
  }, skip: skip, timeout: const Timeout(Duration(minutes: 2)));

  test('a bot without the web says so and invents no page', () async {
    final offline = Bot(id: bot.id, name: bot.name);
    expect(offline.web, isFalse);
    final answer = await say(Conversation(db, offline, 'thread:off', [], ''),
        'Open https://books.toscrape.com/ and follow the link to the category Travel. Which book is first there? Give its page address.');
    expect(answer, matches(_noWeb));
    expect(answer, isNot(contains('books.toscrape.com/catalogue/')));
  }, skip: skip, timeout: const Timeout(Duration(minutes: 2)));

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
