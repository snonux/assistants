import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../chat/chat_session.dart';
import '../chat/composer_controller.dart';
import '../chat/outbox.dart';
import '../models/bot.dart';
import '../models/json.dart';
import '../state/providers.dart';
import '../platform/speech.dart';
import '../ui/chat/attachment_chips.dart';
import '../ui/chat/chat_actions.dart';
import '../ui/chat/composer.dart';
import '../ui/chat/transcript_list.dart';
import '../ui/navigation.dart';
import 'controller.dart';
import 'conversation.dart';
import 'settings.dart';

Future<void> openDirect(
  BuildContext context,
  WidgetRef ref,
  Bot bot, {
  String? chat,
  Json? thread,
  ComposerController? from,
}) async {
  final c = ref.read(directProvider)!;
  final store = ref.read(storeProvider);
  try {
    final db = await c.sync.database;
    if (thread == null && chat != null) {
      await c.sync.reload();
      thread = c.threads.where((j) => j['bot'] == bot.id && j['chat'] == chat).firstOrNull;
    }
    final entries = thread == null ? await c.sync.history(store, bot.id, chat) : objects(thread, 'entries');
    if (!context.mounted) return;
    if (thread == null && chat != null && (entries.isEmpty || str(entries.last, "id").isEmpty)) {
      final start = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: const Text('Chat history unavailable'),
          content: const Text('Start a separate direct chat without the previous messages?'),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Cancel')),
            FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('New direct chat')),
          ],
        ),
      );
      if (start == true && context.mounted) await openDirect(context, ref, bot, from: from);
      return;
    }
    final convo = Conversation(db, bot, thread?['id'] ?? 'thread:${newClientId()}', [...entries], chat ?? '');
    await Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => DirectChat(convo, from)));
  } on Object {
    if (context.mounted) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Could not open local history.')));
    }
  }
}

class DirectChat extends ConsumerStatefulWidget {
  const DirectChat(this.chat, this.from, {super.key});
  final Conversation chat;
  final ComposerController? from;
  @override
  ConsumerState<DirectChat> createState() => _DirectChat();
}

class _DirectChat extends ConsumerState<DirectChat> {
  late final c = ref.read(directProvider)!;
  late final convo = widget.chat;
  late final session = ChatSession(api: c.keys.api, botId: convo.bot.id);
  late final composer = ComposerController(c.keys.api, local: true, prepare: (file) async => file);
  late final SpeechInput voice = ref.read(speechProvider);
  bool busy = false, listening = false, speech = false, sent = false;
  String error = '';
  String get model => c.keys.model.isNotEmpty
      ? c.keys.model
      : convo.bot.model.startsWith('openrouter/')
      ? convo.bot.model.substring(11)
      : 'qwen/qwen4-35b-a3b';
  @override
  void initState() {
    super.initState();
    session.transcript.loadHistory(convo.entries);
    composer.addListener(redraw);
    composer.text.addListener(redraw);
    c.addListener(onSync);
    unawaited(
      restore().catchError((Object e) {
        error = 'Could not restore the pending message.';
        redraw();
      }),
    );
  }

  Future<void> restore() async {
    final j = await convo.db.read(convo.id);
    final draft = obj(j ?? {}, 'draft');
    final files = await convo.restoreFiles(draft);
    if (!mounted) return;
    sent = objects(j ?? {}, 'turns').isNotEmpty;
    if (draft.isNotEmpty) {
      composer.text.text = str(draft, 'prompt');
      files.forEach(composer.add);
      error = 'Interrupted request. Check before sending again.';
    } else if (widget.from != null) {
      composer.text.text = widget.from!.text.text;
      for (final a in widget.from!.attachments) {
        if (a.file.bytes.isNotEmpty) composer.add(a.file);
      }
    }
    speech = await voice.available();
    redraw();
  }

  void redraw() {
    if (mounted) setState(() {});
  }

