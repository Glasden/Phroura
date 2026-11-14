import 'package:flutter/foundation.dart';

/// Where the phone's one connection is (ADR-0047 §2, DESIGN-mobile §3.5,
/// §10.3).
enum LinkState {
  /// No server, key or trusted fingerprint yet: the first-run steps.
  firstRun,
  connecting,
  online,

  /// Lost; retrying with backoff.
  reconnecting,

  /// A failure that is never retried by itself ([LinkProblem]).
  failed,

  /// The user disconnected (§14.3).
  stopped,
}

/// Why the connection failed and is not retried (ADR-0005, ADR-0047 §2).
enum LinkProblem {
  /// The server did not take this phone's key.
  authRejected,

  /// The server's host key is not the one trusted.
  hostKeyChanged,

  /// No helper on the server, or one of another protocol: the phone does not
  /// deploy it (ADR-0047 §2).
  helperMissing,

  /// Anything else that stops retrying.
  other,
}

@immutable
class ConnectionView {
  const ConnectionView({
    required this.state,
    this.server = '',
    this.address = '',
    this.host = '',
    this.port = 22,
    this.user = '',
    this.home,
    this.attempt = 0,
    this.nextRetryAt,
    this.downSince,
    this.onlineSince,
    this.problem,
    this.detail,
    this.trustedHostKey,
    this.seenHostKey,
    this.hostKeyType,
    this.helperProtocol,
    this.appProtocol,
    this.publicKeyLine,
    this.keyFingerprint,
    this.keyComment,
    this.hostKeyTrustedAt,
    this.helperVersion,
    this.appVersion,
  });

  final LinkState state;

  /// The server's short name, for the capsule.
  final String server;

  /// `user@host:port`.
  final String address;

  /// The server as the first-run form holds it (§3.5): empty until filled.
  final String host;
  final int port;
  final String user;

  /// The user's home on the server, to write paths under it as `~/…`.
  final String? home;

  /// Reconnecting: which attempt, and when the next one starts.
  final int attempt;
  final DateTime? nextRetryAt;

  /// Since when the link has been down (reconnecting, failed, stopped).
  final DateTime? downSince;
  final DateTime? onlineSince;

  final LinkProblem? problem;

  /// [LinkProblem.other]: what went wrong, in words. Untrusted text: it may
  /// carry what the server said.
  final String? detail;

  /// The fingerprint trusted, and the one the server showed this time
  /// (first run: the one to check), with its algorithm (`ED25519`).
  final String? trustedHostKey, seenHostKey;
  final String? hostKeyType;

  /// [LinkProblem.helperMissing]: the helper's protocol, null when there is
  /// no helper; and the one this app speaks.
  final int? helperProtocol, appProtocol;

  /// This phone's line for authorized_keys.
  final String? publicKeyLine;

  /// This phone's key: its fingerprint as `ssh-keygen -lf` writes it
  /// (`SHA256:…`), and the comment that ends its line, by which the user finds
  /// the line to delete (§14.4).
  final String? keyFingerprint, keyComment;

  /// When the user checked and trusted [trustedHostKey].
  final DateTime? hostKeyTrustedAt;

  /// The helper's version from hello, and this app's (§14.1 "关于").
  final String? helperVersion, appVersion;

  /// First run: the server showed a fingerprint and the user trusted it.
  bool get hostKeyTrusted => seenHostKey != null && trustedHostKey == seenHostKey;
}

/// The connection, for the interface. The live one is backed by the
/// foreground service; tests and the demo use a fixed one.
abstract class ConnectionSource implements ValueListenable<ConnectionView> {
  /// Try again now: after a failure that is not retried, or to cut a backoff
  /// short. Does nothing after [disconnect]: that takes [connect].
  void retryNow();

  /// First run: the server to connect to. The source reads its host key,
  /// which arrives as [ConnectionView.seenHostKey].
  void setServer({required String host, required int port, required String user});

  /// Trust the fingerprint the server showed: on the first run, or after
  /// the user confirmed a changed one (§3.5).
  void trustHostKey(String fingerprint);

  /// Take back the trust given on the first run.
  void forgetHostKey();

  /// First run done, or after [disconnect]: connect, and keep reconnecting
  /// by itself again.
  void connect();

  /// Stop, and do not reconnect by itself (§14.3).
  void disconnect();

  /// Makes a new key for this phone; the old one stops working at once, and
  /// the new line has to be added to the server before the phone connects
  /// again (§14.4).
  Future<void> newKey();
}
