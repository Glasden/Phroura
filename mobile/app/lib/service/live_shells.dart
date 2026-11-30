import 'dart:async';

import 'package:phroura_core/phroura_core.dart';

import '../state/models.dart' show AgentKind;
import '../state/sessions.dart' show sessionKeyParts;
import '../state/shell.dart';
import 'backend.dart';
import 'live_chats.dart' show backendSession;

/// The quick shells of one server. A job number is only meaningful within
/// that server's current serve connection.
class LiveShells implements ShellSource {
  LiveShells(this.backend, {required this.now}) : _status = backend.status.value {
    _events = backend.shellJobs.listen(_router.event);
    backend.status.addListener(_statusChanged);
  }

  final ShellBackend backend;
  final DateTime Function() now;
  final _router = ShellJobRouter();
  final _sessions = <String, _LiveShell>{};
  late final StreamSubscription<ShellJobEvent> _events;
  LinkStatus _status;

  @override
  QuickShell of(String sessionId) =>
      _sessions.putIfAbsent(sessionId, () => _LiveShell(backend, sessionId, router: _router, now: now));

  void _statusChanged() {
    final before = _status;
    final next = _status = backend.status.value;
    if (before.phase == LinkPhase.online &&
        (next.phase != LinkPhase.online || before.onlineSince != next.onlineSince)) {
      _router.lostConnection();
    }
  }

  void dispose() {
    backend.status.removeListener(_statusChanged);
    unawaited(_events.cancel());
    for (final shell in _sessions.values) {
      shell.dispose();
    }
    _sessions.clear();
  }
}

/// Routes the store's session keys back to the owning server and tmux ID.
class MergedShells implements ShellSource {
  MergedShells(this.parts);

  final Map<String, ShellSource?> Function() parts;
  final _none = NoShells();

  @override
  QuickShell of(String sessionId) {
    final key = sessionKeyParts(sessionId);
    final all = parts();
    final source = key.server.isEmpty ? (all.length == 1 ? all.values.single : null) : all[key.server];
    return (source ?? _none).of(key.id);
  }
}

class _LiveShell extends ShellRuns {
  _LiveShell(this.backend, this.sessionId, {required super.router, required super.now});

  final ShellBackend backend;
  final String sessionId;
  bool _disposed = false;

  @override
  bool get available => !_disposed;

  void _checkOnline() {
    if (_disposed || backend.status.value.phase != LinkPhase.online) throw const LinkFailure('shell unavailable');
  }

  String _sessionName() {
    _checkOnline();
    // Like Chat, take the tmux name from the latest snapshot by its ID.
    final name = backendSession(backend, sessionId)?.name;
    if (name == null || name.isEmpty) throw const RpcError(ShellErrors.notFound, null);
    return name;
  }

  @override
  Future<ShellRunResult> submit(String command, AgentKind agent) =>
      backend.shellRun(ShellRunParams(session: _sessionName(), agent: agent.name, command: command));

  @override
  Future<void> stop(String job) async {
    _checkOnline();
    await backend.shellCancel(ShellJobParams(job: job));
  }

  @override
  Future<ShellForwardResult> forwardJob(String job) async {
    _checkOnline();
    return backend.shellForward(ShellJobParams(job: job));
  }

  @override
  Future<ShellCompleteResult> completeText(String text, AgentKind agent) =>
      backend.shellComplete(ShellCompleteParams(session: _sessionName(), agent: agent.name, text: text));

  @override
  Future<ChatFilesResult> listFiles(String query, AgentKind agent) =>
      backend.chatFiles(ChatFilesParams(session: _sessionName(), agent: agent.name, query: query));

  @override
  void notifyListeners() {
    // ShellRuns' requests may settle after its server or the store was removed.
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
