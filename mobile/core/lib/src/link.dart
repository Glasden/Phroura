import 'dart:async';
import 'dart:convert';
import 'dart:math';
import 'dart:typed_data';

import 'completions.dart';
import 'events.dart';
import 'launch.dart';
import 'models.dart';
import 'records.dart';
import 'rpc.dart';
import 'shell.dart';
import 'spawns.dart';
import 'turns.dart';
import 'transport.dart';
import 'upload.dart';

// Search replies are deferred. sessions.search also has a candidate discovery step.
const _searchTimeout = Duration(seconds: 20);

final _openCodeSessionID = RegExp(r'^ses_[A-Za-z0-9._-]{1,124}$');
final _invalidTmuxTarget = RegExp(r'[.:\p{Cc}\p{Cf}\p{Cs}\uFFFD]', unicode: true);

enum LinkPhase { stopped, connecting, online, retrying, failed }

enum SpawnsListening { idle, listening, replaced, failed, unsupported }

class LinkStatus {
  const LinkStatus({
    required this.phase,
    this.attempt = 0,
    this.nextRetryAt,
    this.reason,
    this.permanent = false,
    this.hostKey,
    this.hello,
    this.onlineSince,
    this.helperProtocol,
  });
  final LinkPhase phase;
  final int attempt;
  final int? helperProtocol;
  final DateTime? nextRetryAt, onlineSince;
  final String? reason, hostKey;
  final bool permanent;
  final JsonMap? hello;
  factory LinkStatus.fromJson(JsonMap j) => LinkStatus(
    phase: LinkPhase.values.byName(j['phase'] as String),
    helperProtocol: j['helperProtocol'] as int?,
    attempt: j['attempt'] as int? ?? 0,
    nextRetryAt: jsonTime(j['nextRetryAt']),
    onlineSince: jsonTime(j['onlineSince']),
    reason: j['reason'] as String?,
    permanent: j['permanent'] == true,
    hostKey: j['hostKey'] as String?,
    hello: optionalMap(j['hello']),
  );
  JsonMap toJson() => {
    'phase': phase.name,
    if (helperProtocol != null) 'helperProtocol': helperProtocol,
    'attempt': attempt,
    'nextRetryAt': nextRetryAt?.toUtc().toIso8601String(),
    'reason': reason,
    'permanent': permanent,
    'hostKey': hostKey,
    'hello': hello,
    'onlineSince': onlineSince?.toUtc().toIso8601String(),
  };
}

class Link {
  Link({required this.target, required this.log, this.options = const LinkOptions(), ServeConnector? connector})
    : _connector = connector ?? SshServeConnector() {
    if (options.connectTimeout <= Duration.zero ||
        options.requestTimeout <= Duration.zero ||
        options.heartbeatInterval <= Duration.zero ||
        options.heartbeatTimeout <= Duration.zero ||
        options.backoffMin <= Duration.zero ||
        options.backoffMax < options.backoffMin ||
        options.tmuxIntervalMs < 500 ||
        options.tmuxIntervalMs > 10000) {
      throw ArgumentError('invalid link options');
    }
  }
  final SshTarget target;
  final EventSink log;
  final LinkOptions options;
  final ServeConnector _connector;
  LinkStatus _status = const LinkStatus(phase: LinkPhase.stopped);
  LinkStatus get status => _status;
  final _statuses = StreamController<LinkStatus>.broadcast();
  Stream<LinkStatus> get statuses => _statuses.stream;
  TmuxSnapshot? _snapshot;
  TmuxSnapshot? get snapshot => _snapshot;
  final _snapshots = StreamController<TmuxSnapshot>.broadcast();
  Stream<TmuxSnapshot> get snapshots => _snapshots.stream;
  Map<String, PaneTurns> _turns = const {};
  Map<String, PaneTurns> get turns => _turns;
  final _turnsChanges = StreamController<Map<String, PaneTurns>>.broadcast();
  Stream<Map<String, PaneTurns>> get turnsChanges => _turnsChanges.stream;
  bool _turnSteps = false;
  _TurnsSubscription? _turnSubscription;
  SpawnsAcceptParams? _spawnDesired;
  int _spawnRevision = 0;
  _SpawnConnection? _spawnConnection;
  SpawnsListening _spawnsListening = SpawnsListening.idle;
  SpawnsListening get spawnsListening => _spawnsListening;
  final _spawnListeningChanges = StreamController<SpawnsListening>.broadcast();
  Stream<SpawnsListening> get spawnsListeningChanges => _spawnListeningChanges.stream;
  final _pendingSpawns = <String, SpawnsPendingParams>{};
  final _spawnsPending = StreamController<SpawnsPendingParams>.broadcast(sync: true);
  Stream<SpawnsPendingParams> get spawnsPending => _spawnsPending.stream;
  final _spawnsEnded = StreamController<SpawnsEndedParams>.broadcast(sync: true);

