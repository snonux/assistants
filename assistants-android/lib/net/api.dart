/// The REST side of docs/API.md, and the door to the chat stream.
library;

import 'dart:convert';

import '../models/bot.dart';
import '../models/catalog.dart';
import '../models/chat.dart';
import '../models/group_chat.dart';
import '../models/json.dart';
import '../models/schedule.dart';
import '../models/server_info.dart';
import '../models/vault.dart';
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

  /// The server itself says that the thing is not there. A 404 without
  /// its code is a reverse proxy's that has no server behind it at the
  /// moment (one that is restarting), or an older server's that does not
  /// know the route; it says nothing about the thing.
  bool get gone => kind == ApiFailure.notFound && code.isNotEmpty;

  /// The 404 of an id the server remembers as a temporary chat that is
  /// over (`temporary_ended`): the screen shows the end, not "This chat
  /// no longer exists", also for a chat it did not know to be one.
  bool get temporaryEnded => code == 'temporary_ended';

  /// 429 `temporary_limit`: too many temporary chats are open.
  bool get temporaryLimit => code == 'temporary_limit';

  /// 404 `confirmation_gone`: the browser's question is not waiting
  /// any more (another client answered, or it expired).
  bool get confirmationGone => code == 'confirmation_gone';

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

/// The file name of a Content-Disposition header (`filename="x.md"` or
/// `filename*=UTF-8''x.md`), without any directory; null without one.
String? dispositionName(String header) {
  final star = RegExp(r"filename\*=(?:UTF-8|utf-8)''([^;]+)").firstMatch(header);
  final plain = RegExp(r'filename="?([^";]+)"?').firstMatch(header);
  var name = plain?.group(1);
  if (star != null) {
    try {
      name = Uri.decodeComponent(star.group(1)!.trim());
    } on ArgumentError {
      // Badly escaped: the plain name, if any.
    }
  }
  name = name?.split(RegExp(r'[/\\]')).last.trim();
  return name == null || name.isEmpty ? null : name;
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

  Future<GroupChat> groupChat() async => GroupChat.fromJson(await getJson('/api/group-chat'));

  Future<void> postGroupMessage(String id, String text) async {
    await send('POST', '/api/group-chat', json: {'id': id, 'text': text});
  }

  /// Changes the given settings of the group chat; the others stay.
  Future<GroupSettings> changeGroupSettings(Json fields) async =>
      GroupSettings.fromJson(_object(await send('PATCH', '/api/group-chat/settings', json: fields)));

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

  // A profile picture from a prompt (docs/API.md, "Pictures"); level 3,
  // on a server with `images.enabled`, for a bot that exists.

  /// A suggestion for the prompt box, made from the bot's name and
  /// persona as they are stored.
  Future<String> avatarPrompt(String id) async => str(await getJson('${_bot(id)}/avatar/prompt'), 'prompt');

  /// Makes one picture (3 to 20 s; one of the day's cap) and answers
  /// the id of its preview. Nothing is stored yet. The server's error
  /// texts are whole sentences, fit to show.
  Future<String> generateAvatar(String id, String prompt) async =>
      str(_object(await send('POST', '${_bot(id)}/avatar/generate', json: {'prompt': prompt})), 'preview');

  /// The preview as it would be stored (a 256×256 PNG); GET with [bytes].
  String avatarPreviewPath(String id, String preview) => '${_bot(id)}/avatar/preview/${Uri.encodeComponent(preview)}';

  /// Makes the preview the avatar; 404 when the server no longer has it.
  Future<Bot> useAvatar(String id, String preview) async =>
      Bot.fromJson(_object(await send('POST', '${_bot(id)}/avatar/use', json: {'preview': preview})));

  // The same before the bot exists (level 5): the form of a new bot.
  // There is no "use" for such a preview: the app keeps the PNG and
  // sends it with [putAvatar] once the bot is created.

  /// The suggestion, made from the name, role and persona as the form has them.
  Future<String> draftAvatarPrompt(String name, String persona, {String role = ''}) async => str(
      _object(await send('POST', '/api/avatar/prompt', json: {'name': name, 'role': role, 'persona': persona})), 'prompt');

  /// Makes one picture that belongs to no bot; answers its preview's id.
  Future<String> generateDraftAvatar(String prompt) async =>
      str(_object(await send('POST', '/api/avatar/generate', json: {'prompt': prompt})), 'preview');

  /// That preview (a 256×256 PNG); GET with [bytes].
  String draftAvatarPreviewPath(String preview) => '/api/avatar/preview/${Uri.encodeComponent(preview)}';

  // Schedules (docs/API.md, "Schedules"); level 3.

  /// The schedules of [bot], or of all bots without one, oldest first.
  Future<ScheduleList> schedules([String? bot]) async =>
      ScheduleList.fromJson(await getJson(bot == null ? '/api/schedules' : '${_bot(bot)}/schedules'));

  String _schedule(String bot, String id) => '${_bot(bot)}/schedules/${Uri.encodeComponent(id)}';

  Future<Schedule> createSchedule(String bot, Json fields) async =>
      Schedule.fromJson(_object(await send('POST', '${_bot(bot)}/schedules', json: fields)));

  /// Changes the fields sent; the others stay. A new rule, or `enabled`
  /// going to true, plans the schedule anew from now.
  Future<Schedule> updateSchedule(String bot, String id, Json fields) async =>
      Schedule.fromJson(_object(await send('PUT', _schedule(bot, id), json: fields)));

  /// The chats its runs made stay.
  Future<void> deleteSchedule(String bot, String id) => send('DELETE', _schedule(bot, id));

  /// Runs it now, outside the plan. The answer does not wait for the
  /// run: poll the list until `running` is false. Busy (409) when it
  /// already runs or waits.
  Future<Schedule> runSchedule(String bot, String id) async =>
      Schedule.fromJson(_object(await send('POST', '${_schedule(bot, id)}/run')));

  /// The past runs of a schedule, newest first (level 5; an older
  /// server has no such route).
  Future<ScheduleRuns> scheduleRuns(String bot, String id) async =>
      ScheduleRuns.fromJson(await getJson('${_schedule(bot, id)}/runs'));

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

  Future<List<Json>> chatsRaw(String bot) async => objects(await getJson('${_bot(bot)}/chats'), 'chats');

  Future<List<ChatInfo>> chats(String bot) async =>
      (await chatsRaw(bot)).map(ChatInfo.fromJson).toList();

  /// Creates an empty chat. [temporary] (level 4) makes one that is not
  /// kept: refused with 403 `temporary_off` or 429 `temporary_limit`,
  /// each with a sentence fit to show.
  Future<ChatInfo> createChat(String bot, {bool temporary = false}) async => ChatInfo.fromJson(
      _object(await send('POST', '${_bot(bot)}/chats', json: temporary ? const {'temporary': true} : null)));

  /// The open temporary chats of all bots (level 4). Asked for anew
  /// each time and never stored: the way back to one whose id this
  /// app has lost with its process.
  Future<TempList> temporaryChats() async => TempList.fromJson(await getJson('/api/temporary'));

  /// Ends all open temporary chats; answers how many there were.
  Future<int> endTemporaryChats() async => integer(_object(await send('DELETE', '/api/temporary')), 'ended');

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

  /// The chat's history entries, as the stream's opening gives them. For
  /// the entry ids of messages that arrived live (events carry none).
  Future<List<Json>> messages(String bot, String chat) async =>
      objects(await getJson('${_chat(bot, chat)}/messages'), 'entries');

  /// Branches the chat at the user message [entry]: a new chat with the
  /// history before it, and that message for the composer. Level 2.
  /// Busy (409) while the chat answers.
  Future<Fork> fork(String bot, String chat, String entry) async =>
      Fork.fromJson(_object(await send('POST', '${_chat(bot, chat)}/fork', json: {'entry': entry})));

  /// The chat with all it was branched from and all branched off it,
  /// every chat before its branches (`branch_tree` of /api/info).
  Future<List<TreeChat>> tree(String bot, String chat) async =>
      objects(await getJson('${_chat(bot, chat)}/tree'), 'chats').map(TreeChat.fromJson).toList();

  /// Marks everything in the chat up to now as read. Level 2.
  Future<ChatInfo> markRead(String bot, String chat) async =>
      ChatInfo.fromJson(_object(await send('POST', '${_chat(bot, chat)}/read', json: const <String, Object>{})));

  /// A Markdown or HTML transcript, [tools] with what the tools did; the name is
  /// the server's (Content-Disposition), made from the chat's. Level 2.
  Future<Download> export(String bot, String chat, {bool tools = false, bool html = false}) async {
    final format = html ? 'html' : 'md';
    final reply = await send('GET', '${_chat(bot, chat)}/export', query: {'format': format, if (tools) 'tools': '1'});
    return Download(dispositionName(reply.headers['content-disposition'] ?? '') ?? 'chat.$format', reply.body);
  }

  /// The unread chats of all bots, newest first (GET /api/unread). Level 2.
  Future<List<Json>> unread() async => objects(await getJson('/api/unread'), 'chats');

  // The browser's questions and the saved logins (docs/API.md,
  // "Browser and vault"); level 6.

  /// What the browser asks in this chat right now, as the stream's
  /// `browser_confirm` events have it: for a chat opened by another
  /// way than its stream (a notification, the chat list's mark).
  Future<List<Json>> confirmations(String bot, String chat) async =>
      objects(await getJson('${_chat(bot, chat)}/confirmations'), 'confirmations');

  /// Every chat's waiting questions in one request, each with its
  /// `bot_id` and `chat_id` (a server before the route answers 404).
  Future<List<Json>> confirmationsAll() async => objects(await getJson('/api/confirmations'), 'confirmations');

  Future<String?> confirmationPushKey() async {
    final config = await getJson('/api/confirmation-push');
    return config['enabled'] == true ? config['vapid'] as String? : null;
  }

  Future<void> putConfirmationPush(String device, Json keys) => send(
    'PUT',
    '/api/confirmation-push/${Uri.encodeComponent(device)}',
    json: keys,
  );

  Future<void> deleteConfirmationPush(String device) =>
      send('DELETE', '/api/confirmation-push/${Uri.encodeComponent(device)}');

  /// The person's yes or no. 404 `confirmation_gone`
  /// ([ApiException.confirmationGone]) when it no longer waits.
  Future<void> answerConfirmation(String bot, String chat, String id, {required bool yes}) => send(
      'POST', '${_chat(bot, chat)}/confirmations/${Uri.encodeComponent(id)}',
      json: {'answer': yes ? 'yes' : 'no'});

  /// The saved logins, by label. Never a password: no route has one.
  Future<List<VaultEntry>> vault() async =>
      objects(await getJson('/api/vault'), 'entries').map(VaultEntry.fromJson).toList();

  /// Saves a login. [fields] is label, origins, username, password and
  /// notes; the password travels in this one request and is kept
  /// nowhere in the app (not in the offline queue: this is no message).
  Future<VaultEntry> createVaultEntry(Json fields) async =>
      VaultEntry.fromJson(_object(await send('POST', '/api/vault', json: fields)));

  /// Changes the fields sent; without a `password` the stored one stays.
  Future<VaultEntry> updateVaultEntry(String id, Json fields) async =>
      VaultEntry.fromJson(_object(await send('PUT', '/api/vault/${Uri.encodeComponent(id)}', json: fields)));

  /// Deletes it; the server takes it off every bot's list.
  Future<void> deleteVaultEntry(String id) => send('DELETE', '/api/vault/${Uri.encodeComponent(id)}');

  // Shares (docs/API.md, "Shares"); only on a server with `shares: true`.

  /// A public link to the chat, or to its [entries] alone. [expiresDays]
  /// 0: it stays until revoked. Busy (409) while the chat answers.
  Future<ShareInfo> createShare(String bot, String chat,
          {List<String>? entries, String title = '', int expiresDays = 0, bool photos = false}) async =>
      ShareInfo.fromJson(_object(await send('POST', '/api/shares', json: {
        'bot': bot,
        'chat': chat,
        'entries': ?entries,
        if (title.isNotEmpty) 'title': title,
        'expires_days': expiresDays,
        'photos': photos,
      })));

  Future<List<ShareInfo>> shares() async =>
      objects(await getJson('/api/shares'), 'shares').map(ShareInfo.fromJson).toList();

  Future<void> revokeShare(String id) => send('DELETE', '/api/shares/${Uri.encodeComponent(id)}');

  /// The address of a share for people: the server's `url`, or its
  /// `path` behind the address this app talks to.
  String shareLink(ShareInfo s) => s.url.isNotEmpty ? s.url : endpoint.resolve(s.path).toString();

  /// Opens the stream of what to load again (changes.dart).
  Future<WireSocket> openEvents() => _connect(endpoint.socket('/api/events', const {}));

  /// Opens the chat's stream. [since] and [epoch] resume where the last
  /// connection stopped; without them the server sends the whole history.
  Future<WireSocket> openStream(String bot, String chat, {int since = 0, String epoch = ''}) async {
    final url = endpoint.socket('${_chat(bot, chat)}/stream', {
      if (since > 0) 'since': '$since',
      if (epoch.isNotEmpty) 'epoch': epoch,
    });
    return _connect(url);
  }

  Future<WireSocket> _connect(Uri url) async {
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

  /// The query that asks [filesPath] for a picture to display (level 2):
  /// the server answers only what is a PNG, JPEG, GIF or WebP by content.
  static Map<String, String> inlineImage(String path) => {'path': path, 'inline': 'image'};

  /// Uploads one file (multipart field "file"). [chat] is the temporary
  /// chat the file is for (level 4): it is stored with that chat and
  /// removed with it. 404 when that chat has ended, 413 when the chat's
  /// files have no room for it; for an ordinary chat it stays empty.
  Future<Attachment> upload(String name, List<int> bytes, String mime, {Progress? onProgress, String chat = ''}) async {
    final form = MultipartFile(name, bytes, mime);
    final reply = await send('POST', '/api/uploads',
        query: chat.isEmpty ? null : {'chat': chat},
        bytes: form.body, contentType: form.contentType, onProgress: onProgress);
    return Attachment.fromJson(_object(reply));
  }

  /// The raw bytes at [path] (an avatar, an uploaded image).
  Future<List<int>> bytes(String path, {Map<String, String>? query}) async =>
      (await send('GET', path, query: query)).body;

  String uploadPath(String id) => '/api/uploads/${Uri.encodeComponent(id)}';
}
