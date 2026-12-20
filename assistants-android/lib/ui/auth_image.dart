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

/// Keyed by (path, query): a record of strings, so equal keys share one
/// provider. The query is written out ("v=3", "path=a.png&inline=image");
/// empty sends none.
final imageBytesProvider = FutureProvider.autoDispose.family<Uint8List, (String, String)>((ref, key) async {
  final (path, query) = key;
  final params = query.isEmpty ? null : Uri.splitQueryString(query);
  if (path == ApiClient.filesPath && (params?['path']?.startsWith('temporary/') ?? false)) {
    return Uint8List.fromList(await requireApi(ref).bytes(path, query: params));
  }
  final cacheKey = '$path?$query';
  final hit = _cache[cacheKey];
  if (hit != null) return hit;
  final bytes = Uint8List.fromList(await requireApi(ref).bytes(path, query: params));
  if (_cache.length >= _capacity) _cache.remove(_cache.keys.first);
  _cache[cacheKey] = bytes;
  return bytes;
});

class AuthImage extends ConsumerWidget {
  const AuthImage(this.path,
      {super.key, this.version = '', this.query = const {}, this.fit = BoxFit.cover, this.semanticLabel, this.fallback});

  final String path;

  /// More of the address: a file of the agent's home is `path` and
  /// `inline=image` on /api/files.
  final Map<String, String> query;

  /// Sent as ?v=: a new avatar is a new URL, so no stale cache.
  final String version;
  final BoxFit fit;
  final String? semanticLabel;

  /// Shown while loading and when the image cannot be read.
  final Widget? fallback;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final all = {...query, if (version.isNotEmpty) 'v': version};
    final bytes = ref.watch(imageBytesProvider((path, Uri(queryParameters: all).query)));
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
  const BotAvatar(this.bot, {super.key, this.radius = 22, this.named = true});
  final Bot bot;
  final double radius;

  /// False where the surrounding control already names the bot: the
  /// picture is decorative then, and the name is not announced twice.
  final bool named;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.watch(apiProvider);
    Widget picture = CircleAvatar(
      radius: radius,
      backgroundColor: parseAccent(bot.accent),
      child: Text(bot.initial,
          style: TextStyle(color: Colors.white, fontWeight: FontWeight.w600, fontSize: radius * 0.9)),
    );
    if (bot.avatarVersion != 0 && api != null) {
      picture = SizedBox.square(
        dimension: radius * 2,
        child: ClipOval(
          child: AuthImage(api.avatarPath(bot), version: '${bot.avatarVersion}', semanticLabel: named ? bot.name : null, fallback: picture),
        ),
      );
    }
    if (!named) return ExcludeSemantics(child: picture);
    return Semantics(label: bot.name, child: ExcludeSemantics(child: picture));
  }
}

/// The message of an error for a person; API errors carry their own.
String errorText(Object error) => error is ApiException ? error.message : 'Something went wrong ($error)';