  /// Card endings, including local ones: `cancelled` on stop, `lost` when
  /// the link drops, `missing` when an answer finds the card gone.
  Stream<SpawnsEndedParams> get spawnsEnded => _spawnsEnded.stream;
  final _spawnsState = StreamController<SpawnsStateParams>.broadcast(sync: true);
  Stream<SpawnsStateParams> get spawnsState => _spawnsState.stream;
  final _events = StreamController<AgentEvent>.broadcast();
  Stream<AgentEvent> get agentEvents => _events.stream;
  final _shellJobs = StreamController<ShellJobEvent>.broadcast();

  /// Ordered events from the current serve, without replay. Listen before
  /// calling [shellRun] and retain early events until the result identifies
  /// the job. Job IDs can be reused after reconnecting.
  Stream<ShellJobEvent> get shellJobs => _shellJobs.stream;
  final _feeds = <String, ChatFeed>{};
  final _random = Random.secure();
  Future<void>? _task;
  bool _running = false, _disposed = false, _offline = false;
  Completer<void> _halt = Completer<void>();
  Completer<void>? _wake;
  RpcPeer? _rpc;
  ServeTransport? _transport;
  Timer? _heartbeatTimer;
  Future<void>? _probe;
  int _generation = 0;

  Upload upload({required String localPath, required String name, required String day}) {
    final transport = _transport, rpc = _rpc;
    return SftpUpload(
      localPath: localPath,
      name: name,
      day: day,
      home: status.hello?['home'] as String?,
      sftp: () {
        if (status.phase != LinkPhase.online || transport == null || rpc == null || !identical(transport, _transport)) {
          throw const LinkFailure('connection lost');
        }
        return transport.uploadSftp();
      },
      disconnected: rpc == null || status.phase != LinkPhase.online
          ? Future.value(const LinkFailure('connection lost'))
          : Future.any([rpc.done, _halt.future.then((_) => const LinkFailure('connection lost'))]),
      log: _log,
      timeout: options.requestTimeout,
    );
  }

  Future<void> removeUpload(String remotePath) async {
    // Shape validation must not need an SSH request.
    final home = status.hello?['home'] as String?;
    if (!RegExp(r'^/(?:[^/]+/)*\.phroura/uploads/[0-9]{8}/[^/]+$').hasMatch(remotePath) ||
        remotePath.split('/').any((p) => p == '.' || p == '..') ||
        !validUploadName(remotePath.split('/').last) ||
        RegExp(r'[\x00-\x1f\x7f-\x9f]').hasMatch(remotePath) ||
        (home != null && !remotePath.startsWith('${home == '/' ? '' : home}/.phroura/uploads/'))) {
      throw ArgumentError('invalid upload path');
    }
    final transport = _transport;
    if (status.phase != LinkPhase.online || transport == null) throw const LinkFailure('connection lost');
    try {
      await removeUploadedFile(await transport.uploadSftp(), home, remotePath).timeout(options.requestTimeout);
      _log('upload.remove', {'result': 'done'});
    } on ArgumentError {
      rethrow;
    } catch (_) {
      _log('upload.remove', {'result': 'failed'});
      throw const LinkFailure('upload removal failed');
    }
  }

  void _log(String kind, [JsonMap data = const {}]) {
    try {
      log.add(kind, data);
    } catch (_) {
      /* Sink contract, defensive guard. */
    }
  }

  void _set(LinkStatus status) {
    _status = status;
    _statuses.add(status);
  }

  /// Completes at stop or permanent failure, not at the first online status.
  /// Observe statuses (or status) for readiness. Safe to call repeatedly.
  Future<void> start() {
    if (_disposed) throw StateError('link disposed');
    if (_task != null) return _task!;
    _running = true;
    _halt = Completer<void>();
    _snapshot = null;
    _offline = false;
    final generation = ++_generation;
    return _task = _loop(generation).whenComplete(() {
      _task = null;
      _running = false;
    });
  }

