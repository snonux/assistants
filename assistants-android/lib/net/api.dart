/// The REST side of docs/API.md, and the door to the chat stream.
library;

import 'dart:convert';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../models/chat.dart';
import '../models/json.dart';
import '../models/server_info.dart';
import 'endpoint.dart';
import 'multipart.dart';
import 'transport.dart';

/// What went wrong, so screens can react to a wrong password differently
/// than to a dead network.
enum ApiFailure {
  /// The reverse proxy's basic auth refused the user or password.
  proxyAuth,

  /// The server refused the password (wrong, or throttled after many
  /// wrong tries).
  tokenAuth,
  network,
  notFound,

  /// 409: a run is in flight.
  busy,
  tooLarge,

  /// Anything else the server reported, or an answer that is not the API's.
  server,
}

class ApiException implements Exception {
  const ApiException(this.kind, this.message, {this.code = '', this.status = 0});
  final ApiFailure kind;
  final String message;

  /// The server's error code ("busy", "not_found", …), when it sent one.
  final String code;
  final int status;

  @override
  String toString() => message;
}

/// Turns a non-2xx reply into an [ApiException]. A 401 tells the two
/// doors apart (docs/API.md, "Authentication"), see [_unauthorized].
ApiException errorOf(HttpReply reply) {
  final j = reply.json;
  final serverText = j == null ? '' : str(j, 'error');
  final code = j == null ? '' : str(j, 'code');
  final s = reply.status;
  if (s == 401) return _unauthorized(reply, code, serverText);
  final kind = switch (s) {
    404 => ApiFailure.notFound,
    409 => ApiFailure.busy,
    413 => ApiFailure.tooLarge,
    _ => ApiFailure.server,
  };
  final text = serverText.isNotEmpty ? serverText : 'The server answered HTTP $s';
  return ApiException(kind, text, code: code, status: s);
}

/// The server's 401, when it sends no text of its own (it does: the app
/// shows that, like the web UI). It throttles wrong passwords per
/// source: after ten in a row even the right one is refused for a few
/// seconds, so the text names both causes.
const wrongPassword = 'Wrong password, or too many wrong tries: wait a minute';

String _sentence(String s) => s.isEmpty ? s : s[0].toUpperCase() + s.substring(1);

/// A 401 is the server's when it is a JSON error (`code: auth`; before
/// API.md said so, only `error`), and a reverse proxy's otherwise: the
/// proxy knows nothing of the token, only of its own login.
ApiException _unauthorized(HttpReply reply, String code, String serverText) {
  if (reply.json != null) {
    final text = serverText.isEmpty ? wrongPassword : _sentence(serverText);
    return ApiException(ApiFailure.tokenAuth, text, code: code, status: 401);
  }
  final basic = (reply.headers['www-authenticate'] ?? '').toLowerCase().startsWith('basic');
  return ApiException(
      ApiFailure.proxyAuth,
      basic
          ? 'The reverse proxy refused the user name or password'
          : 'A reverse proxy refused the request (HTTP 401) and asks for no basic auth login',
      status: 401);
}

/// A memory file changed under the editor (409 code "conflict").
bool isConflict(ApiException e) => e.code == 'conflict';

class ApiClient {
  ApiClient(this.endpoint, this.transport);

  final Endpoint endpoint;
  final Transport transport;

  /// Sends one request with the credentials; any status but 2xx is thrown
  /// as an [ApiException], and so is a network failure.
  Future<HttpReply> send(String method, String path,
      {Map<String, String>? query, Object? json, List<int>? bytes, String? contentType, Progress? onProgress}) async {
    final headers = {...endpoint.headers};
    List<int>? body = bytes;
    if (json != null) {
      body = utf8.encode(jsonEncode(json));
      headers['Content-Type'] = 'application/json';
    } else if (contentType != null) {
      headers['Content-Type'] = contentType;
    }
    final HttpReply reply;
    try {
      reply = await transport.request(method, endpoint.resolve(path, query),
          headers: headers, body: body, onProgress: onProgress);
    } on TransportException catch (e) {
      throw ApiException(ApiFailure.network, e.message);
    }
    if (reply.status < 200 || reply.status > 299) throw errorOf(reply);
    return reply;
  }

  Future<Json> getJson(String path, {Map<String, String>? query}) async =>
      _object(await send('GET', path, query: query));

  Json _object(HttpReply reply) {
    final j = reply.json;
    if (j == null) {
      throw const ApiException(ApiFailure.server, 'The server sent something other than the API expects');
    }
    return j;
  }

  String _bot(String bot) => '/api/bots/${Uri.encodeComponent(bot)}';
  String _chat(String bot, String chat) => '${_bot(bot)}/chats/${Uri.encodeComponent(chat)}';

  // Server.

  Future<ServerInfo> info() async => ServerInfo.fromJson(await getJson('/api/info'));

  /// The person's preferences, which the server keeps so that they
  /// follow to every client ({"editor_keys": …}). A server from before
  /// the route answers 404 ([ApiFailure.notFound]).
  Future<Json> settings() => getJson('/api/settings');

  /// Changes the given preferences; the others stay.
  Future<void> putSettings(Json fields) => send('PUT', '/api/settings', json: fields);

  // Bots.

  Future<List<Bot>> bots() async => objects(await getJson('/api/bots'), 'bots').map(Bot.fromJson).toList();

  Future<Bot> bot(String id) async => Bot.fromJson(await getJson(_bot(id)));

