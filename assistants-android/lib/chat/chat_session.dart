/// One open chat: its stream connection, the transcript it feeds, and
/// the messages on their way. Keeps the three together across lost
/// connections (docs/API.md, "Stream").
library;

import 'dart:async';
import 'dart:convert';

import 'package:clock/clock.dart';
import 'package:flutter/foundation.dart';

import '../models/catalog.dart';
import '../models/chat.dart';
import '../models/json.dart';
import '../net/api.dart';
import '../net/transport.dart';
import '../offline/queue.dart' show Failure, classify;
import 'confirmations.dart';
import 'outbox.dart';
import 'phase.dart';
import 'transcript.dart';

enum LinkState {
  /// A new chat that exists only in the app until its first message.
  draft,
  connecting,
  live,

  /// The link dropped; a new attempt is scheduled or running.
  reconnecting,

  /// The chat was deleted, or cannot be opened.
  gone,
}

/// Waits between reconnect attempts; the last one repeats.
const reconnectDelays = [
  Duration.zero,
  Duration(seconds: 1),
  Duration(seconds: 2),
  Duration(seconds: 4),
  Duration(seconds: 8),
  Duration(seconds: 15),
];

/// The server pings every 25 s; nothing for this long means a dead link
/// (a phone back from sleep keeps a socket that looks open).
const heartbeatTimeout = Duration(seconds: 60);

/// Something for the screen to show once: a notice, a dialog, text for
/// the composer.
sealed class SessionSignal {
  const SessionSignal();
}

class ShowEffect extends SessionSignal {
  const ShowEffect(this.effect);
  final Effect effect;
}

/// What goes back into the composer (stopped or cleared messages).
class RestoreText extends SessionSignal {
  const RestoreText(this.text, {this.attachments = const []});
  final String text;
  final List<Attachment> attachments;
}

/// The bot's browser asks something ([ChatSession.confirmations]): the
/// screen raises a notification when nobody is looking at the chat.
class ConfirmArrived extends SessionSignal {
  const ConfirmArrived(this.confirmation);
  final Confirmation confirmation;
}

/// The missed run that was approved in this chat has begun, in [chat]:
/// that is where its work can be seen.
class RunStartedIn extends SessionSignal {
  const RunStartedIn(this.chat);
  final String chat;
}

class ChatGone extends SessionSignal {
  const ChatGone(this.message);
  final String message;
}

/// The last chat lists and histories the server sent, so a chat can be
/// opened and a message queued when the app starts without a server.
/// SettingsStore implements it; null keeps nothing (a temporary chat).
abstract class HistoryCache {
  String readHistory(String bot, String chat);
  Future<void> writeHistory(String bot, String chat, String json);
  Future<void> dropHistory(String bot, String chat);

  /// A chat the server no longer has: its history and its list row.
  Future<void> forgetChat(String bot, String chat);

  /// Invalidated by a server change or sign-out; a delayed response
  /// that read an older generation must not be stored.
  int get cacheGeneration;
  bool cacheCurrent(int generation);

  /// A damaged cache is no reason not to try the server.
  static Json decode(String raw) {
    if (raw.isEmpty) return {};
    try {
      final data = jsonDecode(raw);
      if (data is Json) return data;
    } on FormatException {
      return {};
    }
    return {};
  }

  /// Bound both server snapshots and imported histories to the last 200
  /// entries and about 512 KB. Never keep a stale copy in place of a huge one.
  static String encode(List<Json> entries, Json metadata) {
    var keep = entries.length < 200 ? entries.length : 200;
    while (true) {
      final text = jsonEncode({
        'entries': entries.sublist(entries.length - keep),
        for (final k in ['model', 'thinking', 'name']) k: str(metadata, k),
      });
      if (text.length <= 512 * 1024) return text;
      if (keep <= 20) return text.length <= 1024 * 1024 ? text : '';
      keep = (keep * 3) ~/ 4;
    }
  }
}

class ChatSession extends ChangeNotifier {
  ChatSession({
    required this.api,
    required this.botId,
    this.chatId,
    this.temporary = false,
    this.expires,
    DateTime Function()? now,
    this.cache,
  })  : _now = now ?? clock.now,
        transcript = Transcript(now: now) {
    link = chatId == null ? LinkState.draft : LinkState.connecting;
  }

  final ApiClient api;
  final String botId;
  final DateTime Function() _now;
  final Transcript transcript;

