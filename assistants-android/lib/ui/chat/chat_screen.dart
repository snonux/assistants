import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../direct/banner.dart';
import '../../direct/controller.dart';
import '../../direct/in_chat.dart';
import '../../direct/sync.dart';
import '../../editing/modal.dart' show EditorKeys;
import '../../chat/chat_session.dart';
import '../../chat/composer_controller.dart';
import '../../chat/message_edit.dart';
import '../../chat/messages.dart';
import '../../chat/outbox.dart';
import '../../chat/reader.dart';
import '../../chat/temporary.dart';
import '../../chat/transcript.dart';
import '../../chat/unread.dart';
import '../../chat/view.dart';
import '../../chat/voice_chat.dart';
import '../../models/bot.dart';
import '../../models/catalog.dart';
import '../../models/chat.dart';
import '../../net/api.dart';
import '../../notify/confirm.dart';
import '../../offline/queue.dart';
import '../../platform/pickers.dart';
import '../../platform/screen_privacy.dart';
import '../../platform/share_intake.dart';
import '../../state/providers.dart';
import '../../storage/store.dart';
import '../auth_image.dart';
import '../bot_editor.dart';
import '../format.dart';
import '../memory_screen.dart';
import '../model_picker.dart';
import '../navigation.dart';
import '../queue_banner.dart';
import '../schedules_screen.dart';
import '../vault_screen.dart';
import 'attachment_chips.dart';
import 'branch_tree.dart';
import 'branching.dart';
import 'chat_actions.dart';
import 'chat_commands.dart';
import 'chat_list_drawer.dart';
import 'command_suggestions.dart';
import 'commands.dart';
import 'composer.dart';
import 'confirm_card.dart';
import 'edit_bar.dart';
import 'export_sheet.dart';
import 'extension_dialogs.dart';
import 'kind_switch.dart';
import 'share_link.dart';
import 'status_line.dart';
import 'temporary.dart';
import 'temporary_sheet.dart';
import 'transcript_list.dart';

/// One chat with a bot over the stream; without [chatId] a new draft
/// that becomes a chat when the first message is sent.
class ChatScreen extends ConsumerStatefulWidget {
  const ChatScreen({
    super.key,
    required this.botId,
    this.chatId,
    this.shared,
    this.draftModel,
    this.earlier,
    this.earlierModel = '',
    this.reveal = '',
    this.compose,
    this.forkedFrom = '',
    this.showChats = false,
    this.temporary = false,
    this.expires,
    this.directThread = '',
  });

  /// A conversation of Direct mode that has no chat on the server yet:
  /// shown again until it is imported.
  final String directThread;
  final String botId;
  final String? chatId;

  /// A draft's model, set on the chat when it is created.
  final String? draftModel;

  /// "Start fresh": the conversation this draft replaces, shown above a
  /// divider for this visit only, and the model it was with.
  final Transcript? earlier;
  final String earlierModel;

  /// The history entry of a search hit: shown once the history is there.
  final String reveal;

  /// The message this branch starts with: sent as soon as it opens.
  final Compose? compose;

  /// The chat this one was just branched from, until its own history
  /// says so.
  final String forkedFrom;

  /// Opens with the bot's chat list (the drawer) showing: a tap on a
  /// notification about several chats lands here.
  final bool showChats;

  /// A temporary chat ([chatId] is its id, known to this app alone),
  /// and when it ends as far as is known. Nothing of it is written to
  /// the phone: no draft, no queued message, no read mark.
  final bool temporary;
  final DateTime? expires;

  /// Content shared from another app, put into the composer.
  final SharedContent? shared;

  @override
  ConsumerState<ChatScreen> createState() => _ChatScreenState();
}

class _ChatScreenState extends ConsumerState<ChatScreen> {
  late final ApiClient _api = ref.read(apiProvider)!;
  late final ChatSession session = ChatSession(
      api: _api,
      botId: widget.botId,
      chatId: widget.chatId,
      temporary: widget.temporary,
      expires: widget.expires,
      cache: widget.temporary ? null : ref.read(storeProvider));

  /// The temporary chats in memory, and the window's FLAG_SECURE: held
  /// from the start, since dispose() may not ask for them.
  late final TempChats _temps = ref.read(tempChatsProvider);
  late final ScreenPrivacy _privacy = ref.read(screenPrivacyProvider);
  bool _hidden = false;
  late final ComposerController composer = ComposerController(_api, prepare: ref.read(prepareProvider));

  /// Picking and editing a sent message (chat/message_edit.dart).
  late final MessageEdit edit = MessageEdit(
      session: session,
      composer: composer,
      allowed: () => mounted && _canBranch,
      locate: (m) async => (await locateEntries(_api, session, m))?.question);
  bool _branching = false; // a branch is being made: one at a time

  /// Direct mode in this chat: takes over while the server is away.
  late final DirectInChat direct = DirectInChat(
      controller: ref.read(directProvider),
      session: session,
      composer: composer,
      store: ref.read(storeProvider),
      queue: _queue,
      bot: () => _bot,
      models: () => ref.read(modelsProvider).value ?? const [],
      create: ref.read(openRouterProvider),
      tell: (text) {
        if (mounted) _snack(text);
      });
  StreamSubscription<SessionSignal>? _signals;
  late String _reveal = widget.reveal;
  bool _speech = false;
  bool _listening = false;
  String? _openDialog;

  /// The open chat is being deleted from here ("/clear", the menu, the
  /// drawer's list): its stream's "This chat was deleted." is no news
  /// then, and would only stand in front of the notice with Undo.
  bool _deleting = false;
  late final _marker = ReadMarker(_api, widget.botId);
  late final PendingQueue _queue = ref.read(queueProvider);
  StreamSubscription<(String, String)>? _created;
  bool _wasOpen = false;

  late final Reader _reader = ref.read(readerProvider);
  late final VoiceChat _voice = VoiceChat(session, ref.read(speechProvider), _reader, _canVoiceListen);
  bool _voiceVisible = true;

  /// The chat this one was branched from: the id that was asked about,
  /// and its title (null: it is gone; empty: not known yet).
  String _branchAsked = '';
  String? _branchName = '';

  /// The chats of this chat's tree of branches, itself included, once
  /// the server was asked ([_treeAsked] is the chat it was asked about).
  String _treeAsked = '';
  int _treeSize = 0;

  /// The scheduled task whose run made this chat: the id that was asked
  /// about, and the task's name (empty: not known, or the task is gone).
  String _scheduleAsked = '';
  String _scheduleName = '';

  final _scaffold = GlobalKey<ScaffoldState>();

  /// Tells the person about a question of the browser while the app is
  /// not in front, and the lists that this chat waits (confirm_notify.dart).
  late final ConfirmNotes _confirmNotes = ref.read(confirmNotesProvider);

  /// What the chat list searches for when it opens (`/search words`).
  String _drawerQuery = '';

  /// The client_ids this screen keeps in the offline queue while they
  /// are on their way ([_holdSending]).
  var _held = <String, bool>{};

