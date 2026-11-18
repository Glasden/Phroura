import 'dart:ui';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/live_sessions.dart';
import 'package:phroura/service/steps_text.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

void main() {
  late FakeBackend backend;
  late MemoryStorage storage;
  late DateTime clock;
  late LiveSessions source;
  final l = lookupL10n(const Locale('zh'));
  Future<void> start() async {
    source = LiveSessions(backend: backend, storage: storage, l: l, now: () => clock);
    await source.ready;
    await flush();
  }

  setUp(() {
    backend = FakeBackend();
    storage = MemoryStorage();
    clock = epoch;
  });
  tearDown(() {
    source.dispose();
    backend.dispose();
  });

  test('states, title fallbacks, messages order and semantic notifications', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(id: r'$shell', agent: false),
        testSession(id: r'$idle'),
        testSession(id: r'$run', state: 'running'),
        testSession(id: r'$wait', state: 'waiting'),
        testSession(id: r'$dialog', state: 'waiting', waiting: 'dialog'),
        testSession(id: r'$error'),
        testSession(id: r'$unknown', kind: 'codex', state: null),
        testSession(id: r'$agy', kind: 'agy', sessionId: null, transcript: null, state: 'idle'),
      ],
    );
    backend.turns.value = {
      r'%$wait': testTurns([], id: r'$wait', lastAt: epoch.subtract(const Duration(minutes: 5))),
      r'%$run': testTurns([
        TurnSummary(
          startedAt: epoch.subtract(const Duration(minutes: 2)),
          steps: 3,
          step: TurnStep(tool: 'Read', summary: '/home/u/app/main.dart', at: epoch),
        ),
      ], id: r'$run'),
      r'%$error': testTurns([
        TurnSummary(
          startedAt: epoch.subtract(const Duration(minutes: 4)),
          endedAt: epoch,
          end: TurnEnding.error,
          error: 'API Error',
        ),
      ], id: r'$error'),
    };
    backend.onList = (_) async => [
      SessionRecord(agent: 'claude', id: 'conversation', title: 'Record title', updatedAt: epoch),
    ];
    await start();
    final states = {for (final s in source.sessions) s.id: s.state};
    expect(states.values, [
      SessionState.noAgent,
      SessionState.idle,
      SessionState.running,
      SessionState.waiting,
      SessionState.dialog,
      SessionState.error,
      SessionState.idle,
      SessionState.idle,
    ]);
    expect(source.sessions[1].title, 'Record title');
    expect(source.sessions[5].preview, 'API Error');
    expect(source.sessions[2].step!.object, 'main.dart');
    expect(source.sessions[2].steps, 3);
    final ordered = messagesOrder(source.sessions);
    expect(ordered.take(3).map((s) => s.id), [r'$wait', r'$error', r'$run']);
    var notifications = 0;
    source.addListener(() => notifications++);
    backend.snapshot.value = TmuxSnapshot.fromJson(backend.snapshot.value!.toJson());
    backend.turns.value = Map.of(backend.turns.value);
    expect(notifications, 0);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(id: r'$spawn', spawn: {'name': 'Child'}),
      ],
    );
    expect(source.sessions.single.title, 'Record title');
    backend.onList = (_) async => [];
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(id: r'$different', spawn: {'name': 'Child'}),
      ],
    );
    await flush();
    expect(source.sessions.single.title, 'Child');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    expect(source.sessions.single.title, 'ph-test-1');
  });

  test('deepest project, history, candidates, mutations and persistence', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(path: '/home/u/app/sub'),
        testSession(id: r'$2', path: '/home/u/app/sub'),
        testSession(id: r'$3', path: '/scratch'),
      ],
    );
    backend.onList = (_) async => [
      SessionRecord(cwd: '/home/u/app/sub/src', title: 'nested', agent: 'claude', updatedAt: epoch),
      SessionRecord(cwd: '/old', title: 'expired', updatedAt: epoch.subtract(const Duration(days: 31))),
      SessionRecord(cwd: '/scratch', title: 'scratch', updatedAt: epoch.subtract(const Duration(days: 1))),
      SessionRecord(cwd: '/history', title: 'history', updatedAt: epoch),
    ];
    await start();
    expect(source.candidates.map((c) => c.path).take(2), ['/home/u/app/sub', '/scratch']);
    expect(source.candidates.first.sessions, 2);
    expect(source.candidates.any((c) => c.path == '/old'), isFalse);
    source.addProject('/home/u/app/', name: 'App');
    source.addProject('/home/u/app/sub', name: 'Sub');
    source.addProject('/home/u/app/sub/');
    expect(source.projects.length, 2);
    expect(source.sessions.first.project, 'Sub');
    expect(source.projects.last.history.single.title, 'nested');
    expect(source.projects.first.history, isEmpty);
    expect(source.candidates.any((c) => c.path == '/home/u/app/sub'), isFalse);
    source.renameProject('/home/u/app/sub', 'Nested');
    source.pinProject('/home/u/app/sub', true);
    source.pinProject('/home/u/app', true);
    expect(projectsOrder(source.projects).map((p) => p.name), ['Nested', 'App']);
    await source.persisted;
    source.dispose();
    await start();
    expect(source.sessions.first.project, 'Nested');
    expect(projectsOrder(source.projects).first.path, '/home/u/app/sub');
    source.pinProject('/home/u/app/sub', false);
    source.removeProject('/home/u/app/sub');
    expect(source.sessions.first.project, 'App');
    expect(source.projects.single.history.single.title, 'nested');
    await source.persisted;
    source.dispose();
    await start();
    expect(source.projects.single.name, 'App');
  });

  test('unread baseline, newer end, seen, persisted mark and reused session identity', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    backend.turns.value = {
      r'%$1': testTurns([
        TurnSummary(endedAt: epoch.subtract(const Duration(minutes: 1)), end: TurnEnding.done, reply: '**Old**'),
      ]),
    };
    await start();
    expect(source.sessions.single.unread, isFalse);
    clock = epoch.add(const Duration(minutes: 2));
    backend.turns.value = {
      r'%$1': testTurns([
        TurnSummary(
          startedAt: epoch,
          endedAt: epoch.add(const Duration(minutes: 1)),
          end: TurnEnding.done,
          reply: '**New**',
          files: 2,
        ),
      ]),
    };
    expect(source.sessions.single.unread, isTrue);
    expect(source.sessions.single.preview, 'New');
    expect(source.sessions.single.filesChanged, 2);
    await source.persisted;
    source.dispose();
    await start();
    expect(source.sessions.single.unread, isTrue);
    source.markSeen(r'$1');
    expect(source.sessions.single.unread, isFalse);
    await source.persisted;
    source.dispose();
    await start();
    expect(source.sessions.single.unread, isFalse);
    backend.snapshot.value = const TmuxSnapshot();
    await source.persisted;
    expect(storage.values['live.seen.v1'], '{}');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(created: clock)]);
    expect(source.sessions.single.unread, isFalse);
  });

  test('initial wait uses lastAt; observed transition uses clock and keeps last event after answering', () async {
    final earlier = epoch.subtract(const Duration(minutes: 3));
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    backend.turns.value = {
      r'%$1': testTurns([TurnSummary(startedAt: earlier)], lastAt: earlier),
    };
    await start();
    expect(source.sessions.single.waitingSince, earlier);
    clock = epoch.add(const Duration(minutes: 1));
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'running')]);
    expect(source.sessions.single.waitingSince, isNull);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    expect(source.sessions.single.waitingSince, clock);
    backend.turns.value = Map.of(backend.turns.value);
    expect(source.sessions.single.waitingSince, clock);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'running')]);
    expect(source.sessions.single.lastEventAt, clock);
  });

  test('activity start/end/error/wait, deduplication, persistence and removed sessions', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    final started = epoch.subtract(const Duration(minutes: 5));
    final ended = epoch.subtract(const Duration(minutes: 4));
    backend.turns.value = {
      r'%$1': testTurns([
        TurnSummary(
          startedAt: started,
          prompt: 'Fix',
          endedAt: ended,
          end: TurnEnding.done,
          reply: '**Fixed**. Done.',
          durationMs: 60000,
          added: 2,
          removed: 1,
          files: 1,
        ),
        TurnSummary(startedAt: ended, endedAt: epoch, end: TurnEnding.error, error: 'API error'),
      ], lastAt: epoch),
    };
    await start();
    expect(source.activity.length, 5);
    expect(source.activity.where((e) => e.kind == ActivityKind.turnEnded).single.text, 'Fixed. Done.');
    final event = source.activity.where((e) => e.kind == ActivityKind.turnEnded).single;
    expect(event.took, const Duration(minutes: 1));
    expect((event.added, event.removed, event.files), (2, 1, 1));
    backend.turns.value = Map.of(backend.turns.value);
    expect(source.activity.length, 5);
    await source.persisted;
    source.dispose();
    await start();
    expect(source.activity.length, 5);
    backend.snapshot.value = const TmuxSnapshot();
    expect(source.activity.length, 5);
    await source.persisted;
    source.dispose();
    await start();
    expect(source.activity.length, 5);
  });

  test('mismatched summaries ignored and disconnected view retained', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'running')]);
    backend.turns.value = {
      r'%$1': testTurns([TurnSummary(startedAt: epoch, reply: 'wrong', steps: 9)], path: '/old'),
    };
    await start();
    expect(source.sessions.single.lastEventAt, isNull);
    expect(source.sessions.single.steps, 0);
    expect(source.activity, isEmpty);
    final old = source.sessions.single;
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    expect(source.sessions.single, same(old));
    backend.snapshot.value = null;
    expect(source.sessions.single, same(old));
  });

  testWidgets('history refreshes on session set, reconnect and five minute timer', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    source = LiveSessions(backend: backend, storage: storage, l: l, now: () => clock);
    await tester.pump();
    expect(backend.listRequests.length, 1);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'renamed')]);
    await tester.pump();
    expect(backend.listRequests.length, 1);
    clock = clock.add(const Duration(minutes: 5));
    await tester.pump(const Duration(minutes: 5));
    expect(backend.listRequests.length, 2);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(),
        testSession(id: r'$2'),
      ],
    );
    await tester.pump();
    expect(backend.listRequests.length, 3);
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    backend.status.value = const LinkStatus(phase: LinkPhase.online);
    await tester.pump();
    expect(backend.listRequests.length, 4);
    expect(backend.listRequests.last.since, clock.subtract(const Duration(days: 30)));
    source.dispose();
  });

  testWidgets('a turn that ends, or a conversation working untitled, lists the conversations again', (tester) async {
    var titled = false;
    backend.onList = (_) async => [
      if (titled) SessionRecord(agent: 'claude', id: 'conversation', title: 'Fix the login page', updatedAt: epoch),
    ];
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'running')]);
    source = LiveSessions(backend: backend, storage: storage, l: l, now: () => clock);
    await tester.pump();
    expect(backend.listRequests.length, 1);
    expect(source.sessions.single.title, 'ph-test-1');
    // Working with no title: its prompt is down by now, asked once.
    titled = true;
    await tester.pump(LiveSessions.titleDelay);
    expect(backend.listRequests.length, 2);
    expect(source.sessions.single.title, 'Fix the login page');
    backend.turns.value = {
      r'%$1': testTurns([TurnSummary(startedAt: epoch, steps: 2)]),
    };
    await tester.pump(LiveSessions.titleDelay);
    expect(backend.listRequests.length, 2);
    // The turn ends: listed again, as the title may have changed.
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    await tester.pump();
    expect(backend.listRequests.length, 2);
    await tester.pump(LiveSessions.titleDelay);
    expect(backend.listRequests.length, 3);
    // Idle to idle is no turn's end.
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(attached: 1)]);
    await tester.pump(LiveSessions.titleDelay);
    expect(backend.listRequests.length, 3);
    // An untitled conversation that stays so is not asked about again.
    titled = false;
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(state: 'running', sessionId: 'other')],
    );
    await tester.pump(LiveSessions.titleDelay);
    expect(backend.listRequests.length, 4);
    backend.turns.value = {
      r'%$1': testTurns([TurnSummary(startedAt: epoch, steps: 3)]),
    };
    await tester.pump(LiveSessions.titleDelay);
    expect(backend.listRequests.length, 4);
    source.dispose();
  });

  test('activity retains the newest 200 across successive summaries and restart', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    await start();
    for (var i = 0; i < 105; i++) {
      backend.turns.value = {
        r'%$1': testTurns([
          TurnSummary(
            startedAt: epoch.add(Duration(seconds: 2 * i)),
            endedAt: epoch.add(Duration(seconds: 2 * i + 1)),
            end: TurnEnding.done,
          ),
        ]),
      };
    }
    expect(source.activity.length, 200);
    expect(source.activity.first.at, epoch.add(const Duration(seconds: 209)));
    expect(source.activity.last.at, epoch.add(const Duration(seconds: 10)));
    await source.persisted;
    source.dispose();
    await start();
    expect(source.activity.length, 200);
  });

  test('history failures are nonfatal and initial waiting without summary uses clock', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    backend.onList = (_) async => throw const LinkFailure('offline');
    await start();
    expect(source.sessions.single.waitingSince, clock);
    expect(source.sessions.single.title, 'ph-test-1');
    source.addProject('/home/u/app');
    expect(source.projects.single.history, isEmpty);
  });

  test('step text uses existing verbs and chat path abbreviation', () async {
    await start();
    final view = stepView(
      const TurnStep(tool: 'Edit', summary: '/home/u/app/a.dart'),
      l,
      cwd: '/home/u/app',
    );
    expect((view.verb, view.object, view.brief), ('编辑', 'a.dart', '编辑'));
    expect(stepView(const TurnStep(tool: 'Read', summary: '/root/other.txt'), l).object, '~/other.txt');
    expect(stepView(const TurnStep(tool: 'exec_command', summary: 'go test ./...'), l).verb, l.chatVerbRun);
    final code = stepView(const TurnStep(tool: 'REPL', title: 'Run the tests'), l);
    expect((code.verb, code.object, code.brief), ('Run the tests', null, 'Run the tests'));
    expect(stepView(const TurnStep(tool: 'REPL'), l).verb, l.chatVerbCode);
    // A tool of no known kind goes by its name, an MCP tool's without its server's.
    expect(stepView(const TurnStep(tool: 'ToolSearch', summary: 'x'), l).verb, 'ToolSearch');
    expect(stepView(const TurnStep(tool: 'mcp__codegraph__codegraph_explore'), l).verb, 'codegraph_explore');
  });

  test('the search over conversations: the agents it can search, as a page of entries (ADR-0074)', () async {
    backend.onLaunchGet = () async => const LaunchGetResult(
      agents: [
        LaunchAgent(kind: 'claude', command: 'claude', roots: ['~/.claude'], source: 'terminal'),
        LaunchAgent(kind: 'pi', command: 'pi', roots: ['~/.pi'], source: 'default'),
        LaunchAgent(kind: 'codex', command: 'codex', roots: ['~/.codex'], source: 'default'),
      ],
    );
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(id: r'$open', sessionId: 'c-open')],
    );
    backend.onSessionsSearch = (p) async => SessionsSearchResult(
      conversations: [
        SearchConversation(
          record: SessionRecord(
            agent: 'claude',
            id: 'c-open',
            cwd: '/home/u/app',
            title: 'Tags',
            updatedAt: epoch,
            transcriptPath: '/home/u/.claude/projects/-home-u-app/c-open.jsonl',
          ),
          hits: [
            ChatSearchHit.fromJson(const {'offset': 10, 'index': 0, 'kind': 'user', 'match': 'tag'}),
          ],
          more: true,
        ),
      ],
      next: 'cursor-2',
    );
    await start();
    final since = epoch.subtract(const Duration(days: 30));
    final page = await source.searchContent('tag', since: since, cursor: 'cursor-1');
    final p = backend.sessionsSearchRequests.single;
    expect(p.text, 'tag');
    expect(p.since, since);
    expect(p.before, isNull);
    expect(p.cursor, 'cursor-1');
    expect(p.roots, {
      'claude': ['~/.claude'],
      'codex': ['~/.codex'],
    }, reason: 'pi is not searched');
    expect(page.next, 'cursor-2');
    final found = page.conversations.single;
    expect(found.entry.title, 'Tags');
    expect(found.entry.path, '/home/u/.claude/projects/-home-u-app/c-open.jsonl');
    expect(found.entry.openIn, r'$open', reason: 'a pane has it open');
    expect(found.hits.single.offset, 10);
    expect(found.more, isTrue);
  });
}
