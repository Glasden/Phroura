import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../l10n/app_localizations.dart';
import '../state/models.dart';
import '../state/sessions.dart';
import 'backend.dart';
import 'live_chats.dart';
import 'live_prompts.dart';
import 'reply_text.dart';
import 'session_title.dart';
import 'steps_text.dart';

class _Starting {
  _Starting(this.agent, this.at);
  final AgentKind agent;
  final DateTime at;
}

class _ResumedCodex {
  _ResumedCodex(this.path);
  final String path;
  (String, int)? process;
}

class LiveSessions extends ChangeNotifier implements SessionsSource {
  LiveSessions({required this.backend, required this.storage, required this.l, required this.now, this.prompts}) {
    backend.snapshot.addListener(_changed);
    backend.turns.addListener(_changed);
    backend.status.addListener(_status);
    prompts?.addListener(_changed);
    ready = _restore();
    _timer = Timer.periodic(const Duration(minutes: 5), (_) => unawaited(_history()));
  }
  final Backend backend;
  final PhoneStorage storage;
  final L10n l;
  final DateTime Function() now;
  final LivePrompts? prompts;

  /// Completes after restoring the phone's small values and consuming the
  /// latest snapshot. Mutations made earlier are queued until restoration.
  late final Future<void> ready;
  late final Timer _timer;
  bool _initialized = false, _disposed = false, _fetching = false, _fetchAgain = false;
  bool _online = false;
  String _sessionSet = '', _signature = '';
  DateTime? _listedAt;
  List<SessionRecord> _records = [];
  final _titles = ConversationTitles();

  /// A listing has come back: what it left untitled is known to be untitled,
  /// not merely not listed yet.
  bool _listed = false;

  /// Each session's state as last seen, to tell a turn's end (_titleSoon).
  final _lastStates = <String, SessionState>{};

  /// The conversations (kind|id) already listed again for working untitled.
  final _untitled = <String>{};
  Timer? _titleTimer;
  final List<ProjectView> _projects = [];
  List<SessionView> _sessions = [];
  List<ActivityEvent> _activity = [];
  final _seen = <String, DateTime>{};
  final _waits = <String, DateTime>{};
  final _lastWait = <String, DateTime>{};
  final _observed = <String>{};
  final _waitIdentity = <String, String>{};
  Launching _launching = Launching.unknown;
  LaunchGetResult? _launch;
  Future<void>? _launchRead;
  int _connection = 0;
  final _starting = <String, _Starting>{};
  final _resumedCodex = <String, _ResumedCodex>{};
  final _startWaiters = <void Function()>{};
  Timer? _stallTimer;
  Future<void> _writes = Future.value();

  // JSON v1: projects = [{name,path,pinned?}]; seen = {"[id,created]":
  // ISO8601 time}; activity = [{sessionId,kind,at,text?,took? (ms),added?,
  // removed?,files?}]. Keys belong to the Backend's server: the assembler
  // should provide a server-scoped PhoneStorage when it supports >1 server.
  static const _projectsKey = 'live.projects.v1';
  static const _seenKey = 'live.seen.v1';
  static const _activityKey = 'live.activity.v1';

  /// What it keeps of its server, under [ServerStorage]'s prefix: gone with
  /// the server (DESIGN-mobile §16.5).
  static const storageKeys = [_projectsKey, _seenKey, _activityKey];

  Future<Object?> _read(String key) async {
    try {
      final value = await storage.read(key);
      return value == null ? null : jsonDecode(value);
    } catch (_) {
      return null;
    }
  }

