import 'package:flutter/foundation.dart';

import 'models.dart';
import 'sessions.dart';

// Spawn cards on the phone (ADR-0093, protocol §5.8 and §6.32). The live
// source sits on phroura_core: spawns.accept when a server connects (with the
// presets this phone trusted and the places it allowed there), spawns.pending
// and spawns.ended for the cards, spawns.answer for the user's choice, and
// spawns.state when another phone takes over.

/// The fields of a preset the phone keeps when it trusts it, to say what
/// changed when the preset comes back with another fingerprint (ADR-0093 §4).
/// [other] marks a fingerprint change none of the kept fields shows.
enum SpawnField { mode, command, resume, delegateCommand, delegateResume, system, systemPayload, other }

/// One child of a card (protocol §6.32 `spawns.pending` `children`). Every
/// string is untrusted text from the server, tokens already taken out.
@immutable
class SpawnChild {
  const SpawnChild({
    required this.name,
    required this.kind,
    required this.preset,
    required this.mode,
    required this.level,
    required this.fp,
    this.command = '',
    this.resume = '',
    this.delegateCommand = '',
    this.delegateResume = '',
    this.system = '',
    this.systemPayload = '',
    this.systemCut = false,
    this.run = '',
    required this.cwd,
    this.worktree = '',
    this.repo = '',
    this.others = const [],
    this.prompt = '',
    this.promptBytes = 0,
    this.round = 0,
    this.replaces = '',
    this.recentInput = false,
    this.outside = false,
    this.writes = const [],
    this.checks = const [],
    this.trustable = false,
    this.changed = const [],
  });

  /// The child session's name, the agent kind and the preset's name.
  final String name, kind, preset;

  /// `tui` or `exec`; `auto` or `confirm` as the published file says.
  final String mode, level;

  /// The execution fingerprint the phone trusts it by (protocol §5.8).
  final String fp;

  /// The preset's fields as the file has them; [system] cut to 16 KiB when
  /// [systemCut].
  final String command, resume, delegateCommand, delegateResume, system;

  /// The system prompt as passed to the agent, which the fingerprint covers;
  /// cut like [system].
  final String systemPayload;
  final bool systemCut;

  /// The command line that will run.
  final String run;

  /// Where it runs; [worktree] and [repo] are empty when there are none.
  final String cwd, worktree, repo;

  /// The other sessions working in the same place.
  final List<String> others;

  /// The prompt's start (at most 16 KiB) and its whole length in bytes.
  final String prompt;
  final int promptBytes;

  /// A delegation's round, 0 when it is none; [replaces] is the session
  /// closed first when it continues one.
  final int round;
  final String replaces;

  /// The floors that make it ask (protocol §5.3): the user typed into the
  /// session it continues lately; it runs outside the caller's repository and
  /// the places the phone allowed.
  final bool recentInput, outside;

  /// What a delegation may write and the checks run on its result.
  final List<String> writes, checks;

  /// The file says auto and only the phone's own trust is missing: the card
  /// offers "以后这个预设免确认" (ADR-0093 §4).
  final bool trustable;

  /// What changed since the phone trusted an earlier version of this preset;
  /// empty when it never did.
  final List<SpawnField> changed;

  /// `kind/name`, as presets are written.
  String get presetId => '$kind/$preset';

  /// Where "总是允许" would allow: the repository, else the directory.
  String get place => repo.isNotEmpty ? repo : cwd;

  /// Fewer bytes arrived than the prompt has: [promptBytes] counts UTF-8.
  bool get truncated => promptBytes > _utf8Length(prompt);
}

int _utf8Length(String s) {
  var n = 0;
  for (final r in s.runes) {
    n += r < 0x80
        ? 1
        : r < 0x800
        ? 2
        : r < 0x10000
        ? 3
        : 4;
  }
  return n;
}

/// How long a card waits before it expires (ADR-0093 §6).
const spawnCardLife = Duration(minutes: 10);

