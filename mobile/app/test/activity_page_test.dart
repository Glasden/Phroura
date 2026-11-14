import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/activity/activity_page.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';

import 'support/shots.dart';

PhoneStore _store(Scenario s) => storeFor(s, ThemeChoice.dark, GlassMaterial.solid);

FakeSessions _sessions(PhoneStore s) => s.sessions as FakeSessions;

Future<void> _openActivity(WidgetTester tester, PhoneStore store) async {
  await pumpApp(tester, store);
  await tester.tap(find.text('动态').last);
  await settle(tester);
}

bool _shows(String text) => find.text(text).evaluate().isNotEmpty;

void main() {
  testWidgets('turn-level blocks, newest first; a turn under way is one live block (§7)', (tester) async {
    await _openActivity(tester, _store(Scenario.typical));
    expect(find.text('所有会话，按时间，最新的在上面'), findsOneWidget);
    // The live turns: what the user said, or when it began.
    expect(find.text('atlas-web · 你：再把筛选条件同步到 URL，刷新和分享链接都要保得住。'), findsOneWidget);
    expect(find.text('atlas-api · 14:15 开始'), findsOneWidget);
    expect(find.text('第 3 步'), findsOneWidget);
    // The wait that is on, as a card to answer.
    expect(find.text('atlas-api · 在等你回答'), findsOneWidget);
    expect(find.text('去回答'), findsOneWidget);
    // A turn that ended, with its time and what it changed.
    expect(find.text('atlas-api · 这一轮结束 · 用时 6 分 41 秒'), findsOneWidget);
    expect(find.text('+212 −148 · 9 个文件'), findsOneWidget);
    // The orders session's start is not a block of its own: it waits now.
    expect(find.text('atlas-api · 你：给 /orders 加分页'), findsNothing);
    // Only the newest reply of a session with an unread one has the dot.
    expect(find.bySemanticsLabel(RegExp('有新回复')), findsOneWidget);
  });

  testWidgets('the filters keep one kind of block, counting who waits and works (§7)', (tester) async {
    await _openActivity(tester, _store(Scenario.typical));
    expect(find.text('2'), findsOneWidget);
    expect(find.text('1'), findsOneWidget);

    await tester.tap(find.text('出错'));
    await settle(tester);
    expect(_shows('升级 Terraform provider'), isTrue);
    expect(_shows('整理 API 的错误码'), isFalse);
    expect(_shows('去回答'), isFalse);

    await tester.tap(find.text('结束了'));
    await settle(tester);
    expect(_shows('整理 API 的错误码'), isTrue);
    expect(_shows('给 CLI 加 --json 输出'), isTrue);
    expect(_shows('升级 Terraform provider'), isFalse);

    await tester.tap(find.text('在工作'));
    await settle(tester);
    expect(_shows('给种子数据补上 tags 字段'), isTrue);
    expect(_shows('整理 API 的错误码'), isFalse);

    await tester.tap(find.text('在等你'));
    await settle(tester);
    expect(_shows('去回答'), isTrue);
    expect(_shows('给种子数据补上 tags 字段'), isFalse);

    await tester.tap(find.text('全部'));
    await settle(tester);
    expect(_shows('去回答'), isTrue);
    expect(_shows('整理 API 的错误码'), isTrue);
  });

  testWidgets('a filter with nothing in it says so', (tester) async {
    await _openActivity(tester, _store(Scenario.quiet));
    await tester.tap(find.text('在等你'));
    await settle(tester);
    expect(find.text('没有这一类的动态'), findsOneWidget);
  });

  testWidgets('"answer" and a block open the conversation and mark it seen', (tester) async {
    final store = _store(Scenario.typical);
    await _openActivity(tester, store);
    await tester.tap(find.text('去回答'));
    await settle(tester);
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$1');
    await tester.tap(find.bySemanticsLabel('返回'));
    await settle(tester);

    await tester.tap(find.text('整理 API 的错误码'));
    await settle(tester);
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$3');
    expect(_sessions(store).seen, [r'$1', r'$3']);
  });

  testWidgets('while the link is down nothing works or waits to be answered', (tester) async {
    await _openActivity(tester, _store(Scenario.reconnecting));
    expect(find.text('去回答'), findsNothing);
    expect(find.text('atlas-api · 断开前在等你回答：分页用哪种方式？'), findsOneWidget);
    expect(find.text('atlas-web · 断开前在工作'), findsOneWidget);
    expect(find.bySemanticsLabel('正在工作'), findsNothing);
  });

  testWidgets('no events yet', (tester) async {
    await _openActivity(tester, _store(Scenario.empty));
    expect(find.text('还没有动态'), findsOneWidget);
  });

  group('shots', () {
    final states = {
      'typical': Scenario.typical,
      'reconnecting': Scenario.reconnecting,
      'empty': Scenario.empty,
      'connecting': Scenario.connecting,
    };
    for (final (look, theme, material) in looks) {
      for (final MapEntry(key: name, value: s) in states.entries) {
        testWidgets('activity $name $look', (tester) async {
          await _openActivity(tester, storeFor(s, theme, material));
          await shot(tester, 'activity-$name-$look');
        });
      }
      testWidgets('activity scrolled $look', (tester) async {
        await _openActivity(tester, storeFor(Scenario.typical, theme, material));
        await tester.drag(
          find.descendant(of: find.byType(ActivityPage), matching: find.byType(Scrollable)).first,
          const Offset(0, -500),
        );
        await settle(tester);
        await shot(tester, 'activity-scrolled-$look');
      });
      testWidgets('activity filter $look', (tester) async {
        await _openActivity(tester, storeFor(Scenario.typical, theme, material));
        await tester.tap(find.text('结束了'));
        await settle(tester);
        await shot(tester, 'activity-ended-$look');
      });
    }
  });
}