  Future<void> _restore() async {
    final values = await Future.wait([_read(_projectsKey), _read(_seenKey), _read(_activityKey)]);
    if (_disposed) return;
    final projects = values[0];
    if (projects is List) {
      for (final p in projects) {
        if (p is! Map || p['path'] is! String || p['name'] is! String) continue;
        final path = _path(p['path'] as String);
        if (_projects.any((p) => p.path == path)) continue;
        _projects.add(
          ProjectView(name: p['name'] as String, path: path, pinned: p['pinned'] is int ? p['pinned'] as int : null),
        );
      }
    }
    final seen = values[1];
    if (seen is Map) {
      for (final entry in seen.entries) {
        final at = entry.value is String ? DateTime.tryParse(entry.value) : null;
        if (entry.key is String && at != null) _seen[entry.key as String] = at;
      }
    }
    final activity = values[2];
    if (activity is List) {
      for (final e in activity) {
        try {
          if (e is! Map) continue;
          _activity.add(
            ActivityEvent(
              sessionId: e['sessionId'] as String,
              kind: ActivityKind.values.byName(e['kind'] as String),
              at: DateTime.parse(e['at'] as String),
              text: e['text'] as String?,
              took: e['took'] == null ? null : Duration(milliseconds: e['took'] as int),
              added: e['added'] as int?,
              removed: e['removed'] as int?,
              files: e['files'] as int?,
            ),
          );
        } catch (_) {
          // Corruption of one saved event does not discard the others.
        }
      }
      _activity = _activity.take(200).toList();
    }
    _initialized = true;
    _online = backend.status.value.phase == LinkPhase.online;
    if (_online) _launchRead = _readLaunch(++_connection);
    _changed();
    if (backend.snapshot.value == null) {
      notifyListeners();
      unawaited(_history(force: true));
    }
  }

  /// The server is being forgotten: nothing more is written (ADR-0087 §10).
  void closeWrites() => _writesClosed = true;
  bool _writesClosed = false;

  void _save(String key, Object value) {
    if (_writesClosed) return;
    final encoded = jsonEncode(value);
    // Serialize writes so an older slow write cannot replace a newer mark.
    _writes = _writes.then((_) => storage.write(key, encoded)).catchError((Object _) {});
  }

  /// Lets the assembler/tests wait for the queued persistence operations.
  Future<void> get persisted => _writes;

  @override
  List<SessionView> get sessions => List.unmodifiable(_sessions);
  @override
  List<ActivityEvent> get activity => List.unmodifiable(_activity);
  @override
  List<ProjectView> get projects => List.unmodifiable(
    _projects.map(
      (p) => ProjectView(
        name: p.name,
        path: p.path,
        pinned: p.pinned,
        branch: p.branch,
        history: List.unmodifiable(_records.where((r) => projectOf(r.cwd, _projects)?.path == p.path).map(_entry)),
      ),
    ),
  );

  @override
  List<HistoryEntry> get history => List.unmodifiable(_records.map(_entry));

  HistoryEntry _entry(SessionRecord r) => HistoryEntry(
    id: r.id,
    cwd: r.cwd,
    openIn: _openIn(r),
    title: TextSafe.line(r.title, 0),
    at: r.updatedAt ?? r.startedAt ?? DateTime.fromMillisecondsSinceEpoch(0),
    agent: AgentKind.of(r.agent),
    path: r.transcriptPath ?? '',
    coordinator: r.role == 'coordinator',
  );

  @override
  Future<ContentPage> searchContent(String text, {DateTime? since, DateTime? before, String? cursor}) async {
    await _launchRead;
    final roots = {
      for (final a in _launch?.agents ?? <LaunchAgent>[])
        if (AgentKind.of(a.kind).searchable) a.kind: a.roots,
    };
    final result = await backend.sessionsSearch(
      SessionsSearchParams(
        text: text,
        since: since,
        before: before,
        cursor: cursor,
        roots: roots.isEmpty ? null : roots,
      ),
    );
    return ContentPage(
      conversations: [
        for (final c in result.conversations) ContentConversation(entry: _entry(c.record), hits: c.hits, more: c.more),
      ],
      next: result.next,
      reached: result.reached,
    );
  }

  String? _openIn(SessionRecord record) => record.id.isEmpty
      ? null
      : backend.snapshot.value?.sessions
            .where(
              (s) => s.windows
                  .expand((w) => w.panes)
                  .any((p) => p.agent?.sessionId == record.id && p.agent?.kind == record.agent),
            )
            .firstOrNull
            ?.id;

  static String _path(String path) => path.length > 1 ? path.replaceFirst(RegExp(r'/+$'), '') : path;
  static String _folder(String path) => path.split('/').where((s) => s.isNotEmpty).lastOrNull ?? path;
  static String _key(TmuxSession s) => jsonEncode([s.id, s.created?.toUtc().toIso8601String()]);
  static DateTime? _latest(Iterable<DateTime?> dates) {
    DateTime? latest;
    for (final date in dates) {
      if (date != null && (latest == null || date.isAfter(latest))) latest = date;
    }
    return latest;
  }

