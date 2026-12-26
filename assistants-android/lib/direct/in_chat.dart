/// Direct mode inside an open chat: while the server does not answer, the
/// same screen goes on with OpenRouter, in the same transcript, and what
/// was said is imported into the same chat when the server is back.
library;

import 'dart:async';
import 'dart:io';
import 'dart:math' show min;

import 'package:flutter/foundation.dart';

import '../chat/chat_session.dart';
import '../chat/composer_controller.dart';
import '../chat/messages.dart';
import '../chat/outbox.dart';
import '../models/bot.dart';
import '../models/catalog.dart';
import '../models/json.dart';
import '../net/api.dart';
import '../offline/queue.dart';
import '../platform/pickers.dart';
import '../storage/store.dart';
import 'controller.dart';
import 'conversation.dart';
import 'database.dart';
import 'provider.dart';
import 'sync.dart';

/// How long a link that was open may be gone before Direct mode begins:
/// a tunnel, a change of network and a restart of the server are shorter,
/// and an answer with the bot's own tools is worth that wait.
const directGrace = Duration(seconds: 5);

/// How often the server is asked for while Direct mode is active.
const directProbe = Duration(seconds: 10);

const directSaved = 'Back on the server. What was said in Direct mode is saved in this chat.';
const directSavedNew = 'This chat is no longer on the server. What was said in Direct mode is saved in a new chat.';
const _fallbackModel = 'qwen/qwen4-35b-a3b';

class DirectInChat extends ChangeNotifier {
  DirectInChat({
    required this.controller,
    required this.session,
    required this.composer,
    required this.store,
    required this.queue,
    required this.bot,
    required this.models,
    required this.create,
    required this.tell,
  });

  /// Null without a server; Direct mode is then never available.
  final DirectController? controller;
  final ChatSession session;
  final ComposerController composer;
  final SettingsStore store;
  final PendingQueue queue;
  final Bot Function() bot;
  final List<ModelInfo> Function() models;
  final OpenRouter Function() create;

  /// Shows one sentence to the person.
  final void Function(String text) tell;

  /// Messages of this chat go to OpenRouter now.
  bool active = false;

  /// Switched on by the person: it stays until they switch it off, also
  /// when the server answers.
  bool manual = false;

  /// An answer is being written.
  bool busy = false;

  bool _hasKey = false;
  bool _closed = false;

  /// Switched off by the person during this outage: it does not come back
  /// by itself before the link was open again.
  bool _declined = false;

  /// The stream was open on this screen. Until then there is no link whose
  /// loss could be a blip.
  bool _opened = false;
  bool _checking = false;

  /// While [start] takes the chat over: what never left the phone is still
  /// Direct mode's.
  bool _taking = false;

  /// The messages [start] took over and has not stored yet. The screen
  /// keeps its copies of them in the offline queue meanwhile, so that
  /// leaving the chat during the first answer does not lose the rest.
  List<Outgoing> get taken => List.unmodifiable(_taken);
  var _taken = <Outgoing>[];

  /// Switched off before everything said was imported: this chat gets it
  /// once its link is open again.
  bool _owed = false;
  Timer? _lost;
  Timer? _probe;
  Conversation? _convo;

  /// The record of what was said here; empty before the first message.
  String _thread = '';

  /// Set up: switched on in Settings, which is the consent, with a key on
  /// the phone. Never for a temporary chat: nothing of it may be kept, and
  /// an import would keep it.
  bool get available => controller != null && controller!.keys.enabled && _hasKey && !session.temporary;

  /// It will take over if the server stays away: a message typed now may
  /// wait on the screen for the one or the other.
  bool get standsBy => available && !active && !_declined;

  /// The model that answers: the one chosen for Direct mode, else the
  /// chat's or the bot's own when OpenRouter has it.
  String get model {
    final chosen = controller?.keys.model ?? '';
    if (chosen.isNotEmpty) return chosen;
    for (final id in [session.transcript.model, bot().model]) {
      if (id.startsWith('openrouter/')) return id.substring('openrouter/'.length);
    }
    return _fallbackModel;
  }