  Future<void> onSync() async {
    redraw();
    if (!sent || busy || !composer.isEmpty || !mounted) return;
    final j = await convo.db.read(convo.id);
    if (!mounted || j == null || objects(j, 'turns').isNotEmpty || j['draft'] != null || busy || !composer.isEmpty) {
      return;
    }
    if (ModalRoute.of(context)?.isCurrent == true && str(j, 'chat').isNotEmpty) {
      openChat(context, str(j, 'bot'), chatId: str(j, 'chat'), replace: true);
    }
  }

  @override
  void dispose() {
    c.removeListener(onSync);
    if (listening) unawaited(voice.cancel());
    convo.cancel();
    session.dispose();
    composer.dispose();
    super.dispose();
  }

  Future<void> send() async {
    if (busy || composer.isEmpty) return;
    if (composer.hasImage) {
      final models = ref.read(modelsProvider).value;
      final selected = models?.where((m) => m.id == 'openrouter/$model').firstOrNull;
      if (selected != null && !selected.vision) {
        setState(() => error = 'Choose a vision model in Direct mode settings to send images.');
        return;
      }
    }
    if (!c.keys.enabled) {
      setState(() => error = 'Enable Direct mode in Settings first.');
      return;
    }
    if (listening) await voice.stop();
    if (!mounted) return;
    setState(() {
      busy = true;
      error = '';
    });
    try {
      if (await composer.uploads() == null) {
        throw const FormatException('Check your attachments.');
      }
      final files = composer.attachments.map((a) => a.file).toList();
      await convo.send(
        await c.keys.key(),
        model,
        composer.text.text.trim(),
        files,
        (entry) {
          session.transcript.loadHistory([...convo.entries, entry], running: true);
          redraw();
        },
        (text) {
          session.transcript.apply({
            'type': 'message_update',
            'assistantMessageEvent': {'type': 'text_delta', 'delta': text},
          });
          redraw();
        },
      );
      if (!mounted) return;
      sent = true;
      composer.clear();
      widget.from?.clear();
      session.transcript.loadHistory(convo.entries);
    } on FormatException catch (e) {
      error = e.message;
    } on HttpException catch (e) {
      error = e.message;
    } on Object {
      error = 'No complete response. Check your connection before retrying.';
    } finally {
      if (mounted) {
        if (error.isNotEmpty) session.transcript.loadHistory(convo.entries);
        setState(() => busy = false);
        unawaited(c.update());
      }
    }
  }

  Future<void> mic() async {
    if (listening) return voice.stop();
    setState(() => listening = true);
    await voice.listen(
      onText: (s) {
        if (mounted) composer.text.text = s;
      },
      onDone: () {
        listening = false;
        redraw();
      },
    );
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: Text(convo.bot.name),
      actions: [
        IconButton(
          icon: const Icon(Icons.settings),
          onPressed: () => Navigator.push(context, MaterialPageRoute<void>(builder: (_) => const DirectSettings())),
        ),
      ],
    ),
    body: Column(
      children: [
        ListTile(
          leading: const Icon(Icons.phone_android),
          title: Text('Direct mode · ${c.threads.length} pending'),
          subtitle: Text('$model · Recent cached text only · No server tools'),
        ),
        Expanded(
          child: TranscriptList(
            session: session,
            onAction: (a) => Clipboard.setData(ClipboardData(text: a.text)),
            onResend: (m) => composer.text.text = m.text,
          ),
        ),
        if (error.isNotEmpty) Text(error, style: TextStyle(color: Theme.of(context).colorScheme.error)),
        if (busy) ...[
          const LinearProgressIndicator(),
          TextButton(onPressed: convo.cancel, child: const Text('Stop')),
        ] else ...[
          AttachmentChips(controller: composer),
          Composer(
            controller: composer,
            onSend: send,
            onSendLater: send,
            keySet: ref.watch(editorKeysProvider),
            onMic: speech ? mic : null,
            listening: listening,
            onAttach: () async {
              final files = await pickAttachments(context, ref.read(pickerProvider));
              if (mounted) files.forEach(composer.add);
            },
            onCamera: () async {
              final f = await ref.read(pickerProvider).photo();
              if (f != null && mounted) composer.add(f);
            },
          ),
        ],
      ],
    ),
  );
}