  /// Where the last history is kept for a cold start without the
  /// server. Null for a temporary chat: nothing of it is written.
  final HistoryCache? cache;

  /// Null while the chat is a draft.
  String? chatId;

  /// A temporary chat (docs/API.md, "Temporary chats"): the server
  /// keeps nothing of it, and so does this app. Its messages never go
  /// to the offline queue ([_failUnsent]), and its end is final
  /// ([ended]): no reconnect.
  bool temporary;

  /// When a temporary chat ends unless something is said in it before:
  /// the opening's `chat.expires`, replaced by every `expires` event.
  DateTime? expires;

  /// A temporary chat has ended (deleted, expired, lost, or a 404 on
  /// any of its routes): the server's sentence for it. Null while it
  /// lives, and for every other chat.
  String? ended;
  late LinkState link;

  /// The last connection failure, shown while reconnecting.
  String? error;

  final outbox = <Outgoing>[];

  /// The model to set when the draft becomes a chat.
  String? draftModel;

  /// The thinking level picked before the chat exists; set on the chat
  /// when the first message creates it.
  String? draftThinking;

  int seq = 0;
  String epoch = '';

  /// Takes the messages that cannot go out because the server cannot be
  /// reached (the offline queue, lib/offline): they leave the outbox.
  /// Null: they stay here and go out with the next connection, as long
  /// as the app lives.
  void Function(List<Outgoing> stranded)? onStranded;

  /// Stop must also cancel the offline copy before listeners release it.
  void Function(String clientId)? onCancelUnsent;

  /// Whether a message that never left the phone stays here when the
  /// server cannot be reached: Direct mode will answer it. Null: never.
  bool Function(Outgoing o)? keepUnsent;

  /// A draft could not become a chat because no server answered.
  void Function()? onUnreachable;

  /// The queue may already own the draft when the POST finishes.
  /// Give it the new chat id, or let it retry creation on failure.
  void Function(String? chat)? onChatCreationFinished;

  /// The chat this one was branched from (`forked_from` of its info);
  /// empty for any other chat.
  String forkedFrom = '';

  /// The schedule whose run made this chat (`scheduled_by`); empty
  /// for any other chat.
  String scheduledBy = '';

  /// The title that schedule had when the run started (`scheduled_title`,
  /// kept with the chat); empty when the server sent none.
  String scheduledTitle = '';

  /// The server has the browser's questions (API level 6): they are
  /// asked for when the chat opens. Off, an older server is never
  /// asked a route it does not have.
  bool confirms = false;

  /// What the bot's browser asks right now, oldest first: one tool
  /// call may ask several times in a row (the server lets four wait),
  /// and the screen shows the first until it is answered.
  final confirmations = <Confirmation>[];

  /// One line about the question that closed last ("Not sent: you
  /// declined."); null when there is none to show.
  String? confirmNote;

  /// Why the last answer did not reach the server; the question still
  /// waits. Null otherwise.
  String? confirmError;

  /// An answer is on its way: the buttons wait, so that two taps are
  /// not two answers.
  bool confirmBusy = false;

  /// Ids that have closed: a list answer that was on its way when the
  /// closing event came must not bring the question back.
  final _closedConfirms = <String>{};

  final _signals = StreamController<SessionSignal>.broadcast();
  Stream<SessionSignal> get signals => _signals.stream;

  WireSocket? _socket;
  StreamSubscription<String>? _sub;
  Timer? _retry;
  Timer? _heartbeat;
  Timer? _cacheTimer;
  bool _caching = false;

  /// A refresh asked for while [api.messages] is in flight: one trailing
  /// fetch after the current one, for the latest settled history.
  bool _cacheAgain = false;
  int _attempt = 0;
  int _generation = 0;
  bool _disposed = false;
  bool _opened = false;

  /// Whether the server took the last connection's opening: messages
  /// are only sent after it.
  bool get isOpen => _opened && link == LinkState.live;

  /// An answer is on its way: a run, or a message not yet taken.
  bool get busy => transcript.running || outbox.any((o) => o.state == SendState.sending);

  /// The status line's phase: "Sending…" until a run takes over.
  Phase get phase {
    if (transcript.running) return transcript.phase;
    if (outbox.any((o) => o.state == SendState.sending)) return const Phase(PhaseKind.sending);
    return Phase.idle;
  }

  DateTime get phaseSince {
    if (transcript.running) return transcript.phaseSince;
    final sending = outbox.where((o) => o.state == SendState.sending);
    return sending.isEmpty ? _now() : sending.first.at;
  }

