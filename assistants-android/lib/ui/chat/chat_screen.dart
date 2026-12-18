import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../chat/chat_session.dart';
import '../../chat/composer_controller.dart';
import '../../chat/messages.dart';
import '../../chat/transcript.dart';
import '../../models/bot.dart';
import '../../models/catalog.dart';
import '../../net/api.dart';
import '../../platform/share_intake.dart';
import '../../state/providers.dart';
import '../auth_image.dart';
import '../bot_editor.dart';
import '../format.dart';
import '../memory_screen.dart';
import '../model_picker.dart';
import '../navigation.dart';
import 'attachment_chips.dart';
import 'chat_actions.dart';
import 'chat_list_drawer.dart';
import 'command_suggestions.dart';
import 'composer.dart';
import 'extension_dialogs.dart';
import 'status_line.dart';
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
  });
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

  /// Content shared from another app, put into the composer.
  final SharedContent? shared;

  @override
  ConsumerState<ChatScreen> createState() => _ChatScreenState();
}

class _ChatScreenState extends ConsumerState<ChatScreen> {
  late final ApiClient _api = ref.read(apiProvider)!;
  late final ChatSession session = ChatSession(api: _api, botId: widget.botId, chatId: widget.chatId);
  late final ComposerController composer = ComposerController(_api, prepare: ref.read(prepareProvider));
  StreamSubscription<SessionSignal>? _signals;
  late String _reveal = widget.reveal;
  bool _speech = false;
  bool _listening = false;
  String? _openDialog;

  @override
  void initState() {
    super.initState();
    session.draftModel = widget.draftModel;
    session.addListener(_rebuild);
    composer.addListener(_rebuild);
    composer.text.addListener(_rebuild);
    _signals = session.signals.listen(_signal);
    session.start();
    _restoreDraft();
    _fillShared(widget.shared);
    unawaited(ref.read(speechProvider).available().then((ok) {
      if (mounted) setState(() => _speech = ok);
    }));
    // Back in the foreground: Android may have cut the socket meanwhile.
    ref.listenManual(foregroundProvider, (_, now) {
      if (now) session.reconnectNow();
    });
  }

  /// Where this chat's unsent text is kept: per chat, and per bot for a
  /// chat not created yet (the web UI's keys).
  String get _draftKey => 'draft:${session.chatId ?? 'new:${widget.botId}'}';

  /// What was typed here and not sent comes back, also after the app
  /// was closed; from then on every change is stored.
  void _restoreDraft() {
    final store = ref.read(storeProvider);
    var key = _draftKey;
    composer.text.text = store.draft(key);
    composer.text.addListener(() {
      // The first message turns a draft into a chat: what is typed from
      // then on is that chat's, and nothing stays behind for the next
      // new chat.
      if (key != _draftKey) unawaited(store.setDraft(key, ''));
      key = _draftKey;
      unawaited(store.setDraft(key, composer.text.text));
    });
  }

  void _fillShared(SharedContent? shared) {
    if (shared == null) return;
    if (shared.text.isNotEmpty) composer.text.text = shared.text;
    for (final f in shared.files) {
      composer.add(f);
    }
  }

  @override
  void dispose() {
    unawaited(_signals?.cancel());
    session.dispose();
    composer.dispose();
    super.dispose();
  }

