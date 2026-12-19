/// How a bot is named in one line, everywhere in the app.
library;

/// Longest role the server keeps (characters).
const roleLimit = 40;

/// The example the role's field shows, the same in every client.
const roleExample = 'e.g. Nutritionist';

/// "Dr. Lagos · Nutritionist": the name, and the role after it when
/// the bot has one. The name comes first, so that a line that is cut
/// keeps it. A bot without a role is its name.
String botLabel(String name, [String role = '']) {
  final r = role.replaceAll(RegExp(r'\s+'), ' ').trim();
  return r.isEmpty ? name : '$name · $r';
}
