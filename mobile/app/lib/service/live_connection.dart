import 'dart:async';
import 'dart:convert';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart' as core;

import '../state/connection.dart';
import 'keep_alive.dart' show ConnectionHistory, historyKey;
import 'storage.dart';

/// Controls the owner of the Links, without tying connection tests to plugins.
abstract class ConnectionDriver {
  /// The servers were saved: the service reads them again. [server]'s
  /// connection starts anew; without one, every server's (a new key).
  Future<void> reload({String? server});

  /// Every server set up is stopped: the service stops.
  Future<void> stop();
  void retry(String server);

  /// The server's name changed: what the ongoing notification calls it.
  void rename(String server, String name);

  /// The server is now another host or account: its notices lead nowhere
  /// they were about (ADR-0087 §10).
  void cancelNotices(String server);
}

class HostKeyProbe {
  const HostKeyProbe(this.fingerprint, [this.algorithm]);
  final String fingerprint;
  final String? algorithm;
}

typedef ProbeHostKey = Future<HostKeyProbe> Function(String host, int port);
Future<HostKeyProbe> probePhoneHostKey(String host, int port) async {
  final info = await core.probeHostKeyInfo(host, port);
  return HostKeyProbe(info.fingerprint, info.algorithm);
}

String phoneKeyFingerprint(String publicLine) {
  final parts = publicLine.split(' ');
  return 'SHA256:${base64Encode(sha256.convert(base64Decode(parts[1])).bytes).replaceAll('=', '')}';
}

/// The servers the phone keeps and its one key (ADR-0087 §10): a
/// synchronous view over queued writes and service commands. Call [settled]
/// in tests or before disposing the composition to wait for void interface
/// actions.
class LiveServers extends ChangeNotifier {
  LiveServers._(
    this.repository,
    this.driver,
    this.data,
    this.statusOf,
    this.appVersion,
    this.probe,
    this.makeKey,
    this.clock,
    this.forget,
  ) {
    // One being set up at a time (§16.5), whatever was saved.
    var pending = false;
    for (final config in data.servers.toList()) {
      if (!config.activated) {
        if (pending) {
          data.servers.remove(config);
          continue;
        }
        pending = true;
      }
      _connections[config.id] = LiveConnection._(this, config);
    }
    _keepOneAdding();
  }

  static Future<LiveServers> load({
    required PhoneRepository repository,
    required ConnectionDriver driver,
    required ValueListenable<core.LinkStatus> Function(String server) statusOf,
    required String appVersion,
    PhoneServers? data,
    ProbeHostKey probe = probePhoneHostKey,
    core.GeneratedKey Function(String) makeKey = core.generateEd25519,
    DateTime Function()? clock,
    Future<void> Function(String server)? forget,
  }) async {
    final servers = LiveServers._(
      repository,
      driver,
      data ?? await repository.loadServers(),
      statusOf,
      appVersion,
      probe,
      makeKey,
      clock ?? DateTime.now,
      forget,
    );
    final private = await repository.keys.read();
    if (private == null) {
      await servers._generateKey();
    } else if (servers.data.publicLine == null) {
      // A key without its line: the line again from the key, never a new key
      // (the servers that have it would stop taking the phone).
      try {
        servers.data.publicLine = core.publicLineOf(private, servers._comment());
        await servers.save();
        for (final c in servers._connections.values) {
          c._changed();
        }
      } catch (_) {
        // Left without a line; "a new key" is the user's to choose.
      }
    }
    return servers;
  }

  final PhoneRepository repository;
  final ConnectionDriver driver;
  final PhoneServers data;

  /// A server's link, as the service reports it; asked for once it is set up.
  final ValueListenable<core.LinkStatus> Function(String server) statusOf;
  final String appVersion;
  final ProbeHostKey probe;
  final core.GeneratedKey Function(String) makeKey;
  final DateTime Function() clock;

  /// Lets go of a removed server's end of the bridge.
  final Future<void> Function(String server)? forget;
  final _connections = <String, LiveConnection>{};
  Future<void> _queue = Future.value();
  Future<void> get settled => _queue;
  bool _disposed = false;

  /// The servers set up, in the order the user added them.
  List<LiveConnection> get all => [
    for (final config in data.servers)
      if (config.activated) _connections[config.id]!,
  ];

  /// The one being set up (DESIGN-mobile §16.5); on the first run, always one.
  LiveConnection? get adding => data.servers.where((c) => !c.activated).map((c) => _connections[c.id]!).firstOrNull;