  void start() {
    final id = chatId;
    if (id == null) return;
    // Show what the phone has while the connection is tried: the
    // person can read and write at once. The server's history replaces
    // it when the stream opens.
    _restoreHistory(id);
    unawaited(_connect());
  }

  /// The last history kept for this chat, if any. Nothing is trusted
  /// beyond a readable shape; the server's own history takes over as
  /// soon as it answers.
  void _restoreHistory(String id) {
    final store = cache;
    if (store == null || temporary) return;
    final data = HistoryCache.decode(store.readHistory(botId, id));
    final entries = objects(data, 'entries');
    if (entries.isEmpty) return;
    transcript.loadHistory(entries,
        model: str(data, 'model'), thinking: str(data, 'thinking'), name: str(data, 'name'));
    link = LinkState.reconnecting;
    error = 'Server not reachable';
  }

  /// Writes the history a server just sent for a later offline start.
  void _storeHistory(List<Json> entries) {
    if (_disposed) return;
    final store = cache;
    final id = chatId;
    if (store == null || id == null || temporary) return;
    // An empty history replaces only one that is here: the last message of
    // the chat was deleted, and must not come back offline or go to
    // OpenRouter with the next question.
    if (entries.isEmpty && store.readHistory(botId, id).isEmpty) return;
    final text = HistoryCache.encode(entries, {
      'model': transcript.model,
      'thinking': transcript.thinking,
      'name': transcript.name,
    });
    unawaited(store.writeHistory(botId, id, text));
  }

  /// How many messages were sent from here. The transcript scrolls to
  /// the newest one when it goes up: the outbox does not tell, since the
  /// server's echo can take a message out of it before the next redraw.
  int sends = 0;

  /// Sends a message; a draft first becomes a chat on the server.
  /// [followUp]: if the bot is answering, the message waits for the end
  /// of that answer instead of steering it.
  Future<void> send(String text, {List<Attachment> attachments = const [], bool followUp = false, String? clientId}) async {
    final o = Outgoing(text, attachments: attachments, followUp: followUp, clientId: clientId, at: _now());
    confirmNote = null; // the next message: the last question's outcome has been read
    outbox.add(o);
    sends++;
    _changed();
    if (chatId == null) return _createChat();
    _transmit(o);
    // No link: an ordinary chat's message waits for it (and is handed
    // to the offline queue); a temporary chat's fails where it stands.
    if (temporary && (link == LinkState.reconnecting || link == LinkState.gone)) _failUnsent();
  }

  /// What a message of a temporary chat says when the server cannot be
  /// reached; the bubble puts "Not sent: " in front.
  static const notQueued = 'the server is not reachable. Temporary chats are not queued.';

  /// A temporary chat's prompts are never written to the phone, so
  /// there is no queue to wait in: without a server they fail in place,
  /// with Retry and Delete.
  void _failUnsent() {
    for (final o in outbox.where((o) => o.state == SendState.sending)) {
      o.state = SendState.failed;
      o.error = ended ?? notQueued;
    }
    _changed();
  }

  /// Drops a failed message ("Delete" under it).
  void discard(Outgoing o) {
    outbox.remove(o);
    _changed();
  }

  Future<void> _createChat() async {
    if (link == LinkState.connecting) return; // the first send already creates it
    link = LinkState.connecting;
    try {
      final chat = await api.createChat(botId);
      chatId = chat.id;
      onChatCreationFinished?.call(chat.id);
    } on ApiException catch (e) {
      onChatCreationFinished?.call(null);
      link = LinkState.draft;
      // No server: the queue creates the chat when there is one again.
      if (classify(e) == Failure.unreachable) {
        final stranded = _strand();
        final kept = outbox.any(_kept);
        if (kept) onUnreachable?.call();
        if (stranded || kept) return _changed();
      }
      for (final o in outbox) {
        o.state = SendState.failed;
        o.error = e.message;
      }
      return _changed();
    }
    if (_disposed) return;
    await _draftModel();
    if (_disposed) return;
    await _draftThinking();
    if (_disposed) return;
    unawaited(_connect());
  }

  /// The model picked in the draft, for the chat just created. Best
  /// effort: the chat exists now, so a failure must not strand its
  /// messages; it goes on with the bot's model and says so.
  Future<void> _draftModel() async {
    final model = draftModel;
    if (model == null) return;
    try {
      await api.setChatModel(botId, chatId!, model);
    } on ApiException catch (e) {
      _signals.add(ShowEffect(Notice('The model could not be switched (${e.message}); the chat uses the bot\'s model.',
          level: 'warning')));
    }
  }

