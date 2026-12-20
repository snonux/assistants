import 'package:flutter/material.dart';

import '../chat/confirmations.dart';
import '../models/json.dart';
import '../net/api.dart';
import 'chat/chat_screen.dart';

/// The notification carries no chat identity. Open an authenticated list of
/// questions still waiting, then let the ordinary chat card confirm one.
class ApprovalInbox extends StatefulWidget {
  const ApprovalInbox({super.key, required this.api});
  final ApiClient api;

  @override
  State<ApprovalInbox> createState() => _ApprovalInboxState();
}

class _ApprovalInboxState extends State<ApprovalInbox> {
  late Future<List<Json>> _waiting = widget.api.confirmationsAll();

  void _refresh() => setState(() => _waiting = widget.api.confirmationsAll());

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: const Text('Browser approvals'),
      actions: [IconButton(onPressed: _refresh, icon: const Icon(Icons.refresh), tooltip: 'Refresh approvals')],
    ),
    body: FutureBuilder<List<Json>>(
      future: _waiting,
      builder: (context, pending) {
        if (pending.connectionState != ConnectionState.done) {
          return const Center(child: CircularProgressIndicator());
        }
        if (pending.hasError) {
          return const Center(child: Text('Could not check for waiting approvals. Refresh to try again.'));
        }
        final questions = pending.data ?? const [];
        if (questions.isEmpty) {
          return const Center(child: Text('No browser approvals are waiting.'));
        }
        return ListView(
          children: [
            for (final q in questions)
              if (q['bot_id'] case final String bot)
                if (q['chat_id'] case final String chat) _question(q, bot, chat),
          ],
        );
      },
    ),
  );

  Widget _question(Json data, String bot, String chat) {
    final question = Confirmation.fromJson(data);
    if (question == null) return const SizedBox.shrink();
    return ListTile(
      title: Text(question.title),
      subtitle: question.origin.isEmpty ? null : Text(question.origin),
      trailing: const Icon(Icons.chevron_right),
      onTap: () async {
        await Navigator.of(context).push(
          MaterialPageRoute<void>(
            builder: (_) => ChatScreen(botId: bot, chatId: chat),
          ),
        );
        if (mounted) _refresh();
      },
    );
  }
}
