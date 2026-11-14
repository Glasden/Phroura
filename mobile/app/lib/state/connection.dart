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
    this.attempt = 0,
    this.nextRetryAt,
    this.downSince,
    this.onlineSince,
    this.problem,
    this.trustedHostKey,
    this.seenHostKey,
    this.publicKeyLine,
  });

  final LinkState state;

  /// The server's short name, for the capsule.
  final String server;

  /// `user@host:port`.
  final String address;

  /// Reconnecting: which attempt, and when the next one starts.
  final int attempt;
  final DateTime? nextRetryAt;

  /// Since when the link has been down (reconnecting, failed).
  final DateTime? downSince;
  final DateTime? onlineSince;

  final LinkProblem? problem;

  /// The fingerprint trusted, and the one the server showed this time.
  final String? trustedHostKey, seenHostKey;

  /// This phone's line for authorized_keys.
  final String? publicKeyLine;
}

/// The connection, for the interface. The live one is backed by the
/// foreground service; tests and the demo use a fixed one.
abstract class ConnectionSource implements ValueListenable<ConnectionView> {
  /// Try again now: after a failure that is not retried, or to cut a backoff
  /// short.
  void retryNow();
}