/// A batch waiting for the user on the phone (protocol §6.32 `spawns.pending`).
@immutable
class SpawnCard {
  const SpawnCard({
    required this.serverId,
    required this.requestId,
    required this.session,
    this.sessionId,
    this.agent,
    this.offered = false,
    this.quiet = false,
    required this.expiresAt,
    required this.children,
  });

  final String serverId, requestId;

  /// The parent session's tmux name, and its id in the store ([sessionKey])
  /// when the snapshot has it.
  final String session;
  final String? sessionId;

  /// The calling agent's kind, when the server could tell.
  final String? agent;

  /// The same batch is on the desktop too; whoever answers first decides.
  final bool offered;

  /// The desktop had input in the last minute: no system notification.
  final bool quiet;

  final DateTime expiresAt;
  final List<SpawnChild> children;

  /// When it came: a card waits [spawnCardLife] before it expires.
  DateTime get came => expiresAt.subtract(spawnCardLife);

  bool get trustable => children.any((c) => c.trustable);
  bool get outside => children.any((c) => c.outside);
}

/// How a card ended (protocol §6.32 `spawns.ended`); [other] for a reason
/// this app does not know, which ends it too.
enum SpawnEnd {
  allowed,
  denied,
  expired,
  cancelled,
  desktop,
  sessionClosed,
  off,
  gone,
  failed,

  /// Not from the server: the link dropped; a card still waiting comes back
  /// when it connects again.
  lost,

  /// Not from the server: answering found the card already over.
  missing,
  other;

  static SpawnEnd of(String reason) => switch (reason) {
    'allowed' => allowed,
    'denied' => denied,
    'expired' => expired,
    'cancelled' => cancelled,
    'desktop' => desktop,
    'session_closed' => sessionClosed,
    'off' => off,
    'gone' => gone,
    'failed' => failed,
    'lost' => lost,
    'missing' => missing,
    _ => other,
  };
}

/// What answering a card did.
enum SpawnAnswer {
  /// The server took the answer; the card ends with [SpawnEnd] soon.
  sent,

  /// The card had already ended (another side answered, it expired).
  gone,

  /// Offline, or the server failed: the card stays.
  failed,
}

/// A preset this phone lets run without asking on one server (ADR-0093 §4).
@immutable
class SpawnTrust {
  const SpawnTrust({
    required this.kind,
    required this.name,
    required this.fp,
    this.fields = const {},
    required this.at,
  });
  final String kind, name, fp;

  /// The fields as they were when trusted, for [SpawnChild.changed].
  final Map<SpawnField, String> fields;
  final DateTime at;

  String get presetId => '$kind/$name';
}

/// A repository or directory this phone allowed children to run in on one
/// server (ADR-0093 §5); exactly one of [repo] and [dir].
@immutable
class SpawnPlace {
  const SpawnPlace({this.repo, this.dir, required this.at}) : assert((repo == null) != (dir == null));
  final String? repo, dir;
  final DateTime at;

  String get path => repo ?? dir!;
}

/// Whether a server's serve stands in for the desktop (ADR-0093 §1, §8).
enum StandinState {
  /// The switch "由手机接派活" is off for this server.
  off,

  /// The server is not connected, or not yet listening.
  idle,

  listening,

  /// Another phone connected later and took over (§8).
  replaced,

  /// The serve could not listen (an unsafe directory, the server forbids it).
  failed,

  /// The server's helper is too old to stand in.
  unsupported,
}

/// The phone's spawn cards and what it keeps per server for them.
abstract class SpawnSource implements Listenable {
  /// The cards waiting across all servers, oldest first; at most one per
  /// session.
  List<SpawnCard> get cards;

  /// How the card [requestId] ended, for a while after it did; null while it
  /// waits or once forgotten.
  SpawnEnd? endOf(String requestId);

  /// Answers [card]. [trust] trusts its trustable children as they are now,
  /// [allowPlaces] allows the places of its children outside; both only with
  /// [allow].
  Future<SpawnAnswer> answer(SpawnCard card, {required bool allow, bool trust = false, bool allowPlaces = false});