  LiveConnection? byId(String id) => _connections[id];

  /// Every server set up is stopped: nothing to keep the service for.
  bool get allStopped => data.activated.isNotEmpty && data.activated.every((c) => c.stopped);

  /// On the first run there is a server to set up, whatever was saved.
  void _keepOneAdding() {
    if (data.activated.isEmpty && adding == null) _make();
  }

  LiveConnection _make() {
    final config = PhoneConfig();
    data.servers.add(config);
    return _connections[config.id] = LiveConnection._(this, config);
  }

  /// Starts adding a server; the one already being added when there is one.
  LiveConnection add() {
    final existing = adding;
    if (existing != null) return existing;
    final made = _make();
    notifyListeners();
    return made;
  }

  /// Gives up the server being added. On the first run there is always one.
  void cancelAdd() {
    final pending = adding;
    if (pending == null || data.activated.isEmpty) return;
    _drop(pending);
    notifyListeners();
    unawaited(enqueue(save).catchError((Object _) {}));
  }

  void _drop(LiveConnection connection) {
    data.servers.remove(connection.config);
    _connections.remove(connection.config.id);
    connection.dispose();
  }

  /// Forgets a server and what the phone kept of it: its projects, unread
  /// marks and activity ([perServerKeys] under [ServerStorage]'s prefix),
  /// its connection history and trusted fingerprint. Never the last one.
  ///
  /// [drained] completes once nothing writes the per-server keys any more:
  /// a write still on its way would bring them back.
  void remove(String id, {List<String> perServerKeys = const [], Future<void> Function()? drained}) {
    final connection = _connections[id];
    if (connection == null) return;
    // Never the last one set up, nor the one the first run sets up.
    if (connection.config.activated ? data.activated.length <= 1 : data.activated.isEmpty) return;
    final address = connection.config.address;
    _drop(connection);
    notifyListeners();
    Future<void> step(Future<void> Function() work) => work().catchError((Object _) {});
    unawaited(
      enqueue(() async {
        await save();
        // The service lets go of it first: nothing after can keep it connected.
        await step(() => apply(id));
        await step(() async => forget?.call(id));
        await step(() async => drained?.call());
        await step(() => repository.storage.write(historyKey(id), null));
        if (id == legacyServerId) {
          // What it was migrated from goes too.
          await step(() => repository.storage.write(ConnectionHistory.key, null));
          await step(() => repository.storage.write(PhoneRepository.legacyConfigKey, null));
        }
        // Another server of the same address keeps them.
        if (data.servers.every((c) => c.address != address)) {
          for (final key in perServerKeys) {
            await step(() => repository.storage.write('server[$address].$key', null));
          }
        }
      }).catchError((Object _) {}),
    );
  }

  /// Applies the saved list to the service.
  Future<void> apply(String server) => allStopped ? driver.stop() : driver.reload(server: server);

  Future<void> save() => repository.saveServers(data);

  Future<void> enqueue(Future<void> Function() action) {
    final next = _queue.then((_) => action());
    _queue = next.catchError((Object _) {
      for (final c in _connections.values) {
        c._failedSaving();
      }
    });
    return next;
  }

  /// A server joined [all] or left it.
  void _membership() {
    if (_disposed) return;
    _keepOneAdding();
    notifyListeners();
  }

  /// Another server of the same address is set up already (§16.5).
  bool taken(LiveConnection connection, String host, int port, String user) => data.servers.any(
    (c) =>
        c.id != connection.config.id && c.activated && c.host == host.trim() && c.port == port && c.user == user.trim(),
  );

  String _comment() => 'phroura-phone-${clock().toIso8601String().substring(0, 10).replaceAll('-', '')}';

  Future<void> _generateKey() async {
    final key = makeKey(_comment());
    // Stop the old identity before touching it; it must never authenticate again.
    await repository.keys.write(key.privatePem);
    data.publicLine = key.publicLine;
    await save();
    for (final c in _connections.values) {
      c._changed();
    }
  }

  /// A new key for this phone: every server needs its line again (§16.5).
  Future<void> newKey() => enqueue(() async {
    final live = data.servers.where((c) => c.live).toList();
    for (final c in _connections.values) {
      c._acceptStatus = false;
    }
    await driver.stop();
    for (final c in live) {
      c.manualConnectAt = clock();
    }
    await _generateKey();
    if (live.isNotEmpty) {
      await driver.reload();
      for (final c in _connections.values) {
        c._acceptStatus = true;
        c._changed();
      }
    }
  });

