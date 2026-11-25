import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/chat.dart';
import '../state/models.dart';
import 'backend.dart';
import 'live_attachments.dart';

/// Shared selection rule: desktop sessionPanes, with the chosen agent's
/// pane retained so that summaries and transcript paths refer to that agent.
TmuxPane? sessionAgentPane(TmuxSession session, {bool activeOnly = false}) {
  TmuxPane? first;
  for (final window in session.windows) {
    for (final pane in window.panes) {
      if (pane.agent == null) continue;
      first ??= pane;
      if (window.active && pane.active) return pane;
    }
  }
  return activeOnly ? null : first;
}

TmuxSession? backendSession(Backend backend, String id) =>
    backend.snapshot.value?.sessions.where((s) => s.id == id).firstOrNull;

Future<Sent> sentResult(Future<Sent> Function() action, {bool pastedOnError = false}) async {
  try {
    return await action();
  } on LinkFailure {
    return const Sent.not(NotSent.offline);
  } catch (_) {
    return Sent.not(NotSent.other, pasted: pastedOnError);
  }
}

/// Two transcript paths of one conversation: Claude Code keeps a conversation's
/// record at `<config>/projects/<directory>/<id>.jsonl`, and moves it, by rename, to
/// the directory of a worktree it enters and back as it leaves (EnterWorktree,
/// ExitWorktree; 2.1.332). As the desktop's `chatSameRecord`; the other agents'
/// records stay where they are.
bool sameChatRecord(String agent, String a, String b) {
  if (a == b) return true;
  if (agent != 'claude') return false;
  final ma = _claudeRecord.firstMatch(a), mb = _claudeRecord.firstMatch(b);
  return ma != null && mb != null && ma.group(2) == mb.group(2);
}

final _claudeRecord = RegExp(r'^(/.+)/projects/[^/]+/([^/]+\.jsonl)$');

class LiveChats implements ChatSource {
  LiveChats({required this.backend, this.resumedCodexPath, this.endedGrace = const Duration(seconds: 3)});

  /// How long the end of a subscription whose rows show waits to be told
  /// (`_LiveChat._endedGrace`).
  final Duration endedGrace;

  /// A historical rollout supplied by a phone-initiated resume; reading only.
  final String? Function(String sessionId)? resumedCodexPath;
  final Backend backend;
  final _handles = <_LiveChat>{};

  /// The names live models were told by, by agent and id, across
  /// conversations: a light read may not name the model (ADR-0079).
  final _modelNames = <String, String>{};
  static const _modelNamesMost = 256;

  ChatModelSelection? _named(String? agent, ChatModelSelection? m) {
    if (m == null || agent == null) return m;
    final key = '$agent ${m.id}';
    final name = m.name;
    if (name != null && name.isNotEmpty) {
      if (!_modelNames.containsKey(key) && _modelNames.length >= _modelNamesMost) _modelNames.clear();
      _modelNames[key] = name;
      return m;
    }
    final known = _modelNames[key];
    return known == null
        ? m
        : ChatModelSelection(m.id, name: known, effort: m.effort, planner: m.planner, executor: m.executor);
  }

  @override
  ChatHandle open(String sessionId) {
    final handle = _LiveChat(this, sessionId);
    _handles.add(handle);
    handle.follow();
    return handle;
  }

  @override
  ChatHandle openRecord({required AgentKind agent, required String path, String server = ''}) {
    final handle = _LiveChat(this, '', fixedAgent: agent.name, fixedPath: path);
    _handles.add(handle);
    handle.follow();
    return handle;
  }

  /// An already loaded live transcript, for the prompt's ExitPlanMode plan.
  ChatState? stateFor(String sessionId, String path) =>
      _handles.where((h) => !h.closed && h.sessionId == sessionId && h.path == path && h.loaded).firstOrNull?._live;

  void dispose() {
    for (final h in _handles.toList()) {
      h.close();
    }
  }
}

class _LiveChat extends ChangeNotifier implements ChatHandle {
  _LiveChat(this.owner, this.sessionId, {this.fixedAgent, this.fixedPath, this.rootPath});
  final LiveChats owner;
  final String sessionId;
  final String? fixedAgent, fixedPath, rootPath;
  Backend get backend => owner.backend;
  bool get readOnly => fixedPath != null;
  bool closed = false, loaded = false;
  String? path, agent;
  String? _target;
  (String, int)? _process;
  bool _beforeRecord = false, _resumedRecord = false;
  BackendChat? _feed;
  StreamSubscription<ChatUpdate>? _subscription;
  int _generation = 0, _start = 0, _revision = 0;
  Timer? _modelTimer;
  int _modelRead = 0;

  /// The end of a subscription whose rows show, told only after
  /// [LiveChats.endedGrace]: a record that moved (see [sameChatRecord]) ends its
  /// subscription as the file leaves its path, up to a tmux.subscribe interval
  /// (2 s) before a snapshot tells where it went, and the rows stay till then
  /// rather than go and come back.
  Timer? _endedGrace;

