import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/prompt.dart';
import 'backend.dart';
import 'live_chats.dart';

/// Reads once on entering waiting, then only while a panel watches it.
/// Listen to this source to update Messages cards when a read completes.
class LivePrompts extends ChangeNotifier implements PromptSource {
  LivePrompts({required this.backend, this.chats, this.pollInterval = const Duration(seconds: 1)}) {
    backend.snapshot.addListener(_snapshot);
    _snapshot();
  }
  final Backend backend;
  final LiveChats? chats;
  final Duration pollInterval;
  final _current = <String, PromptView>{};
  final _waiting = <String, String>{};
  final _pending = <String, Future<PromptView?>>{};
  final _watches = <_PromptWatch>{};
  final _plans = <String, String>{};
  final _waitPlans = <String, Future<String?>>{};
  final _planFeeds = <BackendChat>{};
  final _epochs = <String, int>{};
  final _idleChecks = <void Function()>{};
  bool _disposed = false;

  String? _identity(String id) {
    final s = backendSession(backend, id);
    final a = s == null ? null : sessionAgentPane(s)?.agent;
    if (a?.state != 'waiting') return null;
    return jsonEncode([s!.created?.toIso8601String(), a!.pid, a.kind, a.transcriptPath, a.waiting]);
  }

  void _snapshot() {
    final waiting = <String, String>{};
    for (final s in backend.snapshot.value?.sessions ?? const <TmuxSession>[]) {
      final identity = _identity(s.id);
      if (identity != null) waiting[s.id] = identity;
    }
    for (final id in _waiting.keys.toList()) {
      if (waiting[id] != _waiting[id]) {
        _waitPlans.removeWhere((key, _) => key.startsWith('$id:${_waiting[id]}:'));
        _epochs[id] = (_epochs[id] ?? 0) + 1;
        _set(id, null);
      }
    }
    final entered = waiting.keys.where((id) => waiting[id] != _waiting[id]).toList();
    _waiting
      ..clear()
      ..addAll(waiting);
    for (final id in entered) {
      unawaited(_read(id));
    }
  }

  @override
  PromptView? current(String sessionId) => _identity(sessionId) == null ? null : _current[sessionId];

  void _set(String id, PromptView? view) {
    if (_disposed) return;
    final old = _current[id];
    if (old == null && view == null) return;
    if (old != null &&
        view != null &&
        old.token == view.token &&
        old.sameScreen(view) &&
        old.planCut == view.planCut &&
        listEquals(old.next, view.next) &&
        listEquals(old.cancel, view.cancel)) {
      return;
    }
    if (view == null) {
      _current.remove(id);
    } else {
      _current[id] = view;
    }
    for (final watch in _watches.where((w) => w.sessionId == id).toList()) {
      watch.value = view;
    }
    notifyListeners();
  }

  Future<PromptView?> _read(String id) {
    if (_disposed || _identity(id) == null) return Future.value(null);
    // An old read may still be returning after /clear. Do not let it block
    // the new record's first read or replace its result.
    final identity = _identity(id)!;
    final epoch = _epochs[id] ?? 0;
    final key = '$id:$identity:$epoch';
    return _pending.putIfAbsent(
      key,
      () => _readOnce(id, identity, epoch).whenComplete(() {
        _pending.remove(key);
      }),
    );
  }

  Future<PromptView?> _readOnce(String id, String identity, int epoch) async {
    final s = backendSession(backend, id)!;
    final a = sessionAgentPane(s)!.agent!;
    try {
      final result = await backend.chatPrompt(ChatPromptParams(session: s.name, agent: a.kind, content: true));
      if (_disposed || _identity(id) != identity || (_epochs[id] ?? 0) != epoch) return current(id);
      String? plan;
      if (result.screen != null &&
          result.open &&
          result.agent?.waiting != 'question' &&
          result.agent?.waiting != 'dialog') {
        final path = a.transcriptPath;
        if (path != null && chats?.stateFor(id, path) != null) {
          plan = await _plan(id, a);
        } else {
          plan = await _waitPlans.putIfAbsent('$id:$identity:${result.screen?.token}', () => _plan(id, a));
        }
      }
      if (!_disposed && _identity(id) == identity && (_epochs[id] ?? 0) == epoch) {
        _set(id, PromptView.fromPrompt(result, plan: plan, agent: a.kind, waiting: a.waiting));
      }
    } catch (_) {
      // A transient read failure keeps the last screen, including its token.
    }
    return current(id);
  }

  Future<String?> _plan(String id, PaneAgent agent) async {
    final path = agent.transcriptPath;
    if (path == null || path.isEmpty || agent.kind != 'claude') return null;
    ChatState? state = chats?.stateFor(id, path);
    if (state == null) {
      BackendChat? feed;
      try {
        feed = backend.openChat(agent: agent.kind, path: path, maxRows: 50);
        _planFeeds.add(feed);
        final reset = await feed.updates.firstWhere((u) => u.reset).timeout(const Duration(seconds: 1));
        state = ChatState()..apply(reset);
      } catch (_) {
        return null;
      } finally {
        if (feed != null && _planFeeds.remove(feed)) {
          // A sync stream can complete firstWhere inside its event callback;
          // close after that callback unwinds.
          await Future<void>.delayed(Duration.zero);
          try {
            await feed.close();
          } catch (_) {
            /* Reading the plan still succeeded. */
          }
        }
      }
    }
    final results = {
      for (final row in state.rows)
        if (row.kind == 'toolResult') row.toolId,
    };
    for (final row in state.rows.reversed) {
      if (row.kind != 'toolUse' || row.tool != 'ExitPlanMode' || row.toolId == null || results.contains(row.toolId)) {
        continue;
      }
      final key = '$id:$path:${row.toolId}';
      final text = row.text;
      if (text != null && text.isNotEmpty) _plans[key] = text;
      return _plans[key];
    }
    return null;
  }

