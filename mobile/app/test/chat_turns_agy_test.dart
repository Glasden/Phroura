import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/chat_view.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/fake_backend.dart';
import 'support/shots.dart';

void main() {
  test('wake begins a turn; info remains in that turn', () {
    var offset = 0;
    ChatRow row(String kind, Map<String, Object?> fields) =>
        ChatRow.fromJson({'offset': offset += 10, 'kind': kind, ...fields});
    final user = row('user', {'text': 'go', 'at': '2026-11-16T10:00:00Z'});
    final done = row('text', {'text': 'done'});
    final wake = row('notice', {'notice': 'wake', 'text': 'child reply', 'at': '2026-11-16T10:00:10Z'});
    final info = row('notice', {'notice': 'info', 'text': 'still this turn'});
    final ack = row('text', {'text': 'ack', 'at': '2026-11-16T10:00:13Z'});
    final end = row('notice', {'notice': 'turnEnd'});
    final task = row('notice', {'notice': 'task', 'toolId': 's11', 'text': 'task finished'});
    final tr = Transcript([
      user,
      done,
      wake,
      info,
      ack,
      end,
      task,
      row('text', {'text': 'working'}),
    ]);
    expect(tr.turns, hasLength(3));
    expect(tr.turns[0].user, same(user));
    expect(tr.turns[0].end, TurnEnd.done);
    final t = tr.turns[1];
    expect(t.user, isNull);
    expect(t.notice, same(wake));
    expect(t.rows, contains(info));
    expect(t.startedAt, DateTime.utc(2026, 11, 16, 10, 0, 10));
    expect(t.took, const Duration(seconds: 3));
    expect(t.end, TurnEnd.done);
    expect(tr.turnOf(wake), same(t));
    expect(tr.turnOf(info), same(t));
    expect(tr.turns[2].notice, same(task));
    expect(tr.turns[2].end, TurnEnd.open);
    expect(Transcript([wake]).turns.single.notice, same(wake));
  });

  test('native tool names classify and count successful file changes', () {
    const groups = {
      ToolKind.read: ['read_file', 'view_file'],
      ToolKind.write: ['write_file', 'write_to_file'],
      ToolKind.edit: ['edit_file', 'replace_file_content', 'multi_replace_file_content'],
      ToolKind.run: ['run_command'],
    };
    for (final entry in groups.entries) {
      for (final tool in entry.value) {
        expect(toolKind(tool), entry.key, reason: tool);
        var offset = 0;
        ChatRow row(String kind, Map<String, Object?> fields) =>
            ChatRow.fromJson({'offset': offset += 10, 'kind': kind, ...fields});
        final tr = Transcript([
          row('user', {'text': 'go'}),
          row('toolUse', {'tool': tool, 'toolId': 's1', 'summary': '/a'}),
          row('toolResult', {'toolId': 's1', 'added': 3, 'removed': 1}),
          row('toolUse', {'tool': tool, 'toolId': 's2', 'summary': '/failed'}),
          row('toolResult', {'toolId': 's2', 'error': true}),
        ]);
        final changes = tr.turns.single.changes;
        if (entry.key == ToolKind.write || entry.key == ToolKind.edit) {
          expect(changes, hasLength(1));
          expect(changes.single.path, '/a');
          expect(changes.single.added, 3);
          expect(changes.single.removed, 1);
        } else {
          expect(changes, isEmpty);
        }
      }
    }
  });

  test('inferred interrupted turn ids mark open turns without overriding replies', () {
    const user1 = ChatRow(offset: 10, kind: 'user', text: 'first');
    const user2 = ChatRow(offset: 20, kind: 'user', text: 'second');
    const reply2 = ChatRow(offset: 30, kind: 'text', text: 'answered');
    const end2 = ChatRow(offset: 40, kind: 'notice', notice: 'turnEnd');
    final openId = Transcript(const [user1]).turns.single.id;
    final answeredId = Transcript(const [user1, user2, reply2]).turns.last.id;
    final trOpenReply = Transcript(const [user1, user2, reply2], interrupted: {openId, answeredId});
    expect(trOpenReply.turns[0].end, TurnEnd.interrupted);
    expect(trOpenReply.turns[1].end, TurnEnd.open);
    final trDoneReply = Transcript(const [user1, user2, reply2, end2], interrupted: {openId, answeredId});
    expect(trDoneReply.turns[1].end, TurnEnd.done);
  });

  testWidgets('agy unfinished turn shows 已中断 on running -> idle even without tool steps, and clears on reply', (
    tester,
  ) async {
    const id = 'agy-run';
    final store = chatStore(
      sessions: [
        SessionView(
          id: id,
          name: 'ph-atlas-agy-1',
          title: '中断测试',
          project: 'atlas',
          path: '/home/u/atlas',
          created: fixedNow,
          agent: AgentKind.agy,
          state: SessionState.running,
        ),
      ],
    );
    await pumpChat(tester, store, id);
    final chat = chatOf(store, id);
    chat.state.apply(
      const ChatUpdate(
        reset: true,
        rows: [ChatRow(offset: 1, kind: 'user', text: 'run long command')],
      ),
    );
    chat.notifyListeners();
    await settle(tester);
    expect(find.text('已中断'), findsNothing);

    final sessions = store.sessions as FakeSessions;
    sessions.sessions = [
      SessionView(
        id: id,
        name: 'ph-atlas-agy-1',
        title: '中断测试',
        project: 'atlas',
        path: '/home/u/atlas',
        created: fixedNow,
        agent: AgentKind.agy,
        state: SessionState.idle,
      ),
    ];
    await settle(tester);
    expect(find.text('已中断'), findsOneWidget);

    // Late reply arriving from SQLite clears the inferred interrupted line.
    chat.state.apply(
      const ChatUpdate(
        rows: [ChatRow(offset: 2, kind: 'text', text: 'completed')],
      ),
    );
    chat.notifyListeners();
    await settle(tester);
    expect(find.text('已中断'), findsNothing);
    expect(find.text('completed'), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('an idle ahead of its turn\'s rows marks that turn, not a later one in the same batch', (tester) async {
    const id = 'agy-batch';
    SessionView sessionOf(SessionState st) => SessionView(
      id: id,
      name: 'ph-atlas-agy-1',
      title: '中断测试',
      project: 'atlas',
      path: '/home/u/atlas',
      created: fixedNow,
      agent: AgentKind.agy,
      state: st,
    );
    final store = chatStore(sessions: [sessionOf(SessionState.running)]);
    await pumpChat(tester, store, id);
    final chat = chatOf(store, id);
    chat.state.apply(
      const ChatUpdate(
        reset: true,
        rows: [
          ChatRow(offset: 1, kind: 'user', text: 'earlier'),
          ChatRow(offset: 2, kind: 'text', text: 'done'),
          ChatRow(offset: 3, kind: 'notice', notice: 'turnEnd'),
        ],
      ),
    );
    chat.notifyListeners();
    await settle(tester);
    (store.sessions as FakeSessions).sessions = [sessionOf(SessionState.idle)];
    await settle(tester);
    expect(find.text('已中断'), findsNothing);
    chat.state.apply(
      const ChatUpdate(
        start: 3,
        end: 3,
        rows: [
          ChatRow(offset: 4, kind: 'user', text: 'stopped'),
          ChatRow(offset: 5, kind: 'user', text: 'next, still to start'),
        ],
      ),
    );
    chat.notifyListeners();
    await settle(tester);
    expect(find.text('已中断'), findsOneWidget);
    final mark = tester.getTopLeft(find.text('已中断')).dy;
    expect(mark, greaterThan(tester.getTopLeft(find.text('stopped')).dy));
    expect(mark, lessThan(tester.getTopLeft(find.text('next, still to start')).dy));
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('after switching between two running records, the new one\'s own interrupt still shows', (tester) async {
    const id = r'$1';
    const recordA =
        '/home/u/.gemini/antigravity-cli/brain/8f3c2a00-0000-4000-8000-00000000000a/.system_generated/logs/transcript_full.jsonl';
    const recordB =
        '/home/u/.gemini/antigravity-cli/brain/8f3c2a00-0000-4000-8000-00000000000b/.system_generated/logs/transcript_full.jsonl';
    SessionView sessionOf(SessionState st) => SessionView(
      id: id,
      name: 'ph-atlas-agy-2',
      title: '切换测试',
      project: 'atlas',
      path: '/home/u/atlas',
      created: fixedNow,
      agent: AgentKind.agy,
      state: st,
    );
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: id, name: 'ph-atlas-agy-2', kind: 'agy', state: 'running', transcript: recordA)],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    final store = chatStore(chats: chats, sessions: [sessionOf(SessionState.running)]);
    await pumpChat(tester, store, id);
    backend.feeds.last.add(
      const ChatUpdate(
        reset: true,
        rows: [ChatRow(offset: 0, kind: 'user', text: 'in record A')],
      ),
    );
    await settle(tester);

    // B runs too: nothing in the session's row changes.
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(id: id, name: 'ph-atlas-agy-2', kind: 'agy', state: 'running', transcript: recordB)],
    );
    await settle(tester);
    backend.feeds.last.add(
      const ChatUpdate(
        reset: true,
        rows: [ChatRow(offset: 0, kind: 'user', text: 'in record B')],
      ),
    );
    await settle(tester);
    expect(find.text('in record B'), findsOneWidget);
    expect(find.text('已中断'), findsNothing);

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(id: id, name: 'ph-atlas-agy-2', kind: 'agy', state: 'idle', transcript: recordB)],
    );
    (store.sessions as FakeSessions).sessions = [sessionOf(SessionState.idle)];
    await settle(tester);
    expect(find.text('已中断'), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets(
    'agy ignores stateKnown=false, handles state before USER_INPUT, clears on reset, isolates search window across next turn, and isolates conversation switches',
    (tester) async {
      const id = r'$1';
      const recordA =
          '/home/u/.gemini/antigravity-cli/brain/8f3c2a00-0000-4000-8000-000000000001/.system_generated/logs/transcript_full.jsonl';
      const recordB =
          '/home/u/.gemini/antigravity-cli/brain/8f3c2a00-0000-4000-8000-000000000002/.system_generated/logs/transcript_full.jsonl';
      SessionView sessionOf(SessionState st, {bool known = true}) => SessionView(
        id: id,
        name: 'ph-atlas-agy-2',
        title: '边界测试',
        project: 'atlas',
        path: '/home/u/atlas',
        created: fixedNow,
        agent: AgentKind.agy,
        state: st,
        stateKnown: known,
      );

      final backend = FakeBackend()
        ..snapshot.value = TmuxSnapshot(
          sessions: [
            testSession(
              id: id,
              name: 'ph-atlas-agy-2',
              kind: 'agy',
              state: 'running',
              sessionId: null,
              transcript: null,
            ),
          ],
        );
      final chats = LiveChats(backend: backend);
      addTearDown(() {
        chats.dispose();
        backend.dispose();
      });

      final store = chatStore(chats: chats, sessions: [sessionOf(SessionState.running)]);
      await pumpChat(tester, store, id);
      final sessions = store.sessions as FakeSessions;
      ChatHandle viewHandle() => tester.widget<ChatView>(find.byType(ChatView)).handle;

      // 0. Empty pre-record Chat: running -> idle arrives before recordA exists and before initial empty + non-empty resets.
      sessions.sessions = [sessionOf(SessionState.idle)];
      await settle(tester);
      backend.snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: id, name: 'ph-atlas-agy-2', kind: 'agy', state: 'idle', transcript: recordA)],
      );
      await settle(tester);
      var feed = backend.feeds.last;
      feed.add(const ChatUpdate(reset: true, rows: []));
      await settle(tester);
      feed.add(
        const ChatUpdate(
          reset: true,
          start: 10000,
          rows: [ChatRow(offset: 10000, kind: 'user', text: 'pre-record first turn')],
        ),
      );
      await settle(tester);
      expect(find.text('已中断'), findsOneWidget);

      // Configure search/history on feed for recordA so the historical stretch stays genuinely windowed (s.end < _start).
      sessions.sessions = [sessionOf(SessionState.running)];
      await settle(tester);
      feed.onSearch = (text, scope, before) async => ChatSearchResult(
        hits: [
          ChatSearchHit.fromJson(const {'offset': 5, 'index': 0, 'kind': 'user', 'match': 'old'}),
        ],
        start: 0,
        end: 15000,
      );
      feed.onHistory = (before) async => ChatHistoryPage(start: before > 10 ? before - 5 : 0, rows: const []);
      feed.onHistoryAfter = (after) async => ChatHistoryPage(
        start: after,
        end: after + 60,
        rows: [
          for (var i = 0; i < 60; i++)
            ChatRow(
              offset: after + i,
              kind: 'user',
              text: 'old unanswered stretch row ${after + i}\nline two\nline three\nline four',
            ),
        ],
      );

      // 1. Open user turn + transient stateKnown=false mapped to idle -> must NOT show 已中断.
      feed.add(
        const ChatUpdate(
          reset: true,
          start: 10000,
          rows: [ChatRow(offset: 10000, kind: 'user', text: 'turn one')],
        ),
      );
      await settle(tester);
      sessions.sessions = [sessionOf(SessionState.idle, known: false)];
      await settle(tester);
      expect(find.text('已中断'), findsNothing);

      // Real idle (stateKnown=true) after transient unknown -> marks 已中断.
      sessions.sessions = [sessionOf(SessionState.idle, known: true)];
      await settle(tester);
      expect(find.text('已中断'), findsOneWidget);

      // 1b. Consecutive interrupt where Turn 2 running -> idle precedes Turn 2's USER_INPUT row:
      // BOTH Turn 1 and Turn 2 must show 已中断.
      sessions.sessions = [sessionOf(SessionState.running)];
      await settle(tester);
      sessions.sessions = [sessionOf(SessionState.idle)];
      await settle(tester);
      feed.add(
        const ChatUpdate(
          start: 10000,
          end: 10010,
          rows: [ChatRow(offset: 10010, kind: 'user', text: 'turn one-b consecutive esc')],
        ),
      );
      await settle(tester);
      expect(find.text('已中断'), findsNWidgets(2));

      // 2. Non-empty reset reusing offset 10000 clears stale interrupted turn IDs.
      sessions.sessions = [sessionOf(SessionState.running)];
      await settle(tester);
      feed.add(
        const ChatUpdate(
          reset: true,
          start: 10000,
          rows: [
            ChatRow(offset: 10000, kind: 'user', text: 'new conversation turn one'),
            ChatRow(offset: 10010, kind: 'text', text: 'first reply'),
            ChatRow(offset: 10020, kind: 'notice', notice: 'turnEnd'),
          ],
        ),
      );
      await settle(tester);
      expect(find.text('已中断'), findsNothing);

      // 3. running -> idle arrives BEFORE second turn's USER_INPUT row.
      sessions.sessions = [sessionOf(SessionState.idle)];
      await settle(tester);
      expect(find.text('已中断'), findsNothing);
      feed.add(
        const ChatUpdate(
          start: 10020,
          end: 10030,
          rows: [ChatRow(offset: 10030, kind: 'user', text: 'turn two esc')],
        ),
      );
      await settle(tester);
      expect(find.text('已中断'), findsOneWidget);

      // 4. While viewing a search stretch (verified windowed == true), Turn 3 interrupts AND Turn 4 starts before
      // returning to latest: historical slice shows 0 已中断, and returning to latest preserves Turn 3's 已中断!
      sessions.sessions = [sessionOf(SessionState.running)];
      feed.add(
        const ChatUpdate(
          reset: true,
          start: 10000,
          rows: [ChatRow(offset: 10000, kind: 'user', text: 'live turn three')],
        ),
      );
      await settle(tester);
      expect(find.text('已中断'), findsNothing);

      await tester.tap(find.bySemanticsLabel('会话菜单'));
      await settle(tester);
      await tester.tap(find.text('搜索对话'));
      await settle(tester);
      await tester.enterText(find.byType(TextField).last, 'old');
      await tester.pump(const Duration(milliseconds: 350));
      await settle(tester);
      await tester.tap(find.bySemanticsLabel('更早的一个'));
      await settle(tester);
      expect(viewHandle().windowed, isTrue);
      expect(find.textContaining('old unanswered stretch row 5'), findsOneWidget);

      // Live Turn 3 transitions running -> idle while viewing the historical stretch, then Turn 4 starts!
      sessions.sessions = [sessionOf(SessionState.idle)];
      await settle(tester);
      expect(viewHandle().windowed, isTrue);
      expect(find.text('已中断'), findsNothing);

      sessions.sessions = [sessionOf(SessionState.running)];
      feed.add(
        const ChatUpdate(
          start: 10000,
          end: 10040,
          rows: [ChatRow(offset: 10040, kind: 'user', text: 'live turn four')],
        ),
      );
      await settle(tester);
      expect(viewHandle().windowed, isTrue);
      expect(find.text('已中断'), findsNothing);

      // Exit search and return to latest live rows -> BOTH Turn 3 and Turn 4 are visible, and Turn 3 is marked 已中断!
      await tester.tap(find.text('取消'));
      await settle(tester);
      expect(viewHandle().windowed, isTrue);
      expect(find.byType(ToLatestButton), findsOneWidget);
      await tester.tap(find.byType(ToLatestButton));
      await settle(tester);
      expect(viewHandle().windowed, isFalse);
      expect(find.text('live turn three'), findsOneWidget);
      expect(find.text('live turn four'), findsOneWidget);
      expect(find.text('已中断'), findsOneWidget);

      // 5. Switching from running recordA directly to idle recordB must NOT mark recordB's unanswered user turn!
      expect(sessions.sessions.single.state, SessionState.running);
      backend.snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: id, name: 'ph-atlas-agy-2', kind: 'agy', state: 'idle', transcript: recordB)],
      );
      sessions.sessions = [sessionOf(SessionState.idle)];
      await settle(tester);
      final feedB = backend.feeds.last;
      feedB.add(
        const ChatUpdate(
          reset: true,
          start: 0,
          rows: [ChatRow(offset: 0, kind: 'user', text: 'unanswered in record B')],
        ),
      );
      await settle(tester);
      expect(find.text('unanswered in record B'), findsOneWidget);
      expect(find.text('已中断'), findsNothing);

      await tester.pumpWidget(const SizedBox.shrink());
    },
  );
}
