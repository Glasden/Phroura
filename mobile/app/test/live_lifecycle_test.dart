import 'dart:async';
import 'dart:ui';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/service/live_sessions.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

void main() {
  late FakeBackend backend;
  late DateTime clock;
  LiveSessions? source;
  LiveSessions build() => source = LiveSessions(
    backend: backend,
    storage: MemoryStorage(),
    l: lookupL10n(const Locale('zh')),
    now: () => clock,
  );
  Future<LiveSessions> load() async {
    final s = build();
    await s.ready;
    await flush();
    return s;
  }

  void reconnect() {
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    backend.status.value = const LinkStatus(phase: LinkPhase.online);
  }

  setUp(() {
    backend = FakeBackend();
    clock = epoch;
    source = null;
  });
  tearDown(() {
    source?.dispose();
    backend.dispose();
  });

  test('launch.get precedes history, orders known launchers and forwards every root', () async {
    final settings = Completer<LaunchGetResult>();
    backend.onLaunchGet = () => settings.future;
    backend.snapshot.value = const TmuxSnapshot();
    final s = build();
    await s.ready;
    await flush();
    expect(s.launching, Launching.unknown);
    expect(backend.calls, ['launch.get']);
    var changed = 0;
    s.addListener(() => changed++);
    settings.complete(
      const LaunchGetResult(
        order: ['codex', 'future', 'claude'],
        agents: [
          LaunchAgent(kind: 'claude', command: 'claude', roots: ['~/.claude-profiles/*'], source: 'default'),
          LaunchAgent(
            kind: 'codex',
            command: 'wrapper codex',
            resume: 'resume {id}',
            roots: ['~/codex'],
            source: 'terminal',
          ),
          LaunchAgent(kind: 'future', command: 'future', roots: ['~/future'], source: 'default'),
        ],
      ),
    );
    await flush();
    expect(s.launching, Launching.ready);
    expect(s.launchers.map((a) => a.agent), [AgentKind.codex, AgentKind.claude]);
    expect(s.launchers.first.command, 'wrapper codex');
    expect(s.launchers.first.resumable, true);
    expect(s.launchers.first.fromDesktop, true);
    expect(s.launchers.last.resumable, false);
    expect(s.launchers.last.fromDesktop, false);
    expect(backend.listRequests.single.roots, {
      'claude': ['~/.claude-profiles/*'],
      'codex': ['~/codex'],
      'future': ['~/future'],
    });
    expect(changed, greaterThan(0));
    changed = 0;
    backend.onLaunchGet = () async => throw const LinkFailure('lost');
    reconnect();
    await flush();
    expect(s.launching, Launching.ready);
    expect(s.launchers.first.command, 'wrapper codex');
    expect(changed, 0);
    backend.onLaunchGet = () async => throw const RpcError(-32601, null);
    reconnect();
    await flush();
    expect(s.launching, Launching.oldHelper);
    expect(s.launchers, isEmpty);
    expect(backend.listRequests.last.roots, isNull);
    expect(changed, greaterThan(0));
    backend.onLaunchGet = () async => const LaunchGetResult();
    reconnect();
    await flush();
    expect(s.launching, Launching.ready, reason: 'a desktop can upgrade the helper between connections');
  });

  test('initial launch failure stays unknown and history uses its existing defaults', () async {
    backend.onLaunchGet = () async => throw const RpcError(-1, 'failed');
    final s = await load();
    expect(s.launching, Launching.unknown);
    expect(s.launchers, isEmpty);
    expect(backend.listRequests.single.roots, isNull);
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    expect(s.launching, Launching.unknown);
  });

  test('history links kind and record id across every pane; close metadata is projected', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(
          attached: 1,
          spawn: {},
          windows: [
            const TmuxWindow(
              panes: [
                TmuxPane(
                  agent: PaneAgent(kind: 'claude', sessionId: 'same'),
                ),
                TmuxPane(
                  agent: PaneAgent(kind: 'codex', sessionId: 'codex-record'),
                ),
              ],
            ),
          ],
        ),
      ],
    );
    backend.onList = (_) async => [
      SessionRecord(agent: 'codex', id: 'codex-record', cwd: '/app', updatedAt: epoch),
      SessionRecord(agent: 'codex', id: 'same', cwd: '/app', updatedAt: epoch),
    ];
    final s = await load();
    s.addProject('/app');
    final history = s.projects.single.history;
    expect(history.first.id, 'codex-record');
    expect(history.first.cwd, '/app');
    expect(history.first.openIn, r'$1');
    expect(history.last.openIn, isNull);
    expect(s.sessions.single.attached, true);
    expect(s.sessions.single.spawned, true);
    var changed = 0;
    s.addListener(() => changed++);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(
          attached: 1,
          spawn: {},
          windows: [
            const TmuxWindow(
              panes: [
                TmuxPane(
                  agent: PaneAgent(kind: 'claude', sessionId: 'same'),
                ),
                TmuxPane(
                  agent: PaneAgent(kind: 'codex', sessionId: 'other-record'),
                ),
              ],
            ),
          ],
        ),
      ],
    );
    expect(s.projects.single.history.first.openIn, isNull);
    expect(changed, 1, reason: 'a history-only association change must rebuild the page');
  });

  testWidgets('start waits for the snapshot, stalls at twenty seconds and recognizes the agent permanently', (
    tester,
  ) async {
    backend.snapshot.value = const TmuxSnapshot();
    final s = build();
    await tester.pump();
    final pending = s.start(AgentKind.pi, '/app');
    await tester.pump();
    expect(backend.launchRequests.single.toJson(), {'agent': 'pi', 'cwd': '/app', 'cols': 120, 'rows': 36});
    var completed = false;
    unawaited(pending.then((_) => completed = true));
    expect(completed, false);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1', agent: false)]);
    await tester.pump();
    expect((await pending).sessionId, r'$1');
    expect(s.sessions.single.launching, AgentKind.pi);
    expect(s.sessions.single.stalled, false);
    var changed = 0;
    s.addListener(() => changed++);
    clock = clock.add(const Duration(seconds: 20));
    await tester.pump(const Duration(seconds: 20));
    expect(s.sessions.single.stalled, true);
    expect(changed, 1);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(name: 'ph-new-1', kind: 'pi')],
    );
    expect(s.sessions.single.launching, isNull);
    expect(s.sessions.single.stalled, false);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1', agent: false)]);
    expect(s.sessions.single.launching, isNull);
    s.dispose();
  });

  testWidgets('an agent that reports itself shows only with a state or a record; Codex with its process', (
    tester,
  ) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1', agent: false)]);
    final s = build();
    await tester.pump();
    TmuxSnapshot bare(String kind, {String? state, String? transcript, DateTime? created}) => TmuxSnapshot(
      sessions: [
        testSession(
          name: 'ph-new-1',
          created: created,
          kind: kind,
          state: state,
          sessionId: null,
          transcript: transcript,
        ),
      ],
    );
    expect((await s.start(AgentKind.agy, '/app')).sessionId, r'$1');
    // agy's trust dialog: the process, no state, no record (ADR-0068 L1).
    backend.snapshot.value = bare('agy');
    expect(s.sessions.single.launching, AgentKind.agy);
    clock = clock.add(const Duration(seconds: 20));
    await tester.pump(const Duration(seconds: 20));
    expect(s.sessions.single.stalled, true, reason: 'the stall explains trust and login dialogs');
    backend.snapshot.value = bare('agy', state: 'idle');
    expect(s.sessions.single.launching, isNull, reason: 'agy has no record before its first message');

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(name: 'ph-new-1', created: epoch, agent: false)],
    );
    expect((await s.start(AgentKind.claude, '/app')).sessionId, r'$1');
    backend.snapshot.value = bare('claude', created: epoch);
    expect(s.sessions.single.launching, AgentKind.claude);
    backend.snapshot.value = bare('claude', created: epoch, transcript: '/records/new.jsonl');
    expect(s.sessions.single.launching, isNull);

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1', agent: false)]);
    expect((await s.start(AgentKind.codex, '/app')).sessionId, r'$1');
    backend.snapshot.value = bare('codex');
    expect(s.sessions.single.launching, isNull, reason: 'Codex says nothing before its first turn');
    s.dispose();
  });

  testWidgets('start timeout, disappearance, identity replacement and disposal release pending work', (tester) async {
    backend.snapshot.value = const TmuxSnapshot();
    final s = build();
    await tester.pump();
    final timedOut = s.start(AgentKind.claude, '/app');
    await tester.pump();
    await tester.pump(const Duration(seconds: 10));
    expect((await timedOut).why, NotStarted.failed);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1', agent: false)]);
    expect((await s.start(AgentKind.claude, '/app')).sessionId, r'$1');
    expect(s.sessions.single.launching, AgentKind.claude);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(name: 'ph-new-1', created: epoch, agent: false)],
    );
    expect(s.sessions.single.launching, isNull);
    backend.snapshot.value = const TmuxSnapshot();
    final disposed = s.start(AgentKind.claude, '/app');
    await tester.pump();
    s.dispose();
    expect((await disposed).why, NotStarted.failed);
  });

  test('start errors and offline map to the public results', () async {
    final s = await load();
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    expect((await s.start(AgentKind.claude, '/app')).why, NotStarted.offline);
    expect(backend.launchRequests, isEmpty);
    reconnect();
    await flush();
    backend.onLaunchStart = (_) async => throw const RpcError(-1, 'not_found');
    expect((await s.start(AgentKind.claude, '/app')).why, NotStarted.noFolder);
    backend.onLaunchStart = (_) async => throw const RpcError(-1, 'unsupported');
    expect((await s.start(AgentKind.claude, '/app')).why, NotStarted.failed);
    backend.onLaunchStart = (_) async => throw const LinkFailure('lost');
    expect((await s.start(AgentKind.claude, '/app')).why, NotStarted.failed);
    backend.onLaunchStart = (_) async => throw const RpcError(-32601, null);
    expect((await s.start(AgentKind.claude, '/app')).why, NotStarted.oldHelper);
    expect(s.launching, Launching.oldHelper);
    final count = backend.launchRequests.length;
    expect((await s.start(AgentKind.claude, '/app')).why, NotStarted.oldHelper);
    expect(backend.launchRequests.length, count);
  });

  test('close requires the snapshot identity and maps not_found without retrying', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    final s = await load();
    expect(await s.close('gone'), Closed.gone);
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    expect(await s.close(r'$1'), Closed.offline);
    reconnect();
    await flush();
    backend.snapshot.value = const TmuxSnapshot(
      sessions: [TmuxSession(id: r'$1', name: 'missing-created')],
    );
    expect(await s.close(r'$1'), Closed.failed);
    expect(backend.killRequests, isEmpty);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'renamed')]);
    expect(await s.close(r'$1'), Closed.closed);
    expect(backend.killRequests.single.toJson(), {'name': 'renamed', 'id': r'$1', 'created': '2026-11-13T12:00:00Z'});
    backend.onKill = (_) async => throw const RpcError(-1, 'not_found');
    expect(await s.close(r'$1'), Closed.gone);
    backend.onKill = (_) async => throw const RpcError(-1, 'internal_error');
    expect(await s.close(r'$1'), Closed.failed);
    backend.onKill = (_) async => throw const LinkFailure('lost');
    expect(await s.close(r'$1'), Closed.failed);
  });

  for (final end in ['record', 'process', 'gone', 'identity']) {
    test('resumed Codex reads its historical record until $end and sends without it', () async {
      backend.snapshot.value = const TmuxSnapshot();
      backend.onList = (_) async => [
        SessionRecord(agent: 'claude', id: 'resume', transcriptPath: '/wrong-kind', updatedAt: epoch),
        SessionRecord(agent: 'codex', id: 'resume', transcriptPath: '/saved/rollout.jsonl', updatedAt: epoch),
      ];
      final s = await load();
      final chats = LiveChats(backend: backend, resumedCodexPath: s.resumedCodexPath);
      addTearDown(chats.dispose);
      backend.onLaunchStart = (_) async {
        backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1', agent: false)]);
        return const LaunchStartResult(name: 'ph-new-1');
      };
      expect((await s.start(AgentKind.codex, '/app', resume: 'resume')).sessionId, r'$1');
      expect(backend.launchRequests.single.resume, 'resume');
      final h = chats.open(r'$1');
      backend.snapshot.value = TmuxSnapshot(
        sessions: [testSession(kind: 'codex', state: null, sessionId: null, transcript: null)],
      );
      expect(h.error, isNull);
      final feed = backend.feeds.single;
      expect(feed.path, '/saved/rollout.jsonl');
      feed.add(const ChatUpdate(reset: true, rows: [ChatRow(offset: 0, text: 'Previous turn')]));
      expect(h.state.rows.single.text, 'Previous turn');
      expect((await h.send('Continue')).sent, true);
      expect(backend.sendRequests.last.transcriptPath, isNull);
      if (end == 'record') {
        backend.snapshot.value = TmuxSnapshot(
          sessions: [testSession(kind: 'codex', transcript: '/actual.jsonl')],
        );
        expect(backend.feeds.last.path, '/actual.jsonl');
        await h.send('Again');
        expect(backend.sendRequests.last.transcriptPath, '/actual.jsonl');
      } else if (end == 'process') {
        backend.snapshot.value = TmuxSnapshot(
          sessions: [testSession(kind: 'codex', pid: 11, transcript: null, sessionId: null)],
        );
        expect(h.error, isNull);
        expect(h.state.rows, isEmpty);
      } else if (end == 'gone') {
        backend.snapshot.value = const TmuxSnapshot();
      } else {
        backend.snapshot.value = TmuxSnapshot(
          sessions: [testSession(kind: 'codex', created: epoch, transcript: null, sessionId: null)],
        );
      }
      expect(s.resumedCodexPath(r'$1'), isNull);
      expect(feed.closed, true);
      h.close();
    });
  }
}