  /// The TUI's selection for a live model picker or Codex before its first record.
  ChatModelSelection? _liveModel;
  ChatModelsResult? _agyCatalog;
  String? _mode;
  @override
  String? get mode => _mode;
  ModelConflict? _conflict;
  @override
  ModelConflict? get modelConflict => _conflict;
  bool get _liveModels => agent != null && AgentKind.of(agent!).liveModels;
  bool get _agy => agent == 'agy';
  bool get _codexBeforeRecord => agent == 'codex' && _beforeRecord;

  /// The generation the catalog of Codex's pane was last read in, null once a
  /// record's was, and its models: a choice from it is for that process only, and
  /// only of those (ADR-0082).
  int? _paneCatalog;
  List<ChatModelOption> _paneOptions = const [];

  /// What a read of Codex's pane tells of its model, by Codex's rules: a reply
  /// with a binding or a reason is no read of a pane (protocol §6.16).
  static ChatModelSelection? _paneCurrent(ChatModelsResult r) {
    final current = r.current;
    if (r.reason != null || r.binding != null || current == null) return null;
    return ChatModelSelection.parse(current.toJson(), live: false);
  }

  /// The subscription's rows: the latest ones, and the earlier pages joined
  /// to them.
  ChatState _live = ChatState();
  ChatQueue _queue = const ChatQueue();
  String _suggestion = '';
  ChatRecap? _screenRecap;
  DateTime? _screenRecapAt;
  Steer? _steer;
  bool _hasOlder = false, _loadingOlder = false;
  Object? _olderError;

  /// The stretch around a search hit shown instead (DESIGN-mobile §5.7).
  _Stretch? _stretch;
  late Object _liveEpoch = this;
  Object _conversationKey = Object();
  final _loadedWaiters = <Completer<void>>[];

  bool get _online => backend.status.value.phase == LinkPhase.online;

  @override
  ChatState get state => _stretch?.state ?? _live;
  @override
  ChatState get liveState => _live;
  @override
  ChatQueue get queue => _online ? _queue : const ChatQueue();
  @override
  String get suggestion => _online ? _suggestion : '';
  @override
  ChatRecap? get screenRecap => _online ? _screenRecap : null;
  @override
  DateTime? get screenRecapAt => _online ? _screenRecapAt : null;
  @override
  Steer? get steer => _steer;
  @override
  Object get conversationKey => _conversationKey;
  @override
  Object get epoch => _stretch ?? _liveEpoch;
  @override
  Object? error;
  @override
  bool get hasOlder => _stretch?.hasOlder ?? _hasOlder;
  @override
  bool get loadingOlder => _stretch?.loadingOlder ?? _loadingOlder;
  @override
  Object? get olderError => _stretch == null ? _olderError : _stretch!.olderError;
  @override
  bool get windowed => _stretch != null;
  @override
  bool get loadingNewer => _stretch?.loadingNewer ?? false;
  @override
  Object? get newerError => _stretch?.newerError;
  @override
  bool get searchable => agent != null && AgentKind.of(agent!).searchable && path != null && _feed != null;

  @override
  bool get opening => _feed != null && !loaded && error == null;

  void follow() {
    if (!readOnly) {
      backend.snapshot.addListener(_snapshot);
      backend.status.addListener(_linkChanged);
    }
    _snapshot();
  }

  bool get _hasScreenValues =>
      _queue.items.isNotEmpty || _queue.sendNow || _suggestion.isNotEmpty || _screenRecap != null;

  void _clearScreenValues() {
    _queue = const ChatQueue();
    _suggestion = '';
    _screenRecap = null;
    _screenRecapAt = null;
  }

  void _linkChanged() {
    if (!_hasScreenValues) return;
    if (!_online) _clearScreenValues();
    notifyListeners();
  }

