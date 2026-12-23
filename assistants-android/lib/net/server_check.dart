/// The setup screen's "Test": three steps, each with its own message, so a
/// wrong proxy login, a wrong password and an old server are told
/// apart instead of all being "cannot connect".
library;

import '../models/server_info.dart';
import 'api.dart';
import 'endpoint.dart';
import 'transport.dart';

class CheckResult {
  const CheckResult(this.ok, this.message, [this.info]);

  /// Whether the app can work with this server.
  final bool ok;
  final String message;
  final ServerInfo? info;
}

Future<CheckResult> checkServer(Endpoint endpoint, Transport transport) async {
  final reach = await _health(endpoint, transport);
  if (reach != null) return CheckResult(false, reach);
  final ServerInfo info;
  try {
    info = await ApiClient(endpoint, transport).info();
  } on ApiException catch (e) {
    return CheckResult(false, _tokenMessage(e));
  }
  return CheckResult(true, levelMessage(info), info);
}

/// Step 1: GET /healthz, with the proxy login but before the password
/// matters. Null when the server answers.
Future<String?> _health(Endpoint endpoint, Transport transport) async {
  final HttpReply reply;
  try {
    reply = await transport.request('GET', endpoint.resolve('/healthz'), headers: endpoint.headers);
  } on TransportException catch (e) {
    return e.message;
  }
  if (reply.status == 200) return null;
  final error = errorOf(reply);
  // /healthz needs no password, so a 401 here is the proxy's (the check of
  // the JSON body in errorOf agrees, and words it by the challenge).
  if (error.kind == ApiFailure.proxyAuth) {
    return '${error.message}. Check the user name and password, or leave both empty if there '
        'is no proxy login.';
  }
  return 'No assistants server at this address (HTTP ${reply.status})';
}

/// Step 2: GET /api/info with the password.
String _tokenMessage(ApiException e) => switch (e.kind) {
      ApiFailure.tokenAuth => e.message.endsWith('.') ? e.message : '${e.message}.', // the server's own text ends its sentence
      ApiFailure.proxyAuth => e.message,
      ApiFailure.network => e.message,
      _ => 'No assistants API at this address (${e.message})',
    };

/// Step 3: the API level of the server against the app's.
String levelMessage(ServerInfo info) {
  final who = 'Connected to ${info.name} ${info.version}'.trim();
  if (info.api == appApiLevel) return '$who.';
  if (info.api > appApiLevel) {
    return '$who. The server is newer (API level ${info.api}, this app speaks $appApiLevel): '
        'everything here works, update the app for the rest.';
  }
  return '$who. The server is older (API level ${info.api}, this app speaks $appApiLevel): '
      'what it does not have yet is hidden in the app; update the server for the rest.';
}