  /// The same for the thinking level picked in the draft.
  Future<void> _draftThinking() async {
    final level = draftThinking;
    if (level == null) return;
    try {
      await api.setChatThinking(botId, chatId!, level);
    } on ApiException catch (e) {
      _signals.add(ShowEffect(
          Notice('The thinking level could not be set (${e.message}); the chat uses the bot\'s.', level: 'warning')));
    }
  }

  void _transmit(Outgoing o) {
    o.state = SendState.sending;
    if (!isOpen) return;
    _write(o);
  }

  void _write(Outgoing o) {
    // Told before it is written: the copy in the offline queue must name
    // this server first, or another one could be given the same prompt.
    if (!o.transmitted) {
      o.transmitted = true;
      _changed();
    }
    _socket?.send(jsonEncode(o.toPrompt()));
  }

  bool _kept(Outgoing o) => o.state == SendState.sending && !o.transmitted && (keepUnsent?.call(o) ?? false);

  /// Hands the messages still on their way to the offline queue; false
  /// when there is none to take them, or nothing to hand over.
  bool _strand() {
    final take = onStranded;
    final stranded = outbox.where((o) => o.state == SendState.sending && !_kept(o)).toList();
    if (take == null || stranded.isEmpty) return false;
    outbox.removeWhere(stranded.contains);
    take(stranded);
    return true;
  }

  /// Sends a failed message again, with its own client_id.
  void retry(Outgoing o) {
    o.error = '';
    if (chatId == null) {
      o.state = SendState.sending;
      unawaited(_createChat());
    } else {
      _transmit(o);
      if (temporary && (link == LinkState.reconnecting || link == LinkState.gone)) _failUnsent();
    }
    _changed();
  }

  /// Stop: the run ends and the queue is cleared. The wish is kept until
  /// the run is seen to end, and sent again after the next opening: the
  /// link may be down, or dead without anybody having noticed.
  void abort() {
    // The server cannot cancel a prompt that is still waiting for the link.
    final unsent = outbox.where((o) => o.state == SendState.sending && !o.transmitted).toList();
    if (unsent.isNotEmpty) {
      outbox.removeWhere(unsent.contains);
      for (final o in unsent) {
        onCancelUnsent?.call(o.clientId);
      }
      _signals.add(RestoreText(unsent.map((o) => o.text).join('\n\n'),
          attachments: [for (final o in unsent) ...o.attachments]));
    }
    _command({'type': 'abort'});
    stopPending = transcript.running || !isOpen;
    _changed();
  }

  /// Stop was pressed, and the run is not known to have ended.
  bool stopPending = false;

  /// When the run in flight began, as the last opening said.
  String _runId = '';

  /// The extension questions on screen.
  final _dialogs = <String>{};

  void answerDialog(String id, {String? value, bool? confirmed, bool cancelled = false}) => _command({
        'type': 'dialog',
        'id': id,
        if (cancelled) 'cancelled': true else if (confirmed != null) 'confirmed': confirmed else 'value': value ?? '',
      });

  void _command(Json message) {
    if (isOpen) _socket?.send(jsonEncode(message));
  }

  /// Attempts to connect since the stream was last open, the loss itself
  /// included.
  int get failures => _attempt;

  /// Direct mode has the chat (lib/direct/in_chat.dart): the link is given
  /// up and not tried again until [resume].
  bool get paused => _paused;
  bool _paused = false;

  /// Hands the chat to Direct mode. Returns the messages that never left
  /// the phone, for it to answer; any other that is still on its way goes
  /// to the offline queue, since it may have arrived.
  List<Outgoing> pause() {
    _paused = true;
    _retry?.cancel();
    _drop();
    transcript.detach();
    if (chatId != null) link = LinkState.reconnecting;
    final unsent = outbox.where(_kept).toList();
    outbox.removeWhere(unsent.contains);
    _strand();
    _changed();
    return unsent;
  }

  /// Back on the server, in [chat] when a draft became one there (or a
  /// deleted chat got a successor). The history is read anew: it has what
  /// was imported, and the screen's own notes are gone with it.
  void resume({String? chat}) {
    if (!_paused || _disposed) return;
    _paused = false;
    if (chat != null) moveTo(chat);
    _attempt = 0;
    if (chatId == null) {
      link = LinkState.draft;
      return _changed();
    }
    seq = 0;
    epoch = '';
    link = LinkState.connecting;
    unawaited(_connect());
  }

