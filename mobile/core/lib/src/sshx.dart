import 'dart:async';
import 'dart:convert';
import 'package:dartssh2/dartssh2.dart';
import 'transport.dart';

/// Asks the server for its host key and hangs up before authenticating, so the
/// user can compare the fingerprint before any key of theirs is offered.
/// The result is written as `ssh-keygen -lf` writes it: `SHA256:<base64>`.
Future<String> probeHostKey(
  String host,
  int port, {
  Duration timeout = const Duration(seconds: 15),
}) async {
  SSHSocket? socket;
  SSHClient? client;
  String? fingerprint;
  try {
    socket = await SSHSocket.connect(host, port, timeout: timeout);
    client = SSHClient(
      socket,
      username: 'probe',
      keepAliveInterval: null,
      handshakeTimeout: timeout,
      onVerifyHostKey: (_, bytes) {
        fingerprint = utf8.decode(bytes);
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
  final found = fingerprint;
  if (found == null) throw const LinkFailure('network unreachable');
  return found;
}
