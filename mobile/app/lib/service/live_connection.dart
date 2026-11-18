import 'dart:async';
import 'dart:convert';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart' as core;

import '../state/connection.dart';
import 'storage.dart';

/// Controls the owner of the Link, without tying connection tests to plugins.
abstract class ConnectionDriver {
  Future<void> reload();
  Future<void> stop();
  void retry();

  /// The server's name changed: what the ongoing notification calls it.
  void rename(String name);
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

/// A synchronous view over queued writes and service commands. Call settled in
/// tests or before disposing the composition to wait for void interface actions.
class LiveConnection extends ValueNotifier<ConnectionView> implements ConnectionSource {
  LiveConnection._(
    this.repository,
    this.driver,
    this.status,
    this.config,
    this.appVersion,
    this.probe,
    this.makeKey,
    this.clock,
  ) : super(const ConnectionView(state: LinkState.firstRun)) {
    status.addListener(_changed);
    _changed();
  }
  static Future<LiveConnection> load({
    required PhoneRepository repository,
    required ConnectionDriver driver,
    required ValueListenable<core.LinkStatus> status,
    required String appVersion,
    ProbeHostKey probe = probePhoneHostKey,
    core.GeneratedKey Function(String) makeKey = core.generateEd25519,
    DateTime Function()? clock,
  }) async {
    final config = await repository.loadConfig();
    final connection = LiveConnection._(
      repository,
      driver,
      status,
      config,
      appVersion,
      probe,
      makeKey,
      clock ?? DateTime.now,
    );
    if (await repository.keys.read() == null || config.publicLine == null) await connection._generateKey();
    return connection;
  }

  final PhoneRepository repository;
  final ConnectionDriver driver;
  final ValueListenable<core.LinkStatus> status;
  final PhoneConfig config;
  final String appVersion;
  final ProbeHostKey probe;
  final core.GeneratedKey Function(String) makeKey;
  final DateTime Function() clock;
  Future<void> _queue = Future.value();
  Future<void> get settled => _queue;
  int _serverRevision = 0;
  DateTime? _downSince;
  core.JsonMap? _hello;
  String? _localError;
  bool _disposed = false, _acceptStatus = true;
  HostKeyRead _read = HostKeyRead.idle;

  Future<void> _enqueue(Future<void> Function() action) {
    final next = _queue.then((_) => action());
    _queue = next.catchError((Object _) {
      _localError = 'connection settings unavailable';
      _changed();
    });
    return next;
  }

  void _changed() {
    if (_disposed) return;
    final s = _acceptStatus ? status.value : const core.LinkStatus(phase: core.LinkPhase.stopped);
    if (s.hello != null) _hello = s.hello;
    if (s.phase == core.LinkPhase.online) {
      _downSince = null;
    } else {
      _downSince ??= clock();
    }
    value = connectionView(
      config,
      s,
      appVersion: appVersion,
      hello: _hello,
      downSince: _downSince,
      localError: _localError,
      hostKeyRead: _read,
    );
  }

  @override
  void setServer({required String host, required int port, required String user}) {
    if (port < 1 || port > 65535) return;
    final revision = ++_serverRevision;
    _acceptStatus = false;
    config.activated = false;
    // Invalidate trust synchronously, before a stale probe can finish.
    final changed = config.host != host.trim() || config.port != port;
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
    _changed();
    unawaited(
      _enqueue(() async {
        await repository.saveConfig(config);
        if (config.stopped) {
          await driver.stop();
        } else {
          await driver.reload();
        }
        if (!config.serverSet) return;
        try {
          final found = await probe(config.host, config.port);
          if (revision != _serverRevision) return;
          config.seenKey = found.fingerprint;
          config.keyType = found.algorithm;
          _read = HostKeyRead.idle;
          await repository.saveConfig(config);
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
        await repository.saveConfig(config);
        driver.rename(named);
      }).catchError((Object _) {}),
    );
  }

  @override
  void trustHostKey(String fingerprint) {
    if (fingerprint != value.seenHostKey) return;
    config.seenKey = fingerprint;
    if (config.activated && !config.stopped) config.manualConnectAt = clock();
    config.trustedKey = fingerprint;
    config.trustedAt = clock();
    _changed();
    unawaited(
      _enqueue(() async {
        await repository.saveConfig(config);
        if (config.activated && !config.stopped) await driver.reload();
      }).catchError((Object _) {}),
    );
  }

  @override
  void forgetHostKey() {
    config.trustedKey = null;
    config.trustedAt = null;
    config.activated = false;
    _acceptStatus = false;
    _changed();
    unawaited(
      _enqueue(() async {
        await repository.saveConfig(config);
        if (config.stopped) {
          await driver.stop();
        } else {
          await driver.reload();
        }
      }).catchError((Object _) {}),
    );
  }

  @override
  void connect() {
    if (!config.complete) return;
    config.stopped = false;
    config.activated = true;
    config.manualConnectAt = clock();
    _localError = null;
    _changed();
    unawaited(
      _enqueue(() async {
        await repository.saveConfig(config);
        if (!config.stopped && config.complete) {
          await driver.reload();
          _acceptStatus = true;
          _changed();
        }
      }).catchError((Object _) {}),
    );
  }

  @override
  void disconnect() {
    config.stopped = true;
    _changed();
    unawaited(
      _enqueue(() async {
        await repository.saveConfig(config);
        await driver.stop();
      }).catchError((Object _) {}),
    );
  }

  @override
  void retryNow() {
    if (config.stopped || !config.complete || !config.activated) return;
    driver.retry();
  }

  Future<void> _generateKey() async {
    final day = clock().toIso8601String().substring(0, 10).replaceAll('-', '');
    final key = makeKey('phroura-phone-$day');
    // Stop the old identity before touching it; it must never authenticate again.
    await repository.keys.write(key.privatePem);
    config.publicLine = key.publicLine;
    await repository.saveConfig(config);
    _changed();
  }

  @override
  Future<void> newKey() => _enqueue(() async {
    _acceptStatus = false;
    await driver.stop();
    if (config.activated && !config.stopped) config.manualConnectAt = clock();
    await _generateKey();
    if (!config.stopped && config.complete && config.activated) {
      await driver.reload();
      _acceptStatus = true;
      _changed();
    }
  });
  @override
  void dispose() {
    _disposed = true;
    status.removeListener(_changed);
    super.dispose();
  }
}

ConnectionView connectionView(
  PhoneConfig c,
  core.LinkStatus s, {
  required String appVersion,
  core.JsonMap? hello,
  DateTime? downSince,
  String? localError,
  HostKeyRead hostKeyRead = HostKeyRead.idle,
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
  final line = c.publicLine;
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
  );
}
