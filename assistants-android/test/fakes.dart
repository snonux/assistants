/// A scripted stand-in for an assistants server (REST and the chat
/// stream, per docs/API.md), for tests without a network.
library;

import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:assistants/net/endpoint.dart';
import 'package:assistants/net/transport.dart';
import 'package:assistants/notify/answers.dart';
import 'package:assistants/platform/notification_gate.dart';
import 'package:assistants/platform/pickers.dart';
import 'package:assistants/platform/share_intake.dart';
import 'package:assistants/platform/tts.dart';

typedef Json = Map<String, dynamic>;

/// The server's end of one websocket.
class FakeSocket implements WireSocket {
  FakeSocket(this.server, this.url, this.chat);

  final FakeServer server;
  final Uri url;
  final FakeChat chat;
  final _in = StreamController<String>();

  /// What the client sent, decoded.
  final sent = <Json>[];
  bool closedByClient = false;

  @override
  Stream<String> get messages => _in.stream;

  @override
  void send(String text) {
    final msg = jsonDecode(text) as Json;
    sent.add(msg);
    server.received(this, msg);
  }

  @override
  Future<void> close() async {
    closedByClient = true;
    await drop();
  }

  /// The server sends [record].
  void push(Json record) {
    if (!_in.isClosed) _in.add(jsonEncode(record));
  }

  /// The link breaks.
  Future<void> drop() async {
    if (!_in.isClosed) await _in.close();
  }

  bool get isOpen => !_in.isClosed;
}

