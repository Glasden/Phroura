import 'dart:async';
import 'dart:convert';

import 'package:dartssh2/dartssh2.dart';

import 'transport.dart';

/// Public host key metadata; the algorithm is its SSH name (ssh-ed25519, etc.).
class HostKeyInfo {
  const HostKeyInfo({required this.fingerprint, required this.algorithm});
  final String fingerprint, algorithm;
}

/// Compatibility wrapper for callers needing only the SHA256 fingerprint.
Future<String> probeHostKey(String host, int port, {Duration timeout = const Duration(seconds: 15)}) async =>
    (await probeHostKeyInfo(host, port, timeout: timeout)).fingerprint;

/// Hangs up before authentication after reading the fingerprint and algorithm,
/// so no phone identity is offered before the user has checked the host.
Future<HostKeyInfo> probeHostKeyInfo(String host, int port, {Duration timeout = const Duration(seconds: 15)}) async {
  SSHSocket? socket;
  SSHClient? client;
  HostKeyInfo? found;
  try {
    socket = await SSHSocket.connect(host, port, timeout: timeout);
    client = SSHClient(
      socket,
      username: 'probe',
      keepAliveInterval: null,
      handshakeTimeout: timeout,
      onVerifyHostKey: (algorithm, bytes) {
        found = HostKeyInfo(fingerprint: utf8.decode(bytes), algorithm: algorithm);
        return false;
      },
    );
    unawaited(client.done.then<void>((_) {}, onError: (Object _) {}));
    await client.authenticated.timeout(timeout);
  } catch (_) {
    // Refusing the key ends the handshake with an error: that is the plan.
  } finally {
    if (client != null) unawaited(client.close().catchError((Object _) {}));
    socket?.destroy();
  }
  if (found == null) throw const LinkFailure('network unreachable');
  return found!;
}
