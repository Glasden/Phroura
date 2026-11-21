import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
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
}
