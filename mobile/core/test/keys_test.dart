import 'dart:io';
import 'package:dartssh2/dartssh2.dart';
import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  test('a generated key parses back and signs', () {
    final key = generateEd25519('phone');
    final pair = SSHKeyPair.fromPem(key.privatePem).single;
    expect(pair.name, 'ssh-ed25519');
    expect(key.publicLine, startsWith('ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA'));
    expect(key.publicLine, endsWith(' phone'));
    expect(publicLineOf(key.privatePem, 'phone'), key.publicLine);
  });

  test('OpenSSH derives the same public key from it', () async {
    final key = generateEd25519('phone');
    final dir = await Directory.systemTemp.createTemp('ph-key-');
    addTearDown(() => dir.delete(recursive: true));
    final file = File('${dir.path}/id');
    await file.writeAsString(key.privatePem);
    await Process.run('chmod', ['600', file.path]);
    final out = await Process.run('ssh-keygen', ['-y', '-f', file.path]);
    expect(out.exitCode, 0, reason: '${out.stderr}');
    final derived = (out.stdout as String).trim().split(' ');
    expect(
      derived.take(2).join(' '),
      key.publicLine.split(' ').take(2).join(' '),
    );
  });
}
