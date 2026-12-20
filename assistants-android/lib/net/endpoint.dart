/// Where the server is and how to log in to it.
library;

import 'dart:convert';

/// The API level this app speaks (docs/API.md, "API, level 7"). Compared
/// with `api` of GET /api/info by the server test. What a level added is
/// only used when the server has it (`ServerInfo.level2`, `level3`, `level4`, `level5`, `level6`, `level7`): the
/// app works with an older server, without those features.
const appApiLevel = 7;

/// The app's version, as /about says it: the versionName of
/// pubspec.yaml (a test holds the two together).
const appVersion = '0.6.0';

/// Address and credentials of the server: all a request needs.
class Endpoint {
  const Endpoint(this.base, {this.token = '', this.username = '', this.password = ''});

  /// The server's base URL, ending in "/", e.g. https://bots.example.org/.
  final Uri base;

  /// The server's password, sent as X-Assistants-Token on every request
  /// (the header keeps its old name).
  final String token;

  /// The reverse proxy's basic-auth login; empty when there is none.
  final String username;
  final String password;

  /// Sent on every request and on the websocket upgrade. The token goes in
  /// its own header so `Authorization` stays free for the proxy's basic
  /// auth; no Origin is sent, which is how the server tells a native
  /// client from a cross-site browser request.
  Map<String, String> get headers => {
        if (token.isNotEmpty) 'X-Assistants-Token': token,
        if (username.isNotEmpty) 'Authorization': basicAuth(username, password),
      };

  /// [path] (absolute, e.g. "/api/info") under the base URL, which may
  /// itself carry a path prefix behind a proxy.
  Uri resolve(String path, [Map<String, String>? query]) {
    final prefix = base.path.endsWith('/') ? base.path.substring(0, base.path.length - 1) : base.path;
    return base.replace(path: '$prefix$path', queryParameters: query == null || query.isEmpty ? null : query);
  }

  /// The websocket address of [path]: ws for http, wss for https.
  Uri socket(String path, Map<String, String> query) {
    final http = resolve(path, query);
    return http.replace(scheme: http.scheme == 'https' ? 'wss' : 'ws');
  }
}

String basicAuth(String user, String password) =>
    'Basic ${base64Encode(utf8.encode('$user:$password'))}';

/// Turns what a user types ("bots.example.org", "https://host/bots") into a
/// base URL with a scheme and a path ending in "/".
Uri normalizeBaseUrl(String input) {
  var text = input.trim();
  if (!text.contains('://')) text = 'https://$text';
  final uri = Uri.parse(text);
  final path = uri.path.endsWith('/') ? uri.path : '${uri.path}/';
  return Uri(
    scheme: uri.scheme.toLowerCase(),
    host: uri.host,
    port: uri.hasPort ? uri.port : null,
    path: path,
  );
}

/// Null when [input] is a usable server address, else what is wrong.
String? validateServerUrl(String input) {
  if (input.trim().isEmpty) return 'Enter the server address';
  final Uri uri;
  try {
    uri = normalizeBaseUrl(input);
  } on FormatException {
    return 'Not a valid address';
  }
  if (uri.host.isEmpty) return 'Not a valid address';
  if (uri.scheme != 'https' && uri.scheme != 'http') {
    return 'The address must start with https:// or http://';
  }
  return null;
}
