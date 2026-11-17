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

  /// Whether the phone offers a conversation before the agent has a record:
  /// agy starts one only when the first message is sent (ADR-0062); Codex
  /// tells its record only from the first turn's hook (ADR-0069 §3).
  bool get chatBeforeRecord => this == agy || this == codex;

  /// Whether the phone shows only its state: no Chat reads pi (ADR-0069 §3).
  bool get stateOnly => this == pi;

  /// Whether the helper has the agent's own word from its first screen on
  /// (protocol §6.5: Claude's session file, agy's screen). Its process with
  /// neither a state nor a record is still behind a terminal dialog such as
  /// trust or login (ADR-0068 L1). Codex and pi say nothing before their
  /// first turn's hook.
  bool get selfReports => this == claude || this == agy;

  /// Whether files can go with a message (protocol §6.20; ADR-0025, ADR-0063).
  bool get chatAttachments => this == claude || this == codex || this == agy;

  /// Whether a message with files needs words: agy sends nothing for files
  /// alone (ADR-0063).
  bool get attachmentsNeedText => this == agy;

  static AgentKind of(String kind) => switch (kind) {
    'claude' => claude,
    'codex' => codex,
    'pi' => pi,
    'agy' => agy,
    _ => other,
  };
}
