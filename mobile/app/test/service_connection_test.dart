// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/service_connection_test.dart
import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/live_connection.dart';
import 'package:phroura/service/storage.dart';
import 'package:phroura/state/connection.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura_core/phroura_core.dart' as core;

class _Keys implements KeyStorage {
  String? value;
  @override
  Future<String?> read() async => value;
  @override
  Future<void> write(String privatePem) async {
    value = privatePem;
  }
}

class _Driver implements ConnectionDriver {
  int reloads = 0, stops = 0, retries = 0;
  final renames = <String>[];

  @override
  void rename(String name) => renames.add(name);

  @override
  Future<void> reload() async {
    reloads++;
  }

  @override
  Future<void> stop() async {
    stops++;
  }

  @override
  void retry() {
    retries++;
  }
}

void main() {
  late MemoryStorage storage;
  late _Keys keys;
  late PhoneRepository repo;
  late _Driver driver;
  late ValueNotifier<core.LinkStatus> status;
  late LiveConnection connection;
  final now = DateTime.utc(2026, 11, 14);
  Future<void> load({ProbeHostKey? probe}) async {
    connection = await LiveConnection.load(
      repository: repo,
      driver: driver,
      status: status,
      appVersion: '1.2.3',
      clock: () => now,
      probe: probe ?? (_, _) async => const HostKeyProbe('SHA256:server', 'ED25519'),
    );
  }

  setUp(() {
    storage = MemoryStorage();
    keys = _Keys();
    repo = PhoneRepository(storage, keys);
    driver = _Driver();
    status = ValueNotifier(const core.LinkStatus(phase: core.LinkPhase.stopped));
  });
  tearDown(() {
    connection.dispose();
    status.dispose();
  });

  test('first run: server, generated key, trust; public line and SHA256 fingerprint', () async {
    // The server is named by the host's first label, or the whole IP address.
    String name(String host) => (PhoneConfig()..host = host).server;
    expect(name('cloud.example.com'), 'cloud');
    expect(name('198.51.100.7'), '198.51.100.7');
    expect(name('2001:db8::1'), '2001:db8::1');
    await load();
    expect(connection.value.state, LinkState.firstRun);
    expect(connection.value.publicKeyLine, startsWith('restrict ssh-ed25519 '));
    expect(connection.value.keyComment, 'phroura-phone-20261114');
    expect(connection.value.keyFingerprint, matches(RegExp(r'^SHA256:[A-Za-z0-9+/]{43}$')));
    expect(keys.value, isNotNull);
    expect(jsonEncode(storage.values), isNot(contains(keys.value!)));
    connection.connect();
    await connection.settled;
    expect(driver.reloads, 0);
    connection.setServer(host: 'cloud.example', port: 2222, user: 'u');
    await connection.settled;
    expect(connection.value.server, 'cloud');
    expect(connection.value.address, 'u@cloud.example:2222');
    expect(connection.value.seenHostKey, 'SHA256:server');
    expect(connection.value.hostKeyType, 'ED25519');
    expect(connection.value.hostKeyTrusted, false);
    connection.trustHostKey('wrong');
    await connection.settled;
    expect(connection.value.trustedHostKey, null);
    connection.trustHostKey('SHA256:server');
    await connection.settled;
    expect(connection.value.hostKeyTrusted, true);
    expect(connection.value.state, LinkState.firstRun);
    expect(connection.value.hostKeyTrustedAt, now);
    connection.connect();
    await connection.settled;
    expect(driver.reloads, 2);
  });

  test('a name of its own: kept on the phone, shown for the host, and nothing reconnects (§3.5)', () async {
    await load();
    connection.setServer(host: '203.0.113.10', port: 22, user: 'u');
    await connection.settled;
    expect(connection.value.server, '203.0.113.10');
    final reloads = driver.reloads;
    connection.rename('  家里的\n开发机  ');
    expect(connection.value.name, '家里的 开发机');
    expect(connection.value.server, '家里的 开发机');
    expect(connection.value.address, 'u@203.0.113.10:22');
    await connection.settled;
    expect(driver.reloads, reloads);
    expect(driver.renames, ['家里的 开发机']);
    expect(jsonDecode(storage.values[PhoneRepository.configKey]!)['name'], '家里的 开发机');

    // Loaded again, it is still there.
    connection.dispose();
    await load();
    expect(connection.value.server, '家里的 开发机');
    // The same name again tells no one; emptied, it is the host's again.
    connection.rename('家里的 开发机 ');
    await connection.settled;
    expect(driver.renames, hasLength(1));
    connection.rename(' ');
    await connection.settled;
    expect(connection.value.server, '203.0.113.10');
    expect(driver.renames.last, '');
    // Another server keeps the name: it is the user's, not the host's.
    connection.rename('hk');
    connection.setServer(host: 'cloud.example', port: 22, user: 'u');
    await connection.settled;
    expect(connection.value.server, 'hk');
    connection.rename('x' * 60);
    expect(connection.value.name, 'x' * serverNameMost);
  });

  test('a server that cannot be reached: said so, and read again only when asked', () async {
    var down = true;
    var probes = 0;
    await load(
      probe: (_, _) async {
        probes++;
        if (down) throw Exception('network unreachable');
        return const HostKeyProbe('SHA256:server', 'ED25519');
      },
    );
    connection.setServer(host: 'cloud.example', port: 22, user: 'u');
    expect(connection.value.hostKeyRead, HostKeyRead.reading);
    await connection.settled;
    expect(connection.value.hostKeyRead, HostKeyRead.failed);
    expect(connection.value.seenHostKey, null);
    await Future<void>.delayed(const Duration(milliseconds: 10));
    expect(probes, 1);
    down = false;
    connection.setServer(host: 'cloud.example', port: 22, user: 'u');
    expect(connection.value.hostKeyRead, HostKeyRead.reading);
    await connection.settled;
    expect(connection.value.seenHostKey, 'SHA256:server');
    expect(connection.value.hostKeyRead, HostKeyRead.idle);
    // Read once, a later failure does not hide what was read.
    down = true;
    connection.setServer(host: 'cloud.example', port: 22, user: 'u');
    await connection.settled;
    expect(connection.value.seenHostKey, 'SHA256:server');
    expect(connection.value.hostKeyRead, HostKeyRead.idle);
    // Loaded again with a server set and never read: not reading.
    connection.setServer(host: 'other.example', port: 22, user: 'u');
    await connection.settled;
    connection.dispose();
    await load();
    expect(connection.value.seenHostKey, null);
    expect(connection.value.hostKeyRead, HostKeyRead.idle);
  });

  test('address or port invalidates trust; stale probes cannot replace a newer result', () async {
    final first = Completer<HostKeyProbe>();
    var calls = 0;
    await load(
      probe: (_, _) {
        calls++;
        return calls == 1 ? first.future : Future.value(const HostKeyProbe('new'));
      },
    );
    connection.setServer(host: 'one.example', port: 22, user: 'u');
    await Future<void>.delayed(Duration.zero);
    connection.setServer(host: 'two.example', port: 2222, user: 'u');
    first.complete(const HostKeyProbe('stale'));
    await connection.settled;
    expect(connection.value.seenHostKey, 'new');
    connection.trustHostKey('new');
    await connection.settled;
    connection.setServer(host: 'two.example', port: 22, user: 'u');
    expect(connection.value.trustedHostKey, null);
    expect(connection.value.seenHostKey, null);
    await connection.settled;
    connection.trustHostKey('new');
    await connection.settled;
    connection.forgetHostKey();
    await connection.settled;
    expect(connection.value.state, LinkState.firstRun);
  });

  test('disconnect survives process restart, retry cannot reconnect; connect resumes', () async {
    await load();
    connection.setServer(host: 'cloud', port: 22, user: 'u');
    await connection.settled;
    connection.trustHostKey('SHA256:server');
    connection.connect();
    await connection.settled;
    connection.disconnect();
    await connection.settled;
    final reloads = driver.reloads;
    connection.retryNow();
    expect(driver.retries, 0);
    expect(connection.value.state, LinkState.stopped);
    final private = keys.value;
    connection.dispose();
    await load();
    expect(connection.value.state, LinkState.stopped);
    expect(keys.value == private, true);
    expect(driver.reloads, reloads);
    connection.connect();
    await connection.settled;
    expect(driver.reloads, reloads + 1);
  });

  test('newKey replaces only secure identity and reconnects; stopped stays stopped', () async {
    await load();
    connection.setServer(host: 'cloud', port: 22, user: 'u');
    await connection.settled;
    connection.trustHostKey('SHA256:server');
    connection.connect();
    await connection.settled;
    final before = keys.value, line = connection.value.publicKeyLine, reloads = driver.reloads;
    await connection.newKey();
    expect(keys.value != before, true);
    expect(connection.value.publicKeyLine, isNot(line));
    expect(driver.reloads, reloads + 1);
    expect(jsonEncode(storage.values), isNot(contains(keys.value!)));
    connection.disconnect();
    await connection.settled;
    await connection.newKey();
    expect(driver.reloads, reloads + 1);
  });

  test('all LinkStatus phases, permanent failures, changed fingerprint, hello', () async {
    await load();
    connection.setServer(host: 'cloud', port: 22, user: 'u');
    await connection.settled;
    connection.trustHostKey('SHA256:server');
    await connection.settled;
    connection.connect();
    await connection.settled;
    final retryAt = now.add(const Duration(seconds: 4));
    status.value = core.LinkStatus(phase: core.LinkPhase.retrying, attempt: 3, nextRetryAt: retryAt);
    expect(connection.value.state, LinkState.reconnecting);
    expect(connection.value.attempt, 3);
    expect(connection.value.nextRetryAt, retryAt);
    expect(connection.value.downSince, isNotNull);
    status.value = core.LinkStatus(
      phase: core.LinkPhase.online,
      onlineSince: now,
      hello: {'home': '/home/u', 'helper': '2.0', 'protocol': 1},
    );
    expect(connection.value.state, LinkState.online);
    expect(connection.value.home, '/home/u');
    expect(connection.value.helperVersion, '2.0');
    expect(connection.value.appVersion, '1.2.3');
    for (final entry in {
      'auth rejected': LinkProblem.authRejected,
      'authentication interrupted': LinkProblem.authRejected,
      'host key changed': LinkProblem.hostKeyChanged,
      'helper missing': LinkProblem.helperMissing,
      'protocol mismatch': LinkProblem.helperMissing,
      'invalid private key': LinkProblem.other,
    }.entries) {
      status.value = core.LinkStatus(
        phase: core.LinkPhase.failed,
        permanent: true,
        reason: entry.key,
        helperProtocol: entry.key == 'protocol mismatch' ? 7 : null,
        hostKey: 'SHA256:new',
      );
      expect(connection.value.state, LinkState.failed);
      expect(connection.value.problem, entry.value);
      if (entry.key == 'protocol mismatch') expect(connection.value.helperProtocol, 7);
      if (entry.key == 'helper missing') expect(connection.value.helperProtocol, null);
      expect(connection.value.seenHostKey, 'SHA256:new');
      expect(connection.value.trustedHostKey, 'SHA256:server');
      expect(connection.value.detail, entry.key);
    }
    // A confirmed changed fingerprint can be trusted without another probe.
    connection.trustHostKey('SHA256:new');
    await connection.settled;
    expect(connection.value.trustedHostKey, 'SHA256:new');
  });

  test('server edits discard the old online identity before probing', () async {
    await load();
    connection.setServer(host: 'old.example', port: 22, user: 'u');
    await connection.settled;
    connection.trustHostKey('SHA256:server');
    connection.connect();
    await connection.settled;
    status.value = const core.LinkStatus(
      phase: core.LinkPhase.online,
      hostKey: 'SHA256:old',
      hello: {'home': '/old', 'helper': 'old'},
    );
    connection.setServer(host: 'new.example', port: 22, user: 'u');
    expect(connection.value.state, LinkState.firstRun);
    expect(connection.value.seenHostKey, null);
    expect(connection.value.home, null);
    connection.trustHostKey('SHA256:old');
    expect(connection.value.trustedHostKey, null);
    await connection.settled;
    expect(connection.value.seenHostKey, 'SHA256:server');
  });

  test('all settings fields persist across repositories without isolate cache', () async {
    await load();
    final s = AppSettings(
      theme: ThemeChoice.system,
      material: GlassMaterial.solid,
      fullCards: true,
      showImages: false,
      notifyWaiting: false,
      notifyTurnEnded: false,
      notifySubagents: true,
    );
    await repo.saveSettings(s);
    final restored = await PhoneRepository(storage, keys).loadSettings();
    expect(settingsJson(restored), settingsJson(s));
    s.dispose();
    restored.dispose();
  });
}