  Future<void> _loop(int generation) async {
    int attempt = 0;
    Duration backoff = options.backoffMin;
    while (_running && generation == _generation) {
      final started = Stopwatch()..start();
      RpcPeer? rpc;
      String? hostKey;
      int? helperProtocol;
      LinkFailure failure;
      DateTime? onlineSince;
      _set(LinkStatus(phase: LinkPhase.connecting, attempt: ++attempt));
      _log('connect.start', {'attempt': attempt});
      try {
        final connecting = _connector.connect(target, options);
        // A fake/custom connector may not honor cancellation. Late transports
        // are closed, and can never publish state into a subsequent run.
        connecting.then((t) {
          if (!_running || generation != _generation) unawaited(t.close());
        }, onError: (Object _) {});
        final transport = await Future.any<ServeTransport>([
          connecting,
          _halt.future.then((_) => throw const LinkFailure('stopped')),
        ]);
        _transport = transport;
        hostKey = transport.hostKey;
        bool baselineApplied = false;
        final pendingTmux = <TmuxSnapshot>[];
        rpc = RpcPeer(transport, (method, params) {
          // A response and its following notification can share one SSH chunk.
          // Apply the baseline before those newer snapshots, even though the
          // awaiting call resumes in a later microtask.
          if (method == 'tmux.changed' && !baselineApplied) {
            pendingTmux.add(TmuxSnapshot.fromJson(params));
          } else {
            _notify(method, params);
          }
        }, options.requestTimeout);
        _rpc = rpc;
        final turnSubscription = _TurnsSubscription(rpc);
        _turnSubscription = turnSubscription;
        final hello = await rpc.call('hello', {'protocol': 1, 'terminal': options.terminal});
        helperProtocol = hello['protocol'] is int ? hello['protocol'] as int : null;
        if (hello['protocol'] != 1) throw const LinkFailure('protocol mismatch', permanent: true);
        final helloMs = started.elapsedMilliseconds;
        final initial = await rpc.call('tmux.subscribe', {'intervalMs': options.tmuxIntervalMs});
        _acceptSnapshot(TmuxSnapshot.fromJson(initial));
        baselineApplied = true;
        for (final next in pendingTmux) {
          _acceptSnapshot(next);
        }
        pendingTmux.clear();
        await _subscribeTurns(turnSubscription);
        // Include feeds opened while an earlier subscription is awaiting RPC.
        while (true) {
          final pending = _feeds.values.where((f) => !f._closed && !identical(f._subscribed, rpc)).toList();
          if (pending.isEmpty) break;
          for (final feed in pending) {
            try {
              await feed._subscribe(rpc);
            } on RpcError catch (error, stack) {
              // An invalid/unsupported transcript must not reconnect SSH.
              feed._subscribed = rpc;
              if (!feed._closed) feed._updates.addError(error, stack);
            }
          }
        }
        if (!_running) throw const LinkFailure('stopped');
        onlineSince = DateTime.now().toUtc();
        final spawnConnection = _spawnConnection = _SpawnConnection(rpc);
        _set(LinkStatus(phase: LinkPhase.online, hostKey: hostKey, hello: hello, onlineSince: onlineSince));
        unawaited(_syncSpawns(spawnConnection));
        _log('connect.ok', {'ms': helloMs});
        attempt = 0;
        backoff = options.backoffMin;
        final active = rpc;
        _heartbeatTimer = Timer.periodic(options.heartbeatInterval, (_) {
          _heartbeat(active);
        });
        failure = await Future.any<LinkFailure>([rpc.done, _halt.future.then((_) => const LinkFailure('stopped'))]);
      } catch (error) {
        if (error is LinkFailure) {
          failure = error;
        } else if (error is RpcError && (error.code == 1002 || error.reason == 'protocol_mismatch')) {
          helperProtocol = error.data?['expected'] is int ? error.data!['expected'] as int : null;
          failure = const LinkFailure('protocol mismatch', permanent: true);
        } else if (error is TimeoutException) {
          failure = const LinkFailure('request timed out');
        } else {
          failure = const LinkFailure('protocol error');
        }
      }
      _heartbeatTimer?.cancel();
      _heartbeatTimer = null;
      _probe = null;
      if (identical(_rpc, rpc)) {
        _spawnConnection = null;
        _endSpawns('lost');
        _setSpawnsListening(SpawnsListening.idle);
        _transport = null;
        _rpc = null;
        _turnSubscription = null;
      }
      if (rpc != null) {
        await rpc.close();
      }
      if (!_running) break;
      if (onlineSince != null) {
        _offline = true;
        final now = DateTime.now().toUtc();
        final lastRead = rpc?.lastReadAt;
        // What tells a helper that ended from a connection that was cut, and
        // a path that had gone quiet from one closed mid-conversation.
        _log('link.down', {
          'reason': failure.reason,
          'onlineSeconds': now.difference(onlineSince).inMilliseconds / 1000,
          'exitCode': ?failure.exitCode,
          'ending': ?(failure.ending ?? rpc?.transport.ending),
          if (lastRead != null) 'quietMs': now.difference(lastRead).inMilliseconds,
        });
      } else {
        _log('connect.fail', {'reason': failure.reason, 'permanent': failure.permanent});
      }
      if (_snapshot != null) _offline = true;
      hostKey ??= failure.hostKey;
      if (failure.permanent) {
        _set(
          LinkStatus(
            phase: LinkPhase.failed,
            attempt: attempt,
            reason: failure.reason,
            permanent: true,
            hostKey: hostKey,
            helperProtocol: helperProtocol,
          ),
        );
        break;
      }
      _wake = Completer<void>();
      _set(
        LinkStatus(
          phase: LinkPhase.retrying,
          attempt: attempt,
          nextRetryAt: DateTime.now().toUtc().add(backoff),
          reason: failure.reason,
          hostKey: hostKey,
        ),
      );
      _log('retry.wait', {'seconds': backoff.inMilliseconds / 1000});
      final timer = Timer(backoff, () {
        if (!_wake!.isCompleted) _wake!.complete();
      });
      await Future.any([_wake!.future, _halt.future]);
      timer.cancel();
      _wake = null;
      backoff = Duration(microseconds: min(backoff.inMicroseconds * 2, options.backoffMax.inMicroseconds));
    }
  }