  void _status() {
    if (!_initialized || _disposed) return;
    final online = backend.status.value.phase == LinkPhase.online;
    if (online && !_online) {
      _launchRead = _readLaunch(++_connection);
      unawaited(_history(force: true));
    } else if (!online && _online) {
      _connection++;
    }
    _online = online;
  }

  Future<void> _readLaunch(int connection) async {
    try {
      final result = await backend.launchGet();
      if (_disposed || connection != _connection || backend.status.value.phase != LinkPhase.online) return;
      final changed = _launching != Launching.ready || jsonEncode(_launch?.toJson()) != jsonEncode(result.toJson());
      _launch = result;
      _launching = Launching.ready;
      if (changed) notifyListeners();
    } on RpcError catch (e) {
      if (!_disposed && connection == _connection && e.code == -32601) _oldHelper();
    } catch (_) {
      // Keep the last successful settings through connection failures.
    }
  }

  void _oldHelper() {
    final changed = _launching != Launching.oldHelper || _launch != null;
    _launching = Launching.oldHelper;
    _launch = null;
    if (changed) notifyListeners();
  }

  Future<void> _history({bool force = false}) async {
    await _launchRead;
    if (!_initialized || _disposed || backend.status.value.phase != LinkPhase.online) return;
    if (_fetching) {
      _fetchAgain = _fetchAgain || force;
      return;
    }
    if (!force && _listedAt != null && now().difference(_listedAt!) < const Duration(minutes: 5)) return;
    _fetching = true;
    _listedAt = now();
    try {
      final since = now().subtract(const Duration(days: 30));
      final records = await backend.sessionsList(
        SessionsListParams(
          since: since,
          roots: _launch == null ? null : {for (final a in _launch!.agents) a.kind: a.roots},
        ),
      );
      if (_disposed) return;
      _records = records.where((r) {
        final at = r.updatedAt ?? r.startedAt;
        return at != null && !at.isBefore(since);
      }).toList()..sort((a, b) => (b.updatedAt ?? b.startedAt!).compareTo(a.updatedAt ?? a.startedAt!));
      _titles.learn(_records);
      _listed = true;
    } catch (_) {
      if (_disposed) return;
      _records = [];
      _titles.learn(_records);
    } finally {
      _fetching = false;
      if (!_disposed) {
        _changed();
        if (_fetchAgain) {
          _fetchAgain = false;
          unawaited(_history(force: true));
        }
      }
    }
  }

  /// A turn that ended may have named its conversation, or renamed it (Claude's
  /// title comes after the prompt); a conversation working with no title has
  /// its prompt down by now. Either way the conversations are listed again in a
  /// moment, so the row and the notices that follow call the session by its
  /// title (DESIGN §9.6). An untitled conversation asks once.
  void _titleCheck(String key, SessionState state, PaneAgent? agent) {
    final was = _lastStates[key];
    _lastStates[key] = state;
    if (was == SessionState.running && (state == SessionState.idle || state == SessionState.error)) {
      _titleSoon();
    }
    final id = agent?.sessionId;
    if (state != SessionState.running || id == null || id.isEmpty || !_listed || _fetching) return;
    if (_titles.of(agent!) != null || !_untitled.add('${agent.kind}|$id')) return;
    if (_untitled.length > 256) _untitled.remove(_untitled.first);
    _titleSoon();
  }

  /// Several asking at once list once.
  void _titleSoon() {
    if (_titleTimer?.isActive ?? false) return;
    _titleTimer = Timer(titleDelay, () => unawaited(_history(force: true)));
  }

  /// How long after a turn's end the conversations are listed again: Claude
  /// writes its title a moment after the prompt.
  static const titleDelay = Duration(seconds: 2);

  Map<String, Object?> _eventJson(ActivityEvent e) => {
    'sessionId': e.sessionId,
    'kind': e.kind.name,
    'at': e.at.toUtc().toIso8601String(),
    'text': e.text,
    'took': e.took?.inMilliseconds,
    'added': e.added,
    'removed': e.removed,
    'files': e.files,
  };

