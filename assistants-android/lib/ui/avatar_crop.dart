import 'dart:typed_data';

import 'package:crop_your_image/crop_your_image.dart';
import 'package:flutter/material.dart';

import '../platform/image_prep.dart';

/// Crops a picked image to a square for a bot's avatar; returns PNG
/// bytes, or null when cancelled.
Future<Uint8List?> cropAvatar(BuildContext context, Uint8List image) => Navigator.of(context)
    .push(MaterialPageRoute<Uint8List>(builder: (_) => AvatarCropScreen(image: image), fullscreenDialog: true));

class AvatarCropScreen extends StatefulWidget {
  const AvatarCropScreen({super.key, required this.image});
  final Uint8List image;

  @override
  State<AvatarCropScreen> createState() => _AvatarCropScreenState();
}

class _AvatarCropScreenState extends State<AvatarCropScreen> {
  final _controller = CropController();
  bool _busy = false;

  Future<void> _cropped(CropResult result) async {
    switch (result) {
      case CropSuccess(:final croppedImage):
        // The crop is square already; squarePng re-encodes and bounds it.
        final png = await squarePng(croppedImage);
        if (mounted) Navigator.of(context).pop(png);
      case CropFailure():
        if (!mounted) return;
        setState(() => _busy = false);
        ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('This picture cannot be cropped')));
    }
  }

  @override
  Widget build(BuildContext context) => Scaffold(
        appBar: AppBar(title: const Text('Crop avatar'), actions: [
          TextButton(
            onPressed: _busy
                ? null
                : () {
                    setState(() => _busy = true);
                    _controller.crop();
                  },
            child: const Text('Use'),
          ),
        ]),
        body: Crop(
          image: widget.image,
          controller: _controller,
          aspectRatio: 1,
          withCircleUi: true,
          interactive: true,
          fixCropRect: true,
          onCropped: _cropped,
          progressIndicator: const Center(child: CircularProgressIndicator()),
        ),
      );
}