  @override
  void dispose() {
    _disposed = true;
    for (final c in _connections.values) {
      c.dispose();
    }
    super.dispose();
  }
}

/// One server's connection, for the interface.
class LiveConnection extends ValueNotifier<ConnectionView> implements ConnectionSource {
  LiveConnection._(this.owner, this.config) : super(const ConnectionView(state: LinkState.firstRun)) {
    if (config.activated) _attach();
    _changed();
  }

  final LiveServers owner;
  final PhoneConfig config;
  ValueListenable<core.LinkStatus>? _status;
  int _serverRevision = 0;
  DateTime? _downSince;
  core.JsonMap? _hello;
  String? _localError;
  bool _disposed = false, _acceptStatus = true;
  HostKeyRead _read = HostKeyRead.idle;

  String get id => config.id;
  Future<void> get settled => owner.settled;

  void _attach() {
    if (_status != null) return;
    _status = owner.statusOf(config.id)..addListener(_changed);
  }

  Future<void> _enqueue(Future<void> Function() action) => owner.enqueue(action);

  void _failedSaving() {
    _localError = 'connection settings unavailable';
    _changed();
  }

  void _changed() {
    if (_disposed) return;
    final s = _acceptStatus && _status != null ? _status!.value : const core.LinkStatus(phase: core.LinkPhase.stopped);
    if (s.hello != null) _hello = s.hello;
    if (s.phase == core.LinkPhase.online) {
      _downSince = null;
    } else {
      _downSince ??= owner.clock();
    }
    value = connectionView(
      config,
      s,
      publicLine: owner.data.publicLine,
      appVersion: owner.appVersion,
      hello: _hello,
      downSince: _downSince,
      localError: _localError,
      hostKeyRead: _read,
      taken: !config.activated && config.serverSet && owner.taken(this, config.host, config.port, config.user),
    );
  }

  @override
  void setServer({required String host, required int port, required String user}) {
    if (port < 1 || port > 65535) return;
    final revision = ++_serverRevision;
    _acceptStatus = false;
    final was = config.activated;
    config.activated = false;
    // Invalidate trust synchronously, before a stale probe can finish.
    final changed = config.host != host.trim() || config.port != port;
    // Another host or account: the notices it left are of somewhere else.
    if (was && (changed || config.user != user.trim())) owner.driver.cancelNotices(config.id);
    config.host = host.trim();
    config.port = port;
    config.user = user.trim();
    if (changed) {
      config.trustedKey = null;
      config.trustedAt = null;
      config.seenKey = null;
      config.keyType = null;
      _hello = null;
    }
    _localError = null;
    _read = config.serverSet ? HostKeyRead.reading : HostKeyRead.idle;
    if (was) _onlyOneAdding();
    _changed();
    if (was) owner._membership();
    unawaited(
      _enqueue(() async {
        await owner.save();
        await owner.apply(config.id);
        if (!config.serverSet) return;
        try {
          final found = await owner.probe(config.host, config.port);
          if (revision != _serverRevision) return;
          config.seenKey = found.fingerprint;
          config.keyType = found.algorithm;
          _read = HostKeyRead.idle;
          await owner.save();
        } catch (_) {
          if (revision == _serverRevision) {
            _localError = 'host key probe failed';
            _read = HostKeyRead.failed;
          }
        }
        _changed();
      }).catchError((Object _) {
        // Settings that could not be saved: not left reading for ever.
        if (revision == _serverRevision && _read == HostKeyRead.reading) {
          _read = HostKeyRead.failed;
          _changed();
        }
      }),
    );
  }

  @override
  void rename(String name) {
    final named = cleanServerName(name);
    if (named == config.name) return;
    config.name = named;
    _changed();
    unawaited(
      _enqueue(() async {
        await owner.save();
        owner.driver.rename(config.id, named);
      }).catchError((Object _) {}),
    );
  }

  @override
  void trustHostKey(String fingerprint) {
    if (fingerprint != value.seenHostKey) return;
    config.seenKey = fingerprint;
    if (config.activated && !config.stopped) config.manualConnectAt = owner.clock();
    config.trustedKey = fingerprint;
    config.trustedAt = owner.clock();
    // Decided now: a "connect" right after applies the server itself.
    final live = config.activated && !config.stopped;
    _changed();
    unawaited(
      _enqueue(() async {
        await owner.save();
        if (live) await owner.apply(config.id);
      }).catchError((Object _) {}),
    );
  }