  @override
  PromptWatch watch(String sessionId) {
    final watch = _PromptWatch(this, sessionId);
    _watches.add(watch);
    unawaited(watch.reread());
    return watch;
  }

  @override
  Future<Sent> sendKeys(String sessionId, {required String token, required List<String> keys}) => sentResult(() async {
    final s = backendSession(backend, sessionId);
    final a = s == null ? null : sessionAgentPane(s)?.agent;
    if (_disposed || s == null || a == null) return const Sent.not(NotSent.noAgent);
    return Sent.action(
      await backend.chatKeys(ChatKeysParams(session: s.name, agent: a.kind, token: token, keys: keys)),
    );
  });

  @override
  Future<Sent> fill(String sessionId, {required String token, required String text}) async {
    if (backend.status.value.phase != LinkPhase.online) return const Sent.not(NotSent.offline);
    final s = backendSession(backend, sessionId);
    final a = s == null ? null : sessionAgentPane(s)?.agent;
    if (_disposed || s == null || a == null) return const Sent.not(NotSent.noAgent);
    try {
      return Sent.fill(
        await backend.chatFill(ChatFillParams(session: s.name, agent: a.kind, token: token, text: text)),
      );
    } on RpcError catch (e) {
      // An older helper has no chat.fill: answer in words the old way.
      final missing = e.code == -32601 || e.reason == 'method_not_found';
      return Sent.not(missing ? NotSent.noInput : NotSent.other);
    } on LinkFailure catch (e) {
      // No reply in time: the words may sit in the box's input, unsent.
      if (e.reason == 'request timed out') return const Sent.not(NotSent.unconfirmed, pasted: true);
      return Sent.not(e.reason == 'service unavailable' ? NotSent.other : NotSent.offline);
    } catch (_) {
      return const Sent.not(NotSent.other);
    }
  }

  @override
  Future<WordsSent> answerInWords(
    String sessionId, {
    required String token,
    required List<String> cancel,
    required String text,
  }) async {
    final original = backendSession(backend, sessionId);
    final agent = original == null ? null : sessionAgentPane(original)?.agent;
    // No key closes this box: nothing to press.
    if (cancel.isEmpty) return const WordsSent(closing: NotSent.other);
    final closing = await sendKeys(sessionId, token: token, keys: cancel);
    if (!closing.sent) return WordsSent(closing: closing.reason);
    if (original == null || agent == null) return const WordsSent(sending: NotSent.noAgent);
    final idle = Completer<NotSent?>();
    void check() {
      if (idle.isCompleted) return;
      final s = backendSession(backend, sessionId);
      final a = s == null ? null : sessionAgentPane(s)?.agent;
      if (backend.status.value.phase != LinkPhase.online) {
        idle.complete(NotSent.offline);
      } else if (_disposed || s == null || a == null) {
        idle.complete(NotSent.noAgent);
      } else if (s.created != original.created ||
          a.kind != agent.kind ||
          a.pid != agent.pid ||
          a.transcriptPath != agent.transcriptPath) {
        idle.complete(NotSent.conversation);
      } else if (a.state == 'idle') {
        idle.complete(null);
      }
    }

    _idleChecks.add(check);
    backend.snapshot.addListener(check);
    backend.status.addListener(check);
    final timer = Timer(const Duration(seconds: 30), () {
      if (!idle.isCompleted) idle.complete(NotSent.waiting);
    });
    check();
    final reason = await idle.future;
    timer.cancel();
    _idleChecks.remove(check);
    backend.snapshot.removeListener(check);
    backend.status.removeListener(check);
    if (reason != null) return WordsSent(sending: reason);
    final result = await sentResult(
      () async => Sent.send(
        await backend.chatSend(
          ChatSendParams(
            session: backendSession(backend, sessionId)!.name,
            agent: agent.kind,
            transcriptPath: agent.transcriptPath,
            text: text,
          ),
        ),
      ),
      pastedOnError: true,
    );
    return WordsSent(sending: result.reason, pasted: result.pasted);
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    for (final check in _idleChecks.toList()) {
      check();
    }
    backend.snapshot.removeListener(_snapshot);
    for (final watch in _watches.toList()) {
      watch.close();
    }
    for (final feed in _planFeeds.toList()) {
      unawaited(feed.close());
    }
    _planFeeds.clear();
    super.dispose();
  }
}

class _PromptWatch extends ValueNotifier<PromptView?> implements PromptWatch {
  _PromptWatch(this.owner, this.sessionId) : super(owner.current(sessionId)) {
    _timer = Timer.periodic(owner.pollInterval, (_) => unawaited(reread()));
  }
  final LivePrompts owner;
  final String sessionId;
  late final Timer _timer;
  bool _closed = false;

  @override
  Future<PromptView?> reread({String? after}) async {
    if (_closed) return value;
    if (after == null) return owner._read(sessionId);
    final done = Completer<PromptView?>();
    var expired = false;
    final timer = Timer(const Duration(milliseconds: 1500), () {
      expired = true;
      if (!done.isCompleted) done.complete(value);
    });
    () async {
      var view = await owner._read(sessionId);
      while (!_closed && !expired && view?.token == after) {
        await Future<void>.delayed(const Duration(milliseconds: 100));
        if (_closed || expired) break;
        view = await owner._read(sessionId);
      }
      if (!done.isCompleted) done.complete(_closed ? value : view);
    }();
    try {
      return await done.future;
    } finally {
      timer.cancel();
    }
  }

  @override
  void close() {
    if (_closed) return;
    _closed = true;
    _timer.cancel();
    owner._watches.remove(this);
    dispose();
  }
}