  void _snapshot() {
    if (closed) return;
    final session = backendSession(backend, sessionId);
    final pane = session == null ? null : sessionAgentPane(session);
    final presence = pane?.agent;
    final nextAgent = fixedAgent ?? presence?.kind;
    final openCode = nextAgent == 'opencode';
    final codex = nextAgent == 'codex';
    final screenTarget = codex || nextAgent == 'agy' || nextAgent == 'claude';
    final nextTarget = !readOnly && (nextAgent == 'pi' || openCode || screenTarget) ? session?.name : null;
    final foreground = readOnly || session == null ? null : sessionAgentPane(session, activeOnly: true)?.agent;
    final nextSteer = foreground?.kind == nextAgent && nextAgent != null && AgentKind.of(nextAgent).chatSteer
        ? switch (foreground?.steer) {
            'ready' => Steer.ready,
            'restart' => Steer.restart,
            'setup' => Steer.setup,
            _ => null,
          }
        : null;
    final steerChanged = nextSteer != _steer;
    _steer = nextSteer;
    final nextProcess = presence == null ? null : (presence.kind, presence.pid);
    final sameProcess = nextProcess == _process;
    final chatBeforeRecord = nextAgent != null && AgentKind.of(nextAgent).chatBeforeRecord;
    // OpenCode has no record file: its session goes by the TUI's session ID
    // (protocol §6.5, §6.13).
    var nextPath = fixedPath ?? (openCode ? presence?.sessionId : presence?.transcriptPath);
    if (nextPath != null && nextPath.isEmpty) nextPath = null;
    // OpenCode's home is told outright: a state without a session is its home
    // screen, after a session of the same process too (ADR-0076).
    final openCodeHome = openCode && nextPath == null && presence?.state != null;
    final resumedPath = !readOnly && codex && nextPath == null ? owner.resumedCodexPath?.call(sessionId) : null;
    final resumedRecord = resumedPath != null;
    nextPath ??= resumedPath;
    // A transient record read failure in the same process keeps the feed.
    // A phone resume's fallback must stop as soon as its owner revokes it.
    if (!readOnly && chatBeforeRecord && sameProcess && nextPath == null && !_resumedRecord && !openCodeHome) {
      nextPath = path;
    }
    final beforeRecord =
        !readOnly &&
        chatBeforeRecord &&
        nextPath == null &&
        // Once entered, an unrecognized screen does not end the empty chat.
        ((sameProcess && _beforeRecord) ||
            ((codex || presence?.state != null) && (presence?.sessionId?.isEmpty ?? true)));
    if ((!chatBeforeRecord && nextAgent != 'pi' || sameProcess) &&
        nextAgent == agent &&
        nextTarget == _target &&
        nextPath == path &&
        beforeRecord == _beforeRecord &&
        resumedRecord == _resumedRecord &&
        (loaded || _feed != null || error != null || beforeRecord)) {
      if (steerChanged) notifyListeners();
      return;
    }
    // The same conversation's record at another path: what shows stays, and the
    // subscription there replaces the rows in place with its reset, as a resync does.
    final oldPath = path;
    if (!readOnly &&
        nextAgent != null &&
        nextAgent == agent &&
        nextTarget == _target &&
        !beforeRecord &&
        !_beforeRecord &&
        !resumedRecord &&
        !_resumedRecord &&
        oldPath != null &&
        nextPath != null &&
        nextPath != oldPath &&
        sameChatRecord(nextAgent, oldPath, nextPath)) {
      _process = nextProcess;
      path = nextPath;
      _endedGrace?.cancel();
      _endedGrace = null;
      unawaited(_subscription?.cancel());
      final moved = _feed;
      if (moved != null) unawaited(moved.close());
      _feed = null;
      // The new subscription will supply the current screen values.
      _clearScreenValues();
      error = null;
      _openFeed(_generation, nextAgent, nextPath, nextTarget, openCode: false);
      notifyListeners();
      return;
    }
    final enteringFirstRecord = _beforeRecord && sameProcess && nextAgent == agent && nextPath != null;
    final renamed = screenTarget && sameProcess && nextPath == path && nextTarget != _target;
    _process = nextProcess;
    _target = nextTarget;
    _beforeRecord = beforeRecord;
    _resumedRecord = resumedRecord;
    agent = nextAgent;
    path = nextPath;
    if (!enteringFirstRecord && !renamed) {
      _conversationKey = Object();
    }
    final generation = ++_generation;
    _modelTimer?.cancel();
    _liveModel = null;
    _agyCatalog = null;
    _mode = null;
    _conflict = null;
    unawaited(_subscription?.cancel());
    _endedGrace?.cancel();
    _endedGrace = null;
    final old = _feed;
    if (old != null) unawaited(old.close());
    _feed = null;
    _live = ChatState();
    _clearScreenValues();
    if (_stretch != null) _liveEpoch = Object();
    _stretch = null;
    loaded = false;
    _loadingOlder = false;
    _olderError = null;
    _hasOlder = false;
    _start = 0;
    // The page recognizes no-agent via SessionView.agent and empty rows;
    // setting error here would hide that state behind "cannot read".
    error = nextAgent == null
        ? (session == null ? StateError('Session unavailable') : null)
        : (nextPath == null && !beforeRecord ? StateError('No transcript path') : null);
    if (nextAgent != null && nextPath != null && nextPath.isNotEmpty) {
      _openFeed(generation, nextAgent, nextPath, nextTarget, openCode: openCode);
    }
    if (!readOnly && session != null && (_liveModels || _codexBeforeRecord)) {
      unawaited(_readLiveModel(generation, session.name));
    }
    notifyListeners();
  }

