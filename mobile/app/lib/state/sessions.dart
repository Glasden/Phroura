import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart' show ChatSearchHit;

import 'models.dart';
import 'prompt.dart';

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
  const StepView(this.verb, [this.object, this.brief]);
  final String verb;
  final String? object;

  /// The verb alone, for the Activity page's step box (`读取`); [verb] when
  /// null.
  final String? brief;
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
    this.stateKnown = true,
    this.lastEventAt,
    this.waitingSince,
    this.turnStartedAt,
    this.preview,
    this.step,
    this.stepAt,
    this.steps = 0,
    this.filesChanged,
    this.unread = false,
    this.prompt,
    this.attached = false,
    this.spawned = false,
    this.coordinator = false,
    this.launching,
    this.stalled = false,
    this.server = '',
    this.serverName,
  });

  /// tmux's session id (`$3`): stable while the session lives. In the
  /// interface's lists, with its server's in front ([sessionKey]).
  final String id;

  /// The server's id; empty within one server's own source.
  final String server;

  /// What the rows call the server: only with several (DESIGN-mobile §16.2).
  final String? serverName;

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

  /// The agent said what it is doing: [state] idle without it is only the
  /// default, which the state-only page must not read as a finished turn.
  final bool stateKnown;

  /// The last turn-level event: a message sent, a turn ended, an error, a
  /// wait began (§3.1). Tool calls do not count.
  final DateTime? lastEventAt;
  final DateTime? waitingSince;
  final DateTime? turnStartedAt;

  /// Idle: the reply's start; error: the reason. Untrusted text.
  final String? preview;

  /// Running: what it is doing now, since when, and how many steps this
  /// turn has taken so far. The activity strip shows the step that changed
  /// last (§4).
  final StepView? step;
  final DateTime? stepAt;
  final int steps;

  /// How many files the last turn changed, when it changed any.
  final int? filesChanged;

  /// A turn ended and the user has not opened the session since.
  final bool unread;

  /// Waiting: what it asks, for the card on the Messages page (§3.3).
  final PromptView? prompt;

  /// A desktop has it open (tmux's attached count), for the close dialog
  /// (ADR-0068 §5).
  final bool attached;

  /// An agent sent it out (protocol §6.5 `spawn`).
  final bool spawned;

  /// The server recognized the session as a coordinator (ADR-0130).
  final bool coordinator;

  /// This phone started it with this agent, which its pane has not shown yet
  /// (ADR-0068 §3); null once it did, or for any other session.
  final AgentKind? launching;

  /// [launching] for 20 seconds without the agent showing.
  final bool stalled;

  bool get waiting => state == SessionState.waiting;

  /// This view in the list of all the servers' sessions: [id] with the
  /// server's in front.
  SessionView onServer(String server, String? name) =>
      _copy(id: sessionKey(server, id), server: server, serverName: name);

  /// This view while a spawn card waits on it (DESIGN-mobile §17): it waits
  /// for the user, since [since] unless it already did.
  SessionView spawnWaiting(DateTime since) => waiting ? this : _copy(state: SessionState.waiting, waitingSince: since);

  SessionView _copy({String? id, SessionState? state, DateTime? waitingSince, String? server, String? serverName}) =>
      SessionView(
        id: id ?? this.id,
        name: name,
        title: title,
        project: project,
        path: path,
        created: created,
        agent: agent,
        state: state ?? this.state,
        stateKnown: stateKnown,
        lastEventAt: lastEventAt,
        waitingSince: waitingSince ?? this.waitingSince,
        turnStartedAt: turnStartedAt,
        preview: preview,
        step: step,
        stepAt: stepAt,
        steps: steps,
        filesChanged: filesChanged,
        unread: unread,
        prompt: prompt,
        attached: attached,
        spawned: spawned,
        coordinator: coordinator,
        launching: launching,
        stalled: stalled,
        server: server ?? this.server,
        serverName: serverName ?? this.serverName,
      );
}

/// A session's id among all the servers' (DESIGN-mobile §16): the server's
/// id, then tmux's.
String sessionKey(String server, String tmuxId) => '$server/$tmuxId';

/// [sessionKey]'s parts. An id without a server's is of the only server (the
/// fixed sources of the tests and the demo).
({String server, String id}) sessionKeyParts(String key) {
  final at = key.indexOf('/');
  return at < 0 ? (server: '', id: key) : (server: key.substring(0, at), id: key.substring(at + 1));
}

/// The Messages page's order (DESIGN-mobile §3.1): who waits first, by when
/// they began to; then by the last turn-level event, newest first; last the
/// sessions that never had one, newest first by tmux's creation time.
List<SessionView> messagesOrder(Iterable<SessionView> sessions) {
  int rank(SessionView s) => s.waiting ? 0 : (s.lastEventAt != null ? 1 : 2);
  final all = sessions.toList();
  final index = {for (var i = 0; i < all.length; i++) all[i].id: i};
  return all..sort((a, b) {
    final r = rank(a).compareTo(rank(b));
    if (r != 0) return r;
    final c = switch (rank(a)) {
      0 => _cmp(a.waitingSince ?? a.lastEventAt, b.waitingSince ?? b.lastEventAt),
      1 => _cmp(b.lastEventAt, a.lastEventAt),
      _ => b.created.compareTo(a.created),
    };
    return c != 0 ? c : index[a.id]!.compareTo(index[b.id]!);
  });
}