  /// Back to setting it up (§3.5); with several servers, it leaves the
  /// list until it connects again, as the one being added.
  @override
  void forgetHostKey() {
    config.trustedKey = null;
    config.trustedAt = null;
    final was = config.activated;
    config.activated = false;
    _acceptStatus = false;
    _onlyOneAdding();
    _changed();
    if (was) owner._membership();
    unawaited(
      _enqueue(() async {
        await owner.save();
        await owner.apply(config.id);
      }).catchError((Object _) {}),
    );
  }

  /// One being set up at a time (§16.5): another one half added gives way
  /// to this one leaving the list.
  void _onlyOneAdding() {
    for (final other in owner.data.servers.where((c) => !c.activated && c.id != config.id).toList()) {
      owner._drop(owner._connections[other.id]!);
    }
  }

  /// The latest connect or disconnect: one superseded by a later one leaves
  /// the reload to it.
  int _linkOp = 0;

  @override
  void connect() {
    if (!config.complete) return;
    if (!config.activated && owner.taken(this, config.host, config.port, config.user)) return;
    final op = ++_linkOp;
    config.stopped = false;
    final joined = !config.activated;
    config.activated = true;
    config.manualConnectAt = owner.clock();
    _localError = null;
    _attach();
    _changed();
    if (joined) owner._membership();
    unawaited(
      _enqueue(() async {
        if (op != _linkOp) return;
        await owner.save();
        if (!config.stopped && config.complete) {
          await owner.apply(config.id);
          _acceptStatus = true;
          _changed();
        }
      }).catchError((Object _) {}),
    );
  }

  @override
  void disconnect() {
    config.stopped = true;
    final op = ++_linkOp;
    _changed();
    unawaited(
      _enqueue(() async {
        if (op != _linkOp) return;
        await owner.save();
        await owner.apply(config.id);
      }).catchError((Object _) {}),
    );
  }

  @override
  void retryNow() {
    if (!config.live) return;
    owner.driver.retry(config.id);
  }

  @override
  Future<void> newKey() => owner.newKey();

  @override
  void dispose() {
    _disposed = true;
    _status?.removeListener(_changed);
    super.dispose();
  }
}

ConnectionView connectionView(
  PhoneConfig c,
  core.LinkStatus s, {
  required String? publicLine,
  required String appVersion,
  core.JsonMap? hello,
  DateTime? downSince,
  String? localError,
  HostKeyRead hostKeyRead = HostKeyRead.idle,
  bool taken = false,
}) {
  hello = s.hello ?? hello;
  final problem = switch (s.reason) {
    'auth rejected' || 'authentication interrupted' => LinkProblem.authRejected,
    'host key changed' => LinkProblem.hostKeyChanged,
    'helper missing' || 'protocol mismatch' => LinkProblem.helperMissing,
    _ => LinkProblem.other,
  };
  final state = (!c.complete || !c.activated)
      ? LinkState.firstRun
      : c.stopped
      ? LinkState.stopped
      : switch (s.phase) {
          core.LinkPhase.stopped => LinkState.connecting,
          core.LinkPhase.connecting => LinkState.connecting,
          core.LinkPhase.online => LinkState.online,
          core.LinkPhase.retrying => LinkState.reconnecting,
          core.LinkPhase.failed => LinkState.failed,
        };
  final line = publicLine;
  return ConnectionView(
    state: state,
    server: c.server,
    name: c.name,
    address: c.address,
    host: c.host,
    port: c.port,
    user: c.user,
    home: hello?['home'] as String?,
    attempt: s.attempt,
    nextRetryAt: s.nextRetryAt,
    onlineSince: s.onlineSince,
    downSince: downSince,
    problem: state == LinkState.failed ? problem : null,
    detail: localError ?? s.reason,
    trustedHostKey: c.trustedKey,
    seenHostKey: s.hostKey ?? c.seenKey,
    hostKeyType: c.keyType,
    hostKeyTrustedAt: c.trustedAt,
    helperProtocol: s.phase == core.LinkPhase.failed && problem == LinkProblem.helperMissing
        ? s.helperProtocol
        : s.helperProtocol ?? (hello?['protocol'] as int?),
    appProtocol: 1,
    publicKeyLine: line == null ? null : 'restrict $line',
    keyFingerprint: line == null ? null : phoneKeyFingerprint(line),
    keyComment: line?.split(' ').last,
    helperVersion: hello?['helper'] as String?,
    appVersion: appVersion,
    hostKeyRead: (s.hostKey ?? c.seenKey) == null ? hostKeyRead : HostKeyRead.idle,
    taken: taken,
  );
}