  void _rebuild() {
    if (mounted) setState(() {});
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
      case RestoreText(:final text):
        composer.restore(text);
      case ChatGone(:final message):
        _snack(message);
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

  /// Sends the composer's content, after its uploads; [command] goes in
  /// front ("/nutrition" for the calories quick action). [followUp]: it
  /// waits for the end of the answer in flight.
  Future<void> _send({String command = '', bool followUp = false}) async {
    final typed = composer.text.text.trim();
    if (typed == '/new' || typed == '/clear') {
      composer.clear();
      return typed == '/new' ? _newChat() : _clear();
    }
    final text = command.isEmpty ? typed : '$command $typed'.trim();
    if (text.isEmpty && composer.attachments.isEmpty) return;
    final attachments = await composer.uploads();
    if (!mounted) return;
    if (attachments == null) return _snack('An attachment did not upload. Retry or remove it.');
    composer.clear();
    await session.send(text, attachments: attachments, followUp: followUp);
    unawaited(ref.read(botsProvider.notifier).refresh());
  }

  void _resend(Msg m) => unawaited(session.send(m.shownText, attachments: m.attachments));

  void _newChat() => openChat(context, widget.botId, replace: true);

  /// "/clear" and "Clear conversation": the chat goes to the server's
  /// trash and a new draft takes its place, so the bot starts with a
  /// fresh context (its memory stays). Undo restores the chat and opens
  /// it again. A draft has nothing on the server to clear: it only
  /// drops, without a word, what "Start fresh" kept on screen.
  Future<void> _clear() async {
    final chat = session.chatId;
    if (chat == null) return widget.earlier == null ? null : _newChat();
    final api = _api, bot = widget.botId;
    final messenger = ScaffoldMessenger.of(context);
    final nav = Navigator.of(context);
    try {
      await api.deleteChat(bot, chat);
    } on ApiException catch (e) {
      return _snack(errorText(e));
    }
    if (!mounted) return;
    unawaited(ref.read(botsProvider.notifier).refresh());
    _newChat();
    messenger.showSnackBar(SnackBar(
      content: const Text('Conversation cleared'),
      duration: clearUndoWindow,
      action: SnackBarAction(label: 'Undo', onPressed: () => unawaited(_unclear(api, nav, messenger, bot, chat))),
    ));
  }

  /// Opens another chat of the bot; [entry] is a search hit's message,
  /// which the chat scrolls to (in this chat too).
  void _openOther(String chatId, {String entry = ''}) {
    if (chatId != session.chatId) {
      return openChat(context, widget.botId, chatId: chatId, replace: true, reveal: entry);
    }
    Navigator.of(context).pop(); // the drawer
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
      onText: (words) => composer.text.text = before.isEmpty ? words : '$before $words',
      onDone: () {
        if (mounted) setState(() => _listening = false);
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    ref.watch(botsProvider);
    final bot = _bot;
    final models = ref.watch(modelsProvider).value ?? const <ModelInfo>[];
    return Scaffold(
      appBar: _appBar(bot, models),
      endDrawer: ChatListDrawer(
          botId: widget.botId,
          currentChat: session.chatId,
          onOpen: _openOther,
          onOpenHit: (chat, entry) => _openOther(chat, entry: entry),
          onNew: _newChat),
      body: Column(children: [
        LinkBanner(session),
        Expanded(
          child: TranscriptList(
            session: session,
            onAction: (a) => showMessageActions(context, ref, a, onRetry: _resend),
            onResend: _resend,
            empty: DraftHint(botName: bot.name, onCamera: _camera, onStarter: _starter),
            earlier: widget.earlier,
            earlierModel: widget.earlierModel,
            models: models,
            reveal: _reveal.trim(),
            revealNonce: _reveal,
            onMemory: (file) => openMemory(context, bot, open: file),
          ),
        ),
        StatusLine(session: session, botName: bot.name, onStop: session.abort),
        VisionWarning(composer: composer, models: models, modelId: _modelId, onSwitch: _setModel),
        CommandSuggestions(botId: widget.botId, text: composer.text.text, onPick: _pickCommand),
        AttachmentChips(controller: composer, onEstimateCalories: () => _send(command: '/nutrition')),
        Composer(
          controller: composer,
          onSend: _send,
          onSendLater: () => _send(followUp: true),
          onAttach: _attach,
          onCamera: _camera,
          onMic: _speech ? _mic : null,
          listening: _listening,
          keySet: ref.watch(editorKeysProvider),
        ),
      ]),
    );
  }

  /// A starter chip: its text goes into the composer, and the one about
  /// a meal opens the camera too.
  void _starter(Starter s) {
    composer.restore(s.text);
    if (s.photo) unawaited(_camera());
  }

  void _pickCommand(Suggestion s) {
    composer.text.text = s.insert;
    composer.text.selection = TextSelection.collapsed(offset: composer.text.text.length);
  }

  PreferredSizeWidget _appBar(Bot bot, List<ModelInfo> models) {
    final model = findModel(models, _modelId);
    final name = session.transcript.name;
    final context_ = contextSize(session.transcript.contextTokens, model?.contextWindow ?? 0);
    return AppBar(
      bottom: context_.isEmpty ? null : ContextLine(context_),
      titleSpacing: 0,
      title: Row(children: [
        BotAvatar(bot, radius: 16),
        const SizedBox(width: 10),
        Expanded(
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
            Text(bot.name, maxLines: 1, overflow: TextOverflow.ellipsis),
            Text(name.isNotEmpty ? name : (model?.label ?? _modelId),
                maxLines: 1, overflow: TextOverflow.ellipsis, style: Theme.of(context).textTheme.bodySmall),
          ]),
        ),
      ]),
      actions: [
        IconButton(tooltip: 'Model: ${model?.label ?? _modelId}', icon: const Icon(Icons.tune), onPressed: _pickModel),
        IconButton(tooltip: 'New chat', icon: const Icon(Icons.add_comment_outlined), onPressed: _newChat),
        Builder(
          builder: (context) => IconButton(
              tooltip: 'Chats', icon: const Icon(Icons.forum_outlined), onPressed: Scaffold.of(context).openEndDrawer),
        ),
        PopupMenuButton<String>(
          tooltip: 'More',
          onSelected: (v) => switch (v) {
            'memory' => openMemory(context, bot),
            'clear' => unawaited(_clear()),
            'thinking' => unawaited(_pickThinking()),
            _ => openBotEditor(context, bot: bot),
          },
          itemBuilder: (_) => [
            PopupMenuItem(value: 'clear', enabled: session.chatId != null, child: const Text('Clear conversation')),
            const PopupMenuItem(value: 'thinking', child: Text('Thinking level')),
            const PopupMenuItem(value: 'memory', child: Text('Memory')),
            const PopupMenuItem(value: 'edit', child: Text('Edit bot')),
          ],
        ),
      ],
    );
  }
}

/// A thin line under the app bar: how full the chat's context is, after
/// each answer ("Context 12.3k / 128k (10%)"). Its own line, since the
/// title's row is too narrow for it beside four buttons.
class ContextLine extends StatelessWidget implements PreferredSizeWidget {
  const ContextLine(this.text, {super.key});
  final String text;

  @override
  Size get preferredSize => const Size.fromHeight(20);

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Container(
      height: 20,
      alignment: Alignment.centerLeft,
      padding: const EdgeInsets.symmetric(horizontal: 16),
      child: Text('Context $text',
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: theme.textTheme.labelSmall?.copyWith(color: theme.colorScheme.outline)),
    );
  }
}

/// How long "Conversation cleared" offers Undo.
const clearUndoWindow = Duration(seconds: 7);

/// Undo of a clear: the chat comes back from the trash and replaces the
/// draft that took its place (this screen is gone by then, hence the
/// navigator and messenger held from before).
Future<void> _unclear(ApiClient api, NavigatorState nav, ScaffoldMessengerState messenger, String bot, String chat) async {
  try {
    await api.restoreChat(bot, chat);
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