  /// Subscribes to the record at [path], the rows it tells going to [_live]. What a
  /// subscription replaced or ended since still tells is nobody's.
  void _openFeed(int generation, String agent, String path, String? target, {required bool openCode}) {
    try {
      final feed = openCode
          ? backend.openChat(agent: agent, session: target, agentSessionId: path)
          : backend.openChat(agent: agent, path: path, session: target);
      _feed = feed;
      bool current() => !closed && generation == _generation && identical(_feed, feed);
      _subscription = feed.updates.listen(
        (update) {
          if (!current()) return;
          final showing = loaded && error == null && _live.rows.isNotEmpty;
          if (update.ended) {
            _clearScreenValues();
          } else if (!readOnly && (_online || backend.status.value.phase == LinkPhase.connecting)) {
            // Link restores subscriptions just before it reports online.
            if (AgentKind.of(agent).chatSteer && update.queue != null) _queue = update.queue!;
            if (update.suggestion case final suggestion?) _suggestion = suggestion.text;
            if (update.recap case final recap?) {
              if (recap.text.isEmpty) {
                _screenRecap = null;
                _screenRecapAt = null;
              } else {
                if (recap.text != _screenRecap?.text) _screenRecapAt = DateTime.now();
                _screenRecap = recap;
              }
            }
          }
          _live.apply(update);
          if (_liveModels && !readOnly) _live.model = _liveModel?.toJson();
          loaded = true;
          _endedGrace?.cancel();
          _endedGrace = null;
          if (update.ended && showing && !readOnly) {
            _endedGrace = Timer(owner.endedGrace, () {
              _endedGrace = null;
              if (!current()) return;
              error = StateError('Transcript unavailable');
              notifyListeners();
            });
          } else {
            error = update.ended ? StateError('Transcript unavailable') : null;
          }
          if (update.reset) {
            _revision++;
            _loadingOlder = false;
            _olderError = null;
            _start = update.start;
            _hasOlder = _start > 0;
          }
          _stretch?.follow(_live);
          _wake();
          notifyListeners();
        },
        onError: (Object e) {
          if (!current()) return;
          _endedGrace?.cancel();
          _endedGrace = null;
          _clearScreenValues();
          error = e;
          notifyListeners();
        },
        onDone: () {
          if (!current() || !_hasScreenValues) return;
          _clearScreenValues();
          notifyListeners();
        },
      );
    } catch (e) {
      error = e;
    }
  }

  /// Where OpenCode's methods go (protocol §6.16, §6.20): its session, or
  /// before it has one, the TUI process the snapshot told of (ADR-0076).
  ({String? id, int? pid})? get _openCodeTarget {
    if (path != null) return (id: path, pid: null);
    final pid = _process?.$2;
    return _beforeRecord && pid != null ? (id: null, pid: pid) : null;
  }

  ChatModelsParams? _modelsParams(String session, {bool currentOnly = false}) {
    if (_codexBeforeRecord) return ChatModelsParams(session: session, agent: 'codex', currentOnly: currentOnly);
    if (_agy) {
      final params = ChatModelsParams(
        session: session,
        agent: 'agy',
        transcriptPath: path,
        agentPid: path == null && _beforeRecord ? _process?.$2 : null,
        currentOnly: currentOnly,
      );
      return params.validAgy ? params : null;
    }
    if (agent == 'pi') {
      return path == null
          ? null
          : ChatModelsParams(session: session, agent: 'pi', transcriptPath: path, currentOnly: currentOnly);
    }
    final target = agent == 'opencode' ? _openCodeTarget : null;
    if (target == null) return null;
    return ChatModelsParams(
      session: session,
      agent: 'opencode',
      agentSessionId: target.id,
      agentPid: target.pid,
      currentOnly: currentOnly,
    );
  }

  /// The selection a read tells, and OpenCode's disagreement with its
  /// session, which still tells the TUI's selection (ADR-0080).
  (ChatModelSelection?, ModelConflict?, String?) _currentOf(ChatModelsResult reply) {
    final binding = reply.binding, current = reply.current;
    if (_codexBeforeRecord) return (_paneCurrent(reply), null, null);
    if (_agy) {
      if (!reply.validLiveFor('agy') || (reply.reason?.isNotEmpty ?? false)) return (null, null, null);
      return (current, null, reply.mode?.isEmpty == true ? null : reply.mode);
    }
    if (binding == null || current == null) return (null, null, null);
    if (reply.reason == null) return (current, null, null);
    if (agent != 'opencode' || reply.reason != 'modelConflict') return (null, null, null);
    // The name comes from the agent: made safe, as the catalog's.
    final name = current.name == null ? null : TextSafe.line(current.name!, 64);
    return (current, ModelConflict(model: current.id, name: name, effort: current.effort, binding: binding), null);
  }

  // Live model readers poll; Codex reads once on entering its empty chat.
  // Discard answers overtaken by a picker read, write or record change.
  Future<void> _readLiveModel(int generation, String session) async {
    if (closed || generation != _generation) return;
    final params = _modelsParams(session, currentOnly: true);
    if (params == null) return;
    final read = ++_modelRead;
    ChatModelSelection? current;
    ModelConflict? conflict;
    String? mode;
    try {
      (current, conflict, mode) = _currentOf(await backend.liveModels(params));
    } catch (_) {
      // A disconnected or older helper cannot confirm the current selection.
    }
    if (closed || generation != _generation) return;
    if (read == _modelRead) _takeLiveModel(current, conflict: conflict, mode: mode);
    if (!_agy || read == _modelRead) _scheduleModelPoll(generation, session);
  }

  void _scheduleModelPoll(int generation, String session) {
    if (closed || generation != _generation || !_liveModels) return;
    _modelTimer?.cancel();
    _modelTimer = Timer(const Duration(seconds: 3), () => _readLiveModel(generation, session));
  }

  void _takeLiveModel(ChatModelSelection? m, {ModelConflict? conflict, String? mode}) {
    m = owner._named(agent, m);
    final changed =
        _liveModel?.id != m?.id ||
        _liveModel?.name != m?.name ||
        _liveModel?.effort != m?.effort ||
        _liveModel?.speed != m?.speed ||
        _liveModel?.planner != m?.planner ||
        _liveModel?.executor != m?.executor ||
        _conflict != conflict ||
        _mode != mode;
    _liveModel = m;
    _conflict = conflict;
    _mode = mode;
    _live.model = m?.toJson();
    _stretch?.follow(_live);
    if (changed) notifyListeners();
  }

