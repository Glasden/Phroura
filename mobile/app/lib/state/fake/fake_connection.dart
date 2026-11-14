import 'package:flutter/foundation.dart';

import '../connection.dart';

// Track A owns this file.

/// The fingerprint the fixtures' server shows on the first run.
const fakeHostKey = 'SHA256:Xq3mVb8LkT2nPw0sRj7YcE5uHd9GfA1oZi4KxN6tQe8';

class FakeConnection extends ValueNotifier<ConnectionView> implements ConnectionSource {
  FakeConnection(ConnectionView v) : super(_fill(v));

  /// What the fixtures' server is beyond what scenario.dart says: its parts
  /// of the address, the home the paths are under, the key's algorithm, and
  /// the helper's protocol when it does not match.
  static ConnectionView _fill(ConnectionView v) {
    final m = RegExp(r'^(.+)@(.+):(\d+)$').firstMatch(v.address);
    return ConnectionView(
      state: v.state,
      server: v.server,
      address: v.address,
      host: v.host.isEmpty ? (m?.group(2) ?? '') : v.host,
      port: v.host.isEmpty && m != null ? int.parse(m.group(3)!) : v.port,
      user: v.user.isEmpty ? (m?.group(1) ?? '') : v.user,
      home: v.home ?? (v.server.isEmpty ? null : '/home/u'),
      attempt: v.attempt,
      nextRetryAt: v.nextRetryAt,
      downSince: v.downSince,
      onlineSince: v.onlineSince,
      problem: v.problem,
      detail: v.detail,
      trustedHostKey: v.trustedHostKey,
      seenHostKey: v.seenHostKey,
      hostKeyType: v.hostKeyType ?? 'ED25519',
      helperProtocol: v.helperProtocol ?? (v.problem == LinkProblem.helperMissing ? 3 : null),
      appProtocol: v.appProtocol ?? 4,
      publicKeyLine: v.publicKeyLine,
    );
  }

  int retries = 0, connects = 0, disconnects = 0;

  @override
  void retryNow() => retries++;

  @override
  void setServer({required String host, required int port, required String user}) {
    final v = value;
    final same = host == v.host && port == v.port && user == v.user;
    value = _with(
      host: host,
      port: port,
      user: user,
      // Another server: its fingerprint has to be read and checked again.
      seen: host.isEmpty || user.isEmpty ? null : fakeHostKey,
      trusted: same ? v.trustedHostKey : null,
    );
  }

  @override
  void trustHostKey(String fingerprint) => value = _with(trusted: fingerprint);

  @override
  void forgetHostKey() => value = _with(trusted: null);

  @override
  void connect() {
    connects++;
    value = _with(state: LinkState.connecting);
  }

  @override
  void disconnect() {
    disconnects++;
    value = _with(state: LinkState.stopped);
  }

  static const _keep = Object();

  ConnectionView _with({
    LinkState? state,
    String? host,
    int? port,
    String? user,
    Object? seen = _keep,
    Object? trusted = _keep,
  }) {
    final v = value;
    return ConnectionView(
      state: state ?? v.state,
      server: v.server,
      address: v.address,
      host: host ?? v.host,
      port: port ?? v.port,
      user: user ?? v.user,
      home: v.home,
      attempt: v.attempt,
      nextRetryAt: v.nextRetryAt,
      downSince: v.downSince,
      onlineSince: v.onlineSince,
      problem: v.problem,
      detail: v.detail,
      trustedHostKey: identical(trusted, _keep) ? v.trustedHostKey : trusted as String?,
      seenHostKey: identical(seen, _keep) ? v.seenHostKey : seen as String?,
      hostKeyType: v.hostKeyType,
      helperProtocol: v.helperProtocol,
      appProtocol: v.appProtocol,
      publicKeyLine: v.publicKeyLine,
    );
  }
}
