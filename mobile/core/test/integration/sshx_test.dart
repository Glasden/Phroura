@Tags(['integration'])
library;

import 'dart:async';
import 'dart:io';

import 'package:dartssh2/dartssh2.dart';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'harness.dart';

void main() {
  final skip = sshIntegrationEnabled ? null : 'Set PHROURA_IT_SSH=1.';

  test('the probed fingerprint is one of sshd\'s host keys', () async {
    final info = await probeHostKeyInfo('127.0.0.1', 22);
    final probed = info.fingerprint;
    expect(info.algorithm, isNotEmpty);
    expect(await probeHostKey('127.0.0.1', 22), probed);
    final known = <String>{};
    for (final file in Directory('/etc/ssh').listSync().whereType<File>()) {
      if (!file.path.endsWith('_key.pub')) continue;
      final out = await Process.run('ssh-keygen', ['-lf', file.path]);
      known.add((out.stdout as String).split(' ')[1]);
    }
    expect(known, contains(probed));
  }, skip: skip);

  // What OpenSSH picks from linkAlgorithms: the cipher that is fast in Dart,
  // both ways. Read from dartssh2's notes, with nothing offered to sign.
  test('OpenSSH and the link settle on ChaCha20-Poly1305', () async {
    final notes = <String>[];
    final socket = await SSHSocket.connect('127.0.0.1', 22);
    final client = SSHClient(
      socket,
      username: 'probe',
      algorithms: linkAlgorithms,
      keepAliveInterval: null,
      printDebug: (note) => notes.add(note ?? ''),
      onVerifyHostKey: (_, _) => false,
    );
    unawaited(client.done.then<void>((_) {}, onError: (Object _) {}));
    await client.authenticated.then<void>((_) {}, onError: (Object _) {});
    socket.destroy();
    final ciphers = notes.where((n) => n.contains('CipherType')).toList();
    expect(ciphers, hasLength(2));
    expect(ciphers, everyElement(contains(SSHCipherType.chacha20poly1305.name)));
  }, skip: skip);
}
