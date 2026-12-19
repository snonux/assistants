/// An SVG the model wrote, drawn as a picture (lib/chat/svg.dart decides
/// what is one and cleans it). flutter_svg compiles the text itself: it
/// fetches nothing, runs nothing and knows no external stylesheet.
library;

import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_svg/flutter_svg.dart';

import '../../chat/svg.dart';
import '../../state/providers.dart';
import '../file_viewer.dart';
import 'markdown_view.dart';

/// Draws a cleaned SVG as PNG bytes; tests replace it (no rasteriser
/// under the fake clock).
typedef SvgRasterizer = Future<Uint8List> Function(String svg);

final svgRasterizerProvider = Provider<SvgRasterizer>((ref) => svgPng);

/// The PNG of [svg] through a picture recorder, on white (a drawing in
/// dark strokes must not vanish in a dark chat app), at most [pngCap]
/// pixels on the long side ([pngSize]).
Future<Uint8List> svgPng(String svg) async {
  final info = await vg.loadPicture(SvgStringLoader(svg), null);
  try {
    final (w, h) = pngSize(info.size.width, info.size.height);
    final recorder = ui.PictureRecorder();
    final canvas = Canvas(recorder)..drawColor(Colors.white, BlendMode.src);
    if (info.size.width > 0 && info.size.height > 0) canvas.scale(w / info.size.width, h / info.size.height);
    canvas.drawPicture(info.picture);
    final picture = recorder.endRecording();
    final image = await picture.toImage(w, h);
    final data = await image.toByteData(format: ui.ImageByteFormat.png);
    picture.dispose();
    image.dispose();
    if (data == null) throw StateError('no PNG');
    return data.buffer.asUint8List();
  } finally {
    info.picture.dispose();
  }
}

/// Shown in place of a picture that cannot be drawn.
const svgUnreadable = 'Not drawn: the SVG could not be read.';

/// The height a picture gets in the conversation: fixed, so the list
/// does not jump when it has been compiled.
const svgHeight = 260.0;

class SvgBlock extends ConsumerStatefulWidget {
  const SvgBlock({super.key, required this.code, this.language = ''});
  final String code;
  final String language;

  @override
  ConsumerState<SvgBlock> createState() => _SvgBlockState();
}

class _SvgBlockState extends ConsumerState<SvgBlock> {
  late SvgCheck _check = inspectSvg(widget.code);
  bool _source = false;

  /// The renderer threw on it.
  bool _failed = false;

  @override
  void didUpdateWidget(SvgBlock old) {
    super.didUpdateWidget(old);
    if (old.code == widget.code) return;
    _check = inspectSvg(widget.code);
    _failed = false;
  }

  /// The renderer reports an error while building: the block turns into
  /// code after the frame.
  Widget _onError(BuildContext context, Object error, StackTrace stack) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && !_failed) setState(() => _failed = true);
    });
    return const SizedBox.shrink();
  }

  @override
  Widget build(BuildContext context) {
    final refusal = _failed ? svgUnreadable : _check.refusal;
    if (refusal.isNotEmpty) return _refused(context, refusal);
    final small = Theme.of(context).textTheme.bodySmall;
    final name = svgName(_check.svg);
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
      Semantics(
        label: 'Picture: $name',
        button: true,
        child: InkWell(
          onTap: () => unawaited(openSvg(context, _check.svg, inexact: _check.inexact)),
          child: SvgCanvas(height: svgHeight, child: SvgPicture.string(_check.svg, errorBuilder: _onError)),
        ),
      ),
      if (_check.inexact) Padding(padding: const EdgeInsets.fromLTRB(12, 4, 12, 0), child: Text(svgInexactNote, style: small)),
      SvgActions(svg: _check.svg, source: _source, onSource: () => setState(() => _source = !_source)),
      if (_source) CodeBlock(code: widget.code, language: widget.language.isEmpty ? 'svg' : widget.language),
    ]);
  }

  Widget _refused(BuildContext context, String reason) =>
      Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [
        CodeBlock(code: widget.code, language: widget.language.isEmpty ? 'svg' : widget.language),
        Padding(
          padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
          child: Text(reason, style: Theme.of(context).textTheme.bodySmall),
        ),
      ]);
}

