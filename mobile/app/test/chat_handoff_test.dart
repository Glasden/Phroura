import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// agy Orchestrator's handoffs (ADR-0112).
void main() {
  test('a handoff is part of the work, even last, and starts no turn', () {
    var offset = 0;
    ChatRow row(String kind, Map<String, Object?> fields) => ChatRow.fromJson({'offset': offset += 10, 'kind': kind, ...fields});
    final user = row('user', {'text': 'go'});
    final use = row('toolUse', {'toolId': 's3', 'tool': 'enter_plan_mode'});
    final result = row('toolResult', {'toolId': 's3', 'text': 'Entered plan mode.'});
    final toPlanner = row('notice', {'notice': 'toPlanner', 'text': 'Status report'});
    var tr = Transcript([user, use, result, toPlanner]);
    expect(tr.turns, hasLength(1));
    expect(tr.turns.single.process, contains(toPlanner));
    expect(tr.turns.single.reply, isEmpty);
    final toExecutor = row('notice', {'notice': 'toExecutor', 'text': 'The plan'});
    final done = row('text', {'text': 'Done.'});
    tr = Transcript([user, use, result, toPlanner, toExecutor, done]);
    expect(tr.turns, hasLength(1));
    expect(tr.turns.single.process, containsAll([toPlanner, toExecutor]));
    expect(tr.turns.single.reply, [done]);
  });

  testWidgets('on the steps side a handoff says who takes over and opens to its words', (tester) async {
    final store = chatStore(
      sessions: [
        ...chatSessions(fixedNow),
        SessionView(
          id: 'orch',
          name: 'ph-atlas-web-4',
          title: 'worktree 新建对话框',
          project: 'atlas-web',
          path: '/home/u/atlas/web',
          created: DateTime(2026, 11, 14, 14),
          agent: AgentKind.agy,
          state: SessionState.running,
        ),
      ],
    );
    await pumpChat(tester, store, 'orch');
    // The conversation side shows none of the work.
    expect(find.text('交给规划模型审阅'), findsNothing);
    await tester.tap(find.text('动态').first);
    await settle(tester);
    expect(find.text('交给规划模型审阅'), findsNWidgets(2));
    expect(find.text('规划模型给出计划，继续执行'), findsOneWidget);
    expect(find.textContaining('跑界面测试', findRichText: true), findsNothing);
    await shot(tester, 'agy-handoff-steps');
    await tester.tap(find.text('规划模型给出计划，继续执行'));
    await settle(tester);
    expect(find.textContaining('跑界面测试', findRichText: true), findsOneWidget);
    await shot(tester, 'agy-handoff-steps-open');
    await tester.tap(find.text('规划模型给出计划，继续执行'));
    await settle(tester);
    expect(find.textContaining('跑界面测试', findRichText: true), findsNothing);
    // The last, agy's word without the report, has nothing to open.
    await tester.tap(find.text('交给规划模型审阅').last);
    await settle(tester);
    expect(find.textContaining('已完成', findRichText: true), findsNothing);
  });
}
