/// "Generate picture…" in the bot editor: a profile picture from a
/// prompt (docs/API.md, "Pictures"). The prompt box starts with the
/// server's suggestion; Generate makes a preview (one of the day's
/// pictures each time), Use makes it the avatar.
///
/// The sheet is the same for a bot that exists and for one that is
/// being created (the "New bot" screen, API level 5). For the latter
/// the prompt is suggested from the name and persona of the form, the
/// preview belongs to no bot, and Use hands the picture back to the
/// form, which sends it once the bot is created.
library;

import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../net/api.dart';
import '../state/providers.dart';

/// Longest prompt the server takes.
const avatarPromptLimit = 4000;

/// What "Use" answers: the picture, so the editor shows it without
/// another request, and for a bot that exists the bot with its new
/// `avatar_version` (null for a bot that is being created: nothing is
/// stored yet).
class GeneratedAvatar {
  const GeneratedAvatar(this.bot, this.png);
  final Bot? bot;
  final Uint8List png;
}

/// Opens the sheet; null when it was closed without "Use". [bot] is
/// the bot as the editor has it; [exists] says whether the server
/// knows it, or it is the form of a new bot.
Future<GeneratedAvatar?> generateAvatar(BuildContext context, Bot bot, {bool exists = true}) =>
    showModalBottomSheet<GeneratedAvatar>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (_) => AvatarGenerateSheet(bot: bot, exists: exists),
    );

class AvatarGenerateSheet extends ConsumerStatefulWidget {
  const AvatarGenerateSheet({super.key, required this.bot, this.exists = true});
  final Bot bot;

  /// False for a bot that is being created.
  final bool exists;

  @override
  ConsumerState<AvatarGenerateSheet> createState() => _AvatarGenerateSheetState();
}

class _AvatarGenerateSheetState extends ConsumerState<AvatarGenerateSheet> {
  final _prompt = TextEditingController();
  bool _busy = false;
  String _error = '';
  String _preview = '';
  Uint8List? _picture;

  ApiClient get _api => ref.read(apiProvider)!;
  String get _bot => widget.bot.id;

  @override
  void initState() {
    super.initState();
    unawaited(_suggest());
  }

  @override
  void dispose() {
    _prompt.dispose();
    super.dispose();
  }

  /// The server's suggestion, unless something was typed meanwhile. A
  /// failure leaves the box empty: the person writes their own.
  Future<void> _suggest() async {
    try {
      final text = widget.exists
          ? await _api.avatarPrompt(_bot)
          : await _api.draftAvatarPrompt(widget.bot.name, widget.bot.persona, role: widget.bot.role);
      if (mounted && _prompt.text.isEmpty) setState(() => _prompt.text = text);
    } on ApiException {
      // Nothing to prefill.
    }
  }

  /// One picture: the preview's id, then its bytes. The server's error
  /// sentences (the day's pictures are used up, the model refused) say
  /// when to try again, and are shown as they are.
  Future<void> _generate() async {
    final prompt = _prompt.text.trim();
    if (prompt.isEmpty) return setState(() => _error = 'Describe the picture first.');
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      final id = widget.exists ? await _api.generateAvatar(_bot, prompt) : await _api.generateDraftAvatar(prompt);
      final path = widget.exists ? _api.avatarPreviewPath(_bot, id) : _api.draftAvatarPreviewPath(id);
      final png = Uint8List.fromList(await _api.bytes(path));
      if (mounted) {
        setState(() {
          _preview = id;
          _picture = png;
        });
      }
    } on ApiException catch (e) {
      if (mounted) setState(() => _error = e.message);
    } finally {
      if (mounted) setState(() => _busy = false);
      // The day's count of pictures moved.
      ref.invalidate(infoProvider);
    }
  }

  /// Stores the preview as the avatar. The server keeps previews for a
  /// quarter of an hour: one that is gone (404) is made again. For a
  /// bot that is being created there is nothing to store it on: the
  /// picture goes back to the form as it is.
  Future<void> _use() async {
    final png = _picture;
    if (png == null) return;
    if (!widget.exists) return Navigator.of(context).pop(GeneratedAvatar(null, png));
    setState(() {
      _busy = true;
      _error = '';
    });
    try {
      final bot = await _api.useAvatar(_bot, _preview);
      if (mounted) Navigator.of(context).pop(GeneratedAvatar(bot, png));
    } on ApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = e.kind == ApiFailure.notFound ? 'The server no longer has this preview. Generate it again.' : e.message;
        if (e.kind == ApiFailure.notFound) _picture = null;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final picture = _picture;
    return Padding(
      // Above the keyboard.
      padding: EdgeInsets.fromLTRB(16, 0, 16, 16 + MediaQuery.viewInsetsOf(context).bottom),
      child: SingleChildScrollView(
        child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
          Text('Generate a profile picture', style: theme.textTheme.titleMedium),
          const SizedBox(height: 4),
          Text(_budget(), style: theme.textTheme.bodySmall),
          const SizedBox(height: 12),
          TextField(
            controller: _prompt,
            enabled: !_busy,
            minLines: 3,
            maxLines: 6,
            maxLength: avatarPromptLimit,
            decoration: const InputDecoration(labelText: 'What it should show', border: OutlineInputBorder()),
          ),
          if (_busy && picture == null) const _Making(),
          if (picture != null)
            Center(
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 8),
                child: CircleAvatar(radius: 72, backgroundImage: MemoryImage(picture)),
              ),
            ),
          if (_error.isNotEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 8),
              child: Text(_error, style: TextStyle(color: theme.colorScheme.error)),
            ),
          const SizedBox(height: 8),
          _buttons(picture != null),
        ]),
      ),
    );
  }

  /// What a picture costs of the day's cap, as far as the server says.
  String _budget() {
    final images = ref.watch(infoProvider).value?.images;
    final used = images == null || images.limit == 0 ? '' : ' ${images.used} of ${images.limit} made today.';
    return 'Each try is one of the day\'s pictures and takes a few seconds.$used';
  }

  Widget _buttons(bool hasPicture) => Wrap(alignment: WrapAlignment.end, spacing: 8, children: [
        TextButton(onPressed: _busy ? null : () => Navigator.of(context).pop(), child: const Text('Cancel')),
        if (hasPicture) OutlinedButton(onPressed: _busy ? null : _generate, child: const Text('Try again')),
        if (hasPicture)
          FilledButton(onPressed: _busy ? null : _use, child: const Text('Use'))
        else
          FilledButton(onPressed: _busy ? null : _generate, child: const Text('Generate')),
      ]);
}

/// The few seconds a picture takes.
class _Making extends StatelessWidget {
  const _Making();

  @override
  Widget build(BuildContext context) => const Padding(
        padding: EdgeInsets.symmetric(vertical: 16),
        child: Row(children: [
          SizedBox.square(dimension: 20, child: CircularProgressIndicator(strokeWidth: 2)),
          SizedBox(width: 12),
          Expanded(child: Text('Making the picture…')),
        ]),
      );
}
