/// Times and numbers the way the lists show them.
library;

import 'package:flutter/material.dart';

const _months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const _days = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];

/// "now", "5 min", "3 h", "yesterday", "Tue", "12 Dec", "12 Dec 2025".
String relativeTime(DateTime? when, {DateTime? now}) {
  if (when == null) return '';
  final n = now ?? DateTime.now();
  final t = when.toLocal();
  final ago = n.difference(t);
  if (ago.inMinutes < 1) return 'now';
  if (ago.inHours < 1) return '${ago.inMinutes} min';
  final today = DateTime(n.year, n.month, n.day);
  final day = DateTime(t.year, t.month, t.day);
  final days = today.difference(day).inDays;
  if (days == 0) return '${ago.inHours} h';
  if (days == 1) return 'yesterday';
  if (days < 7) return _days[t.weekday - 1];
  final date = '${t.day} ${_months[t.month - 1]}';
  return t.year == n.year ? date : '$date ${t.year}';
}

/// 4100000 → "4.1M", 212 → "212".
String compact(int n) {
  if (n >= 1000000) return '${_one(n / 1000000)}M';
  if (n >= 10000) return '${(n / 1000).round()}k';
  if (n >= 1000) return '${_one(n / 1000)}k';
  return '$n';
}

String _one(double x) {
  final s = x.toStringAsFixed(1);
  return s.endsWith('.0') ? s.substring(0, s.length - 2) : s;
}

String fileSize(int bytes) {
  if (bytes >= 1024 * 1024) return '${_one(bytes / (1024 * 1024))} MB';
  if (bytes >= 1024) return '${(bytes / 1024).round()} KB';
  return '$bytes B';
}

/// "#rrggbb" as a colour; the logo's blue when it does not parse.
Color parseAccent(String hex) {
  final h = hex.startsWith('#') ? hex.substring(1) : hex;
  final v = int.tryParse(h, radix: 16);
  if (v == null || h.length != 6) return const Color(0xFF4F6BED);
  return Color(0xFF000000 | v);
}

String accentHex(Color c) {
  final rgb = c.toARGB32() & 0xFFFFFF;
  return '#${rgb.toRadixString(16).padLeft(6, '0')}';
}

/// Amber, for budget and vision warnings; readable on light and dark.
Color warningColor(BuildContext context) =>
    Theme.of(context).brightness == Brightness.dark ? const Color(0xFFFFC857) : const Color(0xFF9A6700);