  /// This session's chat has the id [chat] from now on.
  void moveTo(String chat) {
    if (chat == chatId) return;
    if (chatId != null) {
      transcript.name = '';
      forkedFrom = scheduledBy = scheduledTitle = '';
    }
    chatId = chat;
  }

  /// The app is back in the foreground, where Android may have cut the
  /// socket meanwhile. A waiting reconnect happens now instead of after
  /// its backoff; a link that looks alive must answer a ping within a few
  /// seconds or is replaced.
  void reconnectNow() {
    if (_disposed || _paused || chatId == null) return;
    if (link == LinkState.reconnecting) {
      _attempt = 0;
      unawaited(_connect());
    } else if (isOpen) {
      _command({'type': 'ping'});
      _beat(const Duration(seconds: 5));
    }
  }

  Future<void> _connect() async {
    if (_paused) return;
    final generation = ++_generation;
    _retry?.cancel();
    _opened = false;
    if (link != LinkState.reconnecting) link = LinkState.connecting;
    _changed();
    try {
      final socket = await api.openStream(botId, chatId!, since: seq, epoch: epoch);
      if (generation != _generation || _disposed) {
        unawaited(socket.close());
        return;
      }
      _attach(socket, generation);
    } on ApiException catch (e) {
      if (generation != _generation || _disposed) return;
      await _refused(e, generation);
    }
  }

  /// A stream that cannot be opened: the handshake carries no status, so
  /// the chat's info says why. A chat that is gone, or credentials the
  /// server refuses, end the session; anything else is retried, also the
  /// 404 of a proxy whose server is restarting: the chat is there, and
  /// taking it for deleted would drop its saved history too.
  Future<void> _refused(ApiException e, int generation) async {
    ApiException? why;
    try {
      await api.chatInfo(botId, chatId!);
    } on ApiException catch (probe) {
      why = probe;
    }
    if (generation != _generation || _disposed) return;
    final kind = why?.kind;
    // A 404 on a temporary chat is its end, in the server's words. By
    // its code (`temporary_ended`) also for a chat this app did not
    // know to be one: reopened by its id after the app was restarted.
    if (why != null && why.temporaryEnded) temporary = true;
    if (why != null && why.gone && temporary) return end(why.message);
    if (why != null && why.gone) return _gone('This chat no longer exists.');
    // Keep history readable offline while the credentials are being fixed.
    if (kind == ApiFailure.tokenAuth || kind == ApiFailure.proxyAuth) return _endUnavailable(why!.message);
    _lost(e.message);
  }

  /// What the server says of a temporary chat that is over, for an end
  /// that came without a sentence.
  static const endedText = 'This temporary chat has ended.';

  /// The temporary chat is over: a `closed` notice said so, or one of
  /// its routes answered 404 (the screen calls this for those it asked
  /// itself). The link is not opened again, what was on its way fails,
  /// and no [ChatGone] is signalled: the screen shows [ended] itself.
  void end([String message = endedText]) {
    if (_disposed || ended != null) return;
    ended = message.isEmpty ? endedText : message;
    _drop();
    _retry?.cancel();
    link = LinkState.gone;
    error = ended;
    _failUnsent();
  }

  void _gone(String message) {
    final id = chatId;
    if (id != null && cache != null) unawaited(cache!.forgetChat(botId, id));
    _endUnavailable(message);
  }

  void _endUnavailable(String message) {
    _drop();
    _retry?.cancel();
    link = LinkState.gone;
    error = message;
    _signals.add(ChatGone(message));
    _changed();
  }

  void _attach(WireSocket socket, int generation) {
    _socket = socket;
    link = LinkState.live;
    error = null;
    _beat();
    _sub = socket.messages.listen(
      (text) => _onText(text, generation),
      onDone: () => _onDone(generation),
      onError: (Object _) => _onDone(generation),
    );
    _changed();
  }

  void _onDone(int generation) {
    if (generation != _generation || _disposed || link == LinkState.gone) return;
    _lost('Connection lost');
  }

  void _lost(String why) {
    _drop();
    error = why;
    link = LinkState.reconnecting;
    final delay = reconnectDelays[_attempt < reconnectDelays.length ? _attempt : reconnectDelays.length - 1];
    // The first failure may be a blip, and the retry is immediate. A
    // second one in a row means the server cannot be reached.
    if (_attempt >= 1) temporary ? _failUnsent() : _strand();
    _attempt++;
    _retry = Timer(delay, () => unawaited(_connect()));
    _changed();
  }