  /// Starts to watch the chat. [thread] is a waiting conversation to show
  /// again, for one that has no chat on the server yet.
  Future<void> open({String thread = ''}) async {
    final c = controller;
    if (c == null || session.temporary) return;
    session.keepUnsent = (o) => (standsBy || _taking) && o.attachments.isEmpty;
    session.onUnreachable = () => unawaited(start());
    session.addListener(_follow);
    c.addListener(_settingsChanged);
    await _readKey();
    if (_closed || !c.keys.enabled) return;
    try {
      if (await _showWaiting(thread)) return;
    } on Object {
      if (!_closed) tell('Could not open the Direct mode history.');
    }
    // A draft has no stream that could tell.
    if (_closed || session.chatId != null || !standsBy) return;
    if (await _serverGone() && !_closed && session.chatId == null) await start();
  }

  Future<void> _readKey() async {
    final has = (await controller!.keys.key()).isNotEmpty;
    if (_closed) return;
    if (has != _hasKey) {
      _hasKey = has;
      _changed();
    }
    _follow();
  }

  /// Settings changed, or a sync ran.
  void _settingsChanged() {
    if (active && !busy && !controller!.keys.enabled) _leave();
    unawaited(_readKey());
  }

  /// After every change of the session: is the server gone for good?
  void _follow() {
    if (active || _closed) return;
    if (session.isOpen) {
      _lost?.cancel();
      _lost = null;
      _opened = true;
      _declined = false;
      if (_owed && !session.busy) unawaited(_catchUp());
      return;
    }
    if (!standsBy || session.link != LinkState.reconnecting) return;
    if (_opened) {
      final lost = _lost ??= Timer(directGrace, _follow);
      if (lost.isActive) return;
    }
    if (session.failures >= 2) unawaited(start());
  }

  /// The link is back after Direct mode was switched off: the history it
  /// brought lacks what was said here, so it is read again after the import.
  Future<void> _catchUp() async {
    _owed = false;
    await controller!.update();
    if (_closed || active) return;
    if (_waitingRow() != null || session.busy || !session.isOpen) {
      _owed = true; // the next change of the session tries again
      return;
    }
    session.pause();
    session.resume();
    tell(directSaved);
  }

  Future<bool> _serverGone() async {
    try {
      await controller!.keys.api.info();
      return false;
    } on ApiException catch (e) {
      return classify(e) == Failure.unreachable;
    }
  }

  /// Direct mode begins: by itself, or [manual]ly.
  Future<void> start({bool manual = false}) async {
    if (active || _closed || !available) return;
    active = true;
    this.manual = manual;
    _lost?.cancel();
    _taking = true;
    _taken = [...session.outbox]; // before they leave the outbox
    final unsent = session.pause();
    _taken = [...unsent];
    _taking = false;
    composer.setLocal(true);
    _line(_startLine());
    _changed();
    if (!manual) _later();
    // They never left the phone, so nobody else answers them.
    for (final o in unsent) {
      if (_closed) return; // the queue has the rest
      if (active) {
        await send(o.text, const [], from: o);
      } else {
        // The server came back between two of them: the rest is its again.
        _taken.remove(o);
        await session.send(o.text, clientId: o.clientId);
      }
    }
  }

  /// [o] is stored as this conversation's draft. If the screen was left
  /// before that, the queue has taken it over and must not send it as well.
  void _stored(Outgoing o) {
    _taken.remove(o);
    if (_closed) unawaited(queue.remove(o.clientId));
  }

  String _startLine() {
    final web = bot().id.isEmpty || bot().web;
    final missing = session.chatId != null && session.transcript.messages.isEmpty;
    return [
      manual ? 'Direct mode.' : 'Direct mode · the server does not answer.',
      'Messages go to OpenRouter ($model),',
      web ? "with the web but without the bot's files, memory and other tools."
          : "without the web, the bot's files, memory and other tools.",
      if (missing) 'The earlier messages of this chat are not on this phone.',
    ].join(' ');
  }

  void _line(String text) => session.transcript.messages.add(Msg.note(dividerRole, text));

