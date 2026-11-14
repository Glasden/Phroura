@Tags(['integration'])
library;

import 'dart:io';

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
}