  void _changed() {
    if (!_initialized || _disposed) return;
    final snapshot = backend.snapshot.value;
    // Before the first snapshot (or if a transport temporarily clears it),
    // retain the last view and do not delete saved unread identities.
    if (snapshot == null) return;
    final set = jsonEncode((snapshot.sessions.map(_key).toList()..sort()));
    if (set != _sessionSet) {
      _sessionSet = set;
      unawaited(_history(force: true));
    }
    final seenBefore = jsonEncode(_seen.map((k, v) => MapEntry(k, v.toIso8601String())));
    final activityBefore = jsonEncode(_activity.map(_eventJson).toList());
    final identities = snapshot.sessions.map(_key).toSet();
    _starting.removeWhere((k, _) => !identities.contains(k));
    _resumedCodex.removeWhere((k, _) => !identities.contains(k));
    for (final s in snapshot.sessions) {
      final pending = _starting[_key(s)];
      if (pending != null && s.windows.expand((w) => w.panes).any((p) => _shown(pending.agent, p.agent))) {
        _starting.remove(_key(s));
      }
      resumedCodexPath(s.id);
    }
    _scheduleStall();
    _seen.removeWhere((k, _) => !identities.contains(k));
    _waits.removeWhere((k, _) => !identities.contains(k));
    _lastWait.removeWhere((k, _) => !identities.contains(k));
    _observed.removeWhere((k) => !identities.contains(k));
    _waitIdentity.removeWhere((k, _) => !identities.contains(k));
    _lastStates.removeWhere((k, _) => !identities.contains(k));
    final events = {for (final e in _activity) (e.sessionId, e.kind, e.at): e};
    void event(ActivityEvent e) => events[(e.sessionId, e.kind, e.at)] = e;
    _sessions = [
      for (final s in snapshot.sessions)
        (() {
          final key = _key(s);
          final pane = sessionAgentPane(s);
          final agent = pane?.agent;
          final candidate = backend.turns.value[pane?.id];
          final summary = agent?.transcriptPath != null && candidate?.path == agent!.transcriptPath ? candidate : null;
          final last = summary?.last;
          final ended = summary?.turns.where((t) => t.ended).lastOrNull;
          final running = last != null && !last.ended ? last : null;
          final state = switch (agent?.state) {
            _ when agent == null => SessionState.noAgent,
            'waiting' when agent.waiting == 'dialog' => SessionState.dialog,
            'waiting' => SessionState.waiting,
            'running' => SessionState.running,
            'idle' when last?.end == TurnEnding.error => SessionState.error,
            _ => SessionState.idle,
          };
          _titleCheck(key, state, agent);
          final waitIdentity = jsonEncode([pane?.id, agent?.pid, agent?.transcriptPath]);
          if (state == SessionState.waiting) {
            if (_waitIdentity[key] != waitIdentity) {
              _waitIdentity[key] = waitIdentity;
              _waits[key] = !_observed.contains(key) ? (summary?.lastAt ?? now()) : now();
              _lastWait[key] = _waits[key]!;
            }
            final question = prompts?.current(s.id)?.question;
            final at = _waits[key]!;
            // Enrich the same wait once its asynchronous prompt read returns.
            final previous = events[(s.id, ActivityKind.waiting, at)];
            event(
              ActivityEvent(
                sessionId: s.id,
                kind: ActivityKind.waiting,
                at: at,
                text: question == null || question.isEmpty ? previous?.text : TextSafe.line(question, 0),
              ),
            );
          } else {
            _waits.remove(key);
            _waitIdentity.remove(key);
          }
          if (summary != null) {
            _seen.putIfAbsent(key, () => _latest([now(), ended?.endedAt])!);
            for (final turn in summary.turns) {
              if (turn.startedAt != null) {
                event(
                  ActivityEvent(
                    sessionId: s.id,
                    kind: ActivityKind.turnStarted,
                    at: turn.startedAt!,
                    text: turn.prompt == null ? null : TextSafe.line(turn.prompt!, 0),
                  ),
                );
              }
              if (turn.ended && turn.endedAt != null) {
                event(
                  ActivityEvent(
                    sessionId: s.id,
                    kind: turn.end == TurnEnding.error ? ActivityKind.error : ActivityKind.turnEnded,
                    at: turn.endedAt!,
                    text: turn.end == TurnEnding.error
                        ? TextSafe.line(turn.error ?? '', 0)
                        : replyOpening(turn.reply ?? ''),
                    took: turn.durationMs == null
                        ? (turn.startedAt == null ? null : turn.endedAt!.difference(turn.startedAt!))
                        : Duration(milliseconds: turn.durationMs!),
                    added: turn.added,
                    removed: turn.removed,
                    files: turn.files,
                  ),
                );
              }
            }
          }
          _observed.add(key);
          return SessionView(
            id: s.id,
            name: s.name,
            title: TextSafe.line(sessionTitle(s, _titles), 0),
            project: TextSafe.line(projectOf(s.path, _projects)?.name ?? _folder(s.path), 0),
            path: s.path,
            created: s.created ?? DateTime.fromMillisecondsSinceEpoch(0),
            agent: agent == null ? null : AgentKind.of(agent.kind),
            state: state,
            stateKnown: agent?.state?.isNotEmpty == true,
            lastEventAt: _latest([last?.startedAt, last?.endedAt, _lastWait[key]]),
            waitingSince: _waits[key],
            turnStartedAt: running?.startedAt,
            preview: state == SessionState.error
                ? TextSafe.line(last?.error ?? '', 0)
                : state == SessionState.idle && last?.reply != null
                ? replyLine(last!.reply!)
                : null,
            step: running?.step == null
                ? null
                : stepView(running!.step!, l, cwd: pane?.cwd.isNotEmpty == true ? pane!.cwd : s.path),
            stepAt: running?.step?.at,
            steps: running?.steps ?? 0,
            filesChanged: ended?.files,
            unread: ended?.endedAt != null && _seen[key] != null && ended!.endedAt!.isAfter(_seen[key]!),
            prompt: state == SessionState.waiting ? prompts?.current(s.id) : null,
            attached: s.attached > 0,
            spawned: s.spawn != null,
            coordinator: s.role == 'coordinator',
            launching: _starting[key]?.agent,
            stalled: _starting[key] != null && now().difference(_starting[key]!.at) >= const Duration(seconds: 20),
          );
        })(),
    ];
    _activity = events.values.toList()
      ..sort((a, b) {
        var c = b.at.compareTo(a.at);
        if (c == 0) c = a.sessionId.compareTo(b.sessionId);
        return c == 0 ? a.kind.index.compareTo(b.kind.index) : c;
      });
    _activity = _activity.take(200).toList();
    final seenAfter = _seen.map((k, v) => MapEntry(k, v.toIso8601String()));
    if (seenBefore != jsonEncode(seenAfter)) _save(_seenKey, seenAfter);
    final activityAfter = _activity.map(_eventJson).toList();
    if (activityBefore != jsonEncode(activityAfter)) _save(_activityKey, activityAfter);
    final signature = jsonEncode([
      for (final s in _sessions)
        [
          s.id,
          s.name,
          s.title,
          s.project,
          s.path,
          s.created.toIso8601String(),
          s.agent?.name,
          s.state.name,
          s.stateKnown,
          s.lastEventAt?.toIso8601String(),
          s.waitingSince?.toIso8601String(),
          s.turnStartedAt?.toIso8601String(),
          s.preview,
          s.step?.verb,
          s.step?.object,
          s.stepAt?.toIso8601String(),
          s.steps,
          s.filesChanged,
          s.unread,
          s.attached,
          s.spawned,
          s.coordinator,
          s.launching?.name,
          s.stalled,
          s.prompt?.token,
          s.prompt?.question,
          s.prompt?.plan,
          s.prompt?.frame,
          s.prompt?.options.map((o) => [o.label, o.description, o.keys, o.current, o.checked]).toList(),
        ],
      _projects.map((p) => [p.path, p.name, p.pinned]).toList(),
      _records.map((r) => [r.toJson(), _openIn(r)]).toList(),
      activityAfter,
    ]);
    if (signature != _signature) {
      _signature = signature;
      notifyListeners();
    }
  }