  void _drop() {
    _generation++;
    _heartbeat?.cancel();
    unawaited(_sub?.cancel());
    _sub = null;
    final s = _socket;
    _socket = null;
    _opened = false;
    if (s != null) unawaited(s.close());
  }

  /// Restarts the silence timer; any record from the server resets it.
  void _beat([Duration timeout = heartbeatTimeout]) {
    _heartbeat?.cancel();
    _heartbeat = Timer(timeout, () => _lost('No word from the server'));
  }

  void _onText(String text, int generation) {
    if (generation != _generation || _disposed) return;
    _beat();
    final Object? decoded;
    try {
      decoded = jsonDecode(text);
    } on FormatException {
      return;
    }
    if (decoded is! Json) return;
    _record(decoded);
  }

  void _record(Json rec) {
    if (rec['event'] is Json) return _event(rec);
    switch (str(rec, 'type')) {
      case 'history':
        _history(rec);
      case 'resumed':
        _resumed(rec);
      case 'ack':
        _ack(rec);
      case 'error':
        _commandError(rec);
      case 'closed':
        _closed(str(rec, 'reason'), str(rec, 'message'));
      default:
        return; // ping, pong
    }
    _changed();
  }

  void _history(Json rec) {
    final chat = ChatInfo.fromJson(obj(rec, 'chat'));
    final running = flag(rec, 'running');
    if (chat.forkedFrom.isNotEmpty) forkedFrom = chat.forkedFrom;
    scheduledBy = chat.scheduledBy;
    scheduledTitle = chat.scheduledTitle;
    temporary = temporary || chat.temporary;
    if (chat.expires != null) expires = chat.expires;
    final entries = objects(rec, 'entries');
    transcript.loadHistory(entries,
        running: running, model: str(rec, 'model'), thinking: chat.thinking, name: chat.name, runStarted: time(rec, 'run_started'));
    _storeHistory(entries);
    // The opening's seq is the last event sent so far; the run in
    // flight's events (all at or below it) follow as the replay and
    // raise seq as they are applied. Without a run there is no replay.
    seq = running ? 0 : integer(rec, 'seq');
    if (flag(rec, 'client_ids')) {
      _keepUnread(entries);
    } else {
      _forgetDelivered();
    }
    // A history is about another run than the one Stop was pressed in,
    // unless it says otherwise: what another device has started since
    // is not to be stopped.
    if (str(rec, 'run_started') != _runId) stopPending = false;
    _opening(rec);
    // The replay brings the questions of the run in flight again; the
    // list route says what waits right now, whatever the replay holds.
    confirmations.clear();
    unawaited(loadConfirmations());
  }

  /// Asks the server what the browser is waiting for in this chat. A
  /// failure changes nothing: the stream's events are the main road.
  Future<void> loadConfirmations() async {
    final chat = chatId;
    if (!confirms || chat == null) return;
    final List<Json> list;
    try {
      list = await api.confirmations(botId, chat);
    } on ApiException {
      return;
    }
    if (_disposed) return;
    for (final j in list) {
      final c = Confirmation.fromJson(j);
      if (c != null) _confirmArrived(c);
    }
    _changed();
  }

  void _confirmArrived(Confirmation c) {
    if (_closedConfirms.contains(c.id) || confirmations.any((x) => x.id == c.id)) return;
    confirmations.add(c);
    _signals.add(ConfirmArrived(c));
  }

  /// The question [id] is over, with [answer] (yes, no, expired,
  /// aborted, or gone): it leaves the screen and its outcome stays as
  /// one line.
  void _confirmClosed(String id, String answer) {
    _closedConfirms.add(id);
    final at = confirmations.indexWhere((c) => c.id == id);
    if (at < 0) return;
    confirmNote = confirmations.removeAt(at).outcome(answer);
    confirmError = null;
  }

  /// The person's answer to [c]. The closing event takes the card
  /// away, whoever answered; a 404 (`confirmation_gone`) does the same
  /// here. Any other failure leaves the question standing, with why.
  Future<void> answerConfirmation(Confirmation c, {required bool yes}) async {
    final chat = chatId;
    if (chat == null || confirmBusy) return;
    confirmBusy = true;
    confirmError = null;
    _changed();
    try {
      await api.answerConfirmation(botId, chat, c.id, yes: yes);
      _confirmClosed(c.id, yes ? 'yes' : 'no');
    } on ApiException catch (e) {
      if (e.confirmationGone || e.kind == ApiFailure.notFound) {
        _confirmClosed(c.id, 'gone');
      } else {
        confirmError = 'The answer did not reach the server (${e.message}). Try again.';
      }
    } finally {
      confirmBusy = false;
      _changed();
    }
  }

