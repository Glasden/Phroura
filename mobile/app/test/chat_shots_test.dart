import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// Every state of the chat page in each look (DESIGN-mobile §5, canvas D2,
// D3, D4, F1–F4), written to build/shots/chat-*.png to be held against the
// canvas.

void main() {
  for (final (look, theme, material) in looks) {
    Future<void> open(WidgetTester tester, String id, {bool fullCards = false}) async {
      await pumpChat(
        tester,
        chatStore(theme: theme, material: material),
        id,
        fullCards: fullCards,
      );
    }

    testWidgets('chat d2 $look', (tester) async {
      await open(tester, r'$2');
      await shot(tester, 'chat-d2-$look');
    });

    testWidgets('chat recap claude $look', (tester) async {
      await pumpChat(tester, chatStore(theme: theme, material: material, sessions: recapSessions()), 'claude-recap');
      await shot(tester, 'chat-recap-claude-$look');
      await tester.tap(find.byType(TextField));
      await settle(tester);
      await shot(tester, 'chat-recap-claude-open-$look');
    });

    testWidgets('chat recap codex $look', (tester) async {
      await pumpChat(tester, chatStore(theme: theme, material: material, sessions: recapSessions()), 'codex-recap');
      await shot(tester, 'chat-recap-codex-$look');
    });

    testWidgets('chat d3 $look', (tester) async {
      await open(tester, r'$2');
      await tester.tap(find.text('动态').first);
      await settle(tester);
      await shot(tester, 'chat-d3-$look');
    });

    testWidgets('chat d2 working $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await pumpChat(tester, store, r'$2');
      final chat = chatOf(store, r'$2');
      chat.state.apply(
        ChatUpdate(
          rows: [
            ChatRow.fromJson({
              'offset': 90000000,
              'kind': 'toolResult',
              'toolId': 'toolu_r3',
              'text': 'x',
              'at': fixedNow.subtract(const Duration(seconds: 7)).toUtc().toIso8601String(),
            }),
          ],
        ),
      );
      // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
      chat.notifyListeners();
      await settle(tester);
      await shot(tester, 'chat-d2-working-$look');
    });

    testWidgets('chat d3 code $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await pumpChat(tester, store, r'$2');
      final chat = chatOf(store, r'$2');
      await tester.tap(find.text('动态').first);
      await settle(tester);
      var offset = 90000000;
      final at = fixedNow.subtract(const Duration(seconds: 7)).toUtc().toIso8601String();
      chat.state.apply(
        ChatUpdate(
          rows: [
            for (final r in [
              {'kind': 'toolResult', 'toolId': 'toolu_r3', 'text': 'x'},
              {'kind': 'toolUse', 'toolId': 'r0', 'tool': 'REPL', 'script': true, 'title': '读配置', 'text': 'x'},
              {'kind': 'toolResult', 'toolId': 'r0', 'text': '(dispatched #1)'},
              {'kind': 'toolUse', 'toolId': 'p0', 'tool': 'Poll', 'script': true},
              {'kind': 'toolResult', 'toolId': 'p0', 'text': 'done'},
              {
                'kind': 'toolUse',
                'toolId': 'n0',
                'tool': 'Read',
                'nested': true,
                'summary': '/home/u/atlas/web/vite.config.ts',
              },
              {'kind': 'toolResult', 'toolId': 'n0', 'text': 'a\nb\nc'},
              {'kind': 'toolUse', 'toolId': 'n1', 'tool': 'Bash', 'nested': true, 'summary': 'git status --short'},
              {'kind': 'toolResult', 'toolId': 'n1', 'text': ' M web/src/search/useTagFilter.ts'},
              {
                'kind': 'toolUse',
                'toolId': 'm0',
                'tool': 'mcp__codegraph__codegraph_explore',
                'summary': 'useTagFilter',
              },
              {'kind': 'toolResult', 'toolId': 'm0', 'text': 'x'},
              {'kind': 'toolUse', 'toolId': 'r1', 'tool': 'REPL', 'script': true, 'title': '跑筛选的测试', 'text': 'x'},
              {'kind': 'toolResult', 'toolId': 'r1', 'text': '(dispatched #2)'},
              {'kind': 'toolUse', 'toolId': 'p1', 'tool': 'Poll', 'script': true},
            ])
              ChatRow.fromJson({'offset': offset += 10, 'at': at, ...r}),
          ],
        ),
      );
      // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
      chat.notifyListeners();
      await settle(tester);
      await shot(tester, 'chat-d3-code-$look');
    });

    testWidgets('chat d3 note $look', (tester) async {
      await open(tester, r'$2');
      await tester.tap(find.text('动态').first);
      await settle(tester);
      await tester.tap(find.textContaining('读 query 参数的只有两处'));
      await settle(tester);
      await shot(tester, 'chat-d3-note-$look');
    });

    testWidgets('chat d4 $look', (tester) async {
      await open(tester, r'$1');
      await shot(tester, 'chat-d4-$look');
    });

    testWidgets('chat d4 plan $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      (store.prompts as FakePrompts).show(r'$1', promptPlan());
      await pumpChat(tester, store, r'$1');
      await shot(tester, 'chat-d4-plan-$look');
    });

    testWidgets('chat d4 later $look', (tester) async {
      await open(tester, r'$1');
      tester.widget<PromptPanel>(find.byType(PromptPanel)).onLater();
      await settle(tester);
      await shot(tester, 'chat-d4-later-$look');
    });

    testWidgets('chat d4 elsewhere $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await pumpChat(tester, store, r'$1');
      (store.prompts as FakePrompts).show(r'$1', null);
      await tester.pump();
      await settle(tester);
      await shot(tester, 'chat-d4-elsewhere-$look');
      await tester.pump(PromptGoneChip.shown);
    });

    testWidgets('chat f1 $look', (tester) async {
      await open(tester, r'$3');
      await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 420));
      await settle(tester);
      await shot(tester, 'chat-f1-$look');
    });

    testWidgets('chat latest working $look', (tester) async {
      await open(tester, r'$2');
      await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 420));
      await settle(tester);
      await shot(tester, 'chat-latest-working-$look');
    });

    testWidgets('chat f2 $look', (tester) async {
      await open(tester, 'f2');
      await shot(tester, 'chat-f2-$look');
    });

    testWidgets('chat f2 full $look', (tester) async {
      await open(tester, 'f2', fullCards: true);
      await shot(tester, 'chat-f2-full-$look');
      await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 500));
      await settle(tester);
      await shot(tester, 'chat-f2-full-top-$look');
    });

    testWidgets('chat f3 $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await fetchImages(tester, store, r'$6');
      await pumpChat(tester, store, r'$6');
      await decodeImages(tester);
      await shot(tester, 'chat-f3-$look');
    });

    testWidgets('chat f4 empty $look', (tester) async {
      await open(tester, 'empty');
      await shot(tester, 'chat-f4-empty-$look');
    });

    testWidgets('chat f4 older $look', (tester) async {
      await open(tester, r'$7');
      await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 2000));
      await settle(tester);
      await shot(tester, 'chat-f4-older-$look');
    });

    testWidgets('chat f4 older failed $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await pumpChat(tester, store, r'$7');
      await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 2000));
      await settle(tester);
      chatOf(store, r'$7').failOlder();
      await settle(tester);
      await shot(tester, 'chat-f4-older-failed-$look');
    });

    testWidgets('chat f4 gone $look', (tester) async {
      await open(tester, r'$5');
      await shot(tester, 'chat-f4-gone-$look');
    });

    testWidgets('chat f4 no agent $look', (tester) async {
      await open(tester, r'$8');
      await shot(tester, 'chat-f4-noagent-$look');
    });

    testWidgets('chat codex $look', (tester) async {
      await open(tester, r'$4');
      await shot(tester, 'chat-codex-$look');
    });
  }
}