int _cmp(DateTime? a, DateTime? b) {
  if (a == null || b == null) return (a == null ? 1 : 0) - (b == null ? 1 : 0);
  return a.compareTo(b);
}

/// A turn-level event of some session, for the Activity page (§7).
enum ActivityKind { turnStarted, turnEnded, waiting, error }

@immutable
class ActivityEvent {
  const ActivityEvent({
    required this.sessionId,
    required this.kind,
    required this.at,
    this.text,
    this.took,
    this.added,
    this.removed,
    this.files,
  });
  final String sessionId;
  final ActivityKind kind;
  final DateTime at;

  /// What the user said, the reply's start, the question or the error.
  /// Untrusted text.
  final String? text;

  /// A turn that ended: how long it took, and the lines and files it
  /// changed.
  final Duration? took;
  final int? added, removed, files;

  ActivityEvent onServer(String server) => ActivityEvent(
    sessionId: sessionKey(server, sessionId),
    kind: kind,
    at: at,
    text: text,
    took: took,
    added: added,
    removed: removed,
    files: files,
  );
}

/// A resumable agent conversation under a project (DESIGN §9.13).
@immutable
class HistoryEntry {
  const HistoryEntry({
    required this.title,
    required this.at,
    this.agent,
    this.id = '',
    this.cwd = '',
    this.openIn,
    this.path = '',
    this.server = '',
    this.coordinator = false,
  });

  /// Untrusted text.
  final String title;
  final DateTime at;
  final AgentKind? agent;

  /// The server recorded the conversation's coordinator role (ADR-0130).
  final bool coordinator;

  /// The agent's own id of the conversation, which resuming names.
  final String id;

  /// Where it ran; empty when the record does not say.
  final String cwd;

  /// The open session it is in (tmux's id), when a pane says so: Claude and
  /// agy tell (ADR-0068 §4).
  final String? openIn;

  /// Its record on the server, which reading it names; empty when not known.
  final String path;

  /// The server's id; empty within one server's own source.
  final String server;

  /// The same conversation: on the same server, the agent's kind and id, or
  /// its record when it has no id.
  bool same(HistoryEntry other) =>
      server == other.server && agent == other.agent && (id.isNotEmpty ? id == other.id : path == other.path);

  HistoryEntry onServer(String server) => HistoryEntry(
    title: title,
    at: at,
    agent: agent,
    id: id,
    cwd: cwd,
    openIn: openIn == null ? null : sessionKey(server, openIn!),
    path: path,
    server: server,
    coordinator: coordinator,
  );
}

/// A conversation the server's search found words in (protocol §6.28,
/// ADR-0074): at most three hits, newest first, and whether it has more.
@immutable
class ContentConversation {
  const ContentConversation({required this.entry, this.hits = const [], this.more = false});
  final HistoryEntry entry;
  final List<ChatSearchHit> hits;
  final bool more;

  ContentConversation onServer(String server) =>
      ContentConversation(entry: entry.onServer(server), hits: hits, more: more);
}

/// A page of the server's search over the conversations: [next] continues
/// the same span; null, the span is searched. [reached], with [next]: the
/// span is searched down to this time (null from older helpers).
@immutable
class ContentPage {
  const ContentPage({this.conversations = const [], this.next, this.reached, this.skipped = const []});
  final List<ContentConversation> conversations;
  final String? next;
  final DateTime? reached;

  /// With several servers: the ones not searched, by name, and whether
  /// because they were not connected (DESIGN-mobile §16.3).
  final List<({String name, bool offline})> skipped;

  ContentPage onServer(String server) =>
      ContentPage(conversations: [for (final c in conversations) c.onServer(server)], next: next, reached: reached);
}

/// An agent the phone can start in a folder (ADR-0068 §3): what the server
/// will type, as the desktop published it.
@immutable
class Launcher {
  const Launcher({
    required this.agent,
    required this.command,
    this.resumable = false,
    this.fromDesktop = true,
    this.canCoordinate = false,
  });
  final AgentKind agent;

  /// The command, for the card. Untrusted text: it comes from the server.
  final String command;

  /// It has a resume command.
  final bool resumable;

  /// False: the defaults, until a desktop of this version connects to the
  /// server once.
  final bool fromDesktop;

  /// The server advertises the coordinator role for this agent.
  final bool canCoordinate;
}

/// Whether this server starts sessions for the phone.
enum Launching {
  /// Not read yet.
  unknown,
  ready,

  /// The helper predates launch.* (ADR-0068 §3): a desktop connecting once
  /// updates it.
  oldHelper,
}

/// Why a session did not start.
enum NotStarted {
  offline,
  oldHelper,

  /// The folder is not on the server.
  noFolder,
  failed,
}

