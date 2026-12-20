import 'package:flutter/material.dart';

import '../models/server_info.dart';
import 'format.dart';

/// Share of a daily cap from which the budget line turns amber.
const budgetWarning = 0.8;

/// Today's usage against the server's daily caps, e.g.
/// "Today: 212 of 3k requests · 4.1M of 30M tokens · $0.41 of $5 · 3 of
/// 20 pictures" (the pictures only where the server makes them).
class BudgetLine extends StatelessWidget {
  const BudgetLine(this.info, {super.key});
  final ServerInfo info;

  static String text(ServerInfo i) {
    // Near a cap "3k of 3k" must not hide that a few requests are left.
    String figure(int used, int limit) => limit > 0 && used < limit && limit - used < 1000 ? '$used' : compact(used);
    String part(int used, int limit, String what) =>
        limit > 0 ? '${figure(used, limit)} of ${compact(limit)} $what' : '${compact(used)} $what';
    return [
      'Today: ${part(i.requests, i.requestLimit, 'requests')}',
      part(i.tokens, i.tokenLimit, 'tokens'),
      // What the providers charged, from a server that counts it.
      if (i.costUsd != null) i.costLimit > 0 ? '${usd(i.costUsd!)} of ${usd(i.costLimit)}' : usd(i.costUsd!),
      if (i.canMakePictures) pictures(i.images),
    ].join(' · ');
  }

  /// "3 of 20 pictures", "1 picture" without a cap.
  static String pictures(ImageBudget b) =>
      b.limit > 0 ? '${b.used} of ${b.limit} pictures' : '${b.used} ${b.used == 1 ? 'picture' : 'pictures'}';

  static bool high(ServerInfo i) =>
      (i.requestLimit > 0 && i.requests >= i.requestLimit * budgetWarning) ||
      (i.tokenLimit > 0 && i.tokens >= i.tokenLimit * budgetWarning) ||
      (i.costLimit > 0 && (i.costUsd ?? 0) >= i.costLimit * budgetWarning) ||
      (i.canMakePictures && i.images.limit > 0 && i.images.used >= i.images.limit * budgetWarning);

  @override
  Widget build(BuildContext context) {
    final style = Theme.of(context).textTheme.bodySmall;
    final warn = high(info);
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 4),
      child: Row(children: [
        if (warn) Icon(Icons.warning_amber_rounded, size: 16, color: warningColor(context)),
        if (warn) const SizedBox(width: 4),
        Expanded(
          child: Text(text(info), style: warn ? style?.copyWith(color: warningColor(context)) : style),
        ),
      ]),
    );
  }
}