  /// The outcome line was read (or the next message is on its way).
  void dismissConfirmNote() {
    if (confirmNote == null) return;
    confirmNote = null;
    _changed();
  }

  /// The client keeps what it has; the replay continues right after its
  /// seq, so seq stays as it is. The model comes along because a change
  /// made while this client was away is not in the replay of a run.
  void _resumed(Json rec) {
    transcript.running = flag(rec, 'running');
    transcript.model = str(rec, 'model', transcript.model);
    _opening(rec);
  }

  /// Keeps the epoch for the next reconnect, and sends what waited for
  /// the connection, with the same client_ids.
  void _opening(Json rec) {
    epoch = str(rec, 'epoch');
    _attempt = 0;
    _opened = true;
    _runId = str(rec, 'run_started');
    if (!transcript.running) stopPending = false;
    if (stopPending) _socket?.send(jsonEncode({'type': 'abort'}));
    if (str(rec, 'type') == 'history' || !transcript.running) _closeDialogs();
    outbox.where((o) => o.state == SendState.sending).toList().forEach(_write);
  }

  /// The questions on screen may have been answered elsewhere while this
  /// client was away. Those that still wait come again with the replay.
  void _closeDialogs() {
    for (final id in _dialogs) {
      _signals.add(ShowEffect(DialogClosed(id)));
    }
    _dialogs.clear();
  }

  /// After a full history that names the senders ([entries] with
  /// client_id): a message of this client is in it, or the assistant has
  /// not read it, whatever its ack said ("queued" in a server that was
  /// restarted since). Those are sent again, under the same id.
  void _keepUnread(List<Json> entries) {
    final shown = {for (final e in entries) str(e, 'client_id')};
    outbox.removeWhere((o) => shown.contains(o.clientId));
    for (final o in outbox.where((o) => o.state != SendState.failed)) {
      o.state = SendState.sending;
    }
  }

  /// The same for an older server, whose history has no names: the
  /// messages that were started are in it, or lost with the run.
  void _forgetDelivered() {
    final users = transcript.messages.where((m) => m.role == 'user').map((m) => m.text.trim()).toSet();
    outbox.removeWhere((o) =>
        (o.state == SendState.sent && !transcript.running) ||
        ((o.state == SendState.sent || o.state == SendState.queued) && users.contains(o.text.trim())));
  }

  void _event(Json rec) {
    final n = integer(rec, 'seq');
    if (n != 0 && n <= seq) return; // seen before this reconnect
    if (n != 0) seq = n;
    final event = obj(rec, 'event');
    // The moment a temporary chat ends has moved: the session's to
    // know, like the rest of the chat's info; the transcript has no
    // line for it.
    if (str(event, 'type') == 'expires') {
      expires = time(event, 'expires') ?? expires;
      return _changed();
    }
    if (str(event, 'type') == 'run_chat') {
      final chat = str(event, 'chat');
      if (chat.isNotEmpty) _signals.add(RunStartedIn(chat));
      return;
    }
    // The browser's questions are the session's too: they are no part
    // of the conversation and are gone when answered.
    if (str(event, 'type') == 'browser_confirm') {
      final c = Confirmation.fromJson(event, now: _now);
      if (c != null) _confirmArrived(c);
      return _changed();
    }
    if (str(event, 'type') == 'browser_confirm_closed') {
      _confirmClosed(str(event, 'id'), str(event, 'answer', 'aborted'));
      return _changed();
    }
    for (final effect in transcript.apply(event)) {
      _effect(effect);
    }
    _changed();
  }