/// A session started, by its tmux id, or why not.
@immutable
class Started {
  const Started(String this.sessionId) : why = null;
  const Started.not(NotStarted this.why) : sessionId = null;
  final String? sessionId;
  final NotStarted? why;

  Started onServer(String server) => sessionId == null ? this : Started(sessionKey(server, sessionId!));
}

/// How closing a session went (ADR-0068 §5).
enum Closed {
  closed,

  /// It was not there, or by now is another session of the same name.
  gone,
  offline,
  failed,
}

/// A server folder the user added as a project (ADR-0032).
@immutable
class ProjectView {
  const ProjectView({
    required this.name,
    required this.path,
    this.branch,
    this.pinned,
    this.history = const [],
    this.server = '',
  });

  /// The display name.
  final String name;
  final String path;

  /// Its git branch, when it is a repository.
  final String? branch;

  /// Its place among the pinned projects, or null (ADR-0033).
  final int? pinned;

  /// Its agent conversations of the last 30 days.
  final List<HistoryEntry> history;

  /// The server's id; empty within one server's own source.
  final String server;

  ProjectView onServer(String server) => ProjectView(
    name: name,
    path: path,
    branch: branch,
    pinned: pinned,
    history: [for (final h in history) h.onServer(server)],
    server: server,
  );
}

/// The desktop's order of projects (DESIGN §9.13): the pinned first, in their
/// order; the rest by name, then by path.
List<ProjectView> projectsOrder(Iterable<ProjectView> projects) => projects.toList()
  ..sort((a, b) {
    if (a.pinned != null || b.pinned != null) {
      if (a.pinned == null) return 1;
      if (b.pinned == null) return -1;
      return a.pinned!.compareTo(b.pinned!);
    }
    final n = a.name.compareTo(b.name);
    return n != 0 ? n : a.path.compareTo(b.path);
  });

/// The deepest project the path is in, comparing whole path segments and
/// not resolving links (DESIGN §9.13); null when it is in none.
ProjectView? projectOf(String path, Iterable<ProjectView> projects) {
  List<String> segs(String p) => p.split('/').where((s) => s.isNotEmpty).toList();
  final mine = segs(path);
  ProjectView? best;
  var depth = -1;
  for (final p in projects) {
    final theirs = segs(p.path);
    if (theirs.length > mine.length || theirs.length <= depth) continue;
    var inside = true;
    for (var i = 0; i < theirs.length; i++) {
      if (theirs[i] != mine[i]) {
        inside = false;
        break;
      }
    }
    if (inside) {
      best = p;
      depth = theirs.length;
    }
  }
  return best;
}

/// A folder that could become a project (ADR-0053 §3).
@immutable
class ProjectCandidate {
  const ProjectCandidate({required this.path, this.sessions = 0, this.conversations = 0, this.lastAt});
  final String path;

  /// Open sessions that start in it, and agent conversations of the last 30
  /// days whose directory it is.
  final int sessions, conversations;

  /// The latest of them.
  final DateTime? lastAt;
}

/// The sessions on the server, their events, and the projects they are
/// grouped in.
abstract class SessionsSource implements Listenable {
  List<SessionView> get sessions;
  List<ActivityEvent> get activity;

  /// The phone's own list (ADR-0053 §3), each with its history.
  List<ProjectView> get projects;

  /// The agent conversations of the last 30 days, in projects or not,
  /// newest first: what the home search finds titles in (ADR-0074).
  List<HistoryEntry> get history;

  /// Searches the conversations' words on the server (protocol §6.28):
  /// those whose record changed from [since] to before [before]; [cursor]
  /// continues the span a page left, the other arguments as they were. Only
  /// the agents whose records can be searched. Throws as the server answers:
  /// an RpcError -32601 from a helper that predates it.
  Future<ContentPage> searchContent(String text, {DateTime? since, DateTime? before, String? cursor});

  /// The session opened: its unread mark goes.
  void markSeen(String sessionId);

  /// Folders to offer when adding a project: the open sessions' directories
  /// and those of agent conversations of the last 30 days that are not a
  /// project yet, the most used first.
  List<ProjectCandidate> get candidates;

  /// Adds a project, named after its folder when [name] is null. A path that
  /// already is one is not added again.
  void addProject(String path, {String? name});

  void renameProject(String path, String name);

  /// Pinning puts it after the projects pinned already; unpinning puts it
  /// back among the rest (DESIGN §9.13's order).
  void pinProject(String path, bool pinned);

  void removeProject(String path);

  /// Whether the server starts sessions for the phone (ADR-0068).
  Launching get launching;

  /// What it would start, in the order of the desktop's quick buttons; empty
  /// until read.
  List<Launcher> get launchers;

  /// Starts [agent] in [cwd], or resumes its conversation [resume] there: the
  /// new session once the snapshot has it, which shows [SessionView.launching]
  /// until its pane shows the agent. For a resume, [coordinator] follows
  /// the role on the conversation's record.
  Future<Started> start(AgentKind agent, String cwd, {String? resume, bool coordinator = false});

  /// Closes the session the snapshot knows by [sessionId], and only that one
  /// (its tmux id and creation time).
  Future<Closed> close(String sessionId);
}