  @override
  void initState() {
    super.initState();
    session.draftModel = widget.draftModel;
    if (!session.temporary) {
      final direct = ref.read(directProvider);
      session.archive = (chat, entries) async {
        if (direct == null || !direct.keys.enabled) return;
        try {
          final db = await direct.sync.database;
          await db.save(historyId(widget.botId, chat), {'entries': entries});
        } on Object {
          // The standard cache remains available.
        }
      };
    }
    session.addListener(_rebuild);
    // The browser's questions, on a server that has them (level 6).
    // The server may say so only after the stream opened: then the
    // list route is asked once it has.
    session.confirms = ref.read(level6Provider);
    ref.listenManual(level6Provider, (_, now) {
      session.confirms = now;
      if (now) unawaited(session.loadConfirmations());
    });
    composer.addListener(_rebuild);
    composer.text.addListener(_rebuild);
    edit.addListener(_rebuildOnly);
    _signals = session.signals.listen(_signal);
    session.start();
    _initTemporary();
    // A temporary chat's unsent text is never stored.
    if (!widget.temporary) _restoreDraft();
    _fillShared(widget.shared);
    _fillCompose(widget.compose);
    _reader; // held from the start: dispose() may not ask for it
    _voice.addListener(_rebuildOnly);
    _queue.addListener(_rebuildOnly);
    // A temporary chat has no queue: its session fails what cannot go out.
    if (!widget.temporary) {
      // Chat creation can fail after leaving the screen and clearing the queue.
      final generation = _queue.generation;
      session.onStranded = (messages) {
        if (_queue.generation == generation) _stranded(messages);
      };
    }
    _created = _queue.created.stream.listen(_draftCreated);
    direct.addListener(_rebuild);
    direct.addListener(_holdSending);
    unawaited(direct.open(thread: widget.directThread));
    HardwareKeyboard.instance.addHandler(_escape);
    unawaited(ref.read(speechProvider).available().then((ok) {
      if (mounted) setState(() => _speech = ok);
    }));
    // Back in the foreground: Android may have cut the socket meanwhile.
    ref.listenManual(foregroundProvider, (_, now) {
      if (now) session.reconnectNow();
      if (now) unawaited(direct.check());
      if (!now) _voice.stop();
      if (now) _sessionChanged();
      // Looking at the chat again: the card is the notice now.
      if (now) unawaited(_confirmNotes.seen(widget.botId));
      // Leaving with a question on the card: it runs out in two
      // minutes, so the notification says that it waits.
      if (!now && session.confirmations.isNotEmpty) _confirmArrived();
    });
    // The server may say only now that it knows read marks.
    ref.listenManual(level2Provider, (_, _) => _sessionChanged());
    session.onChatCreated = (chat) {
      if (mounted) unawaited(_queue.bindHeld(widget.botId, chat));
    };
    if (widget.showChats) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _scaffold.currentState?.openEndDrawer());
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _voiceVisible = ModalRoute.isCurrentOf(context) ?? true;
    if (!_voiceVisible && _voice.active) scheduleMicrotask(_voice.stop);
  }

  /// A temporary chat: its files are uploaded for it alone (`?chat=`),
  /// and the window is hidden from screenshots and the app switcher
  /// while it is on screen, unless the setting says otherwise.
  void _initTemporary() {
    _temps; // held from the start
    if (!widget.temporary) return;
    composer.uploadChat = widget.chatId ?? '';
    composer.onRefused = _tempGone;
    if (!ref.read(hideTemporaryProvider)) return;
    _hidden = true;
    unawaited(_privacy.acquire());
  }

  /// The server's 404 on any route of a temporary chat is its end: true when [e]
  /// was that, and the screen now shows the end.
  bool _tempGone(ApiException e) {
    // By its code also where this screen did not know the chat to be
    // a temporary one.
    if (e.temporaryEnded) session.temporary = true;
    if (!session.temporary || !e.gone) return false;
    session.end(e.message);
    return true;
  }

  /// The list of open temporary chats follows this one: its end as the
  /// stream reports it, and its removal once it has ended. A saved chat
  /// is noted as the one "Saved" comes back to.
  void _followTemporary() {
    final chat = session.chatId;
    if (chat == null) return;
    if (!session.temporary) {
      _temps.saved[widget.botId] = chat;
      return;
    }
    session.ended == null ? _temps.keep(widget.botId, chat, session.expires) : _temps.forget(chat);
  }

  /// "End now" of the banner, after a question: the chat is deleted on
  /// the server (no trash for it) and the screen shows its end.
  Future<void> _endNow() async {
    if (!await confirmEndNow(context) || !mounted) return;
    if (await _deleteTemporary()) session.end();
  }

  /// Deletes the temporary chat; true when it is gone (also when it
  /// already was). Anything else is shown and leaves it open.
  Future<bool> _deleteTemporary() async {
    try {
      await _api.deleteChat(widget.botId, session.chatId!);
    } on ApiException catch (e) {
      if (e.gone) return true;
      if (mounted) _snack(errorText(e));
      return false;
    }
    _temps.forget(session.chatId!);
    return true;
  }

  /// Back out of a temporary chat that lives: end it, or keep it open
  /// (reachable from the bot's chat drawer while the app runs).
  Future<void> _leaveTemporary() async {
    final end = await askEndOnLeave(context);
    if (end == null || !mounted) return;
    if (end && !await _deleteTemporary()) return;
    if (mounted) Navigator.of(context).pop();
  }

  /// "/clear" in a temporary chat: it is deleted and a new temporary
  /// chat opens. Nothing can be restored, so no Undo is offered.
  Future<void> _clearTemporary() async {
    if (!await _deleteTemporary() || !mounted) return;
    await openTemporaryChat(context, ref, widget.botId, replace: true);
    // No new one (the server's sentence was shown): this one has ended.
    if (mounted) session.end();
  }

  void _newTemporary() => unawaited(openTemporaryChat(context, ref, widget.botId,
      replace: true, current: session.temporary && session.ended == null ? session.chatId : null));

  /// "Temporary" of the switch, and /temp: the bot's temporary chat that
  /// is open, the newest, or a new one. The server is asked whether it
  /// still is: its time may have been up meanwhile.
  Future<void> _toTemporary() async {
    if (session.temporary && session.ended == null) return _snack('This is a temporary chat already.');
    final open = _temps.of(widget.botId).lastOrNull;
    if (open != null) {
      try {
        _temps.reconcile({for (final c in (await _api.temporaryChats()).chats) c.id});
      } on ApiException {
        // Opening it says what is wrong.
      }
      if (!mounted) return;
      if (_temps.has(open.id)) return _openTemporary(open);
    }
    _newTemporary();
  }

  /// "Saved" of the switch, and /saved: the saved chat of this bot that
  /// was open before, or a new one when there was none or it is gone.
  /// The temporary chat is not ended by leaving it, and that is said.
  Future<void> _toSaved() async {
    if (!session.temporary) return _snack('This chat is saved already.');
    final messenger = ScaffoldMessenger.of(context);
    var chat = _temps.saved[widget.botId];
    if (chat != null) {
      try {
        if ((await _api.chatInfo(widget.botId, chat)).temporary) chat = null;
      } on ApiException catch (e) {
        if (e.kind == ApiFailure.notFound) chat = null;
      }
    }
    if (!mounted) return;
    if (session.ended == null) messenger.showSnackBar(const SnackBar(content: Text(temporaryLeft)));
    openChat(context, widget.botId, chatId: chat, replace: true);
  }

  /// The tree of this chat's branches; a tap opens one.
  Future<void> _showBranches() async {
    final chat = session.chatId;
    if (session.temporary) return _snack(noBranchesTemporary);
    if (chat == null) return _snack(noBranchesDraft);
    final List<TreeChat> tree;
    try {
      tree = await _api.tree(widget.botId, chat);
    } on ApiException catch (e) {
      return _snack(errorText(e));
    }
    if (!mounted) return;
    if (tree.length < 2) return _snack(noBranches);
    final chosen = await showBranchTree(context, tree, chat);
    if (chosen != null && mounted) _openOther(chosen, drawer: false);
  }

  /// "Open" on a row of the open temporary chats (the drawer's list).
  void _openTemporary(TempChat c) {
    if (c.id == session.chatId) return Navigator.of(context).pop();
    unawaited(Navigator.of(context).pushReplacement(MaterialPageRoute<void>(
        builder: (_) => ChatScreen(botId: c.bot, chatId: c.id, temporary: true, expires: c.expires))));
  }

  /// What a branch starts with goes straight out (its files are on the
  /// server: attached by id).
  void _fillCompose(Compose? c) {
    if (c != null) unawaited(session.send(c.text, attachments: c.attachments));
  }

  /// Esc on a hardware keyboard silences the reader, before the message
  /// box sees the key (where it would leave insert mode), and leaves an
  /// edit. With Vi or Helix keys an edit is left with the bar's button:
  /// there Esc is the way to normal mode.
  bool _escape(KeyEvent event) {
    if (event is! KeyDownEvent || event.logicalKey != LogicalKeyboardKey.escape) return false;
    if (_voice.active) {
      _voice.stop();
      return true;
    }
    if (_reader.speaking != null) {
      _reader.stop();
      return true;
    }
    final keys = ref.read(editorKeysProvider) != EditorKeys.standard;
    return (edit.picking || !keys) && (ModalRoute.of(context)?.isCurrent ?? true) && edit.end();
  }

  /// After every change of the chat: what does not draw. The newest
  /// answer is marked read while the chat is on screen, a live answer
  /// is read aloud when that is switched on, and a branched chat asks
  /// for the name of the chat it came from.
  void _sessionChanged() {
    if (!mounted) return;
    // The stream connected: the server is there, so the queue goes out.
    if (session.isOpen && !_wasOpen && _queue.waiting > 0) unawaited(ref.read(queueRunnerProvider).tryNow());
    _wasOpen = session.isOpen;
    _followTemporary();
    _followConfirmations();
    _holdSending();
    _markRead();
    if (_voice.active) {
      _voice.sync();
    } else {
      _readLive();
    }
    _askBranch();
    _askTree();
    _askSchedule();
  }

  /// The lists' "waiting for you" follows what this chat's browser
  /// asks, and a notification that stood for a question goes with it.
  void _followConfirmations() {
    final chat = session.chatId;
    if (chat == null) return;
    _confirmNotes.follow(widget.botId, chat, waiting: session.confirmations.isNotEmpty);
  }

  /// A question arrived, or the app is left while one waits. In front,
  /// the card above the message box is the notice; behind another app,
  /// a notification is. Never for a temporary chat: nothing of it goes
  /// into a notification.
  void _confirmArrived() {
    final chat = session.chatId;
    if (chat == null || session.temporary || ref.read(foregroundProvider)) return;
    unawaited(_confirmNotes.announce(_bot, chat, session.confirmations.first,
        showText: ref.read(notifySettingsProvider).showText));
  }

  /// A message that is still "Sending…" is also kept in the offline
  /// queue until the server has acknowledged it, so that killing the
  /// app in that moment cannot lose it: the next start finds it there
  /// and sends it again under the same client_id, which the server
  /// takes only once. Here the outbox is compared with what is held:
  /// new ones are stored, acknowledged (or refused) ones are let go. So
  /// are those Direct mode took over, once it has stored them itself.
  void _holdSending() {
    // Not a temporary chat's: its prompts are never written to the phone.
    if (!mounted || session.temporary) return;
    final sending = {
      for (final o in [...session.outbox, ...direct.taken])
        if (o.state == SendState.sending) o.clientId: o,
    };
    for (final id in _held.keys.toSet().difference(sending.keys.toSet())) {
      unawaited(_queue.release(id));
    }
    // Once more when it is written: the copy then names the server.
    for (final o in sending.values.where((o) => _held[o.clientId] != o.transmitted)) {
      unawaited(_queue.hold(
        id: o.clientId,
        source: _api.endpoint.base.toString(),
        transmitted: o.transmitted,
        bot: widget.botId,
        chat: session.chatId ?? '',
        text: o.text,
        followUp: o.followUp,
        attachments: o.attachments.map(QueuedFile.uploaded).toList(),
        model: session.draftModel ?? '',
        thinking: session.draftThinking ?? '',
      ));
    }
    _held = {for (final o in sending.values) o.clientId: o.transmitted};
  }

  /// "From the scheduled task Morning news": the task's name, asked
  /// once. A task that is gone leaves the line without a name.
  void _askSchedule() {
    final id = session.scheduledBy;
    // The chat carries the title itself (`scheduled_title`): no need to ask.
    if (session.scheduledTitle.isNotEmpty) return;
    if (id.isEmpty || id == _scheduleAsked || !ref.read(level3Provider)) return;
    _scheduleAsked = id;
    unawaited(_api.schedules(widget.botId).then<void>((list) {
      final name = list.schedules.where((s) => s.id == id).firstOrNull?.name ?? '';
      if (mounted && name.isNotEmpty) setState(() => _scheduleName = name);
    }, onError: (Object _) {}));
  }

  void _markRead() {
    final chat = session.chatId;
    // A temporary chat is never unread, and no notification stands for it.
    if (session.temporary) return;
    if (chat == null || !session.isOpen || !ref.read(level2Provider) || !ref.read(foregroundProvider)) return;
    final answers = session.transcript.messages.where((m) => m.role == 'assistant').length;
    // Read here: its notification, if there is one, has done its work.
    unawaited(ref.read(answerNotifierProvider).chatRead(widget.botId, chat));
    unawaited(_marker.seen(chat, answers).then((told) {
      // The bot list's count follows.
      if (told && mounted) unawaited(ref.read(botsProvider.notifier).refresh());
    }));
  }

  /// "Read answers aloud": the answer in flight, sentence by sentence.
  /// The live flag going out says that its last sentence is complete.
  Object? _liveKey;
  void _readLive() {
    if (!ref.read(readSettingsProvider).auto || !(ref.read(ttsAvailableProvider).value ?? false)) return;
    final items = buildView(session.transcript);
    final last = items.isEmpty ? null : items.last;
    final key = answerKey(items.length - 1);
    if (last is AnswerView && last.live) {
      _liveKey = key;
      _reader.feed(key, last.text, done: false);
    } else if (last is AnswerView && _liveKey == key) {
      _liveKey = null;
      _reader.feed(key, last.text, done: true);
    }
  }

  String get _forkedFrom => session.forkedFrom.isNotEmpty ? session.forkedFrom : widget.forkedFrom;

  /// The title of the chat this one was branched from; a chat that is
  /// gone gets a line without a link.
  void _askBranch() {
    final from = _forkedFrom;
    if (from.isEmpty || from == _branchAsked) return;
    _branchAsked = from;
    unawaited(_api.chatInfo(widget.botId, from).then<void>((info) {
      if (mounted) setState(() => _branchName = info.title);
    }, onError: (Object e) {
      if (mounted && e is ApiException && e.kind == ApiFailure.notFound) setState(() => _branchName = null);
    }));
  }

  /// Whether this chat belongs to a tree of branches: asked once, when
  /// its history is there. No answer, no button: the menu has the tree
  /// all the same.
  void _askTree() {
    final chat = session.chatId;
    if (chat == null || chat == _treeAsked || session.temporary || !session.isOpen) return;
    if (ref.read(infoProvider).value?.branchTree != true) return;
    _treeAsked = chat;
    unawaited(_api.tree(widget.botId, chat).then<void>((tree) {
      if (mounted) setState(() => _treeSize = tree.length);
    }, onError: (Object _) {}));
  }

  /// Where this chat's unsent text is kept: per chat, and per bot for a
  /// chat not created yet (the web UI's keys).
  String get _draftKey => 'draft:${session.chatId ?? 'new:${widget.botId}'}';

  /// Held from the start: dispose() may not ask for it.
  late final _store = ref.read(storeProvider);

  /// What was typed here and not sent comes back, also after the app
  /// was closed; from then on every change is stored.
  void _restoreDraft() {
    final store = _store;
    var key = _draftKey;
    composer.text.text = store.draft(key);
    composer.text.addListener(() {
      // The first message turns a draft into a chat: what is typed from
      // then on is that chat's, and nothing stays behind for the next
      // new chat.
      if (key != _draftKey) unawaited(store.setDraft(key, ''));
      key = _draftKey;
      unawaited(store.setDraft(key, composer.draftText)); // an edit is no draft
    });
  }

  /// What another app shared, behind an unsent draft of this chat: it
  /// used to replace the draft, which was lost. A very long text becomes
  /// a file, as when it is pasted.
  void _fillShared(SharedContent? shared) {
    if (shared == null) return;
    final draft = composer.text.text.trimRight();
    if (shared.text.length > longPaste) {
      composer.addPasted(shared.text);
    } else if (shared.text.isNotEmpty) {
      composer.text.text = draft.isEmpty ? shared.text : '$draft\n\n${shared.text}';
    }
    for (final f in shared.files) {
      composer.add(f);
    }
  }

  @override
  void dispose() {
    HardwareKeyboard.instance.removeHandler(_escape);
    _queue.removeListener(_rebuildOnly);
    unawaited(_created?.cancel());
    // What is still on its way when the chat is left is the queue's from
    // here on: the session and its connection end with this screen.
    unawaited(_queue.adopt(ids: _held.keys.toSet()));
    // Leaving the chat ends the reading. After this frame: the reader's
    // listeners are being torn down with it.
    final reader = _reader;
    _voice.removeListener(_rebuildOnly);
    _voice.dispose();
    if (_listening) {
      _listening = false;
      unawaited(_voice.input.cancel());
    }
    scheduleMicrotask(reader.stop);
    direct.dispose(); // before the session and the composer it works on
    if (_hidden) unawaited(_privacy.release());
    unawaited(_signals?.cancel());
    // The upload will go to the queue. Leave only what was typed after
    // Send in the draft, before another screen can open it.
    final sending = _uploading;
    if (sending != null && !session.temporary && _queue.generation == sending.generation) {
      composer.removeListener(_rebuild);
      composer.text.removeListener(_rebuild);
      composer.sent(sending.box);
    }
    final words = edit.leftOver;
    if (words != null) unawaited(_store.setDraft(_draftKey, words));
    edit.dispose();
    session.dispose();
    composer.dispose();
    super.dispose();
  }

  void _rebuild() {
    if (mounted) setState(() {});
    _sessionChanged();
  }

  void _rebuildOnly() {
    if (mounted) setState(() {});
  }

  // ---- The offline queue (lib/offline) -----------------------------------

  /// This chat's messages that wait for the server.
  List<PendingMessage> get _pending => _queue.forChat(widget.botId, session.chatId ?? '');

  /// The session could not get these out (no server): they wait in the
  /// queue from now on, under their client_ids: one that was written to
  /// a connection may have arrived, and the server takes an id only once.
  void _stranded(List<Outgoing> stranded) {
    for (final o in stranded) {
      unawaited(_queue.add(
        id: o.clientId,
        source: _api.endpoint.base.toString(),
        transmitted: o.transmitted,
        bot: widget.botId,
        chat: session.chatId ?? '',
        text: o.text,
        followUp: o.followUp,
        attachments: o.attachments.map(QueuedFile.uploaded).toList(),
        model: session.draftModel ?? '',
        thinking: session.draftThinking ?? '',
      ));
    }
    _queue.setUnreachable(true);
  }

  /// The queue created the chat this draft's messages were waiting for:
  /// the screen becomes that chat.
  void _draftCreated((String, String) created) {
    final (bot, chat) = created;
    if (!mounted || bot != widget.botId || session.chatId != null) return;
    // What is said in Direct mode here goes on in that chat.
    if (direct.active) return unawaited(direct.joinChat(chat));
    // Something may be on top when a queued draft arrives.
    final route = ModalRoute.of(context);
    if (route != null && !route.isCurrent) {
      Navigator.of(context).replace(
        oldRoute: route,
        newRoute: MaterialPageRoute<void>(builder: (_) => ChatScreen(botId: bot, chatId: chat)),
      );
      return;
    }
    openChat(context, bot, chatId: chat, replace: true);
  }

  /// Whether a message typed now goes to the queue instead of the
  /// stream: earlier ones of this chat wait there (the order holds), or
  /// the chat's connection is down.
  bool get _offline =>
      !session.temporary &&
      !direct.active &&
      (_pending.isNotEmpty ||
          session.link == LinkState.reconnecting ||
          (session.chatId == null && _queue.unreachable && !_queue.isEmpty));

  /// The message waits on the screen: for the link, should this be a
  /// blip, or for Direct mode, which begins if it is none. In the queue it
  /// would be the server's alone.
  bool get _standsBy => direct.standsBy && _pending.isEmpty;

  /// A message in Direct mode. The message box is emptied once it is
  /// stored on the phone, and gets it back when no answer comes.
  Future<void> _sendDirect(String text, BoxContent box) async {
    if (direct.busy) return _snack('Wait for the answer, or stop it.');
    if (await composer.uploads(box.files) == null) return _snack('Check the attachments.');
    if (!mounted) return;
    final files = composer.directFiles(box.files);
    if (files == null) return _snack('An attachment is only on the server. Remove it, or turn Direct mode off.');
    await direct.send(text, files, stored: () => composer.sent(box));
  }

  /// "Direct mode" of the menu and its mark in the bar.
  Future<void> _toggleDirect() async {
    if (direct.active) return direct.turnOff();
    if (!direct.available) return openDirectSettings(context);
    if (session.busy) return _snack('Wait for the answer, or stop it, before switching to Direct mode.');
    await direct.start(manual: true);
  }

  Future<void> _enqueue(String text, bool followUp, BoxContent box) async {
    composer.sent(box);
    await _queueMessage(text, followUp, box);
    _queue.setUnreachable(true);
  }

  /// A completed upload can outlive the screen even with a healthy link.
  Future<void> _queueMessage(String text, bool followUp, BoxContent box) async {
    await _queue.add(
      source: _api.endpoint.base.toString(),
      bot: session.botId,
      chat: session.chatId ?? '',
      text: text,
      followUp: followUp,
      attachments: composer.forQueue(box.files),
      model: session.draftModel ?? '',
      thinking: session.draftThinking ?? '',
    );
  }

  /// The buttons under a waiting message.
  Future<void> _pendingAction(String action, PendingMessage m) async {
    switch (action) {
      case 'retry':
        await _queue.retry(m.id);
        await ref.read(queueRunnerProvider).tryNow();
      case 'delete':
        await _queue.remove(m.id);
      case 'edit':
        // Back into the composer, files and all; then it is no longer queued.
        for (final f in m.files) {
          if (f.uploaded != null) {
            composer.addUploaded(f.uploaded!);
          } else {
            try {
              composer.add(PickedFile(f.name, await _queue.files.read(f.path), f.mime));
            } on Exception {
              _snack('${f.name} is no longer on the phone.');
            }
          }
        }
        composer.restore(m.text);
        await _queue.remove(m.id);
    }
  }

  Bot get _bot => botById(ref.read(botsProvider).value, widget.botId) ?? Bot(id: widget.botId, name: 'Assistant');

  String get _modelId {
    final live = session.transcript.model;
    return live.isNotEmpty ? live : session.draftModel ?? _bot.model;
  }

  void _snack(String text) => ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

  void _signal(SessionSignal s) {
    if (!mounted) return;
    switch (s) {
      case RestoreText(:final text, :final attachments):
        attachments.forEach(composer.addUploaded);
        if (text.isNotEmpty) composer.restore(text);
      case ConfirmArrived():
        _confirmArrived();
      case RunStartedIn(:final chat):
        // Only from the front: a screen over this one (settings, a file)
        // must not be the one that is replaced.
        if (ModalRoute.of(context)?.isCurrent ?? false) openChat(context, widget.botId, chatId: chat, replace: true);
      case ChatGone(:final message):
        // A temporary chat's end is on the screen itself.
        // Nor is a deletion asked for on this screen news to it.
        if (!session.temporary && !_deleting) _snack(message);
      case ShowEffect(:final effect):
        _effect(effect);
    }
  }

  void _effect(Effect e) {
    switch (e) {
      case Notice(:final message):
        if (message.isNotEmpty) _snack(message);
      case DialogRequest():
        unawaited(_dialog(e));
      case DialogClosed(:final id):
        if (_openDialog == id) {
          _openDialog = null;
          Navigator.of(context, rootNavigator: true).pop();
        }
      default:
        break;
    }
  }

  Future<void> _dialog(DialogRequest r) async {
    _openDialog = r.id;
    final answer = await showExtensionDialog(context, r);
    if (_openDialog == r.id) _openDialog = null;
    if (answer == null) return; // answered elsewhere
    session.answerDialog(r.id, value: answer.value, confirmed: answer.confirmed, cancelled: answer.cancelled);
  }

  /// A message waits for its uploads: a second tap on Send is the same one.
  ({BoxContent box, int generation})? _uploading;

  /// Sends the composer's content, after its uploads; [command] goes in
  /// front ("/nutrition" for the calories quick action). [followUp]: it
  /// waits for the end of the answer in flight.
  Future<void> _send({String command = '', bool followUp = false}) async {
    _voice.stop();
    final typed = composer.text.text.trim();
    // A command of the app (commands.dart) is run here and never sent:
    // /new, /theme, /tasks … With a value, /model and /effort are the
    // server's to set, and go on as a message.
    final own = command.isEmpty ? parseAppCommand(typed) : null;
    if (own != null && runAppCommand(context, ref, _commandHost, own.command, own.arg)) {
      // Not composer.clear(): attachments stay for the message to come.
      if (composer.text.text.trim() == typed) composer.text.clear();
      return;
    }
    final text = command.isEmpty ? typed : '$command $typed'.trim();
    if (text.isEmpty && composer.attachments.isEmpty) return;
    _reader.stop(); // the reader gives way to the next question
    if (edit.editing) return _sendEdit(text);
    // Before the other ways out: the message in the box is on its way.
    if (_uploading != null) return _snack('It is sent as soon as its attachments are uploaded.');
    final box = composer.content;
    if (direct.active) return _sendDirect(text, box);
    if (_offline && !_standsBy) return _enqueue(text, followUp, box);
    await _sendUploaded(text, followUp, box);
  }

  /// The rest of [_send], once the uploads of [box] have ended: they decide
  /// who gets the message. The box may hold the next one by then.
  Future<void> _sendUploaded(String text, bool followUp, BoxContent box) async {
    final bots = ref.read(botsProvider.notifier);
    final generation = _queue.generation;
    _uploading = (box: box, generation: generation);
    final List<Attachment>? attachments;
    try {
      attachments = await composer.uploads(box.files);
      // Direct mode can take over while the upload hangs.
      if (mounted && attachments == null && composer.stranded && _standsBy) await direct.start();
    } finally {
      _uploading = null;
    }
    if (_queue.generation != generation) return;
    if (!mounted) {
      if (!session.temporary) await _queueMessage(text, followUp, box);
      return;
    }
    if (direct.active) return _sendDirect(text, box);
    // No server for the upload: the message waits, with its files.
    // Not a temporary chat's: it has no queue, and its files stay off the phone.
    if (attachments == null && composer.stranded && session.temporary) return _snack(temporaryNotQueued);
    if (attachments == null && composer.stranded) return _enqueue(text, followUp, box);
    if (attachments == null) return _snack('An attachment did not upload. Retry or remove it.');
    composer.sent(box);
    await session.send(text, attachments: attachments, followUp: followUp);
    unawaited(bots.refresh());
  }

  /// Sends the changed message in a branch that ends before the original.
  /// The box keeps it until the branch is there: where that fails (the
  /// chat is answering, no server) nothing that was written is lost.
  Future<void> _sendEdit(String text) async {
    if (_branching) return;
    _branching = true;
    try {
      final attachments = await composer.uploads();
      final message = edit.current;
      if (!mounted || !edit.editing || message == null) return;
      if (attachments == null) return _snack('An attachment did not upload. Retry or remove it.');
      await branchAt(context, ref, session, message,
          entry: edit.entry, edited: Compose(text, attachments), onBranched: edit.end);
    } finally {
      _branching = false;
    }
  }

  /// What the app's commands need of this chat (chat_commands.dart).
  ChatCommandHost get _commandHost => ChatCommandHost(
        bot: _bot,
        // In place of the line of the command before: two in a row
        // must not wait for each other.
        say: (text) {
          ScaffoldMessenger.of(context).hideCurrentSnackBar();
          _snack(text);
        },
        fill: (text) => composer.text.value =
            TextEditingValue(text: text, selection: TextSelection.collapsed(offset: text.length)),
        newChat: _newChat,
        temporary: () => unawaited(_toTemporary()),
        saved: () => unawaited(_toSaved()),
        branches: () => unawaited(_showBranches()),
        clear: () => unawaited(_clear()),
        pickModel: () => unawaited(_pickModel()),
        pickThinking: () => unawaited(_pickThinking()),
        rename: (name) => unawaited(_rename(name)),
        search: _openChats,
        export: _exportChat,
        share: () => _canShare ? _shareChat() : _snack(_nothingYet('share')),
        temps: () => unawaited(_showTemporary()),
      );

  /// Why a chat cannot be exported, shared or renamed yet.
  String _nothingYet(String what) => session.temporary
      ? 'A temporary chat is not kept: there is nothing to $what.'
      : 'This chat has no messages yet: there is nothing to $what.';

  void _exportChat({bool html = false}) {
    if (session.chatId == null) return _snack(_nothingYet('export'));
    unawaited(showExportSheet(context, ref, bot: widget.botId, chat: session.chatId!, html: html, onError: _tempGone));
  }

  /// `/search [words]` and `/sidebar`: the drawer of this bot's chats,
  /// its search already looking for [words].
  void _openChats(String words) {
    setState(() => _drawerQuery = words);
    _scaffold.currentState?.openEndDrawer();
  }

  /// `/rename [name]`: another name for this chat; without one, asked.
  Future<void> _rename(String name) async {
    final chat = session.chatId;
    if (chat == null) return _snack(_nothingYet('rename'));
    var to = name.trim();
    if (to.isEmpty) to = (await askChatName(context, session.transcript.name))?.trim() ?? '';
    if (to.isEmpty || !mounted) return;
    try {
      await _api.renameChat(widget.botId, chat, to);
      _snack('Renamed to "$to".');
    } on ApiException catch (e) {
      if (!_tempGone(e)) _snack(e.message);
    }
  }

  /// `/temps`: the temporary chats that are open, to go back to one.
  Future<void> _showTemporary() async {
    final chosen = await showTemporaryChats(context, current: session.temporary ? session.chatId : null);
    final chat = chosen?.chat;
    if (chat != null && mounted) _openTemporary(TempChat(chat.bot, chat.id, chat.expires));
  }

  void _resend(Msg m) {
    if (!direct.active) return unawaited(session.send(m.shownText, attachments: m.attachments));
    if (m.attachments.isNotEmpty) return _snack('Its files are only on the server.');
    if (direct.busy) return _snack('Wait for the answer, or stop it.');
    unawaited(direct.send(m.shownText, const [], stored: () {}));
  }

  void _stop() {
    _voice.stop();
    _reader.stop();
    direct.active ? direct.stop() : session.abort();
  }

  /// Branching needs a chat on a server that can (level 2), and one
  /// that is kept: a branch of a temporary chat would be a kept chat,
  /// which the server refuses (409 `temporary`).
  bool get _canBranch => session.chatId != null && !direct.active && ref.read(level2Provider) && !session.temporary;

  /// Share links are on, for a chat that is kept (a share is a copy
  /// that is kept: 409 `temporary` otherwise).
  bool get _canShare => session.chatId != null && ref.read(sharesProvider) && !session.temporary;

  Future<void> _deleteMessage(List<String> entries) async {
    final chat = session.chatId;
    if (chat == null || session.temporary || session.busy) return;
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Delete message?'),
        content: const Text('Remove this message and its tool results from this chat on both servers. Other replies and shared copies stay.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
          TextButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('Delete')),
        ],
      ),
    );
    if (!mounted || ok != true || chat != session.chatId) return;
    try {
      await _api.deleteMessages(widget.botId, chat, entries);
    } catch (e) {
      if (mounted) _snack(errorText(e));
    }
  }

  MessageHandlers get _handlers => MessageHandlers(
        onRetry: _resend,
        onDelete: session.temporary || session.busy || !session.isOpen ? null : _deleteMessage,
        subject: session.transcript.name,
        onEdit: _canBranch ? edit.begin : null,
        onAskAgain: _canBranch ? (m) => unawaited(branchAt(context, ref, session, m)) : null,
        onShareLink: _canShare ? _shareAnswer : null,
      );

  String get _shareTitle => session.transcript.name.isNotEmpty ? session.transcript.name : _bot.name;

  /// "Share as link…" on an answer: it and its question.
  void _shareAnswer(Msg question) => unawaited(showShareLinkSheet(
        context,
        bot: widget.botId,
        chat: session.chatId!,
        title: _shareTitle,
        entries: () async {
          final found = await locateEntries(_api, session, question);
          return found == null || found.answer.isEmpty ? null : [found.question, ...found.answer];
        },
      ));

  void _shareChat() =>
      unawaited(showShareLinkSheet(context, bot: widget.botId, chat: session.chatId!, title: _shareTitle));

  void _newChat() => openChat(context, widget.botId, replace: true);

  /// "/clear" and "Clear conversation": the chat goes to the server's
  /// trash and a new draft takes its place, so the bot starts with a
  /// fresh context (its memory stays). Undo restores the chat and opens
  /// it again. A draft has nothing on the server to clear: it only
  /// drops, without a word, what "Start fresh" kept on screen.
  Future<void> _clear() async {
    final chat = session.chatId;
    if (chat == null) return widget.earlier == null ? null : _newChat();
    if (session.temporary) return _clearTemporary();
    final api = _api, bot = widget.botId;
    final messenger = ScaffoldMessenger.of(context);
    final nav = Navigator.of(context);
    final store = ref.read(storeProvider);
    _deleting = true;
    try {
      await api.deleteChat(bot, chat);
    } on ApiException catch (e) {
      _deleting = false;
      if (mounted) _snack(errorText(e));
      return;
    }
    // The cleared chat must not come back from the offline cache.
    unawaited(ref.read(storeProvider).dropCachedChat(bot, chat));
    if (!mounted) return;
    unawaited(ref.read(botsProvider.notifier).refresh());
    _newChat();
    messenger.showSnackBar(SnackBar(
      content: const Text('Conversation cleared'),
      duration: clearUndoWindow,
      // Flutter keeps a SnackBar with an action until it is answered
      // unless told otherwise: the notice is to leave by itself.
      persist: false,
      action: SnackBarAction(label: 'Undo', onPressed: () => unawaited(_unclear(api, nav, messenger, bot, chat, store))),
    ));
  }

  /// Opens another chat of the bot; [entry] is a search hit's message,
  /// which the chat scrolls to (in this chat too).
  void _openOther(String chatId, {String entry = '', bool drawer = true}) {
    if (chatId != session.chatId) {
      return openChat(context, widget.botId, chatId: chatId, replace: true, reveal: entry);
    }
    if (drawer) Navigator.of(context).pop();
    // A new value even for the same hit again, so the list asks again.
    if (entry.isNotEmpty) setState(() => _reveal = _reveal == entry ? '$entry ' : entry);
  }

  /// The chat's thinking level: its own once one was chosen, else the
  /// one picked in the draft, else the bot's.
  String get _thinking {
    final own = session.transcript.thinking;
    return own.isNotEmpty ? own : session.draftThinking ?? _bot.thinking;
  }

  /// "Thinking level" of the menu. A draft keeps the choice for the chat
  /// it becomes. In a chat the server is asked; its thinking_changed
  /// then writes the note, here as on every other device.
  Future<void> _pickThinking() async {
    final level = await pickThinking(context, current: _thinking);
    if (level == null || !mounted || level == _thinking) return;
    final chat = session.chatId;
    if (chat == null) return setState(() => session.draftThinking = level);
    try {
      await _api.setChatThinking(widget.botId, chat, level);
    } on ApiException catch (e) {
      if (_tempGone(e)) return;
      _snack(e.kind == ApiFailure.busy ? 'The chat is answering. Change the thinking level when it is done.' : e.message);
    }
  }

  Future<void> _pickModel() async {
    final m = await pickModel(context, current: _modelId);
    if (m != null) await _setModel(m);
  }

  /// Another model for this chat. With messages in it the user chooses:
  /// continue (the new model reads the conversation) or start fresh (a
  /// new chat with that model, the old one shown above it).
  Future<void> _setModel(ModelInfo m) async {
    final chat = session.chatId;
    if (chat == null) {
      setState(() => session.draftModel = m.id);
      return;
    }
    if (session.transcript.messages.isNotEmpty) {
      final fresh = await askFreshStart(context, m.label);
      if (fresh == null || !mounted) return;
      if (fresh) return _startFresh(m);
    }
    try {
      await _api.setChatModel(widget.botId, chat, m.id);
      setState(() => session.transcript.model = m.id);
    } on ApiException catch (e) {
      if (_tempGone(e)) return;
      _snack(e.kind == ApiFailure.busy ? 'The chat is answering. Switch the model when it is done.' : e.message);
    }
  }

  void _startFresh(ModelInfo m) {
    final models = ref.read(modelsProvider).value ?? const <ModelInfo>[];
    final old = findModel(models, _modelId)?.label ?? _modelId;
    unawaited(Navigator.of(context).pushReplacement(MaterialPageRoute<void>(
      builder: (_) => ChatScreen(
        botId: widget.botId,
        draftModel: m.id,
        earlier: session.transcript,
        earlierModel: old,
      ),
    )));
  }

  Future<void> _camera() async {
    final photo = await ref.read(pickerProvider).photo();
    if (photo != null) composer.add(photo);
  }

  Future<void> _attach() async {
    final files = await pickAttachments(context, ref.read(pickerProvider));
    files.forEach(composer.add);
  }

  Future<void> _mic() async {
    final speech = ref.read(speechProvider);
    if (_listening) return speech.stop();
    final before = composer.text.text.trim();
    setState(() => _listening = true);
    await speech.listen(
      onText: (words) {
        if (mounted && _listening) composer.text.text = before.isEmpty ? words : '$before $words';
      },
      onDone: () {
        if (mounted && _listening) setState(() => _listening = false);
      },
    );
  }

  bool _canVoiceListen() => _voiceVisible && ref.read(foregroundProvider) && _canVoiceChat();

  /// Whether voice chat is offered. Not a matter of what lies on top of
  /// the chat: the button went away under every menu and sheet, and the
  /// message box changed its width with it.
  bool _canVoiceChat() =>
      mounted && !direct.active && !_listening && !_offline &&
      session.ended == null && (session.isOpen || session.link == LinkState.draft) &&
      !session.busy && session.confirmations.isEmpty && _reader.speaking == null;

  @override
  Widget build(BuildContext context) {
    ref.watch(botsProvider);
    // The bot of this chat was deleted while the chat was open (in its
    // editor, or on another device): there is nothing left to chat with,
    // and what is on screen belongs to a bot that no longer exists. The
    // screen leaves, as it does when the chat itself is deleted.
    ref.listen(botsProvider, (previous, next) {
      if (botById(previous?.value, widget.botId) != null && botById(next.value, widget.botId) == null) {
        Navigator.of(context).popUntil((route) => route.isFirst);
      }
    });
    final bot = _bot;
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    final ended = session.ended;
    // A temporary chat that lives is not left by accident: back asks.
    final asks = session.temporary && ended == null;
    return PopScope(
      // An edit is what is in front: back leaves that first.
      canPop: !asks && !edit.active,
      onPopInvokedWithResult: (didPop, _) {
        if (didPop || edit.end()) return;
        unawaited(_leaveTemporary());
      },
      child: Scaffold(
        key: _scaffold,
        appBar: _appBar(bot, models),
        // Closed again: the next opening starts without /search's words.
        onEndDrawerChanged: (open) {
          if (open) {
            _voice.stop();
          } else {
            _drawerQuery = '';
          }
        },
        endDrawer: ChatListDrawer(
            botId: widget.botId,
            query: _drawerQuery,
            currentChat: session.chatId,
            onOpen: _openOther,
            onOpenHit: (chat, entry) => _openOther(chat, entry: entry),
            onNew: _newChat,
            onDeletingCurrent: (deleting) => _deleting = deleting,
            onNewTemporary: _newTemporary,
            onOpenTemporary: _openTemporary),
        body: Column(children: [
          // Not in Direct mode: its chats are on the phone alone.
          if (ref.watch(level4Provider) && !direct.active) _kindSwitch(),
          if (asks) TempBanner(session: session, onEnd: () => unawaited(_endNow())),
          // The end of a temporary chat stands where the composer was.
          // In Direct mode its mark in the bar says it all: one sign, not two.
          if (ended == null && !direct.active) LinkBanner(session),
          if (_offline && !direct.available) const DirectSetup(),
          const QueueBanner(),
          Expanded(child: _transcript(bot, models)),
        ]),
        bottomNavigationBar: _bottomBar(bot, models, ended),
      ),
    );
  }

  Widget _kindSwitch() => KindSwitch(
        temporary: session.temporary,
        onSaved: () => unawaited(_toSaved()),
        onTemporary: () => unawaited(_toTemporary()),
        // One that is open already can be gone back to all the same.
        off: ref.watch(temporaryProvider) || _temps.of(widget.botId).isNotEmpty ? '' : ref.watch(temporaryReasonProvider),
      );

  /// What stands under the conversation: the inputs, or the end of a
  /// temporary chat. It is the Scaffold's bottom bar and not the end of
  /// its body, because the Scaffold lays a SnackBar over the bottom of
  /// the body but above its bottom bar: no notice ("Conversation
  /// cleared · Undo", "Code copied", an error) can lie on the composer
  /// and take the taps meant for the message box and Send. The Scaffold
  /// does not lift its bottom bar over the keyboard, hence the padding
  /// (the body then ends above both).
  Widget _bottomBar(Bot bot, List<ModelInfo> models, String? ended) => Padding(
        padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(context).bottom),
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          if (ended == null) ..._inputs(bot, models),
          if (ended != null)
            TempEnded(message: ended, onNew: _newTemporary, onBack: () => Navigator.of(context).pop()),
        ]),
      );

  /// What a chat that lives has under its conversation: the status, the
  /// composer and what belongs to it.
  List<Widget> _inputs(Bot bot, List<ModelInfo> models) => [
        // The browser's question: in the bottom bar with the message
        // box, where no notice of the Scaffold can lie on its buttons.
        ConfirmArea(session: session),
        StatusLine(session: session, botName: bot.name, onStop: _stop),
        // Direct mode has a model of its own and checks it when sending.
        if (!direct.active) VisionWarning(composer: composer, models: models, modelId: _modelId, onSwitch: _setModel),
        CommandSuggestions(botId: widget.botId, text: composer.text.text, onPick: _pickCommand),
        AttachmentChips(controller: composer, onEstimateCalories: () => _send(command: '/nutrition')),
        if (_voice.active) _voiceControls(),
        EditBar(edit),
        _composer(),
      ];

  /// The conversation, with this chat's waiting messages at its end.
  Widget _transcript(Bot bot, List<ModelInfo> models) => TranscriptList(
      session: session,
      edit: edit,
      onAction: (a) => showMessageActions(context, ref, a, _handlers),
      header: _header(bot),
      onResend: _resend,
      empty: DraftHint(
          botName: bot.name,
          botRole: bot.role,
          onCamera: _camera,
          onStarter: _starter,
          // Deep research reads the web: only for a bot that may.
          deepResearch: bot.web && ref.watch(level3Provider)),
      earlier: widget.earlier,
      earlierModel: widget.earlierModel,
      models: models,
      resetsAt: ref.watch(infoProvider).value?.resetsAt,
      reveal: _reveal.trim(),
      revealNonce: _reveal,
      onMemory: (file) => openMemory(context, bot, open: file),
      pending: _pending,
      onPending: (action, m) => unawaited(_pendingAction(action, m)),
    );

  /// The quiet line on top of a chat that did not start by hand: where
  /// it was branched from, or which scheduled task made it; and the way
  /// to the tree for one that has branches.
  Widget? _header(Bot bot) {
    if (session.scheduledBy.isNotEmpty && ref.watch(level3Provider)) {
      // The title kept with the chat, else the task's name as it is now.
      final name = session.scheduledTitle.isNotEmpty ? session.scheduledTitle : _scheduleName;
      return ScheduledLine(name: name, onOpen: () => openSchedules(context, bot: bot));
    }
    final from = _forkedFrom.isEmpty || _branchName == ''
        ? null
        : BranchedLine(
            name: _branchName ?? '', onOpen: _branchName == null ? null : () => _openOther(_forkedFrom, drawer: false));
    if (_treeSize < 2) return from;
    return BranchHeader(from: from, label: branchCount(_treeSize), onTree: () => unawaited(_showBranches()));
  }

  Widget _composer() => Composer(
      controller: composer,
      onSend: _send,
      onSendLater: () => _send(followUp: true),
      onAttach: _attach,
      onCamera: _camera,
      onMic: _speech && !_voice.active ? _mic : null,
      onVoice: _speech && !_voice.active && (ref.watch(ttsAvailableProvider).value ?? false) && _canVoiceChat()
          ? () => unawaited(_voice.listen())
          : null,
      listening: _listening,
      keySet: ref.watch(editorKeysProvider),
      onPickMessage: ref.watch(level2Provider) && edit.choices.isNotEmpty ? edit.pick : null,
      onKeyFirst: edit.key,
    );

  Widget _voiceControls() {
    final title = switch (_voice.phase) {
      VoicePhase.listening => 'Listening…',
      VoicePhase.waiting => 'Waiting for a reply…',
      VoicePhase.speaking => 'Reading the reply…',
      VoicePhase.paused || VoicePhase.off => _voice.note.isEmpty ? 'Voice chat paused' : _voice.note,
    };
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 12),
      child: Row(children: [
        Expanded(child: Semantics(liveRegion: true, child: Text(title))),
        if (_voice.phase == VoicePhase.paused)
          TextButton(onPressed: _canVoiceListen() ? _voice.listen : null, child: const Text('Resume listening')),
        IconButton(tooltip: 'Stop voice chat', onPressed: _voice.stop, icon: const Icon(Icons.stop_circle_outlined)),
      ]),
    );
  }

  /// A starter chip: its text goes into the composer, and the one about
  /// a meal opens the camera too.
  void _starter(Starter s) {
    composer.restore(s.text);
    s.photo ? unawaited(_camera()) : composer.focus.requestFocus();
  }

  void _pickCommand(Suggestion s) {
    composer.text.text = s.insert;
    composer.text.selection = TextSelection.collapsed(offset: composer.text.text.length);
  }

  PreferredSizeWidget _appBar(Bot bot, List<ModelInfo> models) {
    final model = findModel(models, _modelId);
    final name = session.transcript.name;
    final context_ = contextSize(session.transcript.contextTokens, model?.contextWindow ?? 0);
    // On a narrow screen (a small phone, a large display size) four
    // buttons leave the bot's name a few letters: the model and the new
    // chat then move into the menu.
    final narrow = MediaQuery.sizeOf(context).width < narrowChatBar;
    final temporary = session.temporary;
    final scheme = Theme.of(context).colorScheme;
    return AppBar(
      // A temporary chat's bar is one quiet block with its banner, in
      // the light and the dark theme alike, and names itself. Another
      // chat's keeps the colour of the page also while the conversation
      // is scrolled under it: the switch of saved and temporary stands
      // below the bar and belongs to it, and the bar's own darker colour
      // ended in a hard edge between the two.
      backgroundColor: temporary ? scheme.surfaceContainerHighest : scheme.surface,
      surfaceTintColor: Colors.transparent,
      scrolledUnderElevation: 0,
      bottom: context_.isEmpty ? null : ContextLine(context_, height: ContextLine.heightFor(context)),
      titleSpacing: 0,
      title: _barTitle(bot, name.isNotEmpty ? name : (model?.labelWithHost ?? _modelId)),
      actions: [
        if (!narrow)
          IconButton(tooltip: 'Model: ${model?.labelWithHost ?? _modelId}', icon: const Icon(Icons.tune), onPressed: _pickModel),
        if (!narrow) IconButton(tooltip: 'New chat', icon: const Icon(Icons.add_comment_outlined), onPressed: _newChat),
        Builder(
          builder: (context) => IconButton(
              tooltip: 'Chats', icon: const Icon(Icons.forum_outlined), onPressed: Scaffold.of(context).openEndDrawer),
        ),
        _menu(bot, narrow: narrow, model: model?.labelWithHost ?? _modelId),
      ],
    );
  }

  /// The bot's face and name, and under it the role and the chat's name
  /// or model; a temporary chat has its mark in front of that line. The
  /// role leads the second line instead of following the name: beside
  /// four buttons a phone leaves the first line room for a short name
  /// only, and both have to be readable.
  Widget _barTitle(Bot bot, String line) {
    final small = Theme.of(context).textTheme.bodySmall;
    final role = bot.role.trim();
    if (role.isNotEmpty) line = '$role · $line';
    return Row(children: [
      BotAvatar(bot, radius: 16, named: false),
      const SizedBox(width: 10),
      Expanded(
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text(bot.name, maxLines: 1, overflow: TextOverflow.ellipsis),
          Row(children: [
            if (session.temporary)
              Padding(
                padding: const EdgeInsets.only(right: 4),
                child: Icon(temporaryIcon, size: 14, color: small?.color, semanticLabel: 'Temporary chat'),
              ),
            if (direct.active) DirectMark(onOff: direct.turnOff),
            Flexible(child: Text(line, maxLines: 1, overflow: TextOverflow.ellipsis, style: small)),
          ]),
        ]),
      ),
    ]);
  }

  /// The chat's menu; with [narrow] also what the bar has no room for.
  Widget _menu(Bot bot, {required bool narrow, required String model}) => PopupMenuButton<String>(
        tooltip: 'More',
        onSelected: (v) => switch (v) {
          'model' => unawaited(_pickModel()),
          'new' => _newChat(),
          'temporary' => _newTemporary(),
          'branches' => unawaited(_showBranches()),
          'memory' => openMemory(context, bot),
          'clear' => unawaited(_clear()),
          'thinking' => unawaited(_pickThinking()),
          'direct' => unawaited(_toggleDirect()),
          'export' => _exportChat(),
          'export-html' => _exportChat(html: true),
          'share' => _shareChat(),
          'schedules' => openSchedules(context, bot: bot),
          'vault' => openVault(context, ref),
          _ => openBotEditor(context, bot: bot),
        },
        itemBuilder: (_) => [
          if (narrow) const PopupMenuItem(value: 'new', child: Text('New chat')),
          // Only where the server knows them (level 4).
          // Disabled, with the server's reason, while it makes none.
          if (ref.read(level4Provider))
            PopupMenuItem(value: 'temporary', enabled: ref.read(temporaryProvider), child: const NewTemporaryLabel()),
          if (narrow) PopupMenuItem(value: 'model', child: Text('Model: $model')),
          PopupMenuItem(value: 'clear', enabled: session.chatId != null, child: const Text('Clear conversation')),
          const PopupMenuItem(value: 'thinking', child: Text('Thinking level')),
          if (!session.temporary)
            PopupMenuItem(value: 'direct', child: Text(direct.active ? 'Turn Direct mode off' : 'Use Direct mode')),
          if (session.chatId != null && ref.read(level2Provider)) ...[
            const PopupMenuItem(value: 'export', child: Text('Export as Markdown')),
            if (ref.read(infoProvider).value?.htmlExport == true)
              const PopupMenuItem(value: 'export-html', child: Text('Export as HTML')),
          ],
          if (session.chatId != null && !session.temporary && ref.read(infoProvider).value?.branchTree == true)
            const PopupMenuItem(value: 'branches', child: Text('Branches of this chat…')),
          if (_canShare)
            const PopupMenuItem(value: 'share', child: Text('Share chat as link…')),
          const PopupMenuItem(value: 'memory', child: Text('Memory')),
          if (ref.read(level3Provider)) const PopupMenuItem(value: 'schedules', child: Text('Scheduled tasks')),
          // On a server from level 6 on; one without a vault says why.
          if (ref.read(level6Provider)) const PopupMenuItem(value: 'vault', child: Text('Saved logins')),
          const PopupMenuItem(value: 'edit', child: Text('Edit bot')),
        ],
      );
}