  void _notify(String method, JsonMap params) {
    final spawn = _spawnConnection;
    if (spawn != null && spawn.attempted) {
      switch (method) {
        case 'spawns.pending':
          if (_spawnDesired == null || spawn.unsupported || spawn.replaced || spawn.stopRequested) return;
          final card = SpawnsPendingParams.fromJson(params);
          if (_pendingSpawns.containsKey(card.requestId)) return;
          _pendingSpawns[card.requestId] = card;
          _spawnsPending.add(card);
        case 'spawns.ended':
          final end = SpawnsEndedParams.fromJson(params);
          if (_pendingSpawns.remove(end.requestId) != null) _spawnsEnded.add(end);
        case 'spawns.state':
          final state = SpawnsStateParams.fromJson(params);
          spawn.stateNotices++;
          spawn.replaced = state.reason == 'replaced';
          if (_spawnDesired != null && !spawn.unsupported) {
            _setSpawnsListening(
              state.listening
                  ? SpawnsListening.listening
                  : spawn.replaced
                  ? SpawnsListening.replaced
                  : SpawnsListening.failed,
            );
          }
          _spawnsState.add(state);
      }
    }
    if (method == 'tmux.changed') _acceptSnapshot(TmuxSnapshot.fromJson(params));
    if (method == 'shell.job') _shellJobs.add(ShellJobEvent.fromJson(params));
    if (method == 'turns.changed') {
      final subscription = _turnSubscription;
      if (subscription != null && !subscription.disabled) {
        final update = TurnsUpdate.fromJson(params);
        if (!subscription.baselineApplied) {
          subscription.pending.add(update);
        } else {
          _acceptTurns(update);
        }
      }
    }
    if (method == 'chat.rows') {
      final feed = _feeds[params['subscriptionId']];
      if (feed == null || feed._closed) return;
      final update = ChatUpdate.fromJson(params, agent: feed.agent);
      feed._accept(update);
      _log('chat.rows', {
        'subscriptionId': update.subscriptionId,
        'rows': update.rows.length,
        'start': update.start,
        'end': update.end,
      });
    }
  }

  /// Set the complete place list now and on each future connection.
  /// Observe [spawnsListeningChanges] for the result.
  void spawnsAccept(SpawnsAcceptParams params) {
    if (_disposed) throw StateError('link disposed');
    _spawnDesired = SpawnsAcceptParams(places: List.of(params.places));
    _spawnRevision++;
    final spawn = _spawnConnection;
    if (spawn != null) {
      if (spawn.unsupported) {
        _setSpawnsListening(SpawnsListening.unsupported);
      } else {
        unawaited(_syncSpawns(spawn));
      }
    }
  }

  /// Turn off stand-in on this and subsequent connections.
  void spawnsStop() {
    if (_disposed) throw StateError('link disposed');
    if (_spawnDesired == null) return;
    _spawnDesired = null;
    _spawnRevision++;
    _endSpawns('cancelled');
    _setSpawnsListening(SpawnsListening.idle);
    final spawn = _spawnConnection;
    if (spawn != null) {
      spawn.stopRequested = spawn.attempted;
      spawn.replaced = false;
      unawaited(_syncSpawns(spawn));
    }
  }

  bool _currentSpawns(_SpawnConnection spawn) => _running && identical(_spawnConnection, spawn);

  Future<void> _syncSpawns(_SpawnConnection spawn) async {
    if (spawn.syncing || spawn.unsupported) return;
    spawn.syncing = true;
    try {
      while (_currentSpawns(spawn) && !spawn.unsupported && (spawn.stopRequested || spawn.revision != _spawnRevision)) {
        if (spawn.stopRequested) {
          spawn.stopRequested = false;
          spawn.attempted = false;
          try {
            await spawn.rpc.call('spawns.stop');
            spawn.replaced = false;
          } catch (_) {
            // If the listener did not stop, closing its serve still stops it.
            spawn.rpc.fail(const LinkFailure('spawn stop failed'));
            return;
          }
          continue;
        }
        final desired = _spawnDesired;
        final revision = spawn.revision = _spawnRevision;
        final stateNotices = spawn.stateNotices;
        if (desired == null || spawn.replaced) continue;
        final wasListening = _spawnsListening == SpawnsListening.listening;
        try {
          spawn.attempted = true;
          final result = SpawnsAcceptResult.fromJson(await spawn.rpc.call('spawns.accept', desired.toJson()));
          if (_currentSpawns(spawn) && revision == _spawnRevision && stateNotices == spawn.stateNotices) {
            _setSpawnsListening(result.listening ? SpawnsListening.listening : SpawnsListening.failed);
          }
        } catch (error) {
          if (!_currentSpawns(spawn)) return;
          spawn.unsupported =
              error is RpcError &&
              (error.code == -32601 ||
                  error.code == 4001 ||
                  error.reason == 'method_not_found' ||
                  error.reason == 'unsupported');
          if (_spawnDesired != null && (spawn.unsupported || stateNotices == spawn.stateNotices)) {
            _setSpawnsListening(spawn.unsupported ? SpawnsListening.unsupported : SpawnsListening.failed);
          }
          if (wasListening &&
              error is! LinkFailure &&
              !spawn.unsupported &&
              stateNotices == spawn.stateNotices &&
              revision == _spawnRevision) {
            // A failed settings update may leave the old places active.
            spawn.stopRequested = true;
            _endSpawns('cancelled');
          }
        }
      }
    } finally {
      spawn.syncing = false;
    }
  }

