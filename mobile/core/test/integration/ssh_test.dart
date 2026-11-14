@Tags(['integration'])
library;

import 'dart:async';
import 'dart:io' as io;

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'harness.dart';

void main() {
  group('real OpenSSH and current serve', () {
    final h = IntegrationHarness();
    setUpAll(() => h.setup());
    tearDownAll(h.cleanup);
    const options = LinkOptions(
      tmuxIntervalMs: 500,
      heartbeatInterval: Duration(seconds: 1),
      heartbeatTimeout: Duration(seconds: 2),
      backoffMin: Duration(milliseconds: 100),
    );
    test('hello, snapshots track creation/removal, socket loss recovers', () async {
      final log = IntegrationLog(), connector = FaultConnector();
      final link = Link(target: h.target, log: log, connector: connector, options: options);
      addTearDown(link.dispose);
      unawaited(link.start());
      await waitFor(() => link.status.phase == LinkPhase.online);
      expect(link.status.hello!['protocol'], 1);
      expect(link.status.hostKey, startsWith('SHA256:'));
      expect(link.snapshot!.sessions.any((s) => s.name == h.mainSession), true);
      await h.tmux(['new-session', '-d', '-s', 'ph-mobile-it-extra', 'sleep 3600']);
      await waitFor(() => link.snapshot!.sessions.any((s) => s.name == 'ph-mobile-it-extra'));
      await h.tmux(['kill-session', '-t', '=ph-mobile-it-extra:']);
      await waitFor(() => !link.snapshot!.sessions.any((s) => s.name == 'ph-mobile-it-extra'));
      await connector.disconnectNow();
      await waitFor(() => log.events.where((e) => e['kind'] == 'connect.ok').length == 2);
      expect(link.snapshot!.sessions.any((s) => s.name == h.mainSession), true);
      expect(log.events.where((e) => e['kind'] == 'link.down'), hasLength(1));
      await waitFor(() => log.events.any((e) => e['kind'] == 'heartbeat'));
    });
    test('SFTP uploads share the SSH connection, preserve bytes and avoid name collisions', () async {
      final link = Link(target: h.target, log: IntegrationLog(), options: options);
      addTearDown(link.dispose);
      final local = await io.File('${h.temp.path}/upload-source').writeAsBytes(List.generate(200000, (i) => i % 251));
      unawaited(link.start());
      await waitFor(() => link.status.phase == LinkPhase.online);
      final home = link.status.hello!['home'] as String;
      // Only the isolated harness HOME may be changed by this test.
      expect(home, '${h.temp.path}/home');
      final date = DateTime.now();
      final day = '${date.year}${date.month.toString().padLeft(2, '0')}${date.day.toString().padLeft(2, '0')}';
      final first = link.upload(localPath: local.path, name: '.env', day: day);
      final progress = <int>[];
      final sub = first.progress.listen(progress.add);
      final path = await first.result;
      final second = await link.upload(localPath: local.path, name: '.env', day: day).result;
      expect(path, '$home/.phroura/uploads/$day/.env');
      expect(second, '$home/.phroura/uploads/$day/.env-1');
      expect(await io.File(path).readAsBytes(), await local.readAsBytes());
      expect(await io.File(second).readAsBytes(), await local.readAsBytes());
      await waitFor(() => progress.isNotEmpty);
      expect(progress.last, await local.length());
      await link.removeUpload(path);
      await link.removeUpload(path);
      expect(await io.File(path).exists(), false);
      await link.removeUpload(second);
      await sub.cancel();
    });
    test('wrong pinned host key is permanent and attempts only once', () async {
      final log = IntegrationLog();
      final link = Link(
        target: h.withIdentity(hostKey: 'SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'),
        log: log,
        options: options,
      );
      addTearDown(link.dispose);
      await link.start();
      expect(link.status.phase, LinkPhase.failed);
      expect(link.status.reason, 'host key changed');
      expect(link.status.permanent, true);
      await Future<void>.delayed(const Duration(milliseconds: 400));
      expect(log.events.where((e) => e['kind'] == 'connect.start'), hasLength(1));
    });
    test('unauthorized temporary ed25519 key is permanent, no retry', () async {
      final log = IntegrationLog();
      final link = Link(
        target: h.withIdentity(pem: await h.unauthorizedKey()),
        log: log,
        options: options,
      );
      addTearDown(link.dispose);
      await link.start();
      expect(link.status.phase, LinkPhase.failed);
      expect(link.status.reason, 'auth rejected');
      expect(link.status.permanent, true);
      await Future<void>.delayed(const Duration(milliseconds: 400));
      expect(log.events.where((e) => e['kind'] == 'connect.start'), hasLength(1));
    });
    test('missing helper exec exit 127 is permanent', () async {
      final link = Link(
        target: h.withIdentity(command: '${shellQuote('${h.temp.path}/missing-helper')} serve --stdio'),
        log: IntegrationLog(),
        options: options,
      );
      addTearDown(link.dispose);
      await link.start();
      expect(link.status.phase, LinkPhase.failed);
      expect(link.status.reason, 'helper missing');
    });
    test('isolated transcript append and resume after/file without duplicates', () async {
      final log = IntegrationLog(), connector = FaultConnector();
      final link = Link(target: h.target, log: log, connector: connector, options: options);
      addTearDown(link.dispose);
      final feed = link.openChat(agent: 'claude', path: h.record);
      final updates = <ChatUpdate>[];
      final sub = feed.updates.listen(updates.add);
      addTearDown(sub.cancel);
      unawaited(link.start());
      await waitFor(() => updates.isNotEmpty && link.status.phase == LinkPhase.online);
      expect(updates.first.reset, true);
      expect(updates.first.file, isNotNull);
      expect(updates.first.rows.single.text, 'initial fixture row');
      final history = await feed.history(before: updates.first.end);
      expect(history.rows.single.text, 'initial fixture row');
      await h.append('live fixture row');
      await waitFor(() => updates.expand((u) => u.rows).any((r) => r.text == 'live fixture row'));
      final end = updates.last.end;
      await connector.disconnectNow();
      await waitFor(() => log.events.where((e) => e['kind'] == 'connect.ok').length == 2);
      await h.append('resumed fixture row');
      await waitFor(() => updates.expand((u) => u.rows).any((r) => r.text == 'resumed fixture row'));
      expect(updates.last.start, end);
      expect(updates.last.reset, false);
      expect(updates.expand((u) => u.rows).where((r) => r.text == 'initial fixture row'), hasLength(1));
      expect(updates.expand((u) => u.rows).where((r) => r.text == 'live fixture row'), hasLength(1));
      expect(updates.expand((u) => u.rows).where((r) => r.text == 'resumed fixture row'), hasLength(1));
      await feed.close();
    });
  }, skip: sshIntegrationEnabled ? false : 'Set PHROURA_IT_SSH=1 to use the isolated localhost SSH fixture.');
}