  /// Turns of this chat that the server does not have yet are shown again,
  /// and with them Direct mode, until they are imported.
  Future<bool> _showWaiting(String thread) async {
    final c = controller!;
    final db = await c.sync.database;
    await c.sync.reload();
    _thread = thread;
    final row = _waitingRow();
    if (row == null || _closed || active) return active;
    final convo = _conversation(db, row);
    await _restoreDraft(convo, row);
    final turns = objects(row, 'turns').length;
    if (turns == 0 || _closed || active) return active;
    _convo = convo;
    active = true;
    session.pause();
    composer.setLocal(true);
    final entries = convo.entries;
    final from = entries.length - min<int>(entries.length, 2 * turns);
    session.transcript.loadHistory(entries.sublist(0, from));
    _line(_startLine());
    session.transcript.messages.addAll(entries.sublist(from).map(entryMessage).whereType<Msg>());
    _changed();
    await check();
    return active;
  }

  /// This screen's conversation among those that wait for the server.
  Json? _waitingRow() => controller!.threads
      .where((j) => !needsBot(j) && j['bot'] == session.botId)
      .where((j) => _thread.isNotEmpty ? j['id'] == _thread : session.chatId != null && j['chat'] == session.chatId)
      .firstOrNull;

  /// The app was closed in the middle of an answer: the question goes back
  /// into the message box. It is not asked again by itself, since it may
  /// have been paid for.
  Future<void> _restoreDraft(Conversation convo, Json row) async {
    final draft = obj(row, 'draft');
    if (draft.isEmpty) return;
    final files = await convo.restoreFiles(draft);
    if (_closed) return;
    composer.restore(str(draft, 'prompt'));
    files.forEach(composer.add);
    await convo.dropDraft();
    if (!_closed) tell('The last message was interrupted. Check it before sending it again.');
  }

  Conversation _conversation(DirectDatabase db, Json? row) {
    _thread = row == null ? 'thread:${newClientId()}' : str(row, 'id');
    return Conversation(db, bot(), _thread, row == null ? [] : [...objects(row, 'entries')],
        row == null ? session.chatId ?? '' : str(row, 'chat'), create: create);
  }

  Future<Conversation> _begin() async {
    final c = controller!;
    final db = await c.sync.database;
    await c.sync.reload();
    final row = _waitingRow();
    final convo = _conversation(db, row);
    if (row == null) convo.entries.addAll(await c.sync.history(store, session.botId, session.chatId));
    return convo;
  }

  /// Answers [text] in the open transcript. [stored] is called once the
  /// message is safe on the phone; until then the message box has it, or
  /// for a message [start] took over ([from]) the offline queue. False when
  /// there is no answer; the message is then back in the message box.
  Future<bool> send(String text, List<PickedFile> files, {void Function()? stored, Outgoing? from}) async {
    if (busy || !active) return false;
    if (_blind(files)) {
      tell('Choose a vision model in Direct mode settings to send images.');
      return false;
    }
    busy = true;
    _changed();
    Msg? mine;
    try {
      final convo = _convo ??= await _begin();
      await convo.send(await controller!.keys.key(), model, text, files, (entry) {
        mine = entryMessage(entry);
        session.transcript.messages.add(mine!);
        session.transcript.apply({'type': 'agent_start'});
        if (from != null) _stored(from);
        if (!_closed) stored?.call();
        _changed();
      }, _delta);
      _answered(convo);
      return true;
    } on Object catch (e) {
      // What was not stored is still in the message box, unless it never
      // came from there.
      await _failed(e, mine, text, files, restore: mine != null || from != null);
      if (!_closed) _taken.remove(from);
      return false;
    } finally {
      busy = false;
      _changed();
      if (!manual) unawaited(check());
    }
  }

  bool _blind(List<PickedFile> files) =>
      files.any((f) => f.isImage) && models().where((m) => m.id == 'openrouter/$model').any((m) => !m.vision);

  void _delta(String text) {
    session.transcript.apply({
      'type': 'message_update',
      'assistantMessageEvent': {'type': 'text_delta', 'delta': text},
    });
    _changed();
  }

  void _answered(Conversation convo) {
    final reply = obj(convo.entries.last, 'message');
    session.transcript
      ..apply({
        'type': 'message_end',
        'message': {...reply, if (convo.cancelled) 'stopReason': 'aborted'},
      })
      ..apply({'type': 'agent_settled'});
    unawaited(controller!.reload());
  }