  void _setSpawnsListening(SpawnsListening state) {
    if (_spawnsListening == state) return;
    _spawnsListening = state;
    _spawnListeningChanges.add(state);
  }

  void _endSpawns(String reason) {
    final requests = _pendingSpawns.keys.toList();
    _pendingSpawns.clear();
    for (final id in requests) {
      _spawnsEnded.add(SpawnsEndedParams(requestId: id, reason: reason));
    }
  }

  /// Answer on the active connection. Pass the original [card] to reject a
  /// stale UI reference even if the same request ID was offered again.
  Future<SpawnsAnswerResult> spawnsAnswer(SpawnsAnswerParams params, {SpawnsPendingParams? card}) async {
    final connection = _spawnConnection;
    if (connection == null || !_currentSpawns(connection)) throw const LinkFailure('spawn unavailable');
    final pending = _pendingSpawns[params.requestId];
    if (pending == null || card != null && !identical(pending, card)) {
      throw const RpcError(3001, 'not_found');
    }
    try {
      return SpawnsAnswerResult.fromJson(await connection.rpc.call('spawns.answer', params.toJson()));
    } on RpcError catch (error) {
      if (_currentSpawns(connection) &&
          (error.code == 3001 || error.reason == 'not_found') &&
          identical(_pendingSpawns[params.requestId], pending)) {
        _pendingSpawns.remove(params.requestId);
        _spawnsEnded.add(SpawnsEndedParams(requestId: params.requestId, reason: 'missing'));
      }
      rethrow;
    }
  }

  /// Change summary detail now, or at the next connection while offline.
  void setTurnSteps(bool on) {
    if (_disposed) throw StateError('link disposed');
    if (_turnSteps == on) return;
    _turnSteps = on;
    final subscription = _turnSubscription;
    if (subscription != null && subscription.started) {
      unawaited(_subscribeTurns(subscription));
    }
  }

  Future<void> _subscribeTurns(_TurnsSubscription subscription) {
    if (subscription.disabled) return Future.value();
    subscription.started = true;
    return subscription.task ??= _runTurnsSubscription(subscription).whenComplete(() => subscription.task = null);
  }

  Future<void> _runTurnsSubscription(_TurnsSubscription subscription) async {
    bool requestedSteps;
    do {
      requestedSteps = _turnSteps;
      subscription.baselineApplied = false;
      try {
        final result = await subscription.rpc.call(
          'turns.subscribe',
          {'steps': requestedSteps},
          null,
          // Notifications before this response belong to the old baseline.
          // Keep only notifications that follow it, even within one SSH chunk.
          subscription.pending.clear,
        );
        if (!identical(_turnSubscription, subscription) || !_running) return;
        _acceptTurns(TurnsUpdate.fromJson(result), replace: true);
        subscription.baselineApplied = true;
        for (final update in subscription.pending) {
          _acceptTurns(update);
        }
        subscription.pending.clear();
      } catch (error) {
        if (!identical(_turnSubscription, subscription) || !_running) return;
        subscription.pending.clear();
        subscription.baselineApplied = true;
        subscription.disabled = error is RpcError && (error.code == -32601 || error.reason == 'unsupported');
        if (subscription.disabled) _acceptTurns(const TurnsUpdate(), replace: true);
        // Never log server text, paths, pane IDs or summary contents.
        _log('turns.subscribe.fail', {'unsupported': subscription.disabled, if (error is RpcError) 'code': error.code});
        return;
      }
    } while (_turnSteps != requestedSteps && identical(_turnSubscription, subscription) && _running);
  }

  void _acceptTurns(TurnsUpdate update, {bool replace = false}) {
    final next = <String, PaneTurns>{if (!replace) ..._turns};
    // A pane can be gone and replaced in the same event when its path changes.
    for (final pane in update.gone) {
      next.remove(pane);
    }
    for (final pane in update.panes) {
      next[pane.pane] = pane;
    }
    _turns = Map.unmodifiable(next);
    _turnsChanges.add(_turns);
  }

  void _acceptSnapshot(TmuxSnapshot next) {
    for (final event in diffAgentStates(_snapshot, next, whileOffline: _offline)) {
      _events.add(event);
      _log('agent.event', {'eventKind': event.kind.name, 'agent': event.agent, 'whileOffline': event.whileOffline});
    }
    _snapshot = next;
    _offline = false;
    _snapshots.add(next);
    final counts = <String, int>{'running': 0, 'waiting': 0, 'idle': 0, 'unknown': 0};
    for (final s in next.sessions) {
      for (final w in s.windows) {
        for (final p in w.panes) {
          if (p.agent == null) continue;
          final state = counts.containsKey(p.agent!.state) ? p.agent!.state! : 'unknown';
          counts[state] = counts[state]! + 1;
        }
      }
    }
    _log('snapshot', {'sessions': next.sessions.length, 'states': counts});
  }

