/// The bytes on the wire: HTTP requests and websockets.
///
/// An interface so tests can put a scripted server behind the whole app
/// (test/fakes.dart); [IoTransport] is the real one, on dart:io.
library;

import 'dart:async';
import 'dart:convert';
import 'dart:io';

/// An HTTP answer, read completely. Header names are lower case.
class HttpReply {
  const HttpReply(this.status, this.body, [this.headers = const {}]);

  final int status;
  final List<int> body;
  final Map<String, String> headers;

  /// Decoded leniently: something else answering at this address (a
  /// captive portal, an error page) must come out as "no server here",
  /// not as a decoding error.
  String get text => utf8.decode(body, allowMalformed: true);

  /// The body as a JSON object, or null when it is not one.
  Map<String, dynamic>? get json {
    try {
      final decoded = jsonDecode(text);
      return decoded is Map<String, dynamic> ? decoded : null;
    } on FormatException {
      return null;
    }
  }
}

/// Why nothing came back at all: the server could not be reached, TLS
/// failed, or it took too long.
class TransportException implements Exception {
  const TransportException(this.message);
  final String message;

  @override
  String toString() => message;
}

/// A text websocket. [messages] ends when the connection does, for any
/// reason.
abstract class WireSocket {
  Stream<String> get messages;
  void send(String text);
  Future<void> close();
}

/// Upload progress: bytes handed to the network so far, of [total].
typedef Progress = void Function(int sent, int total);

abstract class Transport {
  Future<HttpReply> request(
    String method,
    Uri url, {
    Map<String, String> headers = const {},
    List<int>? body,
    Progress? onProgress,
  });

  Future<WireSocket> connect(Uri url, Map<String, String> headers);
}

const _connectTimeout = Duration(seconds: 15);

/// A request without an answer after this long is given up. Uploads of
/// 25 MB over a slow phone link need the generous bound.
const _requestTimeout = Duration(minutes: 3);

/// Dead links are noticed by a missing pong (control frames) as well as
/// by the server's JSON ping.
const _pingInterval = Duration(seconds: 20);

class IoTransport implements Transport {
  IoTransport() : _client = HttpClient()..connectionTimeout = _connectTimeout;

  final HttpClient _client;

  @override
  Future<HttpReply> request(
    String method,
    Uri url, {
    Map<String, String> headers = const {},
    List<int>? body,
    Progress? onProgress,
  }) async {
    try {
      return await _send(method, url, headers, body, onProgress).timeout(_requestTimeout);
    } on TimeoutException {
      throw const TransportException('The server did not answer in time');
    } on IOException catch (e) {
      throw TransportException(describeIoError(e));
    }
  }

  Future<HttpReply> _send(
      String method, Uri url, Map<String, String> headers, List<int>? body, Progress? onProgress) async {
    final request = await _client.openUrl(method, url);
    if (url.path.contains('/api/devices/')) request.followRedirects = false;
    headers.forEach(request.headers.set);
    if (body != null) {
      request.contentLength = body.length;
      await request.addStream(_chunks(body, onProgress));
    }
    final response = await request.close();
    final bytes = await response.fold<List<int>>(<int>[], (all, chunk) => all..addAll(chunk));
    final replyHeaders = <String, String>{};
    response.headers.forEach((name, values) => replyHeaders[name.toLowerCase()] = values.join(', '));
    return HttpReply(response.statusCode, bytes, replyHeaders);
  }

  /// The body in 64 KiB pieces, reporting each one, so a large upload can
  /// show its progress.
  Stream<List<int>> _chunks(List<int> body, Progress? onProgress) async* {
    const size = 64 * 1024;
    for (var start = 0; start < body.length; start += size) {
      final end = start + size < body.length ? start + size : body.length;
      yield body.sublist(start, end);
      onProgress?.call(end, body.length);
    }
  }

  /// A handshake that completes after the timeout gave up on it is closed,
  /// or it would stay open with nobody reading it.
  @override
  Future<WireSocket> connect(Uri url, Map<String, String> headers) async {
    final pending = WebSocket.connect(url.toString(), headers: headers, customClient: _client);
    try {
      final socket = await pending.timeout(_connectTimeout);
      socket.pingInterval = _pingInterval;
      return _IoSocket(socket);
    } on TimeoutException {
      unawaited(pending.then<void>((late) => late.close(), onError: (Object _) {}));
      throw const TransportException('The server did not answer in time');
    } on WebSocketException catch (e) {
      throw TransportException('The chat stream was refused (${e.message})');
    } on IOException catch (e) {
      throw TransportException(describeIoError(e));
    }
  }
}

String describeIoError(IOException e) {
  if (e is SocketException) return 'Cannot reach the server (${e.message})';
  if (e is TlsException) return 'TLS error (${e.message})';
  // Not the exception as it is: it carries the whole address, which
  // filled four lines above the chat and says nothing to a person.
  if (e is HttpException) return 'The server closed the connection';
  return 'Connection error ($e)';
}

class _IoSocket implements WireSocket {
  _IoSocket(this._socket);
  final WebSocket _socket;

  @override
  Stream<String> get messages => _socket.where((m) => m is String).cast<String>();

  @override
  void send(String text) {
    // A send after the link dropped would throw; the end of [messages] is
    // what tells the owner, so the write is simply skipped.
    if (_socket.readyState == WebSocket.open) _socket.add(text);
  }

  @override
  Future<void> close() => _socket.close(WebSocketStatus.normalClosure);
}