  void _effect(Effect effect) {
    switch (effect) {
      case UserArrived(:final msg, :final clientId):
        final o = matchArrived(outbox, msg.text, clientId: clientId);
        if (o == null) break;
        outbox.remove(o);
        msg.localClientId = o.clientId;
        if (o.text.trim() != msg.text.trim()) msg.typed = o.text;
        // The files as well: the server gives them as data only when it
        // finds its attachment note in the text, and behind a template
        // ("/nutrition" with a photo) it may not. What this client sent
        // is known here, so the bubble keeps its thumbnails.
        if (msg.attachments.isEmpty) msg.attachments = o.attachments;
        _cacheSoon();
      case QueueCleared():
        // The event's texts are every client's, and pi's (a template
        // arrives expanded): this client puts back only its own queued
        // messages, as they were typed.
        final mine = outbox.where((o) => o.state == SendState.queued).toList();
        outbox.removeWhere(mine.contains);
        if (mine.isNotEmpty) _signals.add(RestoreText(mine.map((o) => o.text).join('\n\n')));
      case RunSettled():
        // Started messages that produced no user message (an extension
        // took them) have nothing left to wait for.
        outbox.removeWhere((o) => o.state == SendState.sent);
        stopPending = false; // the run it was meant for is over
        _cacheSoon();
      case RunDied(:final message):
        // Taken and never read: nothing else will come for them.
        for (final o in outbox.where((o) => o.state == SendState.sent || o.state == SendState.queued)) {
          o.state = SendState.failed;
          o.error = message;
        }
        stopPending = false;
      default:
        if (effect is DialogRequest) _dialogs.add(effect.id);
        if (effect is DialogClosed) _dialogs.remove(effect.id);
        _signals.add(ShowEffect(effect));
    }
  }

  void _ack(Json rec) {
    final o = _byClientId(str(rec, 'client_id'));
    if (o == null) return;
    switch (str(rec, 'disposition')) {
      case 'started':
        o.state = SendState.sent;
      case 'queued':
        o.state = SendState.queued;
      default: // handled, builtin: no run follows
        outbox.remove(o);
    }
  }

  void _commandError(Json rec) {
    final message = str(rec, 'message', 'The server refused the message');
    final o = _byClientId(str(rec, 'client_id'));
    if (o == null) {
      _signals.add(ShowEffect(Notice(message, level: 'error')));
      return;
    }
    if (str(rec, 'code') == 'stopped') {
      // Stop cancelled it on its way: its text goes back to the composer.
      outbox.remove(o);
      _signals.add(RestoreText(o.text));
      return;
    }
    o.state = SendState.failed;
    o.error = message;
  }

  void _closed(String reason, String message) {
    // A temporary chat ends with a sentence to show: deleted, expired
    // (nothing was said for its time to live) or lost (its scratch
    // space is gone). There is nothing to reconnect to.
    if (reason == 'expired' || reason == 'lost' || (temporary && reason == 'deleted')) {
      temporary = true;
      return end(message);
    }
    if (reason == 'deleted') return _gone('This chat was deleted.');
    // "lagging": this client fell behind; resume from the last seq.
    _drop();
    _attempt = 0;
    unawaited(_connect());
  }

  Outgoing? _byClientId(String id) {
    for (final o in outbox) {
      if (o.clientId == id) return o;
    }
    return null;
  }

  ChatInfo get info => ChatInfo(id: chatId ?? '', name: transcript.name, model: transcript.model);

  /// The latest messages are fetched once things settle, so the next
  /// offline start has them. A failed fetch leaves the older cache.
  /// A later settle during that fetch is kept and run once afterwards.
  void _cacheSoon() {
    if (cache == null || chatId == null || temporary) return;
    if (_caching) {
      _cacheAgain = true;
      return;
    }
    _cacheTimer?.cancel();
    _cacheTimer = Timer(const Duration(milliseconds: 500), () => unawaited(_cacheNow()));
  }

  Future<void> _cacheNow() async {
    final store = cache;
    final id = chatId;
    if (store == null || id == null || temporary) return;
    if (_caching) {
      _cacheAgain = true;
      return;
    }
    final generation = store.cacheGeneration;
    _caching = true;
    try {
      final entries = await api.messages(botId, id);
      // Disposal, deletion or sign-out while the answer was in flight
      // must not bring the chat back in the offline cache.
      if (_disposed || !store.cacheCurrent(generation)) return;
      _storeHistory(entries);
    } on ApiException {
      // The server went away: the cache of the last opening stays.
    } finally {
      _caching = false;
      // A trailing fetch would still use this session's API after a server change.
      final again = _cacheAgain && !_disposed && store.cacheCurrent(generation);
      _cacheAgain = false;
      if (again) unawaited(_cacheNow());
    }
  }

  void _changed() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _retry?.cancel();
    _cacheTimer?.cancel();
    _drop();
    unawaited(_signals.close());
    super.dispose();
  }
}
