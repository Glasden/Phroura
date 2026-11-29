/// Shapes the whole app shares. Each area keeps its own in its file under
/// lib/state/ (sessions.dart, chat.dart, prompt.dart, connection.dart).
library;

/// Which agent runs in a pane (protocol §6.5 `agent.kind`, proto.Agents).
enum AgentKind {
  claude,
  codex,
  pi,
  agy,
  opencode,

  /// An agent the helper knows and this app does not.
  other;

  /// Whether the phone offers a conversation before the agent has a record:
  /// agy starts one only when the first message is sent (ADR-0062); Codex
  /// tells its record only from the first turn's hook (ADR-0069 §3); OpenCode's
  /// home screen starts a session with the first message (ADR-0076, ADR-0080).
  bool get chatBeforeRecord => this == agy || this == codex || this == opencode;

  /// Whether the model and level are the TUI's own, read and set through its
  /// pane with a binding (protocol §6.16, §6.23; ADR-0079, ADR-0080).
  bool get liveModels => this == pi || this == opencode || this == agy;

  /// Whether the model picker offers Planner and Executor (§6.16).
  bool get modelRoles => this == agy;

  /// Whether /effort opens the picker at the level controls.
  bool get levelCommand => this == claude || this == agy;

  /// Whether the helper expects state from the agent's first screen (protocol
  /// §6.5: Claude's session file, agy's screen). Its process with neither a
  /// state nor a record is still behind a terminal dialog such as trust or
  /// login (ADR-0068 L1). Codex reports through hooks. Pi can supply state
  /// through its managed extension; the phone also handles Pi without it.
  bool get selfReports => this == claude || this == agy;

  /// Whether files can go with a message (protocol §6.20; ADR-0025, ADR-0063).
  bool get chatAttachments => this == claude || this == codex || this == agy;

  /// Whether serve lists files under its directory for it (protocol §6.40):
  /// the quick shell completes paths only for these (ADR-0134 §5).
  bool get chatFiles => this == claude || this == codex || this == agy;

  /// Whether the TUI supports steering and queue actions (ADR-0098).
  bool get chatSteer => this == claude || this == codex || this == agy;

  /// Whether it can queue a follow-up for after the running turn (§6.20).
  bool get chatSteerTurn => this == codex;

  /// Whether steering delivers immediately, past the point of withdrawal (ADR-0100).
  bool get steerNow => this == agy;

  /// Whether a message with files needs words: agy sends nothing for files
  /// alone (ADR-0063).
  bool get attachmentsNeedText => this == agy;

  /// Whether its records can be searched (protocol §6.28, ADR-0074).
  bool get searchable => this == claude || this == codex || this == agy;

  /// Whether an interrupted turn leaves no marker in the transcript, so a
  /// trailing user turn without a reply shows as interrupted on returning from
  /// running to idle (ADR-0090 §3).
  bool get inferInterrupted => this == agy;

  static AgentKind of(String kind) => switch (kind) {
    'claude' => claude,
    'codex' => codex,
    'pi' => pi,
    'agy' => agy,
    'opencode' => opencode,
    _ => other,
  };
}
