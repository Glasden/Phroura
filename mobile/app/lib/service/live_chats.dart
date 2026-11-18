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

  /// An already loaded live transcript, for the prompt's ExitPlanMode plan.
  ChatState? stateFor(String sessionId, String path) =>
      _handles.where((h) => !h.closed && h.sessionId == sessionId && h.path == path && h.loaded).firstOrNull?.state;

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
  @override
  ChatState state = ChatState();
  @override
  Object? error;
  @override
  bool hasOlder = false;
  @override
  bool loadingOlder = false;
  @override
  Object? olderError;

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
    if ((!chatBeforeRecord || sameProcess) &&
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
    unawaited(_subscription?.cancel());
    final old = _feed;
    if (old != null) unawaited(old.close());
    _feed = null;
    state = ChatState();
    loaded = false;
    loadingOlder = false;
    olderError = null;
    hasOlder = false;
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
            state.apply(update);
            loaded = true;
            error = update.ended ? StateError('Transcript unavailable') : null;
            if (update.reset) {
              _revision++;
              loadingOlder = false;
              olderError = null;
              _start = update.start;
              hasOlder = _start > 0;
            }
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
    notifyListeners();
  }

  @override
  void loadOlder() {
    final feed = _feed;
    if (closed || feed == null || loadingOlder || !hasOlder) return;
    loadingOlder = true;
    olderError = null;
    final generation = _generation;
    final stateAtRequest = state;
    final revision = _revision;
    notifyListeners();
    () async {
      try {
        final page = await feed.history(before: _start);
        if (closed || generation != _generation || (!identical(stateAtRequest, state) || revision != _revision)) return;
        state.prepend(page.rows);
        hasOlder = page.start > 0 && page.start < _start;
        _start = page.start;
      } catch (e) {
        // The page did not come; what is read stays (DESIGN-mobile §5.2).
        if (!closed && generation == _generation && identical(stateAtRequest, state) && revision == _revision) {
          olderError = e;
        }
      } finally {
        if (!closed && generation == _generation && identical(stateAtRequest, state) && revision == _revision) {
          loadingOlder = false;
          notifyListeners();
        }
      }
    }();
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
    if (agent != 'codex' || session == null || feed == null) return ModelCatalog.empty;
    final generation = _generation;
    try {
      final catalog = await feed.models(session: session.name);
      if (closed || generation != _generation || catalog.models.isEmpty) return ModelCatalog.empty;
      return ModelCatalog(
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
    final sent = await sentResult(() async {
      final session = backendSession(backend, sessionId);
      if (closed || readOnly || session == null || agent == null) return const Sent.not(NotSent.noAgent);
      final result = await backend.chatModel(
        ChatModelParams(
          session: session.name,
          agent: agent!,
          transcriptPath: _resumedRecord ? null : path,
          model: change.model,
          effort: change.effort,
          ultracode: change.ultracode,
        ),
      );
      if (!result.accepted) return Sent.not(NotSent.of(result.reason), pasted: result.pasted);
      command = result.command;
      return const Sent.ok();
    }, pastedOnError: true);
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