  Future<void> _failed(Object e, Msg? mine, String text, List<PickedFile> files, {required bool restore}) async {
    // The screen is gone: the stored draft comes back with the next one.
    if (_closed) return;
    session.transcript.live = null;
    session.transcript.detach();
    if (mine != null) session.transcript.messages.remove(mine);
    if (restore) {
      composer.restore(text);
      files.forEach(composer.add);
    }
    if (_convo?.cancelled != true) {
      tell(switch (e) {
        FormatException(:final message) when message.isNotEmpty => message,
        RouterRefused(:final message) => message,
        HttpException() || SocketException() || TimeoutException() => 'No complete answer. Check the internet connection.',
        _ => 'No complete answer. Try again.',
      });
    }
    try {
      await _convo?.dropDraft();
    } on Object {
      // It is offered again at the next start; nothing is lost.
    }
  }

  /// Stop: what was written so far stays; without any, the message is back
  /// in the message box.
  void stop() => _convo?.cancel();

  void _later() {
    _probe?.cancel();
    if (active && !manual && !_closed) _probe = Timer(directProbe, () => unawaited(check()));
  }

  /// Is the server back? Then what was said goes there, and so does the
  /// chat. Not during an answer, which would lose its place.
  Future<void> check() async {
    if (!active || manual || busy || _checking || _closed) return;
    _checking = true;
    try {
      if (!await _serverGone()) await _return();
    } finally {
      _checking = false;
      _later();
    }
  }

  /// Imports and goes back to the server. Stays where it is when the
  /// import has to wait (the chat is answering there): the next check
  /// tries again.
  Future<void> _return() async {
    final c = controller!;
    await c.update();
    if (_closed || busy || !active) return;
    final row = _thread.isEmpty ? null : await (await c.sync.database).read(_thread);
    if (_closed || busy || !active) return;
    if (row == null) return _leave();
    if (objects(row, 'turns').isNotEmpty) return;
    final was = session.chatId, chat = str(row, 'chat');
    _leave(chat: chat);
    tell(was == null || was == chat ? directSaved : directSavedNew);
    // What waited for this draft to become a chat belongs to it too.
    if (was == null && queue.forChat(session.botId, '').isNotEmpty) await queue.assignChat(session.botId, chat);
  }

  void _leave({String chat = ''}) {
    active = manual = false;
    _probe?.cancel();
    _lost = null;
    _convo = null;
    if (chat.isNotEmpty) _thread = '';
    composer.setLocal(false);
    session.resume(chat: chat.isEmpty ? null : chat);
    _changed();
  }

  /// The person switches it off. What was said is imported when the server
  /// answers; until then messages wait for it as they did before.
  Future<void> turnOff() async {
    if (!active) return;
    if (busy) return tell('Wait for the answer, or stop it, before turning Direct mode off.');
    if (!await _serverGone()) await _return();
    if (!active || busy || _closed) return;
    final row = _thread.isEmpty ? null : await (await controller!.sync.database).read(_thread);
    if (!active || busy || _closed) return;
    final chat = str(row ?? {}, 'chat');
    final waits = objects(row ?? {}, 'turns').isNotEmpty;
    if (waits && chat.isEmpty) {
      // A draft would stay on the screen beside the chat it becomes.
      manual = false;
      _later();
      return tell('The server does not answer. Direct mode ends when this new chat can be saved there.');
    }
    // By hand, a draft may have been saved as a chat long ago.
    _leave(chat: chat);
    _owed = waits;
    _declined = true;
    _line('Direct mode is off. Messages wait for the server.');
    _changed();
  }

  /// The offline queue made this draft a chat: what was said here is that
  /// chat's as well.
  Future<void> joinChat(String chat) async {
    session.moveTo(chat);
    if (_thread.isNotEmpty) {
      await (await controller!.sync.database).change(_thread, (row) {
        if (row.isEmpty || str(row, 'chat').isNotEmpty) return;
        row['chat'] = chat;
        row['base'] = unknownBase;
      });
    }
    await check();
  }

  void _changed() {
    if (!_closed) notifyListeners();
  }

  @override
  void dispose() {
    _closed = true;
    _lost?.cancel();
    _probe?.cancel();
    session.removeListener(_follow);
    controller?.removeListener(_settingsChanged);
    // The question stays stored and is offered again.
    _convo?.abandon();
    super.dispose();
  }
}
