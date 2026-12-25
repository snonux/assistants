/// Times and numbers the way the lists show them.
library;

import 'package:flutter/material.dart';

import '../chat/messages.dart';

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

/// A token count the short way, as the web UI writes it: 950, 1.9k,
/// 12.3k, 128k, 1M (one decimal below a hundred thousand, unlike
/// [compact]).
String tokenCount(num n) {
  if (n < 1000) return '${n.round()}';
  if (n < 999950) return n < 100000 ? '${_one(n / 1000)}k' : '${(n / 1000).round()}k';
  return '${_one(n / 1000000)}M';
}

/// The quiet line under an answer: the model and what the server
/// measured, e.g. "gemma4 31B · 42 tok/s · first token 0.8 s · prefill
/// 1.9k tok/s". What is not known (absent or zero) is left out; empty
/// when nothing is.
String answerFooter(String model, AnswerStats? stats) {
  final speed = stats?.tokensPerSecond ?? 0, ttft = stats?.ttftMs ?? 0, prefill = stats?.prefillTokensPerSecond ?? 0;
  return [
    if (model.isNotEmpty) model,
    if (speed > 0) '${speed < 10 ? speed.toStringAsFixed(1) : speed.round()} tok/s',
    if (ttft > 0) 'first token ${(ttft / 1000).toStringAsFixed(1)} s',
    if (prefill > 0) 'prefill ${tokenCount(prefill)} tok/s',
  ].join(' · ');
}

/// [footer] with each figure held to its unit: a line may end anywhere
/// but inside "42 tok/s", whose slash too Android takes for a place to
/// break.
String keepUnits(String footer) => footer
    .replaceAllMapped(RegExp(r'(\d[\d.kM]*) (tok/s|s)(?= ·|$)'), (m) => '${m[1]}\u00a0${m[2]}')
    .replaceAll('tok/s', 'tok/\u2060s');

/// The chat's context size against the model's window: "12.3k / 128k
/// (10%)"; without a known window just "12.3k tokens"; empty when the
/// size is not known.
String contextSize(int? tokens, int window) {
  if (tokens == null || tokens == 0) return '';
  if (window <= 0) return '${tokenCount(tokens)} tokens';
  return '${tokenCount(tokens)} / ${tokenCount(window)} (${(100 * tokens / window).round()}%)';
}

/// Dollars as the budget line writes them: "$0.41", "$5", "$12.30",
/// and fractions of a cent with a third digit ("$0.004").
String usd(double amount) {
  if (amount > 0 && amount < 0.01) return '\$${amount.toStringAsFixed(3)}';
  final s = amount.toStringAsFixed(2);
  return '\$${s.endsWith('.00') ? s.substring(0, s.length - 3) : s}';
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