  @override
  void loadOlder() {
    final feed = _feed;
    if (closed || feed == null || loadingOlder || !hasOlder) return;
    final stretch = _stretch;
    if (stretch != null) return _stretchOlder(feed, stretch);
    _loadingOlder = true;
    _olderError = null;
    final generation = _generation;
    final stateAtRequest = _live;
    final revision = _revision;
    notifyListeners();
    bool current() => !closed && generation == _generation && identical(stateAtRequest, _live) && revision == _revision;
    () async {
      try {
        final page = await feed.history(before: _start);
        if (!current()) return;
        _live.prepend(page.rows);
        _hasOlder = page.start > 0 && page.start < _start;
        _start = page.start;
      } catch (e) {
        // The page did not come; what is read stays (DESIGN-mobile §5.2).
        if (current()) _olderError = e;
      } finally {
        if (current()) {
          _loadingOlder = false;
          notifyListeners();
        }
      }
    }();
  }

  bool _holds(ChatState s, int offset, int index) => s.rows.any((r) => r.offset == offset && r.index == index);

  bool _stillThe(int generation, _Stretch s) => !closed && generation == _generation && identical(_stretch, s);

  void _stretchOlder(BackendChat feed, _Stretch s) {
    s.loadingOlder = true;
    s.olderError = null;
    final generation = _generation;
    notifyListeners();
    () async {
      try {
        final page = await feed.history(before: s.start);
        if (!_stillThe(generation, s)) return;
        s.state.prepend(page.rows);
        s.hasOlder = page.start > 0 && page.start < s.start;
        s.start = page.start;
      } catch (e) {
        if (_stillThe(generation, s)) s.olderError = e;
      } finally {
        if (_stillThe(generation, s)) {
          s.loadingOlder = false;
          notifyListeners();
        }
      }
    }();
  }

  /// The first rows of the subscription came, for whoever waited for them.
  void _wake() {
    for (final c in _loadedWaiters) {
      if (!c.isCompleted) c.complete();
    }
    _loadedWaiters.clear();
  }

  Future<bool> _whenLoaded() async {
    if (loaded) return true;
    final c = Completer<void>();
    _loadedWaiters.add(c);
    await c.future.timeout(const Duration(seconds: 20), onTimeout: () {});
    return loaded && !closed;
  }

  @override
  Future<ChatSearchResult> search(
    String text, {
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  }) async {
    if (!await _whenLoaded()) throw const LinkFailure('chat unavailable');
    final feed = _feed;
    if (closed || feed == null) throw const LinkFailure('chat unavailable');
    return feed.search(text: text, scope: scope, before: before, maxHits: maxHits);
  }

  @override
  Future<bool> reveal(int offset, int index) async {
    if (_holds(state, offset, index)) return true;
    if (_stretch != null && _holds(_live, offset, index)) {
      toLatest();
      return true;
    }
    if (!await _whenLoaded()) return false;
    final feed = _feed;
    if (closed || feed == null) return false;
    if (_holds(state, offset, index)) return true;
    final generation = _generation, revision = _revision;
    try {
      final (before, after) = await (
        offset > 0 ? feed.history(before: offset, maxRows: 100) : Future.value(const ChatHistoryPage()),
        feed.history(after: offset),
      ).wait;
      if (closed || generation != _generation || revision != _revision) return false;
      final s = _Stretch(before.start, after.end ?? offset)
        ..state.prepend(after.rows)
        ..state.prepend(before.rows)
        ..hasOlder = before.start > 0
        ..follow(_live);
      if (!_holds(s.state, offset, index)) return false;
      _stretch = s;
      if (s.end >= _start) _join(s);
      notifyListeners();
      return true;
    } catch (_) {
      return false;
    }
  }

  @override
  void loadNewer() {
    final feed = _feed, s = _stretch;
    if (closed || feed == null || s == null || s.loadingNewer) return;
    s.loadingNewer = true;
    s.newerError = null;
    final generation = _generation;
    notifyListeners();
    () async {
      try {
        final page = await feed.history(after: s.end);
        if (!_stillThe(generation, s)) return;
        s.append(page.rows);
        final end = page.end ?? s.end;
        final stuck = end <= s.end;
        s.end = end;
        if (s.end >= _start || stuck) _join(s);
      } catch (e) {
        if (_stillThe(generation, s)) s.newerError = e;
      } finally {
        if (!closed && generation == _generation) {
          s.loadingNewer = false;
          notifyListeners();
        }
      }
    }();
  }

  /// The stretch reached the latest rows: it joins them, under the same
  /// epoch, so the lists stay where they are.
  void _join(_Stretch s) {
    _live.prepend(s.state.rows);
    if (s.start < _start) {
      _start = s.start;
      _hasOlder = s.hasOlder;
    }
    _liveEpoch = s;
    _stretch = null;
  }

