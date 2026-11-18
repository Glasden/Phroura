import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/chat.dart';
import '../state/models.dart';
import 'backend.dart';
import 'live_attachments.dart';

/// Shared selection rule: desktop sessionPanes, with the chosen agent's
/// pane retained so that summaries and transcript paths refer to that agent.
TmuxPane? sessionAgentPane(TmuxSession session) {
  TmuxPane? first;
  for (final window in session.windows) {
    for (final pane in window.panes) {
      if (pane.agent == null) continue;
      first ??= pane;
      if (window.active && pane.active) return pane;
    }
  }
  return first;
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

class LiveChats implements ChatSource {
  LiveChats({required this.backend, this.resumedCodexPath});

  /// A historical rollout supplied by a phone-initiated resume; reading only.
  final String? Function(String sessionId)? resumedCodexPath;
  final Backend backend;
  final _handles = <_LiveChat>{};

  @override
  ChatHandle open(String sessionId) {
    final handle = _LiveChat(this, sessionId);
    _handles.add(handle);
    handle.follow();
    return handle;
  }

  @override
  ChatHandle openRecord({required AgentKind agent, required String path}) {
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
  ChatModelSelection? _piModel;

  /// The subscription's rows: the latest ones, and the earlier pages joined
  /// to them.
  ChatState _live = ChatState();
  bool _hasOlder = false, _loadingOlder = false;
  Object? _olderError;

  /// The stretch around a search hit shown instead (DESIGN-mobile §5.7).
  _Stretch? _stretch;
  late Object _liveEpoch = this;
  final _loadedWaiters = <Completer<void>>[];

  @override
  ChatState get state => _stretch?.state ?? _live;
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
    if (!readOnly) backend.snapshot.addListener(_snapshot);
    _snapshot();
  }

  void _snapshot() {
    if (closed) return;
    final session = backendSession(backend, sessionId);
    final pane = session == null ? null : sessionAgentPane(session);
    final presence = pane?.agent;
    final nextAgent = fixedAgent ?? presence?.kind;
    final nextTarget = !readOnly && nextAgent == 'pi' ? session?.name : null;
    final nextProcess = presence == null ? null : (presence.kind, presence.pid);
    final sameProcess = nextProcess == _process;
    final chatBeforeRecord = nextAgent != null && AgentKind.of(nextAgent).chatBeforeRecord;
    var nextPath = fixedPath ?? presence?.transcriptPath;
    if (nextPath != null && nextPath.isEmpty) nextPath = null;
    final resumedPath = !readOnly && nextAgent == 'codex' && nextPath == null
        ? owner.resumedCodexPath?.call(sessionId)
        : null;
    final resumedRecord = resumedPath != null;
    nextPath ??= resumedPath;
    // A transient record read failure in the same process keeps the feed.
    // A phone resume's fallback must stop as soon as its owner revokes it.
    if (!readOnly && chatBeforeRecord && sameProcess && nextPath == null && !_resumedRecord) nextPath = path;
    final beforeRecord =
        !readOnly &&
        chatBeforeRecord &&
        nextPath == null &&
        // Once entered, an unrecognized screen does not end the empty chat.
        ((sameProcess && _beforeRecord) ||
            ((nextAgent == 'codex' || presence?.state != null) && (presence?.sessionId?.isEmpty ?? true)));
    if ((!chatBeforeRecord && nextAgent != 'pi' || sameProcess) &&
        nextAgent == agent &&
        nextTarget == _target &&
        nextPath == path &&
        beforeRecord == _beforeRecord &&
        resumedRecord == _resumedRecord &&
        (loaded || _feed != null || error != null || beforeRecord)) {
      return;
    }
    _process = nextProcess;
    _target = nextTarget;
    _beforeRecord = beforeRecord;
    _resumedRecord = resumedRecord;
    agent = nextAgent;
    path = nextPath;
    final generation = ++_generation;
    _modelTimer?.cancel();
    _piModel = null;
    unawaited(_subscription?.cancel());
    final old = _feed;
    if (old != null) unawaited(old.close());
    _feed = null;
    _live = ChatState();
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
      try {
        final feed = backend.openChat(agent: nextAgent, path: nextPath, session: nextTarget);
        _feed = feed;
        _subscription = feed.updates.listen(
          (update) {
            if (closed || generation != _generation) return;
            _live.apply(update);
            if (agent == 'pi' && !readOnly) _live.model = _piModel?.toJson();
            loaded = true;
            error = update.ended ? StateError('Transcript unavailable') : null;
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
            if (closed || generation != _generation) return;
            error = e;
            notifyListeners();
          },
        );
      } catch (e) {
        error = e;
      }
    }
    if (agent == 'pi' && !readOnly && path != null && session != null) {
      unawaited(_pollPiModel(generation, session.name));
    }
    notifyListeners();
  }

  // Only a watched live Pi handle polls. Keep one lightweight read in flight
  // and discard answers overtaken by a picker read, write or record change.
  Future<void> _pollPiModel(int generation, String session) async {
    final read = ++_modelRead;
    ChatModelSelection? current;
    try {
      final reply = await backend.liveModels(
        ChatModelsParams(session: session, agent: 'pi', transcriptPath: path, currentOnly: true),
      );
      if (reply.reason == null && reply.binding != null) current = reply.current;
    } catch (_) {
      // A disconnected or older helper cannot confirm the current selection.
    }
    if (closed || generation != _generation) return;
    if (read == _modelRead) _takePiModel(current);
    _modelTimer = Timer(const Duration(seconds: 3), () => _pollPiModel(generation, session));
  }

  void _takePiModel(ChatModelSelection? m) {
    final changed = _piModel?.id != m?.id || _piModel?.name != m?.name || _piModel?.effort != m?.effort;
    _piModel = m;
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
  Future<Sent> send(String text, {List<String> attachments = const []}) => sentResult(() async {
    final session = backendSession(backend, sessionId);
    if (closed || readOnly || session == null || agent == null || (agent == 'pi' && path == null)) {
      return const Sent.not(NotSent.noAgent);
    }
    return Sent.send(
      await backend.chatSend(
        ChatSendParams(
          session: session.name,
          agent: agent!,
          transcriptPath: _resumedRecord ? null : path,
          text: text.isEmpty ? null : text,
          attachments: attachments,
        ),
      ),
    );
  }, pastedOnError: agent != 'pi');

  @override
  Future<ModelCatalog> models() async {
    if (closed || readOnly || agent == null) return ModelCatalog.empty;
    if (agent == 'claude') return claudeCatalog;
    final session = backendSession(backend, sessionId), feed = _feed;
    final pi = agent == 'pi';
    if (session == null || (pi ? path == null : agent != 'codex' || feed == null)) return ModelCatalog.empty;
    final generation = _generation;
    try {
      final catalog = pi
          ? await backend.liveModels(ChatModelsParams(session: session.name, agent: 'pi', transcriptPath: path))
          : await feed!.models(session: session.name);
      if (closed || generation != _generation || catalog.models.isEmpty) return ModelCatalog.empty;
      if (pi) {
        if (catalog.binding == null || catalog.reason != null || catalog.current == null) return ModelCatalog.empty;
        ++_modelRead;
        _takePiModel(catalog.current);
      }
      return ModelCatalog(
        binding: pi ? catalog.binding : null,
        models: [
          for (final m in catalog.models)
            ModelOption(
              id: m.id,
              name: TextSafe.line(m.name ?? '', 64).isEmpty ? m.id : TextSafe.line(m.name ?? '', 64),
              efforts: m.efforts,
              defaultEffort: m.defaultEffort,
            ),
        ],
      );
    } catch (_) {
      return ModelCatalog.empty;
    }
  }

  @override
  Future<ModelSent> switchModel(ModelChange change) async {
    String? command;
    final generation = _generation;
    final pi = agent == 'pi';
    final sent = await sentResult(() async {
      final session = backendSession(backend, sessionId);
      if (closed || readOnly || session == null || agent == null) return const Sent.not(NotSent.noAgent);
      if (pi && (change.binding == null || path == null)) return const Sent.not(NotSent.changed);
      final result = await backend.chatModel(
        ChatModelParams(
          session: session.name,
          agent: agent!,
          transcriptPath: _resumedRecord ? null : path,
          model: change.model,
          effort: change.effort,
          ultracode: change.ultracode,
          binding: change.binding,
        ),
      );
      if (!result.accepted) return Sent.not(NotSent.of(result.reason), pasted: result.pasted);
      if (pi) {
        final current = result.current;
        if (closed ||
            generation != _generation ||
            current == null ||
            current.id != change.model ||
            current.effort == null ||
            result.pasted ||
            result.command != null ||
            (change.effort != null && current.effort != change.effort)) {
          return const Sent.not(NotSent.unknown);
        }
        ++_modelRead;
        _takePiModel(current);
      }
      command = result.command;
      return const Sent.ok();
    }, pastedOnError: !pi);
    return ModelSent(sent, command: command);
  }

  @override
  Future<Sent> interrupt() => sentResult(() async {
    final session = backendSession(backend, sessionId);
    if (closed || readOnly || session == null || agent == null) return const Sent.not(NotSent.noAgent);
    if (agent == 'pi') return const Sent.not(NotSent.other);
    return Sent.action(await backend.chatInterrupt(ChatInterruptParams(session: session.name, agent: agent!)));
  });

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
    _modelTimer?.cancel();
    _wake();
    _generation++;
    if (!readOnly) backend.snapshot.removeListener(_snapshot);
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