/// Below this width the chat's bar keeps only "Chats" and the menu
/// beside the bot's name.
const narrowChatBar = 360.0;

/// A thin line under the app bar: how full the chat's context is, after
/// each answer ("Context 12.3k / 128k (10%)"). Its own line, since the
/// title's row is too narrow for it beside four buttons.
class ContextLine extends StatelessWidget implements PreferredSizeWidget {
  const ContextLine(this.text, {required this.height, super.key});
  final String text;
  final double height;

  /// The app bar asks for the height before anything is laid out, so it
  /// is worked out here: the line of text at the phone's text size and
  /// 4 pixels of air. A fixed 20 cut the text in half at the largest
  /// size.
  static double heightFor(BuildContext context) {
    final style = Theme.of(context).textTheme.labelSmall;
    final size = style?.fontSize ?? 11;
    return (MediaQuery.textScalerOf(context).scale(size) * (style?.height ?? 1.45)).ceilToDouble() + 4;
  }

  @override
  Size get preferredSize => Size.fromHeight(height);

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Container(
      height: height,
      alignment: Alignment.centerLeft,
      padding: const EdgeInsets.symmetric(horizontal: 16),
      child: Text('Context $text',
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: theme.textTheme.labelSmall?.copyWith(color: theme.colorScheme.outline)),
    );
  }
}

