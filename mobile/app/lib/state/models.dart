/// Shapes the whole app shares. Each area keeps its own in its file under
/// lib/state/ (sessions.dart, chat.dart, prompt.dart, connection.dart).
library;

/// Which agent runs in a pane (protocol §6.5 `agent.kind`, proto.Agents).
enum AgentKind {
  claude,
  codex,
  pi,
  agy,

  /// An agent the helper knows and this app does not.
  other;

  /// Whether the conversation starts only when the first message is sent.
  bool get chatBeforeRecord => this == agy;

  static AgentKind of(String kind) => switch (kind) {
    'claude' => claude,
    'codex' => codex,
    'pi' => pi,
    'agy' => agy,
    _ => other,
  };
}
