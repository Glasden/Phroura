import 'package:flutter/foundation.dart';

import '../connection.dart';
import '../device.dart';
import '../merged.dart';
import '../models.dart';
import '../servers.dart';
import '../sessions.dart';
import '../settings.dart';
import '../store.dart';
import 'fake_chat.dart';
import 'fake_connection.dart';
import 'fake_device.dart';
import 'fake_prompts.dart';
import 'fake_servers.dart';
import 'fake_sessions.dart';
import 'scenario.dart';

// Two servers (DESIGN-mobile §16), for the tests and the demo: the usual
// dev-hk, and gpu-sg with a few sessions of its own. Each one's sources are
// apart, under the merged lists the live store has too.

/// gpu-sg's address.
const fakeSecondAddress = 'ubuntu@gpu-sg.example:22';

/// The second server's connection in [s]; [fakeConnection]'s, renamed.
ConnectionView fakeSecondConnection(Scenario s, DateTime now) {
  final v = fakeConnection(s, now);
  return ConnectionView(
    state: v.state,
    server: v.state == LinkState.firstRun ? '' : 'gpu-sg',
    address: v.state == LinkState.firstRun ? '' : fakeSecondAddress,
    attempt: v.attempt,
    nextRetryAt: v.nextRetryAt,
    downSince: v.downSince,
    onlineSince: v.onlineSince,
    problem: v.problem,
    publicKeyLine: v.publicKeyLine,
    trustedHostKey: v.trustedHostKey == null ? null : 'SHA256:Qw3xY8mN2pL5kR7vT1zA9sD4fG6hJ0cB2nM8xV5qE3w',
    seenHostKey: v.seenHostKey == null ? null : 'SHA256:Qw3xY8mN2pL5kR7vT1zA9sD4fG6hJ0cB2nM8xV5qE3w',
    hostKeyType: v.hostKeyType ?? (v.trustedHostKey == null ? null : 'ED25519'),
    hostKeyTrustedAt: v.hostKeyTrustedAt ?? (v.trustedHostKey == null ? null : DateTime(2026, 11, 20, 10, 20)),
    // As the store has it once connected: set here, so a test can set the
    // value without the fake's own defaults.
    helperVersion: v.helperVersion ?? (v.state == LinkState.firstRun ? null : '0.1.0'),
    helperProtocol: v.helperProtocol,
    appProtocol: v.appProtocol ?? 4,
    appVersion: v.appVersion ?? '0.1.0',
  );
}

/// gpu-sg's sessions: one waiting, one working, one done.
List<SessionView> secondSessions(DateTime now) {
  DateTime ago(int minutes, [int seconds = 0]) => now.subtract(Duration(minutes: minutes, seconds: seconds));
  return [
    SessionView(
      id: r'$1',
      name: 'ph-eval-1',
      title: '评测集补上中文样本',
      project: 'eval',
      path: '/home/ubuntu/eval',
      created: ago(300),
      agent: AgentKind.codex,
      state: SessionState.waiting,
      waitingSince: ago(6),
      lastEventAt: ago(6),
    ),
    SessionView(
      id: r'$2',
      name: 'ph-trainer-1',
      title: '把训练脚本改成断点续训',
      project: 'trainer',
      path: '/home/ubuntu/trainer',
      created: ago(280),
      agent: AgentKind.claude,
      state: SessionState.running,
      turnStartedAt: ago(1, 5),
      lastEventAt: ago(1, 5),
      step: const StepView('正在运行', 'python train.py --resume', '运行'),
      stepAt: ago(0, 20),
      steps: 7,
    ),
    SessionView(
      id: r'$3',
      name: 'ph-trainer-2',
      title: '清洗 11 月的日志',
      project: 'trainer',
      path: '/home/ubuntu/trainer',
      created: ago(260),
      agent: AgentKind.claude,
      state: SessionState.idle,
      lastEventAt: ago(48),
      preview: '清洗完了，丢掉了 3% 的坏行，脚本放在 tools/clean.py',
      filesChanged: 2,
    ),
  ];
}