  /// The switch "由手机接派活" of a server; on by default.
  bool enabled(String serverId);
  void setEnabled(String serverId, bool on);

  StandinState state(String serverId);

  List<SpawnTrust> trusted(String serverId);
  void revokeTrust(String serverId, SpawnTrust trust);

  List<SpawnPlace> places(String serverId);
  void revokePlace(String serverId, SpawnPlace place);
}

extension SpawnCards on SpawnSource {
  /// The card waiting on a session, by the session's id in the store.
  SpawnCard? cardOf(String sessionId) => cards.where((c) => c.sessionId == sessionId).firstOrNull;
}

/// No spawn cards: the stores of tests that do not care.
class NoSpawns extends ChangeNotifier implements SpawnSource {
  NoSpawns();

  @override
  List<SpawnCard> get cards => const [];
  @override
  SpawnEnd? endOf(String requestId) => null;
  @override
  Future<SpawnAnswer> answer(
    SpawnCard card, {
    required bool allow,
    bool trust = false,
    bool allowPlaces = false,
  }) async => SpawnAnswer.gone;
  @override
  bool enabled(String serverId) => true;
  @override
  void setEnabled(String serverId, bool on) {}
  @override
  StandinState state(String serverId) => StandinState.idle;
  @override
  List<SpawnTrust> trusted(String serverId) => const [];
  @override
  void revokeTrust(String serverId, SpawnTrust trust) {}
  @override
  List<SpawnPlace> places(String serverId) => const [];
  @override
  void revokePlace(String serverId, SpawnPlace place) {}
}

/// [base]'s sessions, those with a spawn card waiting for the user like one
/// with a prompt (DESIGN-mobile §17): first in the Messages page, in the nav
/// dot and in the chat page's "n others waiting".
class SpawnSessions implements SessionsSource {
  SpawnSessions(this.base, this.spawns);
  final SessionsSource base;
  final SpawnSource spawns;

  List<SessionView>? _from, _made;
  String _cards = '';

  @override
  List<SessionView> get sessions {
    final all = base.sessions;
    final since = <String, DateTime>{for (final c in spawns.cards) ?c.sessionId: c.came};
    if (since.isEmpty) return all;
    // The same list while nothing changed: pages compare them.
    final cards = (since.entries.map((e) => '${e.key}@${e.value.microsecondsSinceEpoch}').toList()..sort()).join(',');
    if (identical(all, _from) && cards == _cards) return _made!;
    _from = all;
    _cards = cards;
    return _made = List.unmodifiable([for (final s in all) since[s.id] == null ? s : s.spawnWaiting(since[s.id]!)]);
  }

  @override
  void addListener(VoidCallback listener) {
    base.addListener(listener);
    spawns.addListener(listener);
  }

  @override
  void removeListener(VoidCallback listener) {
    base.removeListener(listener);
    spawns.removeListener(listener);
  }

  @override
  List<ActivityEvent> get activity => base.activity;
  @override
  List<ProjectView> get projects => base.projects;
  @override
  List<HistoryEntry> get history => base.history;
  @override
  Future<ContentPage> searchContent(String text, {DateTime? since, DateTime? before, String? cursor}) =>
      base.searchContent(text, since: since, before: before, cursor: cursor);
  @override
  void markSeen(String sessionId) => base.markSeen(sessionId);
  @override
  List<ProjectCandidate> get candidates => base.candidates;
  @override
  void addProject(String path, {String? name}) => base.addProject(path, name: name);
  @override
  void renameProject(String path, String name) => base.renameProject(path, name);
  @override
  void pinProject(String path, bool pinned) => base.pinProject(path, pinned);
  @override
  void removeProject(String path) => base.removeProject(path);
  @override
  Launching get launching => base.launching;
  @override
  List<Launcher> get launchers => base.launchers;
  @override
  Future<Started> start(AgentKind agent, String cwd, {String? resume}) => base.start(agent, cwd, resume: resume);
  @override
  Future<Closed> close(String sessionId) => base.close(sessionId);
}