  @override
  void toLatest() {
    if (_stretch == null) return;
    _stretch = null;
    _liveEpoch = Object();
    notifyListeners();
  }

  @override
  Future<Uint8List?> image({required int offset, String? toolId, required int index}) async {
    try {
      return (await _feed?.image(offset: offset, toolId: toolId, index: index))?.bytes;
    } catch (_) {
      return null;
    }
  }

  @override
  late final Attachments attachments = readOnly ? NoAttachments() : LiveAttachments(backend: backend);

  @override
  Future<Sent> send(String text, {List<String> attachments = const [], SendWhen? when}) => sentResult(() async {
    final session = backendSession(backend, sessionId);
    if (closed || readOnly || session == null || agent == null || (agent == 'pi' && path == null)) {
      return const Sent.not(NotSent.noAgent);
    }
    if (when != null && attachments.isNotEmpty) return const Sent.not(NotSent.other);
    if (_agy && when != null) {
      if (when != SendWhen.step) return const Sent.not(NotSent.other);
      if (_steer != Steer.ready) return Sent.not(_steer == Steer.setup ? NotSent.keys : NotSent.running);
    }
    final openCode = agent == 'opencode', target = openCode ? _openCodeTarget : null;
    if (openCode && target == null) return const Sent.not(NotSent.noAgent);
    return Sent.send(
      await backend.chatSend(
        ChatSendParams(
          session: session.name,
          agent: agent!,
          transcriptPath: _resumedRecord || openCode ? null : path,
          agentSessionId: target?.id,
          agentPid: target?.pid,
          text: text.isEmpty ? null : text,
          attachments: attachments,
          running: when?.name,
        ),
      ),
    );
  }, pastedOnError: !_liveModels || _agy); // Pi and OpenCode have no pending paste on an unknown outcome.

  @override
  Future<ModelCatalog> models() async {
    if (closed || readOnly || agent == null) return ModelCatalog.empty;
    if (agent == 'claude') return claudeCatalog;
    final session = backendSession(backend, sessionId), feed = _feed;
    if (session == null) return ModelCatalog.empty;
    final live = _liveModels, openCode = agent == 'opencode';
    final params = _modelsParams(session.name);
    if (params == null && (agent != 'codex' || feed == null)) return ModelCatalog.empty;
    final generation = _generation;
    final agy = _agy;
    if (agy) {
      _modelTimer?.cancel();
      _agyCatalog = null;
    }
    final read = agy ? ++_modelRead : (_codexBeforeRecord ? _modelRead : null);
    try {
      final catalog = params != null ? await backend.liveModels(params) : await feed!.models(session: session.name);
      if (closed || generation != _generation) return ModelCatalog.empty;
      if (agy) {
        if (read != _modelRead) return ModelCatalog.empty;
        final (current, _, mode) = _currentOf(catalog);
        if (current != null && catalog.models.isNotEmpty) _agyCatalog = catalog;
        _takeLiveModel(current, mode: mode);
        if (current == null) return ModelCatalog.empty;
      } else if (live) {
        final (current, conflict, _) = _currentOf(catalog);
        // An older helper tells the disagreement alone (ADR-0080).
        if (openCode && current == null && catalog.reason == 'modelConflict') return ModelCatalog.conflicted;
        if (current == null && catalog.models.isEmpty) return ModelCatalog.empty;
        ++_modelRead;
        _takeLiveModel(current, conflict: conflict);
        // While OpenCode's two sides disagree, nothing but the TUI's own
        // selection can go: the page offers that one (ADR-0080).
        if (current == null || conflict != null) return ModelCatalog.empty;
      } else if (read != null) {
        _paneCatalog = generation;
        _paneOptions = catalog.models;
        final current = _paneCurrent(catalog);
        if (read == _modelRead && current != null) {
          ++_modelRead;
          _takeLiveModel(current);
        }
      } else if (agent == 'codex') {
        _paneCatalog = null;
      }
      if (catalog.models.isEmpty) return ModelCatalog.empty;
      final roles = agy ? catalog.orchestrator : null;
      return ModelCatalog(
        binding: live ? catalog.binding : null,
        models: [for (final m in catalog.models) _modelOption(m, openCode: openCode)],
        roles: roles == null
            ? null
            : ModelRoles(
                planners: [for (final m in roles.planners) _modelOption(m)],
                executors: [for (final m in roles.executors) _modelOption(m)],
              ),
      );
    } catch (_) {
      if (agy && !closed && generation == _generation && read == _modelRead) _takeLiveModel(null);
      return ModelCatalog.empty;
    } finally {
      if (agy && read == _modelRead) _scheduleModelPoll(generation, session.name);
    }
  }

  ModelOption _modelOption(ChatModelOption m, {bool openCode = false}) {
    final name = TextSafe.line(m.name ?? '', 64);
    return ModelOption(
      id: m.id,
      name: name.isEmpty ? m.id : name,
      // OpenCode's model default is a stop of its own, first.
      efforts: openCode ? [openCodeDefault, ...m.efforts.where((e) => e != openCodeDefault)] : m.efforts,
      defaultEffort: m.defaultEffort,
      tiers: m.tiers,
    );
  }

