import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/agent_page.dart';
import 'package:phroura/pages/chat/cards.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/conversation.dart';
import 'package:phroura/pages/chat/format.dart';
import 'package:phroura/pages/chat/viewer.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_device.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/theme/tokens.dart';
import 'package:phroura/ui/widgets.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/shots.dart';

int side(WidgetTester tester) => tester.widget<IndexedStack>(find.byType(IndexedStack)).index!;

Finder semantics(String label) => find.bySemanticsLabel(label);

/// The chat's own input, not the panel's "another answer".
String composerText(WidgetTester tester) => tester
    .widget<TextField>(find.descendant(of: find.byType(Composer), matching: find.byType(TextField)))
    .controller!
    .text;

void main() {
  testWidgets('the switch shows the steps and back', (tester) async {
    await pumpChat(tester, chatStore(), r'$2');
    expect(side(tester), 0);
    await tester.tap(find.text('动态').first);
    await settle(tester);
    expect(side(tester), 1);
    expect(find.text('pnpm test search'), findsOneWidget);
    await tester.tap(find.text('对话').first);
    await settle(tester);
    expect(side(tester), 0);
  });

  testWidgets('a process line opens its steps, a reply there comes back', (tester) async {
    await pumpChat(tester, chatStore(), r'$2');
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 300));
    await settle(tester);
    await tester.tap(find.text('已完成 · 用时 1 分 34 秒 · 5 步'));
    await settle(tester);
    expect(side(tester), 1);
    final reply = find.text('回复 · 这一轮 1:34');
    expect(reply.hitTestable(), findsOneWidget);
    await tester.tap(reply);
    await settle(tester);
    expect(side(tester), 0);
    expect(find.text('修好了，搜索相关的 14 个测试都通过。', findRichText: true).hitTestable(), findsOneWidget);
  });

  testWidgets('a step opens to its output', (tester) async {
    await pumpChat(tester, chatStore(), r'$2');
    await tester.tap(find.text('动态').first);
    await settle(tester);
    expect(find.textContaining('Tests  14 passed'), findsNothing);
    await tester.tap(find.text('pnpm test search'));
    await settle(tester);
    expect(find.textContaining('Tests  14 passed'), findsOneWidget);
  });

  testWidgets('send records the message and clears the input', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$3');
    expect(semantics('打断'), findsNothing);
    await tester.enterText(find.byType(TextField), '再补一个测试');
    await tester.pump();
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(chatOf(store, r'$3').sent, ['再补一个测试']);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, isEmpty);
  });

  testWidgets('while it runs, an empty input interrupts', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$2');
    await tester.tap(semantics('打断'));
    await settle(tester);
    expect(chatOf(store, r'$2').interrupts, 1);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, isEmpty);

    // Typed words turn it back into send.
    await tester.enterText(find.byType(TextField), '等一下');
    await tester.pump();
    expect(semantics('打断'), findsNothing);
    expect(semantics('发送'), findsOneWidget);
  });

  testWidgets('interrupted before any output, the words go back into the input', (tester) async {
    final now = fixedNow;
    final s = FakeSessions(chatSessions(now));
    final chat = FakeChat([
      ChatRow.fromJson({'offset': 10, 'kind': 'user', 'text': '把测试全跑一遍', 'at': now.toUtc().toIso8601String()}),
    ]);
    final store = PhoneStore(
      connection: FakeConnection(fakeConnection(Scenario.typical, now)),
      sessions: s,
      chats: _One(chat),
      prompts: FakePrompts(s),
      settings: AppSettings(),
      device: FakeDevice(now),
      now: () => now,
    );
    await pumpChat(tester, store, r'$2');
    await tester.tap(semantics('打断'));
    await settle(tester);
    expect(chat.interrupts, 1);
    expect(tester.widget<TextField>(find.byType(TextField)).controller!.text, '把测试全跑一遍');
  });

  testWidgets('the activity capsule says what it does, the warm one opens who waits', (tester) async {
    final store = chatStore();
    await pushChat(tester, store, r'$2');
    expect(find.text('正在读取'), findsOneWidget);
    expect(find.text('0:12'), findsWidgets);
    await tester.tap(semantics('另 1 个在等你'));
    await settle(tester);
    expect(find.text('给 /orders 加分页 · atlas-api'), findsOneWidget);
    expect(find.byType(ChatPage, skipOffstage: false), findsNWidgets(2));
    expect((store.sessions as FakeSessions).seen, [r'$1']);
  });

  testWidgets('waiting on a delegation, the capsule says so', (tester) async {
    await pumpChat(tester, chatStore(), 'f2');
    expect(find.text('在等委派'), findsOneWidget);
  });

  testWidgets("the panel takes the input's place; later folds it into the capsule", (tester) async {
    await pumpChat(tester, chatStore(), r'$1');
    expect(find.byType(PromptPanel), findsOneWidget);
    expect(find.byType(Composer), findsNothing);
    expect(find.text('在等你处理 · 9 步'), findsOneWidget);

    tester.widget<PromptPanel>(find.byType(PromptPanel)).onLater();
    await settle(tester);
    expect(find.byType(PromptPanel), findsNothing);
    expect(find.byType(PromptLaterChip), findsOneWidget);
    expect(find.byType(Composer), findsOneWidget);

    await tester.tap(find.byType(PromptLaterChip));
    await settle(tester);
    expect(find.byType(PromptPanel), findsOneWidget);
  });

  testWidgets('the panel stands between the top controls and the gesture bar', (tester) async {
    final store = chatStore();
    (store.prompts as FakePrompts).show(r'$1', promptPlan());
    await pumpChat(tester, store, r'$1');
    final panel = tester.getRect(find.byType(PromptPanel));
    expect(panel.left, Floating.gap);
    expect(panel.right, phone.width - Floating.gap);
    expect(panel.bottom, lessThanOrEqualTo(phone.height - phonePadding.bottom));
    expect(panel.top, greaterThanOrEqualTo(phonePadding.top + Floating.top + Floating.control));
  });

  testWidgets('a prompt answered elsewhere leaves a capsule that says so, a while', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$1');
    expect(find.byType(PromptPanel), findsOneWidget);
    (store.prompts as FakePrompts).show(r'$1', null);
    await tester.pump();
    await settle(tester);
    expect(find.byType(PromptPanel), findsNothing);
    expect(find.byType(PromptGoneChip), findsOneWidget);
    expect(find.byType(Composer), findsOneWidget);
    await tester.pump(PromptGoneChip.shown);
    await settle(tester);
    expect(find.byType(PromptGoneChip), findsNothing);
  });

  testWidgets('words that did not go come back into the input', (tester) async {
    await pumpChat(tester, chatStore(), r'$1');
    tester.widget<PromptPanel>(find.byType(PromptPanel)).onEnd!(
      const PromptEnd(PromptEndKind.wordsUnsent, words: '先只做游标', reason: NotSent.busy),
    );
    await settle(tester);
    expect(find.byType(PromptPanel), findsNothing);
    expect(composerText(tester), '先只做游标');
  });

  testWidgets('answered, the panel goes; the next prompt brings it back', (tester) async {
    final store = chatStore();
    final prompts = store.prompts as FakePrompts;
    await pumpChat(tester, store, r'$1', preselect: 0);
    expect(tester.widget<PromptPanel>(find.byType(PromptPanel)).preselect, 0);
    tester.widget<PromptPanel>(find.byType(PromptPanel)).onEnd!(const PromptEnd(PromptEndKind.answered));
    await settle(tester);
    expect(find.byType(PromptPanel), findsNothing);
    expect(find.byType(PromptGoneChip), findsNothing);
    expect(find.byType(Composer), findsOneWidget);

    prompts.show(r'$1', null);
    prompts.show(r'$1', promptQuestion());
    await settle(tester);
    expect(find.byType(PromptPanel), findsOneWidget);
    // The option tapped on a Messages card was for the first box.
    expect(tester.widget<PromptPanel>(find.byType(PromptPanel)).preselect, isNull);
  });

  testWidgets('folded, the capsule goes with its prompt', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$1');
    tester.widget<PromptPanel>(find.byType(PromptPanel)).onLater();
    await settle(tester);
    expect(find.byType(PromptLaterChip), findsOneWidget);
    (store.prompts as FakePrompts).show(r'$1', null);
    await settle(tester);
    expect(find.byType(PromptLaterChip), findsNothing);
    expect(find.byType(PromptGoneChip), findsNothing);
  });

  testWidgets('the two settings come from AppSettings and apply at once', (tester) async {
    final store = chatStore();
    // The pictures' futures are cached: made in the real zone, they finish.
    await fetchImages(tester, store, r'$6');
    await pumpChat(tester, store, r'$6');
    expect(find.byType(ShotStrip), findsWidgets);
    store.settings.showImages = false;
    await settle(tester);
    expect(find.byType(ShotStrip), findsNothing);

    await pumpChat(tester, store, 'f2');
    expect(find.byType(CompactCard, skipOffstage: false), findsWidgets);
    store.settings.fullCards = true;
    await settle(tester);
    expect(find.byType(CompactCard, skipOffstage: false), findsNothing);
    expect(find.text('收起'), findsNothing);
  });

  testWidgets('an unreadable conversation goes back to the messages', (tester) async {
    await pushChat(tester, chatStore(), r'$5');
    expect(find.text('读不了这段对话'), findsOneWidget);
    expect(find.byType(TextField), findsNothing);
    await tester.tap(find.text('回到消息'));
    await settle(tester);
    expect(find.byType(ChatPage), findsNothing);
  });

  testWidgets('a session without an agent has nothing to send', (tester) async {
    await pumpChat(tester, chatStore(), r'$8');
    expect(find.text('这个会话里没有 agent'), findsOneWidget);
    expect(find.text('ph-atlas-2 · ~/atlas/web'), findsOneWidget);
    expect(find.byType(TextField), findsNothing);
  });

  testWidgets('a link asks first, showing the whole address', (tester) async {
    final opened = <Uri>[];
    await pumpChat(tester, chatStore(), r'$3', onOpenLink: opened.add);
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 200));
    await settle(tester);
    final rich = find.byWidgetPredicate((w) => w is RichText && w.text.toPlainText().contains('Go 的 csv 包'));
    TapGestureRecognizer? link;
    tester.widget<RichText>(rich).text.visitChildren((span) {
      if (span is TextSpan && span.recognizer is TapGestureRecognizer) link = span.recognizer! as TapGestureRecognizer;
      return link == null;
    });
    link!.onTap!();
    await settle(tester);
    expect(find.text('打开这个链接？'), findsOneWidget);
    expect(find.text('https://pkg.go.dev/encoding/csv'), findsOneWidget);
    expect(opened, isEmpty);

    await tester.tap(find.text('取消'));
    await settle(tester);
    expect(opened, isEmpty);

    link!.onTap!();
    await settle(tester);
    await tester.tap(find.text('打开'));
    await settle(tester);
    expect(opened, [Uri.parse('https://pkg.go.dev/encoding/csv')]);
  });

  testWidgets('a compact card opens whole and folds back', (tester) async {
    await pumpChat(tester, chatStore(), 'f2');
    expect(find.text('从正确性、性能两个角度评审导出'), findsNothing);
    await tester.tap(find.text('review-export'));
    await settle(tester);
    expect(find.text('从正确性、性能两个角度评审导出'), findsOneWidget);
    await tester.tap(find.text('收起').first);
    await settle(tester);
    expect(find.text('从正确性、性能两个角度评审导出'), findsNothing);
  });

  testWidgets('with whole cards set, cards have no fold', (tester) async {
    await pumpChat(tester, chatStore(), 'f2', fullCards: true);
    expect(find.text('收起'), findsNothing);
    expect(find.text('打开会话'), findsOneWidget);
  });

  testWidgets('scrolled up, a button goes back to the newest line', (tester) async {
    await pumpChat(tester, chatStore(), r'$3');
    expect(semantics('回到最新'), findsNothing);
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 400));
    await settle(tester);
    // Round, an arrow and no words; the agent is idle, so no ring.
    expect(semantics('回到最新'), findsOneWidget);
    expect(find.text('回到最新'), findsNothing);
    expect(find.descendant(of: find.byType(ToLatestButton), matching: find.byType(WorkingRing)), findsNothing);
    await tester.tap(semantics('回到最新'));
    await settle(tester);
    expect(semantics('回到最新'), findsNothing);
    expect(find.textContaining('提交了', findRichText: true).hitTestable(), findsOneWidget);
  });

  testWidgets('while the agent works below, the button back has a ring', (tester) async {
    await pumpChat(tester, chatStore(), r'$2');
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 400));
    await settle(tester);
    final ring = find.descendant(of: find.byType(ToLatestButton), matching: find.byType(WorkingRing));
    expect(ring, findsOneWidget);
    // Inside the glass, which is a capsule's height across.
    final glass = tester.getSize(find.descendant(of: find.byType(ToLatestButton), matching: find.byType(Glass)));
    expect(glass, const Size.square(ChatSize.capsule));
    expect(tester.getSize(ring).width, lessThan(ChatSize.capsule));
  });

  testWidgets('a subagent opens its own record, read-only', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$2');
    await tester.tap(find.text('找出所有读 query 参数的地方'));
    await settle(tester);
    expect(chatOf(store, r'$2').agentsOpened, ['a1f0c2']);
    expect(find.byType(AgentPage), findsOneWidget);
    expect(find.text('找出所有读 query 参数的地方，列出文件和行号，不要改代码。'), findsOneWidget);
    expect(find.text('找出所有读 query 参数的地方 · 子代理 · Explore'), findsOneWidget);
    expect(find.byType(TextField), findsNothing);
    await tester.tap(semantics('返回').last);
    await settle(tester);
    expect(find.byType(AgentPage), findsNothing);
  });

  testWidgets('earlier messages load at the top without moving what is read', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$7');
    final chat = chatOf(store, r'$7');
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 2000));
    await settle(tester);
    expect(chat.loadingOlder, isTrue);
    expect(find.text('正在加载更早的消息'), findsWidgets);
    final anchor = find.text('导出的文件名带上日期和筛选条件。');
    final before = tester.getTopLeft(anchor).dy;

    chat.finishOlder();
    await settle(tester);
    expect(find.text('正在加载更早的消息'), findsNothing);
    expect(tester.getTopLeft(anchor).dy, moreOrLessEquals(before, epsilon: 1));
  });

  testWidgets('a picture opens whole, and swipes to the next', (tester) async {
    final store = chatStore();
    await fetchImages(tester, store, r'$6');
    await pumpChat(tester, store, r'$6');
    await decodeImages(tester);
    await tester.tap(find.bySemanticsLabel(RegExp('^agent 读取的图片')).first);
    await settle(tester);
    expect(find.byType(ImageViewer), findsOneWidget);
    expect(find.text('1 / 2'), findsOneWidget);
    await tester.fling(find.byType(PageView), const Offset(-300, 0), 1000);
    await settle(tester);
    expect(find.text('2 / 2'), findsOneWidget);
    await tester.tap(semantics('关闭'));
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
  });

  testWidgets('the page closes its conversation when it goes', (tester) async {
    final store = chatStore();
    await pushChat(tester, store, r'$3');
    final chat = chatOf(store, r'$3');
    expect(chat.closed, isFalse);
    await tester.tap(semantics('返回'));
    await settle(tester);
    expect(chat.closed, isTrue);
  });
}

class _One implements ChatSource {
  _One(this.chat);
  final ChatHandle chat;
  @override
  ChatHandle open(String sessionId) => chat;
}
