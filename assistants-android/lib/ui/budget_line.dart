import 'package:flutter/material.dart';

import '../models/server_info.dart';
import 'format.dart';

/// Share of a daily cap from which the budget line turns amber.
const budgetWarning = 0.8;

/// Today's usage against the server's daily caps, e.g.
/// "Today: 212 of 3k requests · 4.1M of 30M tokens".
class BudgetLine extends StatelessWidget {
  const BudgetLine(this.info, {super.key});
  final ServerInfo info;

  static String text(ServerInfo i) {
    String part(int used, int limit, String what) =>
        limit > 0 ? '${compact(used)} of ${compact(limit)} $what' : '${compact(used)} $what';
    return 'Today: ${part(i.requests, i.requestLimit, 'requests')} · ${part(i.tokens, i.tokenLimit, 'tokens')}';
  }

  static bool high(ServerInfo i) =>
      (i.requestLimit > 0 && i.requests >= i.requestLimit * budgetWarning) ||
      (i.tokenLimit > 0 && i.tokens >= i.tokenLimit * budgetWarning);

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
