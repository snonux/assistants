import 'json.dart';

/// GET /api/info: what the client talks to and whether it can work.
class ServerInfo {
  const ServerInfo({
    this.name = 'assistants',
    this.api = 0,
    this.version = '',
    this.syncConflicts,
    this.syncPeer = false,
    this.ready = true,
    this.providers = const {},
    this.requests = 0,
    this.tokens = 0,
    this.requestLimit = 0,
    this.tokenLimit = 0,
    this.resetsAt,
    this.costUsd,
    this.costLimit = 0,
    this.shares = false,
    this.htmlExport = false,
    this.devicePairing = false,
    this.chatImport = false,
    this.images = const ImageBudget(),
    this.timezone = '',
    this.temporary = false,
    this.temporaryReason = '',
    this.browser = false,
    this.browserReason = '',
    this.vault = false,
    this.groupChat = false,
    this.branchTree = false,
    this.events = false,
  });

  final String name;
  final int api;
  final String version;
  final int? syncConflicts;
  final bool syncPeer;

  /// False until the starter bot exists (a fresh install needs seconds).
  final bool ready;
  final Map<String, bool> providers;

  /// Today's usage and the daily caps; a cap of 0 means none.
  final int requests;
  final int tokens;
  final int requestLimit;
  final int tokenLimit;
  final DateTime? resetsAt;

  /// What the providers charged today, in US dollars, where they say;
  /// null from a server that does not count it (before level 2). The
  /// cap is 0 for none.
  final double? costUsd;
  final double costLimit;

  /// Share links are switched on (`"shares": true`).
  final bool shares;
  final bool htmlExport;
  final bool devicePairing;
  final bool chatImport;

  /// Whether the server makes pictures, and how many of the day's it
  /// has made (level 3; all off and zero from an older server).
  final ImageBudget images;

  /// The IANA name of the zone the clock times of schedules are meant
  /// in (level 3); empty from an older server.
  final String timezone;

  /// A temporary chat can be made right now (level 4). False from an
  /// older server, and while the server makes none: a create then
  /// answers why, in a sentence.
  final bool temporary;

  /// Why none can be made right now (`temporary_reason`): the sentence
  /// a create would be refused with. Empty while one can be made, and
  /// from a server that does not say.
  final String temporaryReason;

  /// The server has a headless browser for the bots (level 6,
  /// `browser`). While it has none, [browserReason] is the sentence to
  /// show beside the disabled switch (empty when the server gave none).
  final bool browser;
  final String browserReason;

  /// The server keeps saved logins (level 6, `vault`).
  final bool vault;
  final bool groupChat;

  /// The tree of a chat's branches can be asked for (`GET …/tree`).
  final bool branchTree;

  /// It says when a list has changed (`GET /api/events`).
  final bool events;

  /// The server has what API level 6 added: the browser, its
  /// confirmations and the saved logins.
  bool get level6 => api >= 6;

  /// The server has what API level 7 added: a thinking level of its
  /// own for a scheduled task.
  bool get level7 => api >= 7;

  /// A bot can be given the browser: level 6 and a server that has one.
  bool get hasBrowser => level6 && browser;

  /// Saved logins can be kept: level 6 and a server with a vault.
  bool get hasVault => level6 && vault;

  /// Why a bot cannot be given the browser here; empty when it can.
  String get noBrowser => !level6
      ? tooOldFor('0.5.0')
      : browser
          ? ''
          : (browserReason.isEmpty ? 'This server has no browser.' : browserReason);

  /// Why no logins can be saved here; empty when they can.
  String get noVault => !level6 ? tooOldFor('0.5.0') : (vault ? '' : 'This server keeps no saved logins.');

  /// The server has what API level 5 added: a model of its own for a
  /// scheduled task and the history of its runs, a profile picture
  /// before the bot exists.
  bool get level5 => api >= 5;

  /// The server has what API level 4 added: temporary chats.
  bool get level4 => api >= 4;

  /// The server has what API level 3 added: scheduled tasks, generated
  /// pictures, /deepresearch and the files a bot wrote.
  bool get level3 => api >= 3;

  /// Pictures can be made: level 3, with an image model and its key.
  bool get canMakePictures => level3 && images.enabled;

  /// The server has what API level 2 added: fork, export, unread marks,
  /// `inline=image` on files. Screens hide those on an older server.
  bool get level2 => api >= 2;

  /// With no provider configured, no bot can answer.
  bool get canAnswer => providers.values.any((v) => v);

  factory ServerInfo.fromJson(Json j) {
    final usage = obj(j, 'usage');
    final limits = obj(j, 'limits');
    final conflicts = j['sync_conflicts'];
    return ServerInfo(
      name: str(j, 'name', 'assistants'),
      api: integer(j, 'api'),
      version: str(j, 'version'),
      syncConflicts: conflicts is int ? conflicts : null,
      syncPeer: flag(j, 'sync_peer'),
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
      costUsd: usage['cost_usd'] is num ? (usage['cost_usd'] as num).toDouble() : null,
      costLimit: limits['cost_usd'] is num ? (limits['cost_usd'] as num).toDouble() : 0,
      shares: flag(j, 'shares'),
      htmlExport: flag(j, 'html_export'),
      devicePairing: flag(j, 'device_pairing'),
      chatImport: flag(j, 'chat_import'),
      images: ImageBudget.fromJson(obj(j, 'images')),
      timezone: str(j, 'timezone'),
      temporary: flag(j, 'temporary'),
      temporaryReason: str(j, 'temporary_reason'),
      browser: flag(j, 'browser'),
      browserReason: str(j, 'browser_reason'),
      vault: flag(j, 'vault'),
      groupChat: flag(j, 'group_chat'),
      branchTree: flag(j, 'branch_tree'),
      events: flag(j, 'events'),
    );
  }
}

/// What every client says of something a server before [release] lacks.
String tooOldFor(String release) => 'The server is too old for this (it needs assistants $release or newer).';

/// `images` of GET /api/info: whether the server can make pictures
/// (it has an image model and the key for it), and today's count
/// against the daily cap (0: no cap).
class ImageBudget {
  const ImageBudget({this.enabled = false, this.model = '', this.used = 0, this.limit = 0});
  final bool enabled;
  final String model;
  final int used;
  final int limit;

  factory ImageBudget.fromJson(Json j) => ImageBudget(
        enabled: flag(j, 'enabled'),
        model: str(j, 'model'),
        used: integer(j, 'used'),
        limit: integer(j, 'limit'),
      );
}
