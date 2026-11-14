@Tags(['integration'])
library;

import 'dart:async';
import 'dart:io';
import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';
import 'harness.dart';

// Additional real-serve validation that needs no SSH credentials. This cannot
// substitute for the OpenSSH exec test (ssh_test.dart).
class ProcessConnector extends ServeConnector {
  ProcessConnector(this.h);
  final IntegrationHarness h;
  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    final process = await Process.start(
      h.helper,
      ['serve', '--stdio', '--tmux-socket', h.socket],
      environment: {
        'HOME': '${h.temp.path}/home',
        'CLAUDE_CONFIG_DIR': '${h.temp.path}/config',
      },
    );
    return ProcessTransport(process);
  }
}

class ProcessTransport extends ServeTransport {
  ProcessTransport(this.process) {
    stderr = process.stderr.listen((_) {}, onError: (Object _) {});
  }
  final Process process;
  late final StreamSubscription<List<int>> stderr;
  @override
  String? get hostKey => null;
  @override
  Stream<List<int>> get stdout => process.stdout;
  @override
  Future<int?> get done => process.exitCode;
  @override
  void write(List<int> bytes) => process.stdin.add(bytes);
  @override
  Future<void> close() async {
    // Process object belongs to this exact spawn; never kill by process name.
    process.kill(ProcessSignal.sigterm);
    await process.exitCode;
    await stderr.cancel();
  }
}

void main() {
  test(
    'current serve: hello, heartbeat, tmux changes, transcript and resume',
    () async {
      final h = IntegrationHarness();
      await h.setup(loadSshIdentity: false);
      addTearDown(h.cleanup);
      final log = IntegrationLog();
      final connector = FaultConnector(ProcessConnector(h));
      final link = Link(
        target: h.target,
        log: log,
        connector: connector,
        options: const LinkOptions(
          tmuxIntervalMs: 500,
          heartbeatInterval: Duration(milliseconds: 100),
          heartbeatTimeout: Duration(seconds: 2),
          backoffMin: Duration(milliseconds: 50),
        ),
      );
      addTearDown(link.dispose);
      final feed = link.openChat(agent: 'claude', path: h.record);
      final updates = <ChatUpdate>[];
      final sub = feed.updates.listen(updates.add);
      addTearDown(sub.cancel);
      unawaited(link.start());
      await waitFor(
        () => link.status.phase == LinkPhase.online && updates.isNotEmpty,
      );
      expect(link.status.hello!['protocol'], 1);
      expect(link.snapshot!.sessions.single.name, h.mainSession);
      expect(updates.single.rows.single.text, 'initial fixture row');
      await waitFor(() => log.events.any((e) => e['kind'] == 'heartbeat'));
      await h.tmux([
        'new-session',
        '-d',
        '-s',
        'ph-mobile-process-extra',
        'sleep 3600',
      ]);
      await waitFor(() => link.snapshot!.sessions.length == 2);
      await h.tmux(['kill-session', '-t', '=ph-mobile-process-extra:']);
      await waitFor(() => link.snapshot!.sessions.length == 1);
      await h.append('appended fixture row');
      await waitFor(() => updates.length == 2);
      expect(updates.last.rows.single.text, 'appended fixture row');
      final end = updates.last.end;
      await connector.disconnectNow();
      await waitFor(
        () => log.events.where((e) => e['kind'] == 'connect.ok').length == 2,
      );
      await h.append('resumed fixture row');
      await waitFor(() => updates.length == 3);
      expect(updates.last.start, end);
      expect(updates.last.reset, false);
      expect(updates.last.rows.single.text, 'resumed fixture row');
      final history = await feed.history(before: updates.last.end);
      expect(history.rows.length, 3);
      expect(log.events.where((e) => e['kind'] == 'link.down'), hasLength(1));
      await feed.close();
    },
    skip: Platform.environment['PHROURA_IT_SERVE'] == '1'
        ? false
        : 'Set PHROURA_IT_SERVE=1 for an isolated real helper process test.',
  );
}