  Future<Bot> createBot(Json profile) async => Bot.fromJson(_object(await send('POST', '/api/bots', json: profile)));

  Future<Bot> updateBot(String id, Json fields) async =>
      Bot.fromJson(_object(await send('PATCH', _bot(id), json: fields)));

  Future<void> deleteBot(String id) => send('DELETE', _bot(id));

  Future<Bot> duplicateBot(String id) async =>
      Bot.fromJson(_object(await send('POST', '${_bot(id)}/duplicate')));

  /// The avatar path, with the version so a changed avatar is a new URL.
  String avatarPath(Bot bot) => '${_bot(bot.id)}/avatar';

  Future<void> putAvatar(String id, List<int> image, String mime) =>
      send('PUT', '${_bot(id)}/avatar', bytes: image, contentType: mime);

  Future<List<CommandInfo>> commands(String bot) async =>
      objects(await getJson('${_bot(bot)}/commands'), 'commands').map(CommandInfo.fromJson).toList();

  Future<List<NamedText>> memory(String bot) async =>
      objects(await getJson('${_bot(bot)}/memory'), 'files').map(NamedText.fromJson).toList();

  /// Writes a memory file; [ifVersion] is the version the editor loaded
  /// ("new" for a file it believes does not exist). The bot writes these
  /// files too: a file changed since fails with 409 code "conflict"
  /// ([isConflict]). Returns the new version.
  Future<String> putMemory(String bot, String name, String content, {String? ifVersion}) async {
    final reply = await send('PUT', '${_bot(bot)}/memory', json: {
      'name': name,
      'content': content,
      if (ifVersion != null && ifVersion.isNotEmpty) 'if': ifVersion,
    });
    final j = reply.json;
    return j == null ? '' : str(j, 'version');
  }

  Future<List<SearchHit>> search(String bot, String q) async =>
      objects(await getJson('${_bot(bot)}/search', query: {'q': q}), 'hits').map(SearchHit.fromJson).toList();

  // Chats.

  Future<List<ChatInfo>> chats(String bot) async =>
      objects(await getJson('${_bot(bot)}/chats'), 'chats').map(ChatInfo.fromJson).toList();

  Future<ChatInfo> createChat(String bot) async =>
      ChatInfo.fromJson(_object(await send('POST', '${_bot(bot)}/chats')));

  Future<void> renameChat(String bot, String chat, String name) =>
      send('PATCH', _chat(bot, chat), json: {'name': name});

  Future<ChatInfo> chatInfo(String bot, String chat) async =>
      ChatInfo.fromJson(_object(await send('GET', _chat(bot, chat))));

  Future<void> deleteChat(String bot, String chat) => send('DELETE', _chat(bot, chat));

  Future<void> restoreChat(String bot, String chat) => send('POST', '${_chat(bot, chat)}/restore');

  Future<void> setChatModel(String bot, String chat, String model) =>
      send('PUT', '${_chat(bot, chat)}/model', json: {'model': model});

  /// How much the model reasons in this chat from the next message on;
  /// refused (busy) while it answers.
  Future<void> setChatThinking(String bot, String chat, String level) =>
      send('PUT', '${_chat(bot, chat)}/thinking', json: {'thinking': level});

  /// Opens the chat's stream. [since] and [epoch] resume where the last
  /// connection stopped; without them the server sends the whole history.
  Future<WireSocket> openStream(String bot, String chat, {int since = 0, String epoch = ''}) async {
    final url = endpoint.socket('${_chat(bot, chat)}/stream', {
      if (since > 0) 'since': '$since',
      if (epoch.isNotEmpty) 'epoch': epoch,
    });
    try {
      return await transport.connect(url, endpoint.headers);
    } on TransportException catch (e) {
      throw ApiException(ApiFailure.network, e.message);
    }
  }

  // Resources.

  Future<List<ModelInfo>> models() async =>
      objects(await getJson('/api/models'), 'models').map(ModelInfo.fromJson).toList();

  Future<List<NamedText>> skills() => resources('skills');

  /// The library: [kind] is "skills" or "prompts" (the slash commands).
  Future<List<NamedText>> resources(String kind) async =>
      objects(await getJson('/api/$kind'), kind).map(NamedText.fromJson).toList();

  Future<void> putResource(String kind, String name, String content) =>
      send('PUT', '/api/$kind/${Uri.encodeComponent(name)}', json: {'content': content});

  Future<void> deleteResource(String kind, String name) => send('DELETE', '/api/$kind/${Uri.encodeComponent(name)}');

  /// A directory of the agent's home (a bot's is "bots/" and its id),
  /// read-only.
  Future<List<FileEntry>> files(String path) async =>
      objects(await getJson(filesPath, query: {'path': path}), 'entries').map(FileEntry.fromJson).toList();

  /// GET this with `path` for a file's bytes ([bytes]).
  static const filesPath = '/api/files';

  /// Uploads one file (multipart field "file").
  Future<Attachment> upload(String name, List<int> bytes, String mime, {Progress? onProgress}) async {
    final form = MultipartFile(name, bytes, mime);
    final reply = await send('POST', '/api/uploads',
        bytes: form.body, contentType: form.contentType, onProgress: onProgress);
    return Attachment.fromJson(_object(reply));
  }

  /// The raw bytes at [path] (an avatar, an uploaded image).
  Future<List<int>> bytes(String path, {Map<String, String>? query}) async =>
      (await send('GET', path, query: query)).body;

  String uploadPath(String id) => '/api/uploads/${Uri.encodeComponent(id)}';
}