List<ProjectView> secondProjects(DateTime now) => [
  ProjectView(
    name: 'trainer',
    path: '/home/ubuntu/trainer',
    branch: 'main',
    history: [
      HistoryEntry(
        title: '加上混合精度',
        at: now.subtract(const Duration(days: 2)),
        agent: AgentKind.claude,
        id: '0199a1b2-3c4d-7e5f-8a6b-000000009901',
        cwd: '/home/ubuntu/trainer',
        path: '/home/ubuntu/.claude/projects/-home-ubuntu-trainer/9901.jsonl',
      ),
    ],
  ),
  const ProjectView(name: 'eval', path: '/home/ubuntu/eval', branch: 'main'),
];

/// The store of the two, as the live one assembles it.
class FakeTwo {
  FakeTwo._(this.store, this.servers, this.first, this.second, this.links);

  factory FakeTwo({
    Scenario first = Scenario.typical,
    Scenario second = Scenario.typical,
    DateTime? now,
    AppSettings? settings,
    List<SessionView>? firstList,
    List<SessionView>? secondList,
  }) {
    final at = now ?? fixedNow;
    final a = firstList == null ? FakeSessions.scenario(first, at) : FakeSessions(firstList);
    final b = switch (second) {
      _ when secondList != null => FakeSessions(secondList),
      Scenario.empty || Scenario.firstRun || Scenario.connecting => FakeSessions(const []),
      _ => FakeSessions(secondSessions(at), projects: secondProjects(at)),
    };
    final la = FakeConnection(fakeConnection(first, at)), lb = FakeConnection(fakeSecondConnection(second, at));
    final wa = ServerSessions('hk', a, name: ValueNotifier('dev-hk'));
    final wb = ServerSessions('sg', b, name: ValueNotifier('gpu-sg'));
    final merged = MergedSessions()..parts = [wa, wb];
    final servers = FakeServers([
      PhoneServer(id: 'hk', connection: la, sessions: wa),
      PhoneServer(id: 'sg', connection: lb, sessions: wb),
    ]);
    final chats = {'hk': FakeChats(at), 'sg': FakeChats(at)};
    final prompts = {'hk': FakePrompts(a), 'sg': FakePrompts(b)};
    final store = PhoneStore(
      servers: servers,
      sessions: merged,
      chats: MergedChats(() => chats),
      prompts: MergedPrompts(() => prompts),
      settings: settings ?? AppSettings(),
      device: FakeDevice(at)..value = twoKeepAlive(at),
      now: () => at,
    );
    return FakeTwo._(store, servers, a, b, [la, lb]);
  }

  final PhoneStore store;
  final FakeServers servers;

  /// Each server's own sessions, with tmux's ids.
  final FakeSessions first, second;

  /// dev-hk's and gpu-sg's connections.
  final List<FakeConnection> links;
}

/// The record with two servers (§16.5): dev-hk's track is the one server's
/// of [typicalKeepAlive]; gpu-sg dropped with it once (the phone) and once
/// on its own for 14 minutes.
KeepAliveView twoKeepAlive(DateTime now) {
  final one = typicalKeepAlive(now);
  final together = one.online[2].from;
  final alone = now.subtract(const Duration(hours: 6, minutes: 30));
  return KeepAliveView(
    switches: one.switches,
    since: one.since,
    until: one.until,
    online: one.online,
    drops: one.drops,
    longestDrop: one.longestDrop,
    allRecovered: one.allRecovered,
    longestScreenOff: one.longestScreenOff,
    servers: [
      ServerTrack(
        id: 'hk',
        name: 'dev-hk',
        since: one.since,
        online: one.online,
        drops: one.drops,
        longestDrop: one.longestDrop,
      ),
      ServerTrack(
        id: 'sg',
        name: 'gpu-sg',
        since: one.since,
        online: [
          Span(one.since, alone),
          Span(alone.add(const Duration(minutes: 14)), one.online[1].to),
          Span(together, now),
        ],
        drops: 2,
        longestDrop: const Duration(minutes: 14),
      ),
    ],
  );
}
