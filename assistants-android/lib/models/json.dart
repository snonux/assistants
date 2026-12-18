/// Lenient readers for server JSON: a missing or mistyped field becomes a
/// default instead of a crash, so a server a level ahead of the app (new
/// fields, a changed type) degrades instead of breaking a screen.
library;

typedef Json = Map<String, dynamic>;

String str(Json j, String key, [String fallback = '']) {
  final v = j[key];
  return v is String ? v : fallback;
}

int integer(Json j, String key, [int fallback = 0]) {
  final v = j[key];
  return v is num ? v.toInt() : fallback;
}

bool flag(Json j, String key, [bool fallback = false]) {
  final v = j[key];
  return v is bool ? v : fallback;
}

DateTime? time(Json j, String key) {
  final v = j[key];
  if (v is! String || v.isEmpty) return null;
  final t = DateTime.tryParse(v);
  // Go's zero time ("0001-01-01T00:00:00Z") means "not set".
  return t == null || t.year < 1970 ? null : t;
}

Json obj(Json j, String key) {
  final v = j[key];
  return v is Json ? v : const {};
}

List<Json> objects(Json j, String key) {
  final v = j[key];
  return v is List ? v.whereType<Json>().toList() : const [];
}

List<String> strings(Json j, String key) {
  final v = j[key];
  return v is List ? v.whereType<String>().toList() : const [];
}