/// How long "Conversation cleared" offers Undo: enough to reach it
/// with a screen reader too, not just a sighted tap.
const clearUndoWindow = Duration(seconds: 20);

/// Undo of a clear: the chat comes back from the trash and replaces the
/// draft that took its place (this screen is gone by then, hence the
/// navigator and messenger held from before).
Future<void> _unclear(ApiClient api, NavigatorState nav, ScaffoldMessengerState messenger, String bot, String chat, SettingsStore store) async {
  try {
    await api.restoreChat(bot, chat);
    store.restoreChat(bot, chat);
  } on ApiException catch (e) {
    messenger.showSnackBar(SnackBar(content: Text(errorText(e))));
    return;
  }
  unawaited(nav.pushReplacement(MaterialPageRoute<void>(builder: (_) => ChatScreen(botId: bot, chatId: chat))));
}

/// Continue (false) or start fresh (true) with [model]; null cancels.
Future<bool?> askFreshStart(BuildContext context, String model) => showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Switch to $model?'),
        content: const Text('The new model can continue this conversation, or start fresh with an empty context. '
            'Starting fresh keeps the earlier messages on screen, but the model does not see them.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
          TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Start fresh')),
          FilledButton(onPressed: () => Navigator.pop(context, false), child: const Text('Continue this conversation')),
        ],
      ),
    );
