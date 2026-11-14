import 'package:flutter/foundation.dart';

import 'models.dart';
import 'prompt.dart';

// Track A (messages, activity, projects) owns this file and may reshape it.

/// What a session shows in the lists (DESIGN-mobile §3.2, DESIGN §9.2).
enum SessionState {
  /// No agent in the session's pane.
  noAgent,
  idle,
  running,

  /// The agent waits for you: a permission or a question.
  waiting,

  /// A dialog the user opened in the terminal (/model…): not waiting for
  /// you (§6.6).
  dialog,

  /// The last turn ended in an error.
  error,
}

/// What a running agent is doing: a verb and its object (`正在读取`,
/// `SearchPage.tsx`); the object is set in monospace.
@immutable
class StepView {
  const StepView(this.verb, [this.object]);
  final String verb;
  final String? object;
}

/// One tmux session as the lists show it.
@immutable
class SessionView {
  const SessionView({
    required this.id,
    required this.name,
    required this.title,
    required this.project,
    required this.path,
    required this.created,
    this.agent,
    this.state = SessionState.noAgent,
    this.lastEventAt,
    this.waitingSince,
    this.turnStartedAt,
    this.preview,
    this.step,
    this.unread = false,
    this.prompt,
  });

  /// tmux's session id (`$3`): stable while the session lives.
  final String id;

  /// tmux's session name (`ph-web-1`).
  final String name;

  /// The row's title (DESIGN §9.2's rules). Untrusted text.
  final String title;

  /// The project's name, or the folder's when it is in none.
  final String project;

  /// session_path.
  final String path;
  final DateTime created;

  final AgentKind? agent;
  final SessionState state;

  /// The last turn-level event: a message sent, a turn ended, an error, a
  /// wait began (§3.1). Tool calls do not count.
  final DateTime? lastEventAt;
  final DateTime? waitingSince;
  final DateTime? turnStartedAt;

  /// Idle: the reply's start; error: the reason. Untrusted text.
  final String? preview;

  /// Running: what it is doing now.
  final StepView? step;

  /// A turn ended and the user has not opened the session since.
  final bool unread;

  /// Waiting: what it asks, for the card on the Messages page (§3.3).
  final PromptView? prompt;
}

/// A turn-level event of some session, for the Activity page (§7).
enum ActivityKind { turnStarted, turnEnded, waiting, error }

@immutable
class ActivityEvent {
  const ActivityEvent({required this.sessionId, required this.kind, required this.at, this.text});
  final String sessionId;
  final ActivityKind kind;
  final DateTime at;

  /// What the user said, the reply's start, the question or the error.
  final String? text;
}

/// The sessions on the server and their events.
abstract class SessionsSource implements Listenable {
  List<SessionView> get sessions;
  List<ActivityEvent> get activity;

  /// The session opened: its unread mark goes.
  void markSeen(String sessionId);
}