  static bool _roleOffered(ModelRole? wanted, List<ChatModelOption> options) =>
      wanted != null &&
      options.any(
        (m) => m.id == wanted.id && (m.efforts.isEmpty ? wanted.effort == null : m.efforts.contains(wanted.effort)),
      );

  static bool _roleTaken(ModelRole? wanted, ChatModelRole? current) =>
      wanted != null && current?.id == wanted.id && (wanted.effort == null || current?.effort == wanted.effort);

  Future<Sent> _switchAgyModel(String session, ModelChange change) async {
    final target = _modelsParams(session), catalog = _agyCatalog;
    if (target == null || catalog == null || change.binding != catalog.binding) return const Sent.not(NotSent.changed);
    final planner = change.planner, executor = change.executor, roles = catalog.orchestrator;
    final orchestrator = change.model == chatOrchestratorModel;
    final params = ChatModelParams(
      session: session,
      agent: 'agy',
      transcriptPath: target.transcriptPath,
      agentPid: target.agentPid,
      binding: change.binding,
      model: change.model,
      effort: change.effort,
      ultracode: change.ultracode,
      planner: planner == null ? null : ChatModelRole(id: planner.id, effort: planner.effort),
      executor: executor == null ? null : ChatModelRole(id: executor.id, effort: executor.effort),
    );
    if (!params.validAgy ||
        !catalog.models.any(
          (m) => m.id == change.model && (change.effort == null || m.efforts.contains(change.effort)),
        ) ||
        (orchestrator &&
            (roles == null || !_roleOffered(planner, roles.planners) || !_roleOffered(executor, roles.executors)))) {
      return const Sent.not(NotSent.other);
    }
    final generation = _generation, read = ++_modelRead;
    _agyCatalog = null;
    _modelTimer?.cancel();
    try {
      final result = await backend.chatModel(params);
      if (!result.sent || (result.reason?.isNotEmpty ?? false)) {
        return Sent.not(NotSent.of(result.reason), pasted: result.pasted);
      }
      final current = result.current;
      if (closed ||
          generation != _generation ||
          current == null ||
          !current.validAgy ||
          current.id != change.model ||
          result.pasted ||
          (result.command?.isNotEmpty ?? false) ||
          (change.effort != null && current.effort != change.effort) ||
          (orchestrator && (!_roleTaken(planner, current.planner) || !_roleTaken(executor, current.executor)))) {
        return Sent.not(NotSent.unknown, pasted: result.pasted);
      }
      if (read == _modelRead) _takeLiveModel(current, mode: _mode);
      return const Sent.ok();
    } finally {
      if (read == _modelRead) _scheduleModelPoll(generation, session);
    }
  }

  @override
  Future<ModelSent> switchModel(ModelChange change) async {
    String? command;
    final generation = _generation;
    final live = _liveModels, openCode = agent == 'opencode';
    final codexBeforeRecord = _codexBeforeRecord;
    final sent = await sentResult(() async {
      final session = backendSession(backend, sessionId);
      if (closed || readOnly || session == null || agent == null) return const Sent.not(NotSent.noAgent);
      if (_agy) return _switchAgyModel(session.name, change);
      if (change.planner != null || change.executor != null) return const Sent.not(NotSent.other);
      final target = openCode ? _openCodeTarget : null;
      if (live && (change.binding == null || (openCode ? target == null : path == null))) {
        return const Sent.not(NotSent.changed);
      }
      // A choice from the catalog of the process before, or not of the catalog:
      // serve would send it to whichever Codex is the pane's now, with a record of
      // its own or not.
      if (agent == 'codex' && (codexBeforeRecord || _paneCatalog != null)) {
        final speed = change.speed;
        final listed = _paneOptions.any(
          (o) =>
              o.id == change.model &&
              o.efforts.contains(change.effort) &&
              (speed == null || speed == 'standard' || o.tiers.contains(speed)),
        );
        if (_paneCatalog != generation || !listed) return const Sent.not(NotSent.changed);
      }
      // OpenCode's default stop sends no variant (protocol §6.23).
      final effort = openCode && change.effort == openCodeDefault ? null : change.effort;
      final result = await backend.chatModel(
        ChatModelParams(
          session: session.name,
          agent: agent!,
          transcriptPath: _resumedRecord || openCode ? null : path,
          agentSessionId: target?.id,
          agentPid: target?.pid,
          model: change.model,
          effort: effort,
          ultracode: change.ultracode,
          fast: change.fast,
          speed: change.speed,
          binding: change.binding,
        ),
      );
      if (!result.accepted) return Sent.not(NotSent.of(result.reason), pasted: result.pasted);
      if (codexBeforeRecord) {
        if (closed || generation != _generation) return const Sent.not(NotSent.changed);
        final model = change.model;
        if (model == null || effort == null) return const Sent.not(NotSent.other);
        // chat.model's result doesn't say whose rules its current follows: Codex's here.
        final told = result.current == null ? null : ChatModelSelection.parse(result.current!.toJson(), live: false);
        final current = told ?? ChatModelSelection(model, effort: effort, speed: change.speed);
        ++_modelRead;
        _takeLiveModel(current);
        // ModelSwitch can confirm immediately from state.model.
        return current.id == model &&
                current.effort == effort &&
                (change.speed == null || current.speed == change.speed)
            ? const Sent.ok()
            : const Sent.not(NotSent.other);
      }
      if (live) {
        final current = result.current;
        if (closed ||
            generation != _generation ||
            current == null ||
            current.id != change.model ||
            (!openCode && current.effort == null) ||
            result.pasted ||
            result.command != null ||
            (openCode ? current.effort != effort : effort != null && current.effort != effort)) {
          return const Sent.not(NotSent.unknown);
        }
        ++_modelRead;
        _takeLiveModel(current);
      }
      command = result.command;
      return const Sent.ok();
    }, pastedOnError: !live || _agy);
    return ModelSent(sent, command: command);
  }

