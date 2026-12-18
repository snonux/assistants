/// Images from the server: they need the password and proxy login, so they
/// are loaded through the API client instead of Image.network, and kept
/// in a small cache (an avatar or upload at a given URL never changes).
library;

import 'dart:typed_data';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/bot.dart';
import '../net/api.dart';
import '../state/providers.dart';
import 'format.dart';

/// Bytes by path and version; the oldest go first past [_capacity].
final _cache = <String, Uint8List>{};
const _capacity = 64;

/// Keyed by (path, version): a record of strings, so equal keys share one
/// provider. An empty version sends no query.
final imageBytesProvider = FutureProvider.family<Uint8List, (String, String)>((ref, key) async {
  final (path, version) = key;
  final cacheKey = '$path?v=$version';
  final hit = _cache[cacheKey];
  if (hit != null) return hit;
  final bytes = Uint8List.fromList(await requireApi(ref).bytes(path, query: version.isEmpty ? null : {'v': version}));
  if (_cache.length >= _capacity) _cache.remove(_cache.keys.first);
  _cache[cacheKey] = bytes;
  return bytes;
});

class AuthImage extends ConsumerWidget {
  const AuthImage(this.path, {super.key, this.version = '', this.fit = BoxFit.cover, this.semanticLabel, this.fallback});

  final String path;

  /// Sent as ?v=: a new avatar is a new URL, so no stale cache.
  final String version;
  final BoxFit fit;
  final String? semanticLabel;

  /// Shown while loading and when the image cannot be read.
  final Widget? fallback;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final bytes = ref.watch(imageBytesProvider((path, version)));
    final placeholder = fallback ?? const ColoredBox(color: Colors.black12);
    return bytes.when(
      data: (b) => Image.memory(b,
          fit: fit, semanticLabel: semanticLabel, errorBuilder: (_, _, _) => placeholder, gaplessPlayback: true),
      loading: () => placeholder,
      error: (_, _) => placeholder,
    );
  }
}

/// A bot's face: its avatar, or its initial on its accent colour.
class BotAvatar extends ConsumerWidget {
  const BotAvatar(this.bot, {super.key, this.radius = 22});
  final Bot bot;
  final double radius;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final initial = CircleAvatar(
      radius: radius,
      backgroundColor: parseAccent(bot.accent),
      child: Text(bot.initial,
          style: TextStyle(color: Colors.white, fontWeight: FontWeight.w600, fontSize: radius * 0.9)),
    );
    final api = ref.watch(apiProvider);
    if (bot.avatarVersion == 0 || api == null) return Semantics(label: bot.name, child: ExcludeSemantics(child: initial));
    return SizedBox.square(
      dimension: radius * 2,
      child: ClipOval(
        child: AuthImage(api.avatarPath(bot),
            version: '${bot.avatarVersion}', semanticLabel: bot.name, fallback: initial),
      ),
    );
  }
}

/// The message of an error for a person; API errors carry their own.
String errorText(Object error) => error is ApiException ? error.message : 'Something went wrong ($error)';