  @override
  void markSeen(String sessionId) {
    if (_disposed) return;
    if (!_initialized) {
      unawaited(ready.then((_) => markSeen(sessionId)));
      return;
    }
    final s = backendSession(backend, sessionId);
    if (s == null) return;
    _seen[_key(s)] = now();
    _save(_seenKey, _seen.map((k, v) => MapEntry(k, v.toIso8601String())));
    _changed();
  }

  @override
  List<ProjectCandidate> get candidates {
    final counts = <String, (int, int, DateTime?)>{};
    void add(String path, {int sessions = 0, int conversations = 0, DateTime? at}) {
      path = _path(path);
      if (path.isEmpty || _projects.any((p) => p.path == path)) return;
      final old = counts[path] ?? (0, 0, null);
      counts[path] = (old.$1 + sessions, old.$2 + conversations, _latest([old.$3, at]));
    }

    for (final s in _sessions) {
      add(s.path, sessions: 1, at: s.lastEventAt ?? s.created);
    }
    for (final r in _records) {
      add(r.cwd, conversations: 1, at: r.updatedAt ?? r.startedAt);
    }
    return [
      for (final e in counts.entries)
        ProjectCandidate(path: e.key, sessions: e.value.$1, conversations: e.value.$2, lastAt: e.value.$3),
    ]..sort((a, b) {
      var c = b.sessions.compareTo(a.sessions);
      if (c == 0) c = b.conversations.compareTo(a.conversations);
      if (c == 0) c = (b.lastAt ?? DateTime(1970)).compareTo(a.lastAt ?? DateTime(1970));
      return c == 0 ? a.path.compareTo(b.path) : c;
    });
  }

