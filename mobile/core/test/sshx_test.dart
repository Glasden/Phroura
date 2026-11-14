// Check: /home/ubuntu/sdk/flutter/bin/dart test test/sshx_test.dart
import 'dart:io';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

void main() {
  test('new and compatibility probes fail safely and close a pre-authentication peer', () async {
    final server = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
    var accepted = 0;
    final subscription = server.listen((socket) {
      accepted++;
      socket.destroy();
    });
    final failure = isA<LinkFailure>().having((e) => e.reason, 'fixed reason', 'network unreachable');
    try {
      await expectLater(
        probeHostKeyInfo('127.0.0.1', server.port, timeout: const Duration(milliseconds: 200)),
        throwsA(failure),
      );
      await expectLater(
        probeHostKey('127.0.0.1', server.port, timeout: const Duration(milliseconds: 200)),
        throwsA(failure),
      );
      expect(accepted, 2);
    } finally {
      await subscription.cancel();
      await server.close();
    }
  });
}
