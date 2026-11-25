import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/recap_card.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// Recaps and the prompt Claude suggests (ADR-0119, DESIGN-mobile §5.2, §5.4).

const suggestion = '把筛选条件同步到 URL';
const recapWords = '搜索页的多标签筛选已经修好，回归测试也通过了。现在刷新页面会清空筛选条件。';

void main() {
  ChatRow row(int offset, Map<String, Object?> j) => ChatRow.fromJson({'offset': offset, ...j});

  test('a recap is under its turn: not its reply, its end or its time', () {
    final at = DateTime.utc(2026, 11, 14, 6);
    String time(int s) => at.add(Duration(seconds: s)).toIso8601String();
    final rows = [
      row(1, {'kind': 'user', 'text': '修一下筛选', 'at': time(0)}),
      row(2, {'kind': 'text', 'text': '修好了。', 'at': time(20)}),
      row(3, {'kind': 'notice', 'notice': 'apiError', 'text': 'overloaded', 'at': time(30)}),
      row(4, {'kind': 'notice', 'notice': 'recap', 'text': '筛选修了一半，接口过载停下了。', 'at': time(900)}),
    ];
    final turn = Transcript(rows).turns.single;
    expect(turn.recaps.map((r) => r.offset), [4]);
    expect(turn.reply.map((r) => r.offset), [2, 3]);
    expect(turn.end, TurnEnd.failed, reason: 'the API error still ends it');
    expect(turn.took, const Duration(seconds: 30));
    expect(turn.last.offset, 4, reason: 'its rows run to the recap');

    // One loaded alone, before any turn of its own.
    final alone = Transcript([rows.last]).turns.single;
    expect(alone.first.offset, 4);
    expect(alone.last.offset, 4);
    expect(alone.id, 'turn:4:0');
  });

  testWidgets('a recap in the record is a card under the turn', (tester) async {
    await pumpChat(tester, chatStore(sessions: recapSessions()), 'claude-recap');
    expect(find.byType(RecapCard), findsOneWidget);
    expect(find.text('回顾'), findsOneWidget);
    expect(find.text(recapWords), findsOneWidget);
    expect(find.text('下一步'), findsNothing);
  });

  testWidgets('the suggested prompt is the placeholder; 填入 puts it in the input, unsent', (tester) async {
    final store = chatStore(sessions: recapSessions());
    await pumpChat(tester, store, 'claude-recap');
    final chat = chatOf(store, 'claude-recap');
    TextField field() => tester.widget<TextField>(find.byType(TextField));
    expect(field().decoration!.hintText, suggestion);
    // Folded there is no room for it; it comes as the input opens.
    expect(find.byType(FillChip), findsNothing);
    await tester.tap(find.byType(TextField));
    await settle(tester);
    expect(find.byType(FillChip), findsOneWidget);
    await tester.tap(find.bySemanticsLabel('把 Claude Code 推荐的提示词填进输入框'));
    await settle(tester);
    expect(field().controller!.text, suggestion);
    expect(chat.sent, isEmpty);
    expect(find.byType(FillChip), findsNothing, reason: 'words in the input: nothing to fill');
  });

  testWidgets('no suggestion while Claude works', (tester) async {
    await pumpChat(tester, chatStore(sessions: recapSessions(claude: SessionState.running)), 'claude-recap');
    expect(tester.widget<TextField>(find.byType(TextField)).decoration!.hintText, isNot(suggestion));
    await tester.tap(find.byType(TextField));
    await settle(tester);
    expect(find.byType(FillChip), findsNothing);
  });

  testWidgets("Codex's screen recap is the last item, with what comes next", (tester) async {
    await pumpChat(tester, chatStore(sessions: recapSessions()), 'codex-recap');
    expect(find.byType(RecapCard), findsOneWidget);
    expect(find.text('标签筛选和测试已经补齐，多个标签现在可以同时生效。'), findsOneWidget);
    expect(find.text('下一步'), findsOneWidget);
    expect(find.text('确认刷新后是否需要保留选中的标签。'), findsOneWidget);
    // Under the last turn's reply.
    final reply = tester.getRect(find.text('已补上多个标签的筛选逻辑，相关测试通过。'));
    expect(tester.getRect(find.byType(RecapCard)).top, greaterThan(reply.bottom));
  });
}
