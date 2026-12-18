import 'json.dart';

/// GET /api/info: what the client talks to and whether it can work.
class ServerInfo {
  const ServerInfo({
    this.name = 'assistants',
    this.api = 0,
    this.version = '',
    this.ready = true,
    this.providers = const {},
    this.requests = 0,
    this.tokens = 0,
    this.requestLimit = 0,
    this.tokenLimit = 0,
    this.resetsAt,
  });

  final String name;
  final int api;
  final String version;

  /// False until the starter bot exists (a fresh install needs seconds).
  final bool ready;
  final Map<String, bool> providers;

  /// Today's usage and the daily caps; a cap of 0 means none.
  final int requests;
  final int tokens;
  final int requestLimit;
  final int tokenLimit;
  final DateTime? resetsAt;

  /// With no provider configured, no bot can answer.
  bool get canAnswer => providers.values.any((v) => v);

  factory ServerInfo.fromJson(Json j) {
    final usage = obj(j, 'usage');
    final limits = obj(j, 'limits');
    return ServerInfo(
      name: str(j, 'name', 'assistants'),
      api: integer(j, 'api'),
      version: str(j, 'version'),
      ready: flag(j, 'ready', true),
      providers: {
        for (final e in obj(j, 'providers').entries)
          if (e.value is bool) e.key: e.value as bool,
      },
      requests: integer(usage, 'requests'),
      tokens: integer(usage, 'tokens'),
      requestLimit: integer(limits, 'requests'),
      tokenLimit: integer(limits, 'tokens'),
      resetsAt: time(j, 'resets_at'),
    );
  }
}
