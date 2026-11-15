import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:dartssh2/dartssh2.dart';

import 'upload.dart';

class SshTarget {
  const SshTarget({
    required this.host,
    this.port = 22,
    required this.user,
    required this.privateKeyPem,
    this.hostKey,
    this.serveCommand = '~/.phroura/bin/phroura serve --stdio',
  });
  final String host, user, privateKeyPem, serveCommand;
  final int port;
  final String? hostKey;
}

class LinkOptions {
  const LinkOptions({
    this.connectTimeout = const Duration(seconds: 15),
    this.heartbeatInterval = const Duration(seconds: 20),
    this.heartbeatTimeout = const Duration(seconds: 10),
    this.backoffMin = const Duration(seconds: 1),
    this.backoffMax = const Duration(seconds: 60),
    this.tmuxIntervalMs = 2000,
    this.requestTimeout = const Duration(seconds: 15),
    this.terminal = 'mobile',
  });
  final Duration connectTimeout, heartbeatInterval, heartbeatTimeout, backoffMin, backoffMax, requestTimeout;
  final int tmuxIntervalMs;

  /// What hello's `terminal` says (protocol §6.2): the app's version.
  final String terminal;
}

/// Only fixed reasons cross the public/logging boundary. Never wrap the original
/// SSH exception: server errors can contain paths and other sensitive text.
class LinkFailure implements Exception {
  const LinkFailure(this.reason, {this.permanent = false, this.hostKey, this.exitCode, this.ending});
  final String reason;
  final bool permanent;
  final String? hostKey;

  /// The helper's exit status, when the server reported one.
  final int? exitCode;

  /// How the transport under the stream ended: a fixed word or the class
  /// name of the error, never its text.
  final String? ending;
  @override
  String toString() => 'LinkFailure($reason)';
}

/// A replaceable byte channel to serve. close must unblock I/O immediately;
/// done carries the remote exec exit status, if reported by the SSH server.
abstract class ServeTransport {
  Stream<List<int>> get stdout;
  Future<int?> get done;
  String? get hostKey;

  /// How the connection under the stream ended, once it has: `closed`, or the
  /// class name of the error. Null while it is open or when unknown.
  String? get ending => null;
  Future<UploadSftp> uploadSftp() async => throw UnsupportedError('SFTP unavailable');
  void write(List<int> bytes);
  Future<void> close();
}

/// What the link offers the server, in the order it prefers (RFC 4253 §7.1).
/// dartssh2 puts AES-GCM first, and its AES-GCM is pointycastle's, which
/// in Dart reads under 1 MiB a second: a page of chat.history took most of
/// a second to decrypt, on the thread that draws the interface. Its own
/// ChaCha20-Poly1305 is some twenty times that and every OpenSSH since 6.5
/// has it; AES-CTR comes next, and AES-GCM stays for a server that allows
/// nothing else.
const linkAlgorithms = SSHAlgorithms(
  cipher: [
    SSHCipherType.chacha20poly1305,
    SSHCipherType.aes128ctr,
    SSHCipherType.aes256ctr,
    SSHCipherType.aes128gcm,
    SSHCipherType.aes256gcm,
  ],
);

abstract class ServeConnector {
  Future<ServeTransport> connect(SshTarget target, LinkOptions options);
  void cancelPending() {}
}