  // A deliberately unknown, side-effect-free RPC must yield -32601. This
  // exercises framing/exec/serve, unlike an SSH transport-only keepalive.
  void _heartbeat(RpcPeer rpc) {
    if (_probe != null || !identical(_rpc, rpc) || status.phase != LinkPhase.online) return;
    _probe = () async {
      final watch = Stopwatch()..start();
      try {
        try {
          await rpc.call('mobile.heartbeat', const {}, options.heartbeatTimeout);
          throw const LinkFailure('protocol error');
        } on RpcError catch (error) {
          if (error.code != -32601) throw const LinkFailure('protocol error');
        }
        if (identical(_rpc, rpc)) _log('heartbeat', {'ms': watch.elapsedMilliseconds});
      } catch (error) {
        if (!identical(_rpc, rpc)) return;
        if (error is TimeoutException) {
          _log('heartbeat.timeout');
          rpc.fail(const LinkFailure('heartbeat timed out'));
        } else {
          rpc.fail(error is LinkFailure ? error : const LinkFailure('connection lost'));
        }
      } finally {
        if (identical(_rpc, rpc)) _probe = null;
      }
    }();
  }

  void poke() {
    if (_wake != null && !_wake!.isCompleted) _wake!.complete();
    final rpc = _rpc;
    if (rpc != null) _heartbeat(rpc);
  }

  void retryNow() {
    if (status.phase == LinkPhase.failed || status.phase == LinkPhase.stopped) {
      unawaited(start());
    } else {
      poke();
    }
  }

  Future<void> stop() async {
    _running = false;
    if (!_halt.isCompleted) _halt.complete();
    _connector.cancelPending();
    _rpc?.fail(const LinkFailure('stopped'));
    await _task;
    _set(const LinkStatus(phase: LinkPhase.stopped));
  }

  /// Terminal shutdown only. stop() alone permits restarting and keeps feeds.
  Future<void> dispose() async {
    await stop();
    _disposed = true;
    for (final feed in _feeds.values.toList()) {
      await feed.close();
    }
    await _statuses.close();
    await _snapshots.close();
    await _events.close();
    await _shellJobs.close();
    await _turnsChanges.close();
    await _spawnListeningChanges.close();
    await _spawnsPending.close();
    await _spawnsEnded.close();
    await _spawnsState.close();
  }

  /// Read the current prompt; set content to obtain its screen and form.
  Future<ChatPromptResult> chatPrompt(ChatPromptParams params) async =>
      ChatPromptResult.fromJson(await _chatCall('chat.prompt', params.toJson()));

  Future<ChatReadyResult> chatReady(ChatReadyParams params) async =>
      ChatReadyResult.fromJson(await _chatCall('chat.ready', params.toJson()));

  /// The server owns text normalization, checks, pasting, and submission.
  /// On any error or timeout, assume some content may already have been pasted.
  /// Actions are never replayed after reconnection.
  Future<ChatSendResult> chatSend(ChatSendParams params) async {
    final images = params.agent == 'claude'
        ? params.attachments.where((p) => RegExp(r'\.(png|jpe?g|gif|webp)$', caseSensitive: false).hasMatch(p)).length
        : 0;
    return ChatSendResult.fromJson(
      await _chatCall('chat.send', params.toJson(), options.requestTimeout + Duration(seconds: 20 * images)),
    );
  }

  /// Model changes are submitted once, just like chat.send; never replay them.
  Future<ChatModelResult> chatModel(ChatModelParams params) async {
    if (!params.valid) throw ArgumentError('Invalid chat model selection');
    return ChatModelResult.fromJson(await _chatCall('chat.model', params.toJson()), agent: params.agent);
  }

  Future<ChatModelsResult> chatModels(ChatModelsParams params) async {
    if (params.agent == 'agy' && !params.validAgy) throw ArgumentError('Invalid chat model target');
    return ChatModelsResult.fromJson(await _chatCall('chat.models', params.toJson()), agent: params.agent);
  }

  Future<ChatActionResult> chatInterrupt(ChatInterruptParams params) async =>
      ChatActionResult.fromJson(await _chatCall('chat.interrupt', params.toJson()));

  /// Operates on the TUI's queue once; never replay after a reconnect.
  Future<ChatActionResult> chatSendNow(ChatSendNowParams params) async =>
      ChatActionResult.fromJson(await _chatCall('chat.sendNow', params.toJson()));

  /// Codex can wait one second for each of up to 32 queued messages.
  Future<ChatWithdrawResult> chatWithdraw(ChatWithdrawParams params) async => ChatWithdrawResult.fromJson(
    await _chatCall('chat.withdraw', params.toJson(), options.requestTimeout + const Duration(seconds: 32)),
  );

  /// A changed prompt requires reading and user confirmation again; never retry it automatically.
  Future<ChatActionResult> chatKeys(ChatKeysParams params) async =>
      ChatActionResult.fromJson(await _chatCall('chat.keys', params.toJson()));