/// One chat on the fake server: settled entries, and the seq records of
/// the run in flight (what a resume replays).
/// A valid 1×1 PNG, for pictures the fake server hands out.
final tinyPng = base64Decode(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==');

class FakeChat {
  FakeChat(this.id, {this.name = ''});
  final String id;
  String name;
  String model = 'ollama-cloud/vision-model';

  /// The chat's own thinking level; empty: the bot's.
  String thinking = '';
  final entries = <Json>[];
  final log = <Json>[];
  int seq = 0;
  bool running = false;
  DateTime modified = DateTime.utc(2026, 12, 18, 10);

  /// Level 2: an answer newer than the read mark, when the newest
  /// answer was written, and the chat this one was branched from.
  bool unread = false;
  DateTime? lastAnswer;
  String forkedFrom = '';

  /// Level 3: the schedule whose run made the chat, and its title then.
  String scheduledBy = '';
  String scheduledTitle = '';

  /// Level 4: a temporary chat, and when it ends.
  bool temporary = false;
  DateTime? expires;
}

class FakeServer implements Transport {
  /// The server is restarting, and the reverse proxy before it answers
  /// everything with its own 404, which is not JSON.
  bool proxied = false;

  String token = 'tok';

  /// The library: skills and prompts by name.
  final library = <String, Map<String, String>>{
    'skills': {'nutrition': '---\ndescription: Calories from photos\n---\n'},
    'prompts': {'remember': '---\ndescription: Remember something\n---\nRemember: \$@'},
  };

  /// The agent's home for GET /api/files: a directory is a map of its
  /// entries' names to nothing (see [dir]), a file is its bytes; both
  /// under their full path.
  final files = <String, Object>{};

  /// Puts a file into [files], and its directories.
  void addFile(String path, List<int> bytes) {
    files[path] = bytes;
    var child = path;
    while (child.contains('/')) {
      final parent = child.substring(0, child.lastIndexOf('/'));
      final entries = (files[parent] ??= <String, Object>{}) as Map<String, Object>;
      entries[child.substring(parent.length + 1)] = files[child]!;
      child = parent;
    }
  }

  /// Set: the reverse proxy wants this basic-auth user, with [proxyPassword].
  String? proxyUser;
  String proxyPassword = '';
  Json info = {
    'name': 'assistants',
    'api': 2,
    'version': '0.1.0',
    'shares': true,
    'ready': true,
    'providers': {'ollama': true, 'openrouter': false},
    'usage': {'day': '2026-12-18', 'requests': 212, 'tokens': 4100000},
    'limits': {'requests': 3000, 'tokens': 30000000},
  };
  String epoch = 'e1';
  Json? syncConflict;

  final bots = <Json>[];
  final chats = <String, List<FakeChat>>{};
  final memory = <String, Map<String, String>>{};
  final uploads = <String, List<int>>{};
  final requests = <(String, Uri, Map<String, String>)>[];
  final sockets = <FakeSocket>[];
  final deleted = <String>[];

  /// When true, a prompt gets a scripted answer at once; tests that
  /// drive a run step by step turn it off.
  bool autoAnswer = true;

  /// When true, a history names the senders of its messages.
  bool clientIds = false;

  /// When true, prompts are recorded but get no answer at all (no ack).
  bool silent = false;

  /// When true, the server cannot be reached at all.
  bool offline = false;

  /// The next request gets this status from something in front of the
  /// server (a gateway's HTML page, not the server's JSON).
  int? failNext;

  /// The person's settings; null is a server from before /api/settings
  /// (404).
  Json? settings = {'editor_keys': 'standard'};

  /// A status for PUT /api/settings instead of doing it.
  int? settingsStatus;

  /// What an upload answers as `extracted`: false is a document
  /// without text (a scan).
  bool extracted = true;

  /// Added to every assistant message [answer] sends, e.g. pi's
  /// `provider` and `model`.
  Json answerFields = {};

  /// A status for PUT …/model instead of doing it (a failing switch).
  int? modelStatus;
  String reply = 'Hello from **the fake**.';

  List<Json> models = [
    {'id': 'ollama-cloud/vision-model', 'name': 'Vision Model', 'vision': true, 'reasoning': true, 'available': true},
    {'id': 'ollama-cloud/text-model', 'name': 'Text Model', 'vision': false, 'reasoning': false, 'available': true},
    {'id': 'mac-studio-sim/slow', 'name': 'Slow Sim', 'vision': true, 'simulated': true, 'available': true},
    {'id': 'openrouter/x', 'name': 'Router X', 'available': false, 'reason': 'no OpenRouter key'},
  ];
  List<Json> commands = [
    {'name': 'new', 'description': 'Start a new chat', 'source': 'builtin'},
    {'name': 'nutrition', 'description': 'Estimate calories', 'argument_hint': '[what it is]', 'source': 'prompt'},
    {'name': 'remember', 'description': 'Save something to memory', 'argument_hint': '<what>', 'source': 'prompt'},
  ];

  Json addBot(String id, String name, {DateTime? lastActive, String lastChat = '', int running = 0, String preview = ''}) {
    final bot = {
      'id': id,
      'name': name,
      'persona': 'You are $name.',
      'model': 'ollama-cloud/vision-model',
      'thinking': 'off',
      'web': true,
      'skills': <String>[],
      'disabled_tools': <String>[],
      'accent': '#5b8def',
      'created': '2026-12-01T00:00:00Z',
      'avatar_version': 0,
      'chats': 0,
      'running': running,
      'last_active': lastActive?.toUtc().toIso8601String(),
      'last_preview': preview,
      'last_role': 'assistant',
      'last_chat': lastChat,
    };
    bots.add(bot);
    memory[id] = {'MEMORY.md': '# Memory index\n'};
    chats[id] = [];
    return bot;
  }

  FakeChat addChat(String bot, String id, {String name = ''}) {
    final chat = FakeChat(id, name: name);
    chats.putIfAbsent(bot, () => []).add(chat);
    return chat;
  }

  FakeChat? chat(String bot, String id) {
    for (final c in chats[bot] ?? const <FakeChat>[]) {
      if (c.id == id) return c;
    }
    return null;
  }

  // ---- REST -------------------------------------------------------------

  @override
  Future<HttpReply> request(String method, Uri url,
      {Map<String, String> headers = const {}, List<int>? body, Progress? onProgress}) async {
    requests.add((method, url, headers));
    if (offline) throw const TransportException('Cannot reach the server');
    if (failNext case final status?) {
      failNext = null;
      return HttpReply(status, utf8.encode('<html>$status</html>'));
    }
    if (proxyUser != null && headers['Authorization'] != basicAuth(proxyUser!, proxyPassword)) {
      return const HttpReply(401, [], {'www-authenticate': 'Basic realm="proxy"'});
    }
    if (proxied) return HttpReply(404, utf8.encode('404 page not found\n'));
    if (url.path == '/healthz') return HttpReply(200, utf8.encode('ok\n'));
    if (headers['X-Assistants-Token'] != token) {
      return HttpReply(401, utf8.encode('{"error":"wrong password, or too many wrong tries: wait a minute","code":"auth"}'),
          {'content-type': 'application/json'});
    }
    if (body != null && onProgress != null) {
      onProgress(body.length ~/ 2, body.length);
      onProgress(body.length, body.length);
    }
    return _route(method, url, body == null ? null : Uint8List.fromList(body));
  }

  HttpReply _json(Object value, [int status = 200]) => HttpReply(status, utf8.encode(jsonEncode(value)));

  HttpReply get _notFound => _json({'error': 'not found', 'code': 'not_found'}, 404);

  HttpReply _route(String method, Uri url, Uint8List? body) {
    final p = url.pathSegments;
    final key = '$method ${p.join('/')}';
    if (key == 'GET api/info') return _json(info);
    if (key == 'GET api/sync') {
      return _json({
        'role': 'coordinator', 'origin': 'test', 'deferred': 2,
        if (syncConflict != null) 'conflicts': [syncConflict],
      });
    }
    if (key == 'GET api/sync/a' && syncConflict != null) return _json(syncConflict!);
    if (key == 'GET api/timeline') return _json({'events': [{'kind':'agent_settled', 'duration_us': 5000, 'recorded_at':'2026-01-02T03:04:05Z'}]});
    if (key == 'GET api/bots') return _json({'bots': [for (final b in bots) {...b, 'unread': _unreadOf(b['id'] as String).length, 'unread_chat': ?_unreadOf(b['id'] as String).firstOrNull?.id}]});
    if (key == 'GET api/unread') return _json({'chats': _unreadList()});
    if (key == 'GET api/confirmations') {
      if ((info['api'] as int) < 6 || !allConfirmationsRoute) return _notFound;
      return _json({
        'confirmations': [
          for (final entry in chats.entries)
            for (final c in entry.value)
              for (final q in confirms[c.id] ?? const <Json>[])
                {...q, 'bot_id': entry.key, 'chat_id': c.id},
        ],
      });
    }
    if (key == 'GET api/temporary') return _tempList();
    if (key == 'DELETE api/temporary') return _endTemps();
    if (p.length >= 2 && p[1] == 'shares') return _shares(method, p.length > 2 ? p[2] : null, body);
    if (key == 'GET api/schedules') return _scheduleList(null);
    if (key == 'POST api/bots') return _createBot(_decode(body));
    if (p.length >= 3 && p[1] == 'avatar') return _draftAvatarRoute(method, p.sublist(2), body);
    if (key == 'GET api/models') return _json({'models': models});
    if (p.length >= 2 && p[1] == 'vault') return _vault(method, p.length > 2 ? p[2] : null, body);
    if (key == 'GET api/settings' || key == 'PUT api/settings') return _settings(method, body);
    if (p.length >= 2 && library.containsKey(p[1])) return _library(method, p[1], p.length > 2 ? p[2] : null, body);
    if (key == 'GET api/files') return _files(url.queryParameters['path'] ?? '', inline: url.queryParameters['inline']);
    if (key == 'POST api/uploads') return _upload(body!, url.queryParameters['chat'] ?? '');
    if (p.length == 3 && p[1] == 'uploads' && _uploadOf.containsKey(p[2]) && !uploads.containsKey(p[2])) return _notFound;
    if (p.length == 3 && p[1] == 'uploads') return HttpReply(200, uploads[p[2]] ?? const []);
    if (p.length >= 3 && p[1] == 'bots') return _botRoute(method, p.sublist(2), url, body);
    return _notFound;
  }

  // ---- Direct mode's import ----------------------------------------------

  /// The bodies of every POST …/chats/import, refused ones included.
  final imports = <Json>[];

  /// Runs before an import is judged: another client writing in between.
  void Function()? beforeImport;

  /// The rules of internal/api/import.go: an exchange continues the entry
  /// it was based on; with anything after that, only a merge that names the
  /// chat's last entry goes through.
  HttpReply _import(String bot, Json j) {
    beforeImport?.call();
    imports.add(j);
    if (j['chat'] != '' && j['base'] == '') return _json({'error': 'bad import', 'code': 'bad_request'}, 400);
    final c = j['chat'] == '' ? addChat(bot, 'direct-${imports.length}') : chat(bot, j['chat'] as String);
    if (c == null) return _notFound;
    if (c.running) return _json({'error': 'the chat is answering', 'code': 'busy'}, 409);
    final head = c.entries.isEmpty ? '' : c.entries.last['id'];
    final fits = j['resolution'] == 'merge' ? head == j['expected'] : j['chat'] == '' || head == j['base'];
    if (!fits) return _json({'error': 'The conversation changed.', 'code': 'conflict'}, 409);
    c.entries
      ..add({'id': '${j['id']}-q', 'type': 'message', 'message': {'role': 'user', 'content': [{'type': 'text', 'text': j['prompt']}]}})
      ..add({'id': j['id'], 'type': 'message', 'message': {'role': 'assistant', 'content': [{'type': 'text', 'text': j['answer']}], 'stopReason': 'stop'}});
    return _json({'chat': c.id, 'revision': j['id']});
  }

  // ---- Level 6: the saved logins and the browser's questions ------------

  /// The saved logins as the server lists them (never a password), and
  /// the bodies of every POST and PUT, passwords included: what a test
  /// looks at to see what was sent.
  final vault = <Json>[];
  final vaultWrites = <Json>[];

  /// A sentence POST and PUT /api/vault refuse with (400) instead of saving.
  String? vaultRefuses;

  HttpReply _vault(String method, String? id, Uint8List? body) {
    if (info['vault'] != true) return _json({'error': 'this server has no vault', 'code': 'not_found'}, 404);
    if (method == 'GET' && id == null) return _json({'entries': vault});
    final at = vault.indexWhere((e) => e['id'] == id);
    if (id != null && at < 0) return _notFound;
    if (method == 'DELETE') {
      vault.removeAt(at);
      for (final b in bots) {
        b['vault'] = [for (final v in (b['vault'] as List? ?? const [])) if (v != id) v];
      }
      return _json({'ok': true});
    }
    final fields = _decode(body);
    vaultWrites.add(fields);
    if (vaultRefuses != null) return _json({'error': vaultRefuses, 'code': 'bad_request'}, 400);
    final entry = {...fields, 'updated': '2026-12-19T09:00:00Z'}
      ..remove('password')
      ..remove('totp_secret');
    if (fields.containsKey('totp_secret')) entry['totp'] = fields['totp_secret'] != '';
    if (id == null) {
      vault.add({'id': 'v${vault.length + 1}aaaaaaa', 'created': '2026-12-19T09:00:00Z', ...entry});
      return _json(vault.last, 201);
    }
    vault[at].addAll(entry);
    return _json(vault[at]);
  }

  /// What the browser asks, by chat id, and the answers that came in
  /// as (id, answer).
  final confirms = <String, List<Json>>{};
  final confirmAnswers = <(String, String)>[];

  /// False for an API-level-6 server from before the all-chats route.
  bool allConfirmationsRoute = true;

  /// The browser of [c] asks: the event on its stream, and the entry
  /// of the list route.
  void ask(FakeChat c, Json question) {
    confirms.putIfAbsent(c.id, () => []).add(question);
    emit(c, {'type': 'browser_confirm', ...question, 'expires_in_seconds': 110});
  }

  /// The question is over ([answer]: yes, no, expired, aborted).
  void closeConfirm(FakeChat c, String id, String answer) {
    confirms[c.id]?.removeWhere((q) => q['id'] == id);
    emit(c, {'type': 'browser_confirm_closed', 'id': id, 'answer': answer});
  }

  HttpReply _answerConfirm(FakeChat c, String id, Uint8List? body) {
    final answer = _decode(body)['answer'];
    if (answer != 'yes' && answer != 'no') return _json({'error': 'the answer is "yes" or "no"', 'code': 'bad_request'}, 400);
    if (!(confirms[c.id] ?? const <Json>[]).any((q) => q['id'] == id)) {
      return _json({'error': 'This question is not waiting any more: it was answered or has expired.', 'code': 'confirmation_gone'}, 404);
    }
    confirmAnswers.add((id, answer as String));
    closeConfirm(c, id, answer);
    return _json({'ok': true});
  }

  /// GET and PUT /api/settings: a PUT changes the fields it names and
  /// refuses editor keys the server does not know.
  HttpReply _settings(String method, Uint8List? body) {
    final now = settings;
    if (now == null) return _notFound;
    if (method == 'GET') return _json(now);
    if (settingsStatus != null) return _json({'error': 'the settings were not saved', 'code': 'failed'}, settingsStatus!);
    final fields = _decode(body);
    if (!const ['standard', 'vi', 'helix', null].contains(fields['editor_keys'])) {
      return _json({'error': 'unknown editor keys', 'code': 'bad_request'}, 400);
    }
    now.addAll(fields);
    return _json(now);
  }

  /// GET /api/skills and /api/prompts, PUT and DELETE of one of them.
  HttpReply _library(String method, String kind, String? name, Uint8List? body) {
    final list = library[kind]!;
    if (method == 'GET' && name == null) {
      return _json({
        kind: [
          for (final e in list.entries) {'name': e.key, 'content': e.value},
        ]
      });
    }
    if (name == null) return _notFound;
    if (method == 'PUT') list[name] = _decode(body)['content'] as String;
    if (method == 'DELETE' && list.remove(name) == null) return _notFound;
    return _json({'ok': true});
  }

  // ---- Level 2: unread, shares ------------------------------------------

  List<FakeChat> _unreadOf(String bot) => [for (final c in chats[bot] ?? const <FakeChat>[]) if (c.unread) c];

  List<Json> _unreadList() => [
        for (final b in bots)
          for (final c in _unreadOf(b['id'] as String))
            {
              'bot': b['id'],
              'bot_name': b['name'],
              'chat': c.id,
              'name': c.name,
              'last_answer': c.lastAnswer?.toIso8601String(),
              'last_preview': 'last words of ${c.id}',
            },
      ];

  /// The POST …/read calls, as "bot/chat".
  final reads = <String>[];

  /// The share links, newest first, and the POST /api/shares bodies.
  final shares = <Json>[];
  final shareRequests = <Json>[];

  /// The server's public address, when it knows one (`url` of a share).
  String? publicUrl;

  /// A status for POST /api/shares instead of making the link.
  int? shareStatus;

  HttpReply _shares(String method, String? id, Uint8List? body) {
    if (info['shares'] != true) return _json({'error': 'shares are switched off', 'code': 'shares_off'}, 403);
    if (method == 'GET' && id == null) return _json({'shares': shares});
    if (method == 'DELETE' && id != null) {
      final before = shares.length;
      shares.removeWhere((s) => s['id'] == id);
      return shares.length < before ? _json({'ok': true}) : _notFound;
    }
    if (method != 'POST') return _notFound;
    final req = _decode(body);
    shareRequests.add(req);
    if (_temp(req['bot'] as String, req['chat'] as String) != null) {
      return _json({
        'error': 'A temporary chat cannot be shared: a share is a copy that is kept. Export it as Markdown to keep it yourself.',
        'code': 'temporary'
      }, 409);
    }
    final c = chat(req['bot'] as String, req['chat'] as String);
    if (c == null) return _notFound;
    if (shareStatus == 413) return _json({'error': 'too much text', 'code': 'too_large'}, 413);
    if (c.running) return _json({'error': 'a run is in flight', 'code': 'busy'}, 409);
    final sid = 's${shares.length + 1}x';
    final days = req['expires_days'] as int? ?? 0;
    final share = {
      'id': sid,
      'path': '/s/$sid',
      if (publicUrl != null) 'url': '$publicUrl/s/$sid',
      'title': req['title'] ?? c.name,
      'created': '2026-12-19T08:00:00Z',
      if (days > 0) 'expires': DateTime.utc(2026, 12, 19, 8).add(Duration(days: days)).toIso8601String(),
      'bot': req['bot'],
      'chat': req['chat'],
      'messages': (req['entries'] as List?)?.length ?? c.entries.length,
      'photos': req['photos'] == true,
    };
    shares.insert(0, share);
    return _json(share, 201);
  }

  /// GET /api/files: a directory's entries, or a file's bytes. With
  /// `inline=image` only what is a PNG or JPEG by its first bytes.
  HttpReply _files(String path, {String? inline}) {
    final at = files[path];
    if (at is List<int> && inline == 'image') {
      final png = at.length > 3 && at[0] == 0x89 && at[1] == 0x50, jpeg = at.length > 2 && at[0] == 0xff && at[1] == 0xd8;
      if (!png && !jpeg) return _json({'error': 'not an image', 'code': 'not_image'}, 415);
      return HttpReply(200, at, {'content-type': png ? 'image/png' : 'image/jpeg'});
    }
    if (at is List<int>) return HttpReply(200, at);
    if (at is! Map<String, Object>) return _notFound;
    return _json({
      'path': path,
      'entries': [
        for (final e in at.entries)
          {'name': e.key, 'dir': e.value is Map, 'size': e.value is List<int> ? (e.value as List<int>).length : 0},
      ],
    });
  }

  Json _decode(Uint8List? body) => body == null ? {} : jsonDecode(utf8.decode(body)) as Json;

  HttpReply _createBot(Json profile) {
    final bot = addBot('b${bots.length + 1}', profile['name'] as String);
    bot.addAll(profile);
    return _json(bot, 201);
  }

  /// A status and sentence for the next upload instead of taking it.
  (int, String, String)? uploadError;

  HttpReply _upload(Uint8List body, String forChat) {
    uploadChats.add(forChat);
    if (uploadError case (final status, final code, final text)?) {
      uploadError = null;
      return _json({'error': text, 'code': code}, status);
    }
    // `?chat=` is strict: a live temporary chat, or 404.
    final temp = forChat.isEmpty ? null : _tempById(forChat);
    if (forChat.isNotEmpty && temp == null) {
      return _json({'error': tempEnded, 'code': tempsEnded.contains(forChat) ? 'temporary_ended' : 'not_found'}, 404);
    }
    final head = latin1.decode(body.sublist(0, body.length < 400 ? body.length : 400));
    final name = RegExp(r'filename="([^"]*)"').firstMatch(head)?.group(1) ?? 'file';
    final type = RegExp(r'Content-Type: (\S+)').firstMatch(head)?.group(1) ?? '';
    final id = 'up${uploads.length + 1}';
    uploads[id] = body;
    if (temp != null) {
      _uploadOf[id] = temp.id;
      touchTemp(temp);
    }
    return _json({
      'id': id,
      'name': name,
      'kind': type.startsWith('image/') ? 'image' : 'text',
      'mime': type,
      'size': body.length,
      'extracted': extracted,
    });
  }

  HttpReply _botRoute(String method, List<String> p, Uri url, Uint8List? body) {
    final bot = p[0];
    Json? b;
    for (final x in bots) {
      if (x['id'] == bot) b = x;
    }
    if (b == null) return _notFound;
    final rest = p.sublist(1).join('/');
    switch ('$method $rest') {
      case 'GET ':
        return _json(b);
      case 'PATCH ':
        b.addAll(_decode(body));
        return _json(b);
      case 'DELETE ':
        bots.remove(b);
        return _json({'ok': true});
      case 'POST chats/import':
        return _import(bot, _decode(body));
      case 'GET commands':
        return _json({'commands': commands});
      case 'GET memory':
        return _json({
          'files': [
            for (final e in memory[bot]!.entries) {'name': e.key, 'content': e.value, 'version': memoryVersion(e.value)}
          ]
        });
      case 'PUT memory':
        final m = _decode(body);
        memoryPuts.add(m);
        final content = m['content'] as String;
        final have = memory[bot]![m['name']];
        final want = m['if'];
        if (want != null && want != (have == null ? 'new' : memoryVersion(have))) {
          return _json({'error': 'the file changed meanwhile', 'code': 'conflict'}, 409);
        }
        if (content.isEmpty && m['name'] != 'MEMORY.md') {
          memory[bot]!.remove(m['name']);
        } else {
          memory[bot]![m['name'] as String] = content;
        }
        return _json({'ok': true, 'version': memoryVersion(content)});
      case 'GET search':
        return _json({'hits': _search(bot, url.queryParameters['q'] ?? '')});
      case 'GET chats':
        return _json({'chats': [for (final c in (chats[bot] ?? <FakeChat>[]).reversed) _chatInfo(c)]});
      case 'POST chats':
        final wish = _decode(body);
        chatCreates.add(wish);
        if (wish['temporary'] == true) return _createTemp(bot);
        final c = addChat(bot, 'c${(chats[bot]?.length ?? 0) + 1}-$bot');
        return _json(_chatInfo(c), 201);
    }
    if (p.length >= 3 && p[1] == 'chats') return _chatRoute(method, bot, p[2], p.sublist(3).join('/'), body, url);
    if (p.length >= 2 && p[1] == 'schedules') return _scheduleRoute(method, b, p.sublist(2), body);
    if (p.length >= 3 && p[1] == 'avatar') return _avatarRoute(method, b, p.sublist(2), body);
    if (method == 'PUT' && rest == 'avatar') return _putAvatar(b, body);
    if (method == 'GET' && rest == 'avatar') return HttpReply(200, tinyPng);
    return _notFound;
  }

  // ---- Level 3: schedules and generated profile pictures ---------------

  /// The schedules as the server lists them, and the bodies of POST
  /// and PUT, in order.
  final schedules = <Json>[];
  final scheduleWrites = <Json>[];

  /// Level 5: the past runs of a schedule, by its id, newest first.
  final scheduleRuns = <String, List<Json>>{};
  String timezone = 'Europe/Sofia';
  String now = '2026-12-19T08:12:00+02:00';

  /// POST …/run leaves the schedule running until the test ends it.
  void finishRun(String id, {String status = 'ok', String chat = '', String error = ''}) {
    final s = schedules.firstWhere((s) => s['id'] == id);
    s['running'] = false;
    s['last_run'] = {'at': '2026-12-19T06:12:00Z', 'status': status, if (chat.isNotEmpty) 'chat': chat, if (error.isNotEmpty) 'error': error};
  }

  Json addSchedule(String bot, String id, {String title = '', String prompt = 'p', Json? rule, String summary = 'Daily at 07:30'}) {
    final s = <String, dynamic>{
      'id': id,
      'bot': bot,
      'bot_name': bots.firstWhere((b) => b['id'] == bot)['name'],
      'title': title,
      'prompt': prompt,
      'rule': rule ?? {'kind': 'daily', 'time': '07:30'},
      'summary': summary,
      'enabled': true,
      'keep': 30,
      'next_run': '2026-12-20T07:30:00+02:00',
      'failures': 0,
      'running': false,
    };
    schedules.add(s);
    return s;
  }

  HttpReply _scheduleList(String? bot) => _json({
        'schedules': [for (final s in schedules) if (bot == null || s['bot'] == bot) s],
        'timezone': timezone,
        'now': now,
        'max_per_bot': 20,
      });

  /// A status and text for the next POST or PUT of a schedule.
  (int, String)? scheduleError;

  HttpReply _scheduleRoute(String method, Json bot, List<String> rest, Uint8List? body) {
    if (rest.isEmpty && method == 'GET') return _scheduleList(bot['id'] as String);
    if (scheduleError case (final status, final text)? when method == 'POST' || method == 'PUT') {
      scheduleError = null;
      return _json({'error': text, 'code': 'bad_request'}, status);
    }
    if (rest.isEmpty && method == 'POST') {
      final fields = _decode(body);
      scheduleWrites.add(fields);
      final s = addSchedule(bot['id'] as String, 's${schedules.length + 1}')..addAll(fields);
      return _json(s, 201);
    }
    final s = schedules.where((s) => s['id'] == rest.firstOrNull && s['bot'] == bot['id']).firstOrNull;
    if (s == null) return _notFound;
    switch ('$method ${rest.skip(1).join('/')}') {
      case 'PUT ':
        final fields = _decode(body);
        scheduleWrites.add(fields);
        s.addAll(fields);
        if (fields['enabled'] == false) s.remove('next_run');
        return _json(s);
      case 'DELETE ':
        schedules.remove(s);
        return _json({'ok': true});
      case 'GET runs':
        // Level 5; an older server has no such route.
        if ((info['api'] as int) < 5) return _notFound;
        return _json({'runs': scheduleRuns[s['id']] ?? const <Json>[], 'max': 50});
      case 'POST run':
        if (s['running'] == true) return _json({'error': 'already running', 'code': 'busy'}, 409);
        s['running'] = true;
        return _json(s, 202);
    }
    return _notFound;
  }

  /// The prompts of POST …/avatar/generate; an error to answer instead
  /// (status, code, sentence); and the previews "used".
  final avatarPrompts = <String>[];
  (int, String, String)? avatarError;
  final avatarUsed = <String>[];

  /// The pictures stored with PUT …/avatar, as (bot id, bytes); a
  /// status and sentence to refuse the next one with instead.
  final avatarPuts = <(String, List<int>)>[];
  (int, String)? avatarPutError;

  /// PUT …/avatar: a picture from a file, or the kept preview of a bot
  /// that was just created.
  HttpReply _putAvatar(Json bot, Uint8List? body) {
    if (avatarPutError case (final status, final text)?) {
      avatarPutError = null;
      return _json({'error': text, 'code': 'bad_request'}, status);
    }
    avatarPuts.add((bot['id'] as String, body ?? const []));
    bot['avatar_version'] = (bot['avatar_version'] as int) + 1;
    return _json(bot);
  }

  /// The bodies of POST /api/avatar/prompt (level 5): the name and
  /// persona of a bot that is still a form.
  final draftPromptAsks = <Json>[];

  /// Level 5: a picture before the bot exists. The previews are "d1",
  /// "d2", …; nothing is stored, and there is no "use".
  HttpReply _draftAvatarRoute(String method, List<String> rest, Uint8List? body) {
    if ((info['api'] as int) < 5) return _notFound;
    switch ('$method ${rest.join('/')}') {
      case 'POST prompt':
        draftPromptAsks.add(_decode(body));
        return _json({'prompt': 'A profile picture for a personal assistant called "${_decode(body)['name']}".'});
      case 'POST generate':
        if (avatarError case (final status, final code, final text)?) return _json({'error': text, 'code': code}, status);
        avatarPrompts.add(_decode(body)['prompt'] as String);
        return _json({'preview': 'd${avatarPrompts.length}', 'mime': 'image/png'});
    }
    if (method == 'GET' && rest.length == 2 && rest.first == 'preview') return HttpReply(200, tinyPng);
    return _notFound;
  }

  HttpReply _avatarRoute(String method, Json bot, List<String> rest, Uint8List? body) {
    switch ('$method ${rest.join('/')}') {
      case 'GET prompt':
        return _json({'prompt': 'A profile picture for a personal assistant called "${bot['name']}".'});
      case 'POST generate':
        if (avatarError case (final status, final code, final text)?) return _json({'error': text, 'code': code}, status);
        avatarPrompts.add(_decode(body)['prompt'] as String);
        return _json({'preview': 'p${avatarPrompts.length}', 'mime': 'image/png'});
      case 'POST use':
        final id = _decode(body)['preview'] as String;
        if (id == 'gone') return _notFound;
        avatarUsed.add(id);
        bot['avatar_version'] = (bot['avatar_version'] as int) + 1;
        return _json(bot);
    }
    if (method == 'GET' && rest.length == 2 && rest.first == 'preview') return HttpReply(200, tinyPng);
    return _notFound;
  }

  /// The PUT …/memory bodies, in order.
  final memoryPuts = <Json>[];

  /// A memory file's version: changes with its content, as on the server.
  static String memoryVersion(String content) => 'v${content.hashCode}';

  /// What GET …/tree answers by chat; the chat alone when nothing is set.
  final tree = <String, List<Json>>{};

  /// Deleted chats by id, for restore.
  final trash = <String, FakeChat>{};

  /// The queries of GET …/export, and the forks made: (chat, entry).
  final exports = <Map<String, String>>[];
  final forks = <(String, String)>[];

  /// POST …/fork: a new chat with the entries before [entry], and that
  /// user message for the composer.
  HttpReply _fork(String bot, FakeChat c, String entry) {
    if (c.running) return _json({'error': 'a run is in flight', 'code': 'busy'}, 409);
    final at = c.entries.indexWhere((e) => e['id'] == entry);
    if (at < 0) return _notFound;
    final m = c.entries[at]['message'] as Json;
    if (m['role'] != 'user') return _json({'error': 'not a user message', 'code': 'bad_request'}, 400);
    forks.add((c.id, entry));
    final branch = addChat(bot, '${c.id}-b${forks.length}', name: '${c.name} (branch)')
      ..forkedFrom = c.id
      ..entries.addAll(c.entries.sublist(0, at));
    final content = m['content'];
    return _json({
      'chat': _chatInfo(branch),
      'text': content is String ? content : ((content as List).first as Json)['text'],
      'attachments': m['attachments'] ?? <Json>[],
    }, 201);
  }

  HttpReply _chatRoute(String method, String bot, String id, String rest, Uint8List? body, Uri url, [FakeChat? given]) {
    if (tempsEnded.contains(id)) return _json({'error': tempEnded, 'code': 'temporary_ended'}, 404);
    final temp = given == null ? _temp(bot, id) : null;
    if (temp != null) return _tempRoute(method, bot, temp, rest, body, url);
    if (method == 'POST' && rest == 'restore') {
      final back = trash.remove(id);
      if (back == null) return _notFound;
      chats[bot]!.add(back);
      return _json({'ok': true});
    }
    final c = given ?? chat(bot, id);
    if (c == null) return _notFound;
    if (method == 'POST' && rest.startsWith('confirmations/')) return _answerConfirm(c, rest.split('/').last, body);
    switch ('$method $rest') {
      case 'GET ':
        return _json(_chatInfo(c));
      case 'PATCH ':
        c.name = _decode(body)['name'] as String;
        return _json(_chatInfo(c));
      case 'DELETE ':
        chats[bot]!.remove(c);
        deleted.add(id);
        trash[id] = c;
        // As the server does: the chat's streams hear of it, the
        // deleting client's own included, before the answer.
        for (final s in sockets.where((s) => s.chat == c && s.isOpen)) {
          s.push({'type': 'closed', 'reason': 'deleted'});
          unawaited(s.drop());
        }
        return _json({'ok': true});
      case 'GET messages':
        return _json({..._chatInfo(c), 'entries': c.entries});
      case 'GET tree':
        return _json({'chats': tree[c.id] ?? [{'id': c.id, 'depth': 0, 'name': c.name}]});
      case 'GET confirmations':
        if ((info['api'] as int) < 6) return _notFound;
        return _json({'confirmations': confirms[c.id] ?? const <Json>[]});
      case 'POST fork':
        return _fork(bot, c, _decode(body)['entry'] as String? ?? '');
      case 'POST read':
        reads.add('$bot/$id');
        c.unread = false;
        return _json(_chatInfo(c));
      case 'GET export':
        exports.add(url.queryParameters);
        final tools = url.queryParameters['tools'] == '1';
        if (url.queryParameters['format'] == 'html') {
          return HttpReply(200, utf8.encode('<!doctype html><p>${c.name}</p>'),
              {'content-disposition': 'attachment; filename="${c.name.isEmpty ? c.id : c.name}.html"'});
        }
        return HttpReply(200, utf8.encode('# ${c.name}\n\n${c.entries.length} messages${tools ? ' with tools' : ''}\n'),
            {'content-disposition': 'attachment; filename="${c.name.isEmpty ? c.id : c.name}.md"'});
      case 'PUT model':
        if (modelStatus != null) return _json({'error': 'bad gateway', 'code': 'failed'}, modelStatus!);
        if (c.running) return _json({'error': 'a run is in flight', 'code': 'busy'}, 409);
        c.model = _decode(body)['model'] as String;
        emit(c, {'type': 'model_changed', 'model': c.model});
        return _json({'ok': true});
      case 'PUT thinking':
        final level = _decode(body)['thinking'];
        if (c.running) return _json({'error': 'a run is in flight', 'code': 'busy'}, 409);
        if (!const ['off', 'minimal', 'low', 'medium', 'high'].contains(level)) {
          return _json({'error': 'thinking is one of off, minimal, low, medium, high', 'code': 'bad_request'}, 400);
        }
        c.thinking = level as String;
        emit(c, {'type': 'thinking_changed', 'thinking': level});
        return _json({'ok': true});
    }
    return _notFound;
  }

  List<Json> _search(String bot, String q) => [
        for (final c in chats[bot] ?? <FakeChat>[])
          for (final e in c.entries)
            if (jsonEncode(e).contains(q))
              {'chat_id': c.id, 'chat_name': c.name, 'entry_id': e['id'], 'role': 'user', 'snippet': '…$q…'},
      ];

  Json _chatInfo(FakeChat c) => {
        'id': c.id,
        'name': c.name,
        'created': '2026-12-18T09:00:00Z',
        'modified': c.modified.toIso8601String(),
        'preview': '',
        'last_preview': 'last words of ${c.id}',
        'last_role': 'assistant',
        'messages': c.entries.length,
        'model': c.model,
        if (c.thinking.isNotEmpty) 'thinking': c.thinking,
        'running': c.running,
        'unread': c.unread,
        if (c.lastAnswer != null) 'last_answer': c.lastAnswer!.toIso8601String(),
        if (c.forkedFrom.isNotEmpty) 'forked_from': c.forkedFrom,
        if (c.scheduledBy.isNotEmpty) 'scheduled_by': c.scheduledBy,
        if (c.scheduledTitle.isNotEmpty) 'scheduled_title': c.scheduledTitle,
        if (c.temporary) 'temporary': true,
        if (c.temporary) 'expires': c.expires!.toIso8601String(),
      };

  // ---- Level 4: temporary chats -----------------------------------------

  static const tempEnded = 'This temporary chat has ended.';

  /// The temporary chats that live, by bot: in no list, found by id only.
  final temps = <String, List<FakeChat>>{};

  /// The ids of the ones that ended: their routes answer 404 with
  /// [tempEnded].
  final tempsEnded = <String>{};

  /// The bodies of POST …/chats, the `chat` of every upload ('' for
  /// none), and a refusal for the next create (status, code, sentence).
  final chatCreates = <Json>[];
  final uploadChats = <String>[];
  (int, String, String)? tempError;

  /// The time to live, and the clock expiry is counted from.
  Duration tempTtl = const Duration(minutes: 60);
  DateTime Function() clock = DateTime.now;

  /// How many may be open at once (`limit` of GET /api/temporary).
  int tempLimit = 5;

  /// GET /api/temporary: the open ones of all bots, and nothing of
  /// what was said in them.
  HttpReply _tempList() => _json({
        'chats': [
          for (final e in temps.entries)
            for (final c in e.value)
              {
                'bot': e.key,
                'bot_name': bots.firstWhere((b) => b['id'] == e.key)['name'],
                'id': c.id,
                'name': c.name.isEmpty ? 'Temporary chat' : c.name,
                'created': c.modified.toIso8601String(),
                'expires': c.expires!.toIso8601String(),
                'running': c.running,
              },
        ],
        'limit': tempLimit,
      });

  /// DELETE /api/temporary: all of them end, as a delete of each would.
  HttpReply _endTemps() {
    final all = [for (final l in temps.values) ...l];
    for (final c in all) {
      unawaited(endTemp(c, 'deleted'));
      deleted.add(c.id);
    }
    return _json({'ok': true, 'ended': all.length});
  }

  FakeChat? _temp(String bot, String id) => (temps[bot] ?? const <FakeChat>[]).where((c) => c.id == id).firstOrNull;

  FakeChat? _tempById(String id) => temps.values.expand((l) => l).where((c) => c.id == id).firstOrNull;

  HttpReply _createTemp(String bot) {
    if (tempError case (final status, final code, final text)?) return _json({'error': text, 'code': code}, status);
    final open = temps.values.fold<int>(0, (n, list) => n + list.length);
    if (open >= tempLimit) {
      return _json({
        'error': 'There are already $tempLimit temporary chats. Close one of them first.',
        'code': 'temporary_limit',
      }, 429);
    }
    final all = temps.putIfAbsent(bot, () => []);
    final c = FakeChat('t${tempsEnded.length + all.length + 1}-$bot')
      ..temporary = true
      ..expires = clock().toUtc().add(tempTtl);
    all.add(c);
    return _json(_chatInfo(c), 201);
  }

  /// The moment [c] ends moves (a message, an answer, an upload, a
  /// switch), and the stream says so.
  void touchTemp(FakeChat c) {
    if (!c.temporary) return;
    c.expires = clock().toUtc().add(tempTtl);
    emit(c, {'type': 'expires', 'expires': c.expires!.toIso8601String()});
  }

  /// A temporary chat ends: its streams get `closed` with [reason] and
  /// the sentence, and everything of it answers 404 from then on.
  Future<void> endTemp(FakeChat c, String reason, [String message = tempEnded]) async {
    for (final list in temps.values) {
      list.remove(c);
    }
    tempsEnded.add(c.id);
    uploads.removeWhere((id, _) => _uploadOf[id] == c.id);
    for (final s in sockets.where((s) => s.chat == c && s.isOpen)) {
      s.push({'type': 'closed', 'reason': reason, 'message': message});
      await s.drop();
    }
  }

  /// Which temporary chat an upload belongs to.
  final _uploadOf = <String, String>{};

  /// The routes of a temporary chat: what works, and the 409s.
  HttpReply _tempRoute(String method, String bot, FakeChat c, String rest, Uint8List? body, Uri url) {
    switch ('$method $rest') {
      case 'DELETE ':
        unawaited(endTemp(c, 'deleted'));
        deleted.add(c.id);
        return _json({'ok': true});
      case 'POST fork':
        return _json({'error': 'A temporary chat cannot be branched: a branch would be a chat that is kept.', 'code': 'temporary'}, 409);
      case 'POST restore':
        return _json({'error': 'A temporary chat cannot be restored.', 'code': 'temporary'}, 409);
      case 'POST read':
        return _json(_chatInfo(c));
    }
    final reply = _chatRoute(method, bot, c.id, rest, body, url, c);
    if (reply.status < 300 && method != 'GET') touchTemp(c);
    return reply;
  }

  // ---- Stream -----------------------------------------------------------

  @override
  Future<WireSocket> connect(Uri url, Map<String, String> headers) async {
    requests.add(('WS', url, headers));
    if (offline) throw const TransportException('Cannot reach the server');
    if (proxyUser != null && headers['Authorization'] != basicAuth(proxyUser!, proxyPassword)) {
      throw const TransportException('The chat stream was refused by the proxy');
    }
    if (proxied) throw const TransportException('The chat stream was refused (404)');
    if (headers['X-Assistants-Token'] != token) throw const TransportException('The chat stream was refused');
    final p = url.pathSegments;
    if (url.path.endsWith('/api/events')) {
      final socket = FakeSocket(this, url, FakeChat('events'));
      events.add(socket);
      return socket..push({'type': 'listening'});
    }
    final c = chat(p[2], p[4]) ?? _temp(p[2], p[4]);
    if (c == null) throw const TransportException('The chat stream was refused (404)');
    final socket = FakeSocket(this, url, c);
    sockets.add(socket);
    scheduleMicrotask(() => _open(socket));
    return socket;
  }

  /// The opening: "resumed" when the client's since is of this epoch and
  /// covered by the log, else "history"; then the replay.
  void _open(FakeSocket s) {
    final c = s.chat;
    final since = int.tryParse(s.url.queryParameters['since'] ?? '') ?? 0;
    final sameEpoch = s.url.queryParameters['epoch'] == epoch;
    final covered = c.log.isEmpty || since >= (c.log.first['seq'] as int) - 1;
    if (sameEpoch && since > 0 && covered) {
      s.push({'type': 'resumed', 'running': c.running, 'seq': c.seq, 'epoch': epoch, 'model': c.model});
      for (final rec in c.log.where((r) => (r['seq'] as int) > since)) {
        s.push(rec);
      }
      return;
    }
    s.push({
      'type': 'history',
      'chat': _chatInfo(c),
      'entries': c.entries,
      if (clientIds) 'client_ids': true,
      'model': c.model,
      'running': c.running,
      'seq': c.seq,
      'epoch': epoch,
    });
    for (final rec in c.log) {
      s.push(rec);
    }
  }

  /// Sends a seq-tagged event to every client of [c].
  void emit(FakeChat c, Json event) {
    c.seq++;
    final rec = {'seq': c.seq, 'event': event};
    if (c.running || event['type'] == 'agent_start') c.log.add(rec);
    for (final s in sockets.where((s) => s.chat == c && s.isOpen)) {
      s.push(rec);
    }
  }

  void received(FakeSocket s, Json msg) {
    switch (msg['type']) {
      case 'prompt':
        if (!silent) _prompt(s, msg);
      case 'abort':
        _abort(s.chat);
      case 'ping':
        s.push({'type': 'pong'});
    }
  }

  /// The connections to `/api/events` (with info `events: true`).
  final events = <FakeSocket>[];

  /// Tells the open ones that [what] has changed.
  void changed(String what, [String bot = '']) {
    for (final s in events.where((s) => s.isOpen)) {
      s.push({'type': 'changed', 'changes': [{'what': what, if (bot.isNotEmpty) 'bot': bot}]});
    }
  }

  final _seen = <String, String>{};

  /// When true, a prompt is run but its ack never reaches the client:
  /// the link broke right after the message went out.
  bool loseAcks = false;

  /// A text the server refuses with an error record (not an ack).
  String? refuses;

  /// The server restarts: every link breaks and the streams begin a new
  /// epoch. It still knows which client_ids it took: a level 2 server
  /// keeps them on disk for 14 days (docs/API.md, `prompt`).
  Future<void> restart() async {
    epoch = '${epoch}x';
    for (final s in sockets) {
      await s.drop();
    }
  }

  /// The server disappears, or is back: links break with it.
  Future<void> setOffline(bool value) async {
    offline = value;
    if (!value) return;
    for (final s in sockets) {
      await s.drop();
    }
  }

  void _prompt(FakeSocket s, Json msg) {
    final id = msg['client_id'] as String;
    if (loseAcks) {
      _seen[id] = 'started';
      startRun(s.chat, msg['text'] as String, attachments: (msg['attachments'] as List).cast<String>(), clientId: id);
      if (autoAnswer) answer(s.chat, reply);
      return;
    }
    if (refuses != null && msg['text'] == refuses) {
      return s.push({'type': 'error', 'client_id': id, 'message': 'The bot has no model'});
    }
    final seen = _seen[id];
    if (seen != null) return s.push({'type': 'ack', 'client_id': id, 'disposition': seen});
    final c = s.chat;
    if (c.running) {
      _seen[id] = 'queued';
      queued.add(msg['text'] as String);
      return s.push({'type': 'ack', 'client_id': id, 'disposition': 'queued'});
    }
    _seen[id] = 'started';
    s.push({'type': 'ack', 'client_id': id, 'disposition': 'started'});
    startRun(c, msg['text'] as String,
        attachments: (msg['attachments'] as List).cast<String>(), clientId: id);
    if (autoAnswer) answer(c, reply);
  }

  /// Messages queued behind the run in flight.
  final queued = <String>[];

  /// Prompt templates, as pi expands them: the user message the chat
  /// shows is the expansion, not what was typed.
  final templates = <String, String>{'/nutrition': 'Estimate the calories of the meal in the picture.'};

  /// How the server at hand answers a template sent with files: pi joins
  /// a template's arguments with spaces, so the attachment note arrives
  /// on one line, the server does not recognise it, and the message
  /// comes with the note in its text and without `attachments`. True
  /// for a server that splits it nevertheless.
  bool splitsTemplateNotes = false;

  /// Starts a run with a user message; [clientId] is echoed in its events
  /// as the server does for the sender's prompts.
  void startRun(FakeChat c, String text, {List<String> attachments = const [], String clientId = ''}) {
    final template = templates[text.trim()];
    final asData = attachments.isNotEmpty && (template == null || splitsTemplateNotes);
    text = template ?? text;
    if (attachments.isNotEmpty && !asData) text = '$text\n\n${_collapsedNote(attachments)}';
    c.log.clear();
    emit(c, {'type': 'agent_start'});
    c.running = true;
    final user = {
      'role': 'user',
      'content': [
        {'type': 'text', 'text': text}
      ],
      if (asData) 'attachments': [for (final a in attachments) {'id': a, 'name': 'file', 'kind': 'text'}],
    };
    final echo = {if (clientId.isNotEmpty) 'client_id': clientId};
    emit(c, {'type': 'message_start', 'message': user, ...echo});
    emit(c, {'type': 'message_end', 'message': user, ...echo});
    c.entries.add({'id': 'e${c.entries.length}', 'type': 'message', 'timestamp': '', 'message': user});
    touchTemp(c);
  }

  /// The attachment note after pi's template expansion: one line.
  String _collapsedNote(List<String> ids) =>
      '[Attached files: ${[for (final id in ids) '- /home/agent/uploads/$id/file (image, shown to you with this message)'].join(' ')}]';

  /// Streams [text] as the answer, in two deltas, and ends the run.
  void answer(FakeChat c, String text, {bool settle = true}) {
    emit(c, {
      'type': 'message_start',
      'message': {'role': 'assistant', 'content': [], 'stopReason': 'pending', ...answerFields},
    });
    final half = text.length ~/ 2;
    for (final part in [text.substring(0, half), text.substring(half)]) {
      emit(c, {
        'type': 'message_update',
        'assistantMessageEvent': {'type': 'text_delta', 'contentIndex': 0, 'delta': part},
      });
    }
    final msg = {
      'role': 'assistant',
      'content': [
        {'type': 'text', 'text': text}
      ],
      'stopReason': 'stop',
      ...answerFields,
    };
    emit(c, {'type': 'message_end', 'message': msg});
    c.entries.add({'id': 'e${c.entries.length}', 'type': 'message', 'timestamp': '', 'message': msg});
    // Unread until a client says it showed it.
    c.unread = true;
    c.lastAnswer = DateTime.utc(2026, 12, 19, 9);
    if (settle) settleRun(c);
  }

  void settleRun(FakeChat c, {bool aborted = false}) {
    emit(c, {'type': 'agent_settled', 'aborted': aborted});
    c.running = false;
    c.log.clear();
    touchTemp(c);
  }

  void _abort(FakeChat c) {
    if (!c.running) return;
    final cleared = [...queued];
    queued.clear();
    emit(c, {'type': 'queue_cleared', 'steering': cleared, 'followUp': <String>[]});
    settleRun(c, aborted: true);
  }

  /// The prompts clients sent, oldest first.
  List<Json> get prompts => [for (final s in sockets) ...s.sent.where((m) => m['type'] == 'prompt')];
}

/// Hands the composer files without a picker UI.
class FakePicker implements AttachmentPicker {
  List<PickedFile> next = [];

  @override
  Future<PickedFile?> avatar() async => next.isEmpty ? null : next.first;

  @override
  Future<List<PickedFile>> files() async => next;

  @override
  Future<List<PickedFile>> gallery() async => next;

  @override
  Future<PickedFile?> photo() async => next.isEmpty ? null : next.first;
}

class FakeShare implements ShareChannel {
  final controller = StreamController<SharedContent>.broadcast();
  SharedContent? start;
  final sharedOut = <String>[];

  @override
  Future<SharedContent?> initial() async => start;

  @override
  Stream<SharedContent> get incoming => controller.stream;

  /// The subjects of what was shared, in step with [sharedOut].
  final subjects = <String>[];

  /// Files shared out: name to bytes.
  final files = <String, Uint8List>{};

  @override
  Future<void> shareText(String text, {String subject = ''}) async {
    sharedOut.add(text);
    subjects.add(subject);
  }

  @override
  Future<void> shareFile(String name, Uint8List bytes, String mime, {String subject = ''}) async {
    files[name] = bytes;
    subjects.add(subject);
  }
}

/// Lets queued microtasks and zero-length timers run (unit tests).
Future<void> settle() => Future<void>.delayed(const Duration(milliseconds: 20));

/// Collects what the app saves on the phone.
class FakeSaver implements FileSaver {
  final saved = <String, List<int>>{};

  @override
  Future<bool> save(String name, Uint8List bytes, String mime) async {
    saved[name] = bytes;
    return true;
  }
}

/// A text-to-speech engine that records what it was asked to say. With
/// [hold] a sentence takes until [release], as a real voice takes time.
class FakeTts implements SpeechOutput {
  FakeTts({this.engine = true});

  /// False: a phone without an engine.
  bool engine;
  bool hold = false;
  final spoken = <String>[];
  final languages = <String>[];
  final rates = <double>[];
  int stops = 0;
  void Function()? interrupted;
  Completer<void>? _saying;
  List<TtsVoice> list = const [TtsVoice('en-us-x-sfg', 'en-US'), TtsVoice('de-de-x-nfh', 'de-DE')];

  @override
  Future<bool> available() async => engine;

  @override
  Future<List<TtsVoice>> voices() async => list;

  @override
  Future<void> speak(String text, {TtsVoice? voice, String language = '', double rate = 1}) async {
    spoken.add(text);
    languages.add(voice?.locale ?? language);
    rates.add(rate);
    if (!hold) return;
    _saying = Completer<void>();
    await _saying!.future;
  }

  /// The sentence being said ends.
  void release() {
    final s = _saying;
    _saying = null;
    if (s != null && !s.isCompleted) s.complete();
  }

  @override
  Future<void> stop() async {
    stops++;
    release();
  }

  @override
  set onInterrupted(void Function()? handler) => interrupted = handler;
}

/// Android's notifications, recorded: what is on screen by bot, every
/// show in order, and whether the app may notify.
class FakeNotes implements NotePlatform {
  FakeNotes({this.permitted = false});
  bool permitted;
  bool inFront = false;
  final shown = <String, AnswerNote>{};
  final shows = <AnswerNote>[];
  final cancels = <String>[];

  @override
  Future<void> show(AnswerNote note) async {
    shown[note.tag] = note;
    shows.add(note);
  }

  @override
  Future<void> cancel(String bot) async {
    shown.remove(bot);
    cancels.add(bot);
  }

  @override
  Future<void> cancelAll() async => shown.clear();

  @override
  Future<bool> allowed() async => permitted;

  @override
  Future<bool> foreground() async => inFront;
}

/// The permission question and tapped notifications. [grants] is what
/// the person answers; granting makes [notes] permitted, as on a phone.
class FakeGate implements NotificationGate {
  FakeGate(this.notes, {this.grants = true});
  final FakeNotes notes;
  bool grants;
  int asked = 0;
  ChatTarget? start;
  final controller = StreamController<ChatTarget>.broadcast();

  @override
  Future<bool> request() async {
    asked++;
    if (grants) notes.permitted = true;
    return grants;
  }

  @override
  Future<ChatTarget?> initial() async => start;

  @override
  Stream<ChatTarget> get taps => controller.stream;
}