class SshServeConnector extends ServeConnector {
  SSHSocket? _pending;
  int _epoch = 0;
  @override
  void cancelPending() {
    _epoch++;
    _pending?.destroy();
    _pending = null;
  }

  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    final epoch = _epoch;
    SSHSocket? socket;
    SSHClient? client;
    String? fingerprint;
    bool authenticated = false;
    bool submittedIdentity = false;
    try {
      List<SSHKeyPair> keys;
      try {
        keys = SSHKeyPair.fromPem(target.privateKeyPem);
        if (keys.isEmpty) throw const FormatException('empty identity');
      } catch (_) {
        throw const LinkFailure('invalid private key', permanent: true);
      }
      socket = await SSHSocket.connect(target.host, target.port, timeout: options.connectTimeout);
      if (epoch != _epoch) {
        socket.destroy();
        throw const LinkFailure('stopped');
      }
      _pending = socket;
      client = SSHClient(
        socket,
        username: target.user,
        identities: keys
            .map(
              (key) => SSHIdentity.custom(
                type: key.type,
                publicKey: key.toPublicKey(),
                shouldProbe: false,
                signer: (data) {
                  submittedIdentity = true;
                  return key.sign(data);
                },
              ),
            )
            .toList(),
        algorithms: linkAlgorithms,
        keepAliveInterval: null,
        handshakeTimeout: options.connectTimeout,
        authTimeout: options.connectTimeout,
        onVerifyHostKey: (_, bytes) {
          fingerprint = utf8.decode(bytes);
          return target.hostKey == null || target.hostKey == fingerprint;
        },
      );
      // Attach the done error handler immediately; it may fail before auth.
      unawaited(client.done.then<void>((_) {}, onError: (Object _) {}));
      await client.authenticated.timeout(options.connectTimeout);
      authenticated = true;
      final session = await client.execute(target.serveCommand).timeout(options.connectTimeout);
      if (epoch != _epoch) throw const LinkFailure('stopped');
      if (identical(_pending, socket)) _pending = null;
      return _SshTransport(socket, client, session, fingerprint);
    } catch (error) {
      if (client != null) unawaited(client.close().catchError((Object _) {}));
      socket?.destroy();
      if (identical(_pending, socket)) _pending = null;
      if (error is LinkFailure) rethrow;
      if (error is SSHHostkeyError || (error is SSHAuthAbortError && error.reason is SSHHostkeyError)) {
        throw LinkFailure('host key changed', permanent: true, hostKey: fingerprint);
      }
      if (error is SSHAuthFailError) throw LinkFailure('auth rejected', permanent: true, hostKey: fingerprint);
      // A network loss after authentication has started is ambiguous. Stop
      // rather than repeatedly submitting keys and risking fail2ban.
      if (!authenticated &&
          submittedIdentity &&
          (error is SSHAuthAbortError ||
              error is TimeoutException ||
              error is SSHSocketError ||
              error is SSHDisconnectError)) {
        throw LinkFailure('authentication interrupted', permanent: true, hostKey: fingerprint);
      }
      throw LinkFailure(
        error is TimeoutException ? 'connection timed out' : 'network unreachable',
        hostKey: fingerprint,
      );
    }
  }
}

class _SshTransport extends ServeTransport {
  _SshTransport(this.socket, this.client, this.session, this.hostKey) {
    // Always drain stderr; neither its contents nor errors enter the event log.
    _stderr = session.stderr.listen((_) {}, onError: (Object _) {});
    done = session.done.then<int?>((_) => session.exitCode, onError: (Object _) => null);
    client.done.then<void>(
      (_) => _ending = 'closed',
      onError: (Object e) {
        _ending = e.runtimeType.toString();
      },
    );
  }
  Future<UploadSftp>? _sftp;
  @override
  Future<UploadSftp> uploadSftp() => _sftp ??= client.sftp().then((s) => _UploadSftp(s));
  String? _ending;
  @override
  String? get ending => _ending;
  final SSHSocket socket;
  final SSHClient client;
  final SSHSession session;
  late final StreamSubscription<List<int>> _stderr;
  @override
  final String? hostKey;
  @override
  late final Future<int?> done;
  @override
  Stream<List<int>> get stdout => session.stdout;
  @override
  void write(List<int> bytes) => session.write(Uint8List.fromList(bytes));
  @override
  Future<void> close() async {
    unawaited(client.close().catchError((Object _) {}));
    socket.destroy();
    await _stderr.cancel();
  }
}

class _UploadSftp implements UploadSftp {
  _UploadSftp(this.client);
  final SftpClient client;
  @override
  Future<String> absolute(String path) => client.absolute(path);
  @override
  Future<UploadEntry?> lstat(String path) async {
    try {
      final attrs = await client.stat(path, followLink: false);
      return attrs.isFile
          ? UploadEntry.file
          : attrs.isDirectory
          ? UploadEntry.directory
          : UploadEntry.other;
    } on SftpStatusError catch (e) {
      if (e.code == 2) return null;
      rethrow;
    }
  }

  @override
  Future<void> mkdir(String path) => client.mkdir(path);
  @override
  Future<UploadFile> createExclusive(String path) async {
    try {
      return _UploadFile(
        await client.open(path, mode: SftpFileOpenMode.create | SftpFileOpenMode.exclusive | SftpFileOpenMode.write),
      );
    } on SftpStatusError catch (e) {
      if (e.code == 11 || (e.code == 4 && await lstat(path) != null)) throw const UploadConflict();
      rethrow;
    }
  }

  @override
  Future<void> remove(String path) async {
    try {
      await client.remove(path);
    } on SftpStatusError catch (e) {
      if (e.code != 2) rethrow;
    }
  }
}

class _UploadFile implements UploadFile {
  _UploadFile(this.file);
  final SftpFile file;
  @override
  Future<void> write(Uint8List bytes, int offset) => file.writeBytes(bytes, offset: offset);
  @override
  Future<void> close() => file.close();
}
