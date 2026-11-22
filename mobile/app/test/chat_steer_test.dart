import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/scenario.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// Sending while the agent works, and the TUI's own queue (ADR-0098,
// DESIGN-mobile §5.4).

void main() {
  Future<FakeChat> open(WidgetTester tester, String id, {bool demo = false}) async {
    final store = chatStore(chats: FakeChats(fixedNow, steerDemo: demo));
    await pumpChat(tester, store, id);
    return chatOf(store, id);
  }

  Finder semantics(String label) => find.bySemanticsLabel(label);

  testWidgets('words steer a running Codex, or go after its turn', (tester) async {
    final chat = await open(tester, r'$4', demo: true);
    expect(find.text('待发 3 条'), findsOneWidget);
    expect(find.text('另外 1 条'), findsOneWidget);
    await tester.enterText(find.byType(TextField), '顺便看看 README');
    await settle(tester);
    expect(semantics('插话：下一步就送到'), findsOneWidget);
    expect(find.text('这一轮之后'), findsWidgets);
    await tester.tap(semantics('插话：下一步就送到'));
    await settle(tester);
    expect(chat.sent.last, '顺便看看 README');
    expect(chat.sentWhen.last, SendWhen.step);
    expect(find.text('待发 4 条'), findsOneWidget);

    await tester.enterText(find.byType(TextField), '最后更新文档');
    await settle(tester);
    await tester.tap(semantics('这一轮结束后再发，送出之前可以撤回'));
    await settle(tester);
    expect(chat.sentWhen.last, SendWhen.turn);
    expect(find.byType(TextField), findsOneWidget);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, isEmpty);
  });

  testWidgets('withdraw puts the words after what is in the input', (tester) async {
    final chat = await open(tester, r'$4', demo: true);
    await tester.enterText(find.byType(TextField), '已有的字');
    await settle(tester);
    await tester.tap(semantics('撤回'));
    await settle(tester);
    expect(chat.withdrawals, 1);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, '已有的字\n做完以后跑一遍 lint\n再更新 CHANGELOG');
    // The steer left can't be withdrawn: the TUI sends it now.
    expect(find.text('待发 1 条'), findsOneWidget);
    expect(semantics('撤回'), findsNothing);
    await tester.tap(semantics('立即发送'));
    await settle(tester);
    expect(chat.sendNows, 1);
    expect(find.text('待发 1 条'), findsNothing);
  });

  testWidgets('without the chords the words wait, and the row says where to enable them', (tester) async {
    final chat = await open(tester, r'$4');
    chat.setSteer(Steer.setup);
    await settle(tester);
    await tester.enterText(find.byType(TextField), '先停一下');
    await settle(tester);
    expect(find.text('在桌面启用提交和弦后才能插话'), findsOneWidget);
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(chat.sent, isEmpty);

    chat.setSteer(Steer.restart);
    await settle(tester);
    expect(find.text('重开 Codex 后才能插话'), findsOneWidget);
    chat.setSteer(null);
    await settle(tester);
    expect(find.text('这一轮结束后才能发送'), findsOneWidget);
  });

  testWidgets('a steer the TUI did not take says the words are in its input', (tester) async {
    final chat = await open(tester, r'$4', demo: true);
    chat.nextSent = const Sent.not(NotSent.keys, pasted: true);
    await tester.enterText(find.byType(TextField), '换个思路');
    await settle(tester);
    await tester.tap(semantics('插话：下一步就送到'));
    await settle(tester);
    expect(find.text('字留在了终端的输入框里'), findsOneWidget);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, '换个思路');
  });

  for (final (look, theme, material) in looks) {
    testWidgets('chat steer queue $look', (tester) async {
      final store = chatStore(theme: theme, material: material, chats: FakeChats(fixedNow, steerDemo: true));
      await pumpChat(tester, store, r'$4');
      await shot(tester, 'chat-steer-queue-$look');
    });

    testWidgets('chat steer typing $look', (tester) async {
      final store = chatStore(theme: theme, material: material, chats: FakeChats(fixedNow, steerDemo: true));
      await pumpChat(tester, store, r'$4');
      await tester.enterText(find.byType(TextField), '顺便把 README 里的命令也改了');
      await settle(tester);
      await shot(tester, 'chat-steer-typing-$look');
    });

    testWidgets('chat steer setup $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await pumpChat(tester, store, r'$4');
      chatOf(store, r'$4').setSteer(Steer.setup);
      await tester.enterText(find.byType(TextField), '先停一下');
      await settle(tester);
      await shot(tester, 'chat-steer-setup-$look');
    });
  }
}