  @override
  Future<Sent> interrupt() => sentResult(() async {
    final session = backendSession(backend, sessionId);
    if (closed || readOnly || session == null || agent == null) return const Sent.not(NotSent.noAgent);
    if (agent == 'pi') return const Sent.not(NotSent.other);
    // OpenCode's home has no turn to stop.
    if (agent == 'opencode' && path == null) return const Sent.not(NotSent.idle);
    return Sent.action(
      await backend.chatInterrupt(
        ChatInterruptParams(session: session.name, agent: agent!, agentSessionId: agent == 'opencode' ? path : null),
      ),
    );
  });

  ChatQueueParams? get _queueTarget {
    final kind = agent, session = backendSession(backend, sessionId);
    if (closed || readOnly || session == null || kind == null || !AgentKind.of(kind).chatSteer) return null;
    return ChatQueueParams(session: session.name, agent: kind, transcriptPath: _resumedRecord ? null : path);
  }

  @override
  Future<Sent> sendNow() => sentResult(() async {
    final params = _queueTarget;
    return params == null ? const Sent.not(NotSent.noAgent) : Sent.action(await backend.chatSendNow(params));
  });

  @override
  Future<Withdrawal> withdraw() async {
    final params = _queueTarget;
    if (params == null) return const Withdrawal(texts: [], left: false);
    try {
      final result = await backend.chatWithdraw(params);
      final reason = result.reason;
      return Withdrawal(texts: result.withdrawn, left: result.left, reason: reason == null ? null : NotSent.of(reason));
    } catch (_) {
      return const Withdrawal(texts: [], left: false, reason: NotSent.other);
    }
  }

  @override
  ChatHandle? openAgent(String agentId) {
    if (closed || agent != 'claude' || !RegExp(r'^[0-9A-Za-z_-]{1,64}$').hasMatch(agentId)) return null;
    final main = rootPath ?? path;
    if (main == null || !main.endsWith('.jsonl')) return null;
    final base = main.substring(0, main.length - 6);
    String? subpath;
    final agents = state.agents;
    for (final sub in (agents?['subagents'] as List? ?? const [])) {
      if (sub is Map && sub['id'] == agentId) subpath = '$base/subagents/agent-$agentId.jsonl';
    }
    for (final workflow in (agents?['workflows'] as List? ?? const [])) {
      if (workflow is! Map) continue;
      final run = workflow['run'];
      if (run is! String || !RegExp(r'^[0-9A-Za-z_-]{1,64}$').hasMatch(run)) continue;
      for (final sub in (workflow['agents'] as List? ?? const [])) {
        if (sub is Map && sub['id'] == agentId) subpath = '$base/subagents/workflows/$run/agent-$agentId.jsonl';
      }
    }
    if (subpath == null) return null;
    final handle = _LiveChat(owner, sessionId, fixedAgent: agent, fixedPath: subpath, rootPath: main);
    owner._handles.add(handle);
    handle.follow();
    return handle;
  }

  @override
  void close() {
    if (closed) return;
    closed = true;
    _clearScreenValues();
    _steer = null;
    _mode = null;
    _modelTimer?.cancel();
    _endedGrace?.cancel();
    _endedGrace = null;
    _wake();
    _generation++;
    if (!readOnly) {
      backend.snapshot.removeListener(_snapshot);
      backend.status.removeListener(_linkChanged);
    }
    unawaited(_subscription?.cancel());
    final feed = _feed;
    if (feed != null) unawaited(feed.close());
    owner._handles.remove(this);
    attachments.dispose();
    dispose();
  }
}

/// The stretch of a transcript around a search hit (DESIGN-mobile §5.7):
/// rows read with chat.history either way from it, the snapshot's parts
/// taken from the latest rows.
class _Stretch {
  _Stretch(this.start, this.end);
  final state = ChatState();

  /// The first row's offset, and the end of the last record read.
  int start, end;
  bool hasOlder = false, loadingOlder = false, loadingNewer = false;
  Object? olderError, newerError;

  void follow(ChatState live) {
    state
      ..meta = live.meta
      ..model = live.model
      ..context = live.context
      ..agents = live.agents
      ..delegations = live.delegations
      ..ended = live.ended;
  }

  void append(List<ChatRow> rows) {
    final have = {for (final r in state.rows) (r.offset, r.index)};
    state.rows.addAll([
      for (final r in rows)
        if (have.add((r.offset, r.index))) r,
    ]);
  }
}