  /// Fill a prompt's own input once, with no replay on reconnect.
  Future<ChatSendResult> chatFill(ChatFillParams params) async =>
      ChatSendResult.fromJson(await _chatCall('chat.fill', params.toJson()));

  Future<ChatFilesResult> chatFiles(ChatFilesParams params) async =>
      ChatFilesResult.fromJson(await _chatCall('chat.files', params.toJson()));

  /// Submit once, following a user action. Await the final event on [shellJobs].
  Future<ShellRunResult> shellRun(ShellRunParams params) async =>
      ShellRunResult.fromJson(await _chatCall('shell.run', params.toJson()));

  /// Request cancellation. The final job state still comes from [shellJobs].
  Future<void> shellCancel(ShellJobParams params) async {
    await _chatCall('shell.cancel', params.toJson());
  }

  Future<ShellCompleteResult> shellComplete(ShellCompleteParams params) async =>
      ShellCompleteResult.fromJson(await _chatCall('shell.complete', params.toJson()));

  /// Prepare draft text following a user action.
  Future<ShellForwardResult> shellForward(ShellJobParams params) async =>
      ShellForwardResult.fromJson(await _chatCall('shell.forward', params.toJson()));

  Future<List<SessionRecord>> sessionsList(SessionsListParams params) async =>
      jsonList((await _chatCall('sessions.list', params.toJson()))['sessions'], SessionRecord.fromJson);

  Future<SessionsSearchResult> sessionsSearch(SessionsSearchParams params) async =>
      SessionsSearchResult.fromJson(await _chatCall('sessions.search', params.toJson(), _searchTimeout));

  Future<LaunchGetResult> launchGet() async => LaunchGetResult.fromJson(await _chatCall('launch.get', const {}));

  /// Create once, without replay after reconnecting. Observe snapshots for agent startup.
  Future<LaunchStartResult> launchStart(LaunchStartParams params) async =>
      LaunchStartResult.fromJson(await _chatCall('launch.start', params.toJson()));

  /// Close only the snapshot identity; a stale identity raises RpcError(not_found).
  Future<void> tmuxKillSession(TmuxKillSessionParams params) async {
    if (params.id.isEmpty) throw ArgumentError('session identity is required');
    await _chatCall('tmux.killSession', params.toJson());
  }

  /// Fetch all chunks on the same connection. Missing or changed images return null.
  Future<ChatImage?> chatImage(ChatImageParams params) async {
    final rpc = _rpc;
    if (_disposed || status.phase != LinkPhase.online || rpc == null) {
      throw const LinkFailure('chat unavailable');
    }
    final bytes = BytesBuilder(copy: false);
    String? mediaType;
    int? size;
    var from = 0;
    try {
      while (true) {
        if (!identical(_rpc, rpc) || status.phase != LinkPhase.online) {
          throw const LinkFailure('chat unavailable');
        }
        final chunk = await rpc.call('chat.image', params.toJson(from: from));
        final chunkSize = chunk['size'];
        final chunkType = chunk['mediaType'];
        final data = chunk['data'];
        if (chunkSize is! int ||
            chunkSize <= 0 ||
            chunkSize > 20 * 1024 * 1024 ||
            chunkType is! String ||
            !const ['image/png', 'image/jpeg', 'image/gif', 'image/webp'].contains(chunkType) ||
            chunk['from'] != from ||
            data is! String ||
            (size != null && (size != chunkSize || mediaType != chunkType)))
          return null;
        size = chunkSize;
        mediaType = chunkType;
        // The wire format is standard padded base64, not URL-safe/unpadded.
        if (data.length > 699052 ||
            !RegExp(r'^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$').hasMatch(data)) {
          return null;
        }
        final part = base64.decode(data);
        if (part.isEmpty || part.length > 524288 || from + part.length > size) return null;
        bytes.add(part);
        from += part.length;
        if (from == size) return ChatImage(mediaType: mediaType, bytes: bytes.takeBytes());
      }
    } on RpcError catch (error) {
      if (const ['not_found', 'unsupported', 'too_large'].contains(error.reason)) return null;
      rethrow;
    } on FormatException {
      return null;
    }
  }

  Future<JsonMap> _chatCall(String method, JsonMap params, [Duration? deadline]) {
    final rpc = _rpc;
    if (_disposed || status.phase != LinkPhase.online || rpc == null) {
      throw const LinkFailure('chat unavailable');
    }
    return rpc.call(method, params, deadline);
  }

