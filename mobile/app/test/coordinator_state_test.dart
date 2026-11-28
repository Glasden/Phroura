import 'dart:ui';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/pages/chat/record_page.dart';
import 'package:phroura/pages/chat/review_state.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/pages/projects/history_page.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/live_sessions.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/merged.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/spawns.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';
import 'support/shots.dart';

void main() {
  Future<LiveSessions> load(FakeBackend backend) async {
    addTearDown(backend.dispose);
    final source = LiveSessions(
      backend: backend,
      storage: MemoryStorage(),
      l: lookupL10n(const Locale('zh')),
      now: () => epoch,
    );
    addTearDown(source.dispose);
    await source.ready;
    await flush();
    return source;
  }

  test('a snapshot role change reaches all session views and notifies listeners', () async {
    final backend = FakeBackend()..snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    final source = await load(backend);
    expect(source.sessions.single.coordinator, isFalse);
    var changes = 0;
    source.addListener(() => changes++);

    backend.snapshot.value = TmuxSnapshot.fromJson({
      'sessions': [
        {...testSession().toJson(), 'role': 'coordinator'},
      ],
    });
    expect(changes, 1);
    final session = source.sessions.single;
    expect(session.coordinator, isTrue);
    expect(session.onServer('srv', 'Server').spawnWaiting(epoch).coordinator, isTrue);

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    expect(changes, 2);
    expect(source.sessions.single.coordinator, isFalse);
  });

  test('launcher capability and conversation role come from their own RPC fields', () async {
    final backend = FakeBackend();
    backend.onLaunchGet = () async => LaunchGetResult.fromJson({
      'agents': [
        {
          'kind': 'claude',
          'command': 'claude',
          'source': 'terminal',
          'roles': ['future'],
        },
        {
          'kind': 'codex',
          'command': 'codex',
          'source': 'terminal',
          'roles': ['coordinator'],
        },
        {'kind': 'pi', 'command': 'pi', 'source': 'terminal'},
      ],
    });
    backend.onList = (_) async => [
      SessionRecord.fromJson({
        'agent': 'claude',
        'id': 'coordinated',
        'updatedAt': epoch.toIso8601String(),
        'role': 'coordinator',
      }),
      SessionRecord.fromJson({'agent': 'claude', 'id': 'ordinary', 'updatedAt': epoch.toIso8601String()}),
    ];
    final source = await load(backend);
    final capabilities = {for (final entry in source.launchers) entry.agent: entry.canCoordinate};
    expect(capabilities, {AgentKind.claude: false, AgentKind.codex: true, AgentKind.pi: false});
    final roles = {for (final entry in source.history) entry.id: entry.onServer('srv').coordinator};
    expect(roles, {'coordinated': true, 'ordinary': false});
  });

  test('start sends the coordinator role and all session sources forward it on resume', () async {
    final backend = FakeBackend()
      ..onList = (_) async => [
        SessionRecord(agent: 'claude', id: 'coordinated', cwd: '/app', updatedAt: epoch, role: 'coordinator'),
        SessionRecord(agent: 'claude', id: 'ordinary', cwd: '/app', updatedAt: epoch),
      ];
    backend.onLaunchStart = (_) async {
      backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-new-1')]);
      return const LaunchStartResult(name: 'ph-new-1');
    };
    final source = await load(backend);
    final name = ValueNotifier<String?>(null);
    addTearDown(name.dispose);
    final server = ServerSessions('srv', source, name: name);
    addTearDown(server.dispose);
    final merged = MergedSessions()..parts = [server];
    addTearDown(merged.dispose);
    final sessions = SpawnSessions(merged, NoSpawns());

    expect((await sessions.start(AgentKind.claude, '/app', coordinator: true)).sessionId, r'srv/$1');
    expect(backend.launchRequests.single.toJson()['role'], 'coordinator');
    expect(backend.launchRequests.single.toJson(), isNot(contains('resume')));
    for (final entry in sessions.history) {
      final started = await sessions.start(entry.agent!, entry.cwd, resume: entry.id, coordinator: entry.coordinator);
      expect(started.sessionId, r'srv/$1');
    }
    final requests = {for (final p in backend.launchRequests.skip(1)) p.resume: p.toJson()};
    expect(requests['coordinated']?['role'], 'coordinator');
    expect(requests['ordinary'], isNot(contains('role')));
  });

  test('invalid_params uses the existing start failure', () async {
    final backend = FakeBackend()..onLaunchStart = (_) async => throw const RpcError(-32602, 'invalid_params');
    final source = await load(backend);
    expect((await source.start(AgentKind.claude, '/app', coordinator: true)).why, NotStarted.failed);
  });

  for (final coordinator in [true, false]) {
    for (final recordPage in [true, false]) {
      final pageName = recordPage ? 'record' : 'project history';
      testWidgets('$pageName resumes the record with coordinator=$coordinator', (tester) async {
        final store = fakeStore(Scenario.typical);
        final sessions = store.sessions as FakeSessions;
        final project = sessions.projects.firstWhere((p) => p.name == 'docs');
        final entry = project.history.firstWhere((e) => e.coordinator == coordinator);
        await pumpApp(
          tester,
          store,
          home: recordPage ? RecordPage(entry: entry) : HistoryPage(project: project),
        );
        if (recordPage) {
          await tester.tap(find.bySemanticsLabel('会话菜单'));
          await settle(tester);
        }
        final resume = find.text('恢复');
        await tester.tap(recordPage ? resume : resume.at(project.history.indexOf(entry)));
        await settle(tester);

        expect(sessions.started.single, (entry.agent, entry.cwd, entry.id));
        expect(sessions.sessions.singleWhere((s) => s.id == r'$100').coordinator, coordinator);
      });
    }
  }

  test('the review demo supplies the coordinator, dispatches and result heads', () {
    final store = fakeStore(Scenario.review);
    final coordinator = store.sessions.sessions.singleWhere((s) => s.coordinator);
    expect(coordinator.name, 'ph-docs-1');
    expect(store.sessions.history.where((e) => e.coordinator), hasLength(1));
    final handle = store.chats.open(coordinator.id);
    addTearDown(handle.close);
    final transcript = Transcript(handle.state.rows, delegations: handle.state.delegations);
    expect(transcript.turns.expand((t) => t.tasks).map((r) => r.name), ['search-tags', 'seed-tags', 'tags-review']);
    expect(transcript.turns.last.heads.whereType<DelegationResultHead>(), hasLength(3));
    final stages = {for (final round in transcript.rounds) round.name: reviewStage(transcript.rounds, round)};
    expect(stages['search-tags']?.kind, ReviewStageKind.fix);
    expect(stages['search-tags']?.findings, 2);
    expect(stages['seed-tags']?.kind, ReviewStageKind.pass);
    expect(stages['tags-review']?.review?.verdict, 'fix');
  });
}
