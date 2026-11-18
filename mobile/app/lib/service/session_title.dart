import 'package:phroura_core/phroura_core.dart';

import 'live_chats.dart' show sessionAgentPane;

/// The titles a whole sessions.list gave conversations (protocol §6.7), by
/// agent and conversation id. A conversation listed without one has none.
class ConversationTitles {
  var _titles = const <(String, String), String>{};

  /// Takes the place of what the last listing said: what it no longer lists
  /// has no title.
  void learn(Iterable<SessionRecord> records) {
    final titles = <(String, String), String>{};
    for (final r in records) {
      if (r.title.trim().isNotEmpty) titles.putIfAbsent((r.agent, r.id), () => r.title);
    }
    _titles = titles;
  }

  String? of(PaneAgent agent) {
    final id = agent.sessionId;
    return id == null || id.isEmpty ? null : _titles[(agent.kind, id)];
  }
}

/// What the phone calls a session, in its row and in its notices (DESIGN
/// §9.6): the title of its agent's conversation, a spawned child's name, else
/// tmux's name. Server text: clean it where it shows.
String sessionTitle(TmuxSession s, [ConversationTitles? titles]) {
  final agent = sessionAgentPane(s)?.agent;
  final spawned = s.spawn?['name'];
  return (agent == null ? null : titles?.of(agent)) ??
      (spawned is String && spawned.trim().isNotEmpty ? spawned : s.name);
}