  void _saveProjects() {
    _save(_projectsKey, _projects.map((p) => {'name': p.name, 'path': p.path, 'pinned': p.pinned}).toList());
    _changed();
    // Projects can be edited before the first snapshot arrives.
    if (backend.snapshot.value == null && !_disposed) notifyListeners();
  }

  @override
  void addProject(String path, {String? name}) {
    if (_disposed) return;
    if (!_initialized) {
      unawaited(ready.then((_) => addProject(path, name: name)));
      return;
    }
    path = _path(path);
    if (path.isEmpty || _projects.any((p) => p.path == path)) return;
    _projects.add(ProjectView(name: name ?? _folder(path), path: path));
    _saveProjects();
  }

  @override
  void renameProject(String path, String name) {
    if (_disposed) return;
    if (!_initialized) {
      unawaited(ready.then((_) => renameProject(path, name)));
      return;
    }
    final i = _projects.indexWhere((p) => p.path == _path(path));
    if (i < 0 || _projects[i].name == name) return;
    final p = _projects[i];
    _projects[i] = ProjectView(name: name, path: p.path, pinned: p.pinned);
    _saveProjects();
  }

  @override
  void pinProject(String path, bool pinned) {
    if (_disposed) return;
    if (!_initialized) {
      unawaited(ready.then((_) => pinProject(path, pinned)));
      return;
    }
    final i = _projects.indexWhere((p) => p.path == _path(path));
    if (i < 0 || (_projects[i].pinned != null) == pinned) return;
    final p = _projects[i];
    final next = _projects.fold<int>(0, (n, p) => p.pinned != null && p.pinned! >= n ? p.pinned! + 1 : n);
    _projects[i] = ProjectView(name: p.name, path: p.path, pinned: pinned ? next : null);
    _saveProjects();
  }

  @override
  void removeProject(String path) {
    if (_disposed) return;
    if (!_initialized) {
      unawaited(ready.then((_) => removeProject(path)));
      return;
    }
    final before = _projects.length;
    _projects.removeWhere((p) => p.path == _path(path));
    if (_projects.length != before) _saveProjects();
  }

  @override
  Launching get launching => _launching;

  @override
  List<Launcher> get launchers {
    final agents = {for (final a in _launch?.agents ?? <LaunchAgent>[]) a.kind: a};
    return List.unmodifiable([
      for (final kind in {...?_launch?.order, ...agents.keys})
        if (agents[kind] != null && AgentKind.of(kind) != AgentKind.other)
          Launcher(
            agent: AgentKind.of(kind),
            command: agents[kind]!.command,
            resumable: agents[kind]!.resume?.isNotEmpty == true,
            fromDesktop: agents[kind]!.source == 'terminal',
            canCoordinate: agents[kind]!.roles.contains('coordinator'),
          ),
    ]);
  }

  /// A launched agent has shown once the page has something to stand on. An
  /// agent that reports itself from its first screen needs a state or a
  /// record: its bare process is still behind a trust or login dialog
  /// (ADR-0068 L1). Codex and pi count from their process.
  static bool _shown(AgentKind kind, PaneAgent? agent) =>
      agent != null &&
      agent.kind == kind.name &&
      (!kind.selfReports || agent.state?.isNotEmpty == true || agent.transcriptPath?.isNotEmpty == true);