  ChatFeed openChat({
    required String agent,
    String path = '',
    int maxRows = 200,
    String? session,
    String? agentSessionId,
  }) {
    if (_disposed) throw StateError('link disposed');
    if (maxRows < 1 || maxRows > 1000) throw ArgumentError.value(maxRows, 'maxRows');
    if (agent == 'opencode') {
      if (path.isNotEmpty) throw ArgumentError('OpenCode chat does not take a path');
      if (session == null || session.isEmpty || session.runes.length > 256 || _invalidTmuxTarget.hasMatch(session)) {
        throw ArgumentError('OpenCode chat requires a valid tmux session');
      }
      if (agentSessionId == null || _openCodeSessionID.stringMatch(agentSessionId) != agentSessionId) {
        throw ArgumentError('OpenCode chat requires a valid agentSessionId');
      }
    } else if (path.isEmpty || agentSessionId != null) {
      throw ArgumentError('Transcript chat requires a path without an agentSessionId');
    }
    final id = 'cs_${List.generate(16, (_) => _random.nextInt(16).toRadixString(16)).join()}';
    final feed = ChatFeed._(this, id, agent, path, maxRows, session, agentSessionId);
    _feeds[id] = feed;
    final rpc = _rpc;
    // During setup, _loop restores all feeds after tmux.subscribe.
    if (rpc != null && status.phase == LinkPhase.online) {
      unawaited(
        feed._subscribe(rpc).catchError((Object error, StackTrace stack) {
          if (!feed._closed && identical(_rpc, rpc)) feed._updates.addError(error, stack);
        }),
      );
    }
    return feed;
  }
}

class ChatFeed {
  ChatFeed._(this._link, this.subscriptionId, this.agent, this.path, this.maxRows, this._session, this.agentSessionId);
  final Link _link;
  final String subscriptionId, agent, path;
  final int maxRows;
  final String? _session;
  final String? agentSessionId;
  final _updates = StreamController<ChatUpdate>.broadcast();
  Stream<ChatUpdate> get updates => _updates.stream;
  bool _closed = false, _ended = false;
  int? _after;
  String? _file;
  RpcPeer? _subscribed;

  Future<void> _subscribe(RpcPeer rpc) async {
    if (_closed || identical(_subscribed, rpc)) return;
    _subscribed = rpc;
    final params = <String, Object?>{
      'subscriptionId': subscriptionId,
      'agent': agent,
      if (agentSessionId != null) 'agentSessionId': agentSessionId else 'path': path,
      'maxRows': maxRows,
      if (_session != null) 'session': _session,
      if (_after != null && _file != null && !_ended) ...{'after': _after, 'file': _file},
    };
    try {
      try {
        await rpc.call('chat.subscribe', params);
      } on RpcError catch (error) {
        // Older helpers rejected the session parameter for these screen reads.
        final canRetry = agent == 'codex' || agent == 'agy' || agent == 'claude';
        if (_closed || !canRetry || _session == null || error.code != -32602) rethrow;
        params.remove('session');
        await rpc.call('chat.subscribe', params);
      }
    } catch (_) {
      _subscribed = null;
      rethrow;
    }
  }

  void _accept(ChatUpdate update) {
    _ended = update.ended;
    // OpenCode's file and offsets are local to this subscription.
    if (agentSessionId == null) {
      if (update.reset || _ended) _file = _ended ? null : update.file;
      _after = _file == null ? null : update.end;
    }
    _updates.add(update);
  }

  RpcPeer _activeRpc() {
    final rpc = _link._rpc;
    if (_closed || _ended || rpc == null || !identical(_subscribed, rpc)) {
      throw const LinkFailure('chat unavailable');
    }
    return rpc;
  }

  Future<ChatHistoryPage> history({int? before, int? after, int maxRows = 200}) async {
    if ((before == null) == (after == null)) throw ArgumentError('exactly one of before or after is required');
    final page = ChatHistoryPage.fromJson(
      await _activeRpc().call('chat.history', {
        'subscriptionId': subscriptionId,
        if (before != null) 'before': before,
        if (after != null) 'after': after,
        'maxRows': maxRows,
      }),
    );
    if (after != null && page.end == null) throw const RpcError(4001, 'unsupported');
    return page;
  }

  Future<ChatSearchResult> search({
    required String text,
    SearchScope scope = SearchScope.conversation,
    int? before,
    int maxHits = 50,
  }) async => ChatSearchResult.fromJson(
    await _activeRpc().call('chat.search', {
      'subscriptionId': subscriptionId,
      'text': text.trim(),
      'scope': scope.name,
      if (before != null) 'before': before,
      'maxHits': maxHits,
    }, _searchTimeout),
  );

  Future<void> close() async {
    if (_closed) return;
    _closed = true;
    _link._feeds.remove(subscriptionId);
    final rpc = _link._rpc;
    try {
      if (!_ended && rpc != null && identical(_subscribed, rpc)) {
        await rpc.call('chat.unsubscribe', {'subscriptionId': subscriptionId});
      }
    } catch (_) {
      // Closing is local: nothing more is read for this feed whatever the
      // server answers (gone already, an error, no answer on a dying
      // connection; a disconnection drops its subscriptions anyway). A close
      // that threw kept the bridge from reopening the Chats after it.
    } finally {
      await _updates.close();
    }
  }
}

class _SpawnConnection {
  _SpawnConnection(this.rpc);
  final RpcPeer rpc;
  bool attempted = false, syncing = false, unsupported = false, replaced = false, stopRequested = false;
  int revision = -1, stateNotices = 0;
}

class _TurnsSubscription {
  _TurnsSubscription(this.rpc);
  final RpcPeer rpc;
  bool started = false, baselineApplied = false, disabled = false;
  final pending = <TurnsUpdate>[];
  Future<void>? task;
}
