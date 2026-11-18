import 'package:flutter/foundation.dart';

import '../connection.dart';

/// The fingerprint the fixtures' server shows on the first run.
const fakeHostKey = 'SHA256:Xq3mVb8LkT2nPw0sRj7YcE5uHd9GfA1oZi4KxN6tQe8';

/// The fingerprint of the fixtures' phone key.
const fakeKeyFingerprint = 'SHA256:4kPqZr8Yb2Lm7Tn0Vx5Cd3Fg6Hj9Ks1Wd0Hs9wLm';

class FakeConnection extends ValueNotifier<ConnectionView> implements ConnectionSource {
  FakeConnection(ConnectionView v) : super(_fill(v)) {
    _hostServer = value.name.isEmpty ? value.server : hostShortName(value.host);
  }

  /// What the server is called without a name of the user's.
  late String _hostServer;

  /// How reading the next server's fingerprint goes: at once, or never
  /// ([HostKeyRead.reading]), or the server cannot be reached.
  HostKeyRead reads = HostKeyRead.idle;

  /// What the fixtures' server is beyond what scenario.dart says: its parts
  /// of the address, the home the paths are under, the key's algorithm, and
  /// the helper's protocol when it does not match.
  static ConnectionView _fill(ConnectionView v) {
    final m = RegExp(r'^(.+)@(.+):(\d+)$').firstMatch(v.address);
    return ConnectionView(
      state: v.state,
      server: v.server,
      name: v.name,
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
      keyFingerprint: v.keyFingerprint ?? (v.publicKeyLine == null ? null : fakeKeyFingerprint),
      keyComment: v.keyComment ?? v.publicKeyLine?.split(' ').last,
      hostKeyTrustedAt: v.hostKeyTrustedAt ?? (v.trustedHostKey == null ? null : DateTime(2026, 11, 13, 21, 4)),
      helperVersion: v.helperVersion ?? (v.server.isEmpty ? null : '0.1.0'),
      appVersion: v.appVersion ?? '0.1.0',
      hostKeyRead: v.hostKeyRead,
    );
  }

  int retries = 0, connects = 0, disconnects = 0, newKeys = 0, servers = 0;

  @override
  Future<void> newKey() async {
    newKeys++;
    value = _with(
      key: 'restrict ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINewKeyForTheFixturesOnly000000000000000 phroura-phone-2',
    );
  }

  @override
  void retryNow() => retries++;

  @override
  void setServer({required String host, required int port, required String user}) {
    servers++;
    final v = value;
    final same = host == v.host && port == v.port && user == v.user;
    final set = host.isNotEmpty && user.isNotEmpty;
    final read = set && reads == HostKeyRead.idle;
    value = _with(
      host: host,
      port: port,
      user: user,
      // Another server: its fingerprint has to be read and checked again.
      seen: read ? fakeHostKey : null,
      trusted: same ? v.trustedHostKey : null,
      read: set ? reads : HostKeyRead.idle,
    );
  }

  @override
  void rename(String name) {
    final named = cleanServerName(name);
    value = _with(name: named, server: named.isEmpty ? _hostServer : named);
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
    String? key,
    String? name,
    String? server,
    HostKeyRead? read,
  }) {
    final v = value;
    return ConnectionView(
      state: state ?? v.state,
      server: server ?? v.server,
      name: name ?? v.name,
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
      hostKeyTrustedAt: identical(trusted, _keep)
          ? v.hostKeyTrustedAt
          : (trusted == null ? null : DateTime(2026, 11, 14, 14, 20)),
      seenHostKey: identical(seen, _keep) ? v.seenHostKey : seen as String?,
      hostKeyType: v.hostKeyType,
      helperProtocol: v.helperProtocol,
      appProtocol: v.appProtocol,
      publicKeyLine: key ?? v.publicKeyLine,
      keyFingerprint: key == null ? v.keyFingerprint : 'SHA256:n3wK3yF0rTh3F1xtur3s0nlyAAAAAAAAAAAAAAAAAAA',
      keyComment: key == null ? v.keyComment : key.split(' ').last,
      helperVersion: v.helperVersion,
      appVersion: v.appVersion,
      hostKeyRead: read ?? v.hostKeyRead,
    );
  }
}