/// White behind every SVG: they are drawn for paper, and dark strokes
/// on a dark theme would not show.
class SvgCanvas extends StatelessWidget {
  const SvgCanvas({super.key, required this.child, this.height});
  final Widget child;
  final double? height;

  @override
  Widget build(BuildContext context) => Container(
        height: height,
        padding: const EdgeInsets.all(8),
        decoration: BoxDecoration(color: Colors.white, borderRadius: BorderRadius.circular(8)),
        child: child,
      );
}

/// A file name for the picture: its `<title>`, else "picture".
String svgName(String svg) {
  final title = RegExp(r'<title[^>]*>([^<]{1,60})</title>').firstMatch(svg)?.group(1)?.trim() ?? '';
  final safe = title.replaceAll(RegExp(r'[^A-Za-z0-9 _-]'), '').trim().replaceAll(RegExp(r'\s+'), '-');
  return safe.isEmpty ? 'picture' : safe;
}

/// Show source, Save SVG, Save PNG, Share (the PNG).
class SvgActions extends ConsumerWidget {
  const SvgActions({super.key, required this.svg, this.source, this.onSource});
  final String svg;

  /// Whether the source is shown; null on the full-screen view, which
  /// has no source toggle.
  final bool? source;
  final VoidCallback? onSource;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final messenger = ScaffoldMessenger.of(context);
    final name = svgName(svg);
    return Wrap(spacing: 4, children: [
      if (source != null) TextButton(onPressed: onSource, child: Text(source! ? 'Hide source' : 'Show source')),
      TextButton(
        onPressed: () => unawaited(saveFile(
            ref.read(saverProvider), messenger, '$name.svg', Uint8List.fromList(utf8.encode(svg)), 'image/svg+xml')),
        child: const Text('Save SVG'),
      ),
      TextButton(onPressed: () => unawaited(_png(ref, messenger, name, share: false)), child: const Text('Save PNG')),
      TextButton(onPressed: () => unawaited(_png(ref, messenger, name, share: true)), child: const Text('Share PNG')),
    ]);
  }

  Future<void> _png(WidgetRef ref, ScaffoldMessengerState messenger, String name, {required bool share}) async {
    final saver = ref.read(saverProvider), channel = ref.read(shareProvider);
    final Uint8List png;
    try {
      png = await ref.read(svgRasterizerProvider)(svg);
    } on Object catch (e) {
      messenger.showSnackBar(SnackBar(content: Text('The picture could not be made into a PNG ($e)')));
      return;
    }
    if (!share) return saveFile(saver, messenger, '$name.png', png, 'image/png');
    await shareBytes(channel, messenger, '$name.png', png, 'image/png');
  }
}

/// The picture full screen, to zoom, as for photos.
Future<void> openSvg(BuildContext context, String svg, {bool inexact = false}) =>
    Navigator.of(context).push(MaterialPageRoute<void>(builder: (_) => SvgView(svg: svg, inexact: inexact)));

class SvgView extends StatelessWidget {
  const SvgView({super.key, required this.svg, this.inexact = false});
  final String svg;
  final bool inexact;

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: Text(svgName(svg))),
        body: Column(children: [
          Expanded(
            child: InteractiveViewer(
              maxScale: 8,
              child: SvgCanvas(
                child: Center(
                  child: SvgPicture.string(svg,
                      errorBuilder: (_, _, _) => const Text(svgUnreadable, style: TextStyle(color: Colors.black))),
                ),
              ),
            ),
          ),
          if (inexact) Padding(padding: const EdgeInsets.all(4), child: Text(svgInexactNote, style: Theme.of(context).textTheme.bodySmall)),
          SafeArea(top: false, child: SvgActions(svg: svg)),
        ]),
      );
}