  void _scheduleStall() {
    _stallTimer?.cancel();
    final remaining =
        _starting.values
            .map((s) => const Duration(seconds: 20) - now().difference(s.at))
            .where((d) => d > Duration.zero)
            .toList()
          ..sort();
    if (remaining.isNotEmpty) _stallTimer = Timer(remaining.first, _changed);
  }

  /// The historical rollout of a Codex resumed by this phone, until the
  /// snapshot supplies its record or its first recognized process changes.
  /// This is a read fallback only: chat.send must still omit transcriptPath.
  String? resumedCodexPath(String sessionId) {
    final session = backendSession(backend, sessionId);
    if (session == null) return null;
    final key = _key(session), resumed = _resumedCodex[_key(session)];
    if (resumed == null) return null;
    final pane = sessionAgentPane(session), agent = pane?.agent;
    final process = agent?.kind == 'codex' ? (pane!.id, agent!.pid) : null;
    if (agent?.transcriptPath?.isNotEmpty == true || (resumed.process != null && process != resumed.process)) {
      _resumedCodex.remove(key);
      return null;
    }
    resumed.process ??= process;
    return process == null ? null : resumed.path;
  }

  Future<TmuxSession?> _waitForSession(String name) async {
    final done = Completer<TmuxSession?>();
    void check() {
      if (done.isCompleted) return;
      final session = backend.snapshot.value?.sessions.where((s) => s.name == name).firstOrNull;
      if (_disposed || backend.status.value.phase != LinkPhase.online) {
        done.complete(null);
      } else if (session != null) {
        done.complete(session);
      }
    }

    _startWaiters.add(check);
    backend.snapshot.addListener(check);
    backend.status.addListener(check);
    final timer = Timer(const Duration(seconds: 10), () {
      if (!done.isCompleted) done.complete(null);
    });
    check();
    try {
      return await done.future;
    } finally {
      timer.cancel();
      _startWaiters.remove(check);
      backend.snapshot.removeListener(check);
      backend.status.removeListener(check);
    }
  }

  @override
  Future<Started> start(AgentKind agent, String cwd, {String? resume, bool coordinator = false}) async {
    if (_disposed || backend.status.value.phase != LinkPhase.online) return const Started.not(NotStarted.offline);
    if (_launching == Launching.oldHelper) return const Started.not(NotStarted.oldHelper);
    final at = now();
    final resumePath = agent == AgentKind.codex && resume?.isNotEmpty == true
        ? _records.where((r) => r.agent == agent.name && r.id == resume).firstOrNull?.transcriptPath
        : null;
    try {
      final result = await backend.launchStart(
        LaunchStartParams(
          agent: agent.name,
          cwd: cwd,
          resume: resume,
          role: coordinator ? 'coordinator' : null,
          cols: 120,
          rows: 36,
        ),
      );
      final session = await _waitForSession(result.name);
      if (session == null) return const Started.not(NotStarted.failed);
      final key = _key(session);
      _starting[key] = _Starting(agent, at);
      if (resumePath?.isNotEmpty == true) _resumedCodex[key] = _ResumedCodex(resumePath!);
      _changed();
      return Started(session.id);
    } on RpcError catch (e) {
      if (e.code == -32601) {
        if (!_disposed) _oldHelper();
        return const Started.not(NotStarted.oldHelper);
      }
      return Started.not(e.reason == 'not_found' ? NotStarted.noFolder : NotStarted.failed);
    } catch (_) {
      return const Started.not(NotStarted.failed);
    }
  }

  @override
  Future<Closed> close(String sessionId) async {
    final session = backendSession(backend, sessionId);
    if (session == null) return Closed.gone;
    if (_disposed || backend.status.value.phase != LinkPhase.online) return Closed.offline;
    if (session.created == null) return Closed.failed;
    try {
      await backend.tmuxKillSession(
        TmuxKillSessionParams(name: session.name, id: session.id, created: session.created!),
      );
      return Closed.closed;
    } on RpcError catch (e) {
      return e.reason == 'not_found' ? Closed.gone : Closed.failed;
    } catch (_) {
      return Closed.failed;
    }
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    _timer.cancel();
    _stallTimer?.cancel();
    _titleTimer?.cancel();
    for (final check in _startWaiters.toList()) {
      check();
    }
    backend.snapshot.removeListener(_changed);
    backend.turns.removeListener(_changed);
    backend.status.removeListener(_status);
    prompts?.removeListener(_changed);
    super.dispose();
  }
}
