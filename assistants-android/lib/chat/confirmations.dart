/// What the bot's browser asks the person before it sends something
/// (docs/API.md, "Browser and vault"): the `browser_confirm` event and
/// the entries of `GET …/confirmations`, and the words the app has for
/// them. No widgets here.
///
/// Every string in a question comes from a web page (labels, values,
/// paths) or was typed by a model: it is shown as plain text, never
/// rendered as Markdown and never made into a link, and [plain] takes
/// out what could make a line look like another.
library;

import '../models/json.dart';

/// One field the browser typed and the request carries.
class ConfirmField {
  const ConfirmField(this.label, this.value, {this.masked = false});
  final String label;

  /// Dots for a password field ([masked]): the server never sends its value.
  final String value;
  final bool masked;
}

/// One held request of a submit: where it goes and what is in it.
class ConfirmRequest {
  const ConfirmRequest({
    required this.origin,
    this.path = '',
    this.method = '',
    this.fields = const [],
    this.files = const [],
    this.otherFields = const [],
  });
  final String origin;
  final String path;
  final String method;
  final List<ConfirmField> fields;

  /// The names of the files a file field sends.
  final List<String> files;

  /// Names (never values) of what the request carries that the browser
  /// did not type.
  final List<String> otherFields;

  factory ConfirmRequest.fromJson(Json j) => ConfirmRequest(
        origin: plain(str(j, 'origin')),
        path: plain(str(j, 'path')),
        method: plain(str(j, 'method')),
        fields: [
          for (final f in objects(j, 'fields'))
            ConfirmField(plain(str(f, 'label')), plain(str(f, 'value')), masked: flag(f, 'masked')),
        ],
        files: strings(j, 'files').map(plain).toList(),
        otherFields: strings(j, 'other_fields').map(plain).toList(),
      );
}

/// A question that waits for the person.
class Confirmation {
  const Confirmation({
    required this.id,
    required this.kind,
    this.text = '',
    this.recipient = '',
    this.requests = const [],
    this.loginLabel = '',
    this.loginOrigin = '',
    this.loginUsername = '',
    this.expiresAt,
  });

  final String id;

  /// `submit` (a form or request would be sent) or `login` (a saved
  /// login would be typed into the page). Anything else is shown as a
  /// submit, with the server's text: a kind a later server adds is
  /// still a question about sending.
  final String kind;

  /// The whole question in the server's words; enough by itself.
  final String text;
  final String recipient;
  final List<ConfirmRequest> requests;
  final String loginLabel;
  final String loginOrigin;
  final String loginUsername;
  final DateTime? expiresAt;

  bool get isMail => kind == 'mail';
  bool get isLogin => kind == 'login';

  /// Where the data goes: shown above everything else.
  String get origin => isMail ? recipient : isLogin ? loginOrigin : (requests.isEmpty ? '' : requests.first.origin);

  String get title => isMail ? 'Send this email?' : isLogin ? 'Sign in with a saved login?' : 'Send this form?';
  String get yesLabel => isLogin ? 'Sign in' : 'Send';
  String get noLabel => isLogin ? 'Don\'t sign in' : 'Don\'t send';

  /// Null without an id: nothing could be answered.
  static Confirmation? fromJson(Json j, {DateTime Function()? now}) {
    final id = str(j, 'id');
    if (id.isEmpty) return null;
    final login = obj(j, 'login');
    var expires = time(j, 'expires_at');
    // The event also says how long is left, which does not depend on
    // this phone's clock being right.
    final left = j['expires_in_seconds'];
    if (left is num && now != null) expires = now().add(Duration(seconds: left.toInt()));
    return Confirmation(
      id: id,
      kind: str(j, 'kind', 'submit'),
      text: plain(str(j, 'text'), lines: true),
      recipient: plain(str(j, 'recipient')),
      requests: objects(j, 'requests').map(ConfirmRequest.fromJson).toList(),
      loginLabel: plain(str(login, 'label')),
      loginOrigin: plain(str(login, 'origin')),
      loginUsername: plain(str(login, 'username')),
      expiresAt: expires,
    );
  }

  /// The line that stays when the question has closed. [answer] is the
  /// event's: yes, no, expired or aborted; `gone` for a 404 on the
  /// answer (somebody else answered, or its time was up).
  String outcome(String answer) {
    if (answer == 'gone') return goneNote;
    if (isLogin) {
      return switch (answer) {
        'yes' => 'You allowed the saved login $loginLabel.',
        'no' => 'Saved login not used: you declined.',
        'expired' => 'Saved login not used: nobody answered in time.',
        _ => 'Saved login not used: the run was stopped.',
      };
    }
    return switch (answer) {
      'yes' => 'You allowed sending to $origin.',
      'no' => 'Not sent: you declined.',
      'expired' => 'Not sent: nobody answered in time.',
      _ => 'Not sent: the run was stopped.',
    };
  }
}

/// The note for a question that was not waiting any more.
const goneNote = 'This question was already answered or has expired.';

/// The mark of a chat whose bot waits for an answer.
const waitingMark = 'waiting for you';

final _control = RegExp(r'[\u0000-\u0008\u000B-\u001F\u007F\u0080-\u009F\u200B-\u200F\u202A-\u202E\u2060-\u2069\uFEFF]');

/// A string of a page as one honest line: control characters and the
/// characters that reorder or hide text (bidi overrides, zero-width)
/// are taken out, so "evil.test" cannot be made to read "example.org".
/// With [lines] the line breaks stay (the server's own text has them).
String plain(String s, {bool lines = false}) {
  var t = s.replaceAll(_control, '');
  t = lines ? t.replaceAll('\t', ' ') : t.replaceAll(RegExp(r'\s+'), ' ');
  return t.trim();
}

/// "1:47", or "0:00" when the time is up; empty without a deadline.
String countdown(DateTime? expires, DateTime now) {
  if (expires == null) return '';
  final left = expires.difference(now).inSeconds;
  final s = left < 0 ? 0 : left;
  return '${s ~/ 60}:${(s % 60).toString().padLeft(2, '0')}';
}
