import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/state/connection.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_servers.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/prompt.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';

import 'support/prompt_host.dart';
import 'support/shots.dart';

// The panel's behaviour (DESIGN-mobile §6): 500 ms before it answers the
// finger, choosing, answering, what it does when nothing was pressed.

const _id = r'$1';

class _Opened {
  _Opened(this.store, this.ends);
  final PhoneStore store;
  final List<PromptEnd> ends;
  FakePrompts get fake => store.prompts as FakePrompts;
  FakeConnection get link => fakeLink(store);
}

Future<_Opened> _open(WidgetTester tester, PromptView view, {int? preselect, bool folded = false}) async {
  final store = storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid);
  (store.prompts as FakePrompts).show(_id, view);
  final ends = <PromptEnd>[];
  await pumpApp(
    tester,
    store,
    home: PromptHost(sessionId: _id, preselect: preselect, folded: folded, ends: ends),
  );
  return _Opened(store, ends);
}

Future<void> _tap(WidgetTester tester, Finder f) async {
  await tester.ensureVisible(f);
  await tester.pump();
  await tester.tap(f, warnIfMissed: false);
  await tester.pump();
}

Future<void> _tapText(WidgetTester tester, String text) => _tap(tester, find.text(text).last);

/// Past the source's latency and the reread after it.
Future<void> _reply(WidgetTester tester) async {
  await tester.pump(FakePrompts.defaultLatency);
  await tester.pump(FakePrompts.defaultLatency);
  await settle(tester);
}

/// What was pressed, a press per item, its keys joined with spaces.
List<String> _keys(_Opened o) => [
  for (final (id, keys) in o.fake.pressed)
    if (id == _id) keys.join(' '),
];

bool _shows(String text) => find.textContaining(text, findRichText: true).evaluate().isNotEmpty;

void main() {
  testWidgets('nothing answers the finger for 500 ms after it shows', (tester) async {
    final o = await _open(tester, promptQuestion(), preselect: 0, folded: true);
    await tester.tap(find.text('在等你回答'));
    await tester.pump();
    // Risen, and 300 ms old.
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('回答“游标（推荐）”'), findsOneWidget);

    // Neither the button nor a choice.
    await tester.tap(find.text('回答“游标（推荐）”'), warnIfMissed: false);
    await tester.tap(find.text('偏移量'), warnIfMissed: false);
    await tester.pump(const Duration(milliseconds: 100));
    expect(o.fake.pressed, isEmpty);
    expect(find.text('回答“游标（推荐）”'), findsOneWidget);

    await tester.pump(const Duration(milliseconds: 150));
    await tester.tap(find.text('回答“游标（推荐）”'));
    await tester.pump();
    expect(_keys(o), ['1']);
    await _reply(tester);
  });

  testWidgets('a choice is made, unmade, and answered', (tester) async {
    final o = await _open(tester, promptQuestion());
    expect(find.text('先选一个回答'), findsOneWidget);

    await _tapText(tester, '偏移量');
    expect(find.text('回答“偏移量”'), findsOneWidget);
    await _tapText(tester, '偏移量');
    expect(find.text('先选一个回答'), findsOneWidget);

    await _tapText(tester, '偏移量');
    await _tapText(tester, '回答“偏移量”');
    expect(find.text('正在回答…'), findsOneWidget);
    expect(find.text('稍后'), findsNothing);
    expect(_keys(o), ['2']);

    await _reply(tester);
    expect(o.ends.single.kind, PromptEndKind.answered);
    expect(o.ends.single.answer, '偏移量');
    expect(o.ends.single.question, '分页用哪种方式？');
    expect(find.byType(PromptPanel), findsNothing);
    expect(find.byType(PromptAnsweredBubble), findsOneWidget);
  });

  testWidgets('a long option is named by its number on the button', (tester) async {
    await _open(tester, promptBash(), preselect: 1);
    expect(find.text('回答第 2 项'), findsOneWidget);
  });

  testWidgets('the next box takes its place and the 500 ms start again', (tester) async {
    final o = await _open(tester, promptBash(), preselect: 0);
    o.fake.keyReplies[_id] = [FakeKeys.answered(promptMigrate())];
    await _tapText(tester, '回答“Yes”');
    await tester.pump(FakePrompts.defaultLatency);
    await tester.pump(FakePrompts.defaultLatency ~/ 3);
    await tester.pump();
    expect(o.ends, isEmpty);
    expect(_shows('npx prisma migrate dev'), isTrue);
    expect(find.text('先选一个回答'), findsOneWidget);
    await tester.tap(find.text('Yes').first, warnIfMissed: false);
    await tester.pump();
    expect(find.text('回答“Yes”'), findsNothing);
    await settle(tester);
    await _tapText(tester, 'Yes');
    expect(find.text('回答“Yes”'), findsOneWidget);
  });

  testWidgets('a changed box is shown, nothing pressed, the choice cleared', (tester) async {
    final o = await _open(tester, promptBash(), preselect: 0);
    o.fake.keyReplies[_id] = [FakeKeys.failed(NotSent.changed, screen: promptMigrate())];
    await _tapText(tester, '回答“Yes”');
    await _reply(tester);
    expect(o.ends, isEmpty);
    expect(find.text('框刚刚变了，什么都没按'), findsOneWidget);
    expect(_shows('npx prisma migrate dev'), isTrue);
    expect(find.text('先选一个回答'), findsOneWidget);
    expect(o.fake.pressed, hasLength(1));
  });

  testWidgets('a redrawn box keeps the choice', (tester) async {
    final o = await _open(tester, promptBash(), preselect: 0);
    o.fake.keyReplies[_id] = [FakeKeys.failed(NotSent.changed, screen: promptBash())];
    await _tapText(tester, '回答“Yes”');
    await _reply(tester);
    expect(find.text('框刚重画了一下，什么都没按，再点一次'), findsOneWidget);
    expect(find.text('回答“Yes”'), findsOneWidget);
  });

  testWidgets('busy says so and does not send again by itself', (tester) async {
    final o = await _open(tester, promptQuestion(), preselect: 0);
    o.fake.keyReplies[_id] = [FakeKeys.failed(NotSent.busy)];
    await _tapText(tester, '回答“游标（推荐）”');
    await _reply(tester);
    expect(find.text('桌面端正在操作这个会话，什么都没按'), findsOneWidget);
    expect(find.text('回答“游标（推荐）”'), findsOneWidget);
    await tester.pump(const Duration(seconds: 3));
    expect(o.fake.pressed, hasLength(1));

    await _tapText(tester, '回答“游标（推荐）”');
    await _reply(tester);
    expect(o.fake.pressed, hasLength(2));
    expect(o.ends.single.kind, PromptEndKind.answered);
  });

  testWidgets('a box answered elsewhere folds away with a note', (tester) async {
    final o = await _open(tester, promptQuestion());
    o.fake.show(_id, null);
    await tester.pump();
    await settle(tester);
    expect(o.ends.single.kind, PromptEndKind.elsewhere);
    expect(find.byType(PromptPanel), findsNothing);
    expect(find.text('这个问题已经在别处回答了'), findsOneWidget);
    await tester.pump(const Duration(seconds: 5));
    expect(find.text('这个问题已经在别处回答了'), findsNothing);
  });

  testWidgets('offline: nothing can be sent until the link is back', (tester) async {
    final o = await _open(tester, promptQuestion(), preselect: 0);
    o.link.value = ConnectionView(state: LinkState.reconnecting, attempt: 1, downSince: fixedNow);
    await tester.pump();
    expect(find.text('等待重新连接…'), findsOneWidget);
    await _tapText(tester, '偏移量');
    expect(o.fake.pressed, isEmpty);

    o.link.value = ConnectionView(state: LinkState.online, onlineSince: fixedNow);
    await tester.pump();
    await tester.pump(FakePrompts.defaultLatency ~/ 3);
    await tester.pump();
    // Read again, and the 500 ms start again.
    expect(find.text('回答“游标（推荐）”'), findsOneWidget);
    await tester.tap(find.text('回答“游标（推荐）”'), warnIfMissed: false);
    await tester.pump();
    expect(o.fake.pressed, isEmpty);
    await settle(tester);
    await _tapText(tester, '回答“游标（推荐）”');
    expect(o.fake.pressed, hasLength(1));
    await _reply(tester);
  });

  testWidgets('ticks go to the terminal one by one; the page moves on', (tester) async {
    final o = await _open(tester, promptMulti());
    expect(find.text('下一步：核对回答'), findsOneWidget);
    final label = promptMulti().options[1].label;
    await _tapText(tester, label);
    expect(_keys(o), ['2']);
    expect(find.text('正在同步到终端…'), findsOneWidget);
    await _reply(tester);
    expect(o.fake.current(_id)!.options[1].checked, isTrue);
    expect(o.ends, isEmpty);

    // The tick did not start the 500 ms again.
    await _tapText(tester, '下一步：核对回答');
    expect(_keys(o).last, 'Tab');
    await _reply(tester);
  });

  testWidgets('with nothing ticked the page cannot move on', (tester) async {
    await _open(tester, promptMulti(checked: const [false, false, false]));
    expect(find.text('先勾至少一项'), findsOneWidget);
  });

  testWidgets("another answer in words goes into the box's own input", (tester) async {
    final o = await _open(tester, promptQuestion(), preselect: 0);
    final token = o.fake.current(_id)!.token;
    await tester.enterText(find.byType(EditableText), '先只做游标');
    await tester.pump();
    expect(find.text('用这句话回答'), findsOneWidget);
    // Writing takes the place of the choice.
    expect(find.text('回答“游标（推荐）”'), findsNothing);
    await _tapText(tester, '用这句话回答');
    expect(find.text('正在回答…'), findsOneWidget);
    await _reply(tester);
    expect(o.fake.filled, [(_id, token, '先只做游标')]);
    expect(o.fake.said, isEmpty);
    expect(o.fake.pressed, isEmpty);
    expect(o.ends.single.kind, PromptEndKind.answered);
    expect(o.ends.single.answer, '先只做游标');
  });

  testWidgets('a permission is denied with words', (tester) async {
    final o = await _open(tester, promptBash());
    await tester.enterText(find.byType(EditableText), '先别跑测试');
    await tester.pump();
    await _tapText(tester, '不批准，发这句话');
    await _reply(tester);
    expect(o.fake.filled.single.$3, '先别跑测试');
    expect(o.ends.single.kind, PromptEndKind.answered);
  });

  testWidgets('a plan is sent back with words', (tester) async {
    final p = await _open(tester, promptPlan());
    expect(find.text('要改计划？写下要改的地方…'), findsOneWidget);
    await tester.enterText(find.byType(EditableText), '第二步先写测试');
    await tester.pump();
    await _tapText(tester, '按这句话改计划');
    await _reply(tester);
    expect(p.fake.filled.single.$3, '第二步先写测试');
    expect(p.ends.single.kind, PromptEndKind.answered);
  });

  testWidgets('without an input to fill, the words close the box and go as a message', (tester) async {
    final o = await _open(tester, promptQuestion());
    // An older helper: chat.fill is not there.
    o.fake.fillReplies[_id] = [FakeFill.failed(NotSent.noInput)];
    await tester.enterText(find.byType(EditableText), '先只做游标');
    await tester.pump();
    await _tapText(tester, '用这句话回答');
    await _reply(tester);
    await _reply(tester);
    expect(o.fake.said, [(_id, '先只做游标')]);
    expect(o.ends.single.kind, PromptEndKind.words);
    expect(o.ends.single.words, '先只做游标');
  });

  testWidgets('words that did not go come back to the input', (tester) async {
    final o = await _open(tester, promptQuestion());
    o.fake.fillReplies[_id] = [FakeFill.failed(NotSent.noInput)];
    o.fake.wordReplies[_id] = [const WordsSent(sending: NotSent.running)];
    await tester.enterText(find.byType(EditableText), '先只做游标');
    await tester.pump();
    await _tapText(tester, '用这句话回答');
    await _reply(tester);
    await _reply(tester);
    expect(o.ends.single.kind, PromptEndKind.wordsUnsent);
    expect(o.ends.single.reason, NotSent.running);
    expect(find.text('先只做游标'), findsOneWidget);
  });

  testWidgets('the box went while the words were not taken: they come back to the input', (tester) async {
    final o = await _open(tester, promptQuestion());
    o.fake.fillReplies[_id] = [FakeFill.failed(NotSent.changed, gone: true)];
    await tester.enterText(find.byType(EditableText), '先只做游标');
    await tester.pump();
    await _tapText(tester, '用这句话回答');
    await _reply(tester);
    expect(o.ends.single.kind, PromptEndKind.wordsUnsent);
    expect(o.ends.single.words, '先只做游标');
  });

  testWidgets("words already in the box's input: nothing pressed, the words stay", (tester) async {
    for (final (reason, title) in [
      (NotSent.draft, '终端里这个框的输入栏已经有字，什么都没按'),
      (NotSent.unconfirmed, '字可能留在了终端的输入栏里，没有提交'),
      (NotSent.focus, '没能移到框的输入栏，什么都没填'),
    ]) {
      final o = await _open(tester, promptQuestion());
      o.fake.fillReplies[_id] = [FakeFill.failed(reason, pasted: reason == NotSent.unconfirmed)];
      await tester.enterText(find.byType(EditableText), '先只做游标');
      await tester.pump();
      await _tapText(tester, '用这句话回答');
      await _reply(tester);
      expect(_shows(title), isTrue, reason: reason.name);
      expect(o.ends, isEmpty);
      expect(o.fake.said, isEmpty);
      expect(find.text('先只做游标'), findsOneWidget);
    }
  });

  testWidgets('on a multiple choice page the words are an answer and go in before next', (tester) async {
    final o = await _open(tester, promptMulti(checked: const [false, false, false]));
    expect(find.text('先勾至少一项'), findsOneWidget);
    await tester.enterText(find.byType(EditableText), '导出');
    await tester.pump();
    // Not "send this": the page's own button takes the words with it.
    expect(find.text('发送这句话'), findsNothing);
    await _tapText(tester, '下一步：核对回答');
    expect(find.text('正在同步到终端…'), findsOneWidget);
    await _reply(tester);
    await _reply(tester);
    expect(o.fake.filled.single.$3, '导出');
    expect(_keys(o), ['Tab']);
  });

  testWidgets('words already in the input from elsewhere are not taken for these', (tester) async {
    final view = promptMulti(checked: const [false, false, false]);
    final o = await _open(
      tester,
      view.copyWith(input: const PromptInput(InputKind.answer, submit: false, text: '导出', checked: true)),
    );
    await tester.enterText(find.byType(EditableText), '导出');
    await tester.pump();
    await _tapText(tester, '下一步：核对回答');
    await _reply(tester);
    expect(o.fake.filled.single.$3, '导出');
    expect(_keys(o), isEmpty);
    expect(_shows('终端里这个框的输入栏已经有字，什么都没按'), isTrue);
  });

  testWidgets('a next that did not go does not fill the words again', (tester) async {
    final view = promptMulti(checked: const [false, false, false]);
    final o = await _open(tester, view);
    final filled = view.copyWith(input: const PromptInput(InputKind.answer, submit: false, text: '导出', checked: true));
    o.fake.keyReplies[_id] = [FakeKeys.failed(NotSent.changed, screen: filled)];
    await tester.enterText(find.byType(EditableText), '导出');
    await tester.pump();
    await _tapText(tester, '下一步：核对回答');
    await _reply(tester);
    await _reply(tester);
    expect(o.fake.filled, hasLength(1));
    expect(_keys(o), ['Tab']);
    expect(find.text('导出'), findsOneWidget);
    await tester.pump(PromptPanel.arming);
    await settle(tester);
    await _tapText(tester, '下一步：核对回答');
    await _reply(tester);
    expect(o.fake.filled, hasLength(1));
    expect(_keys(o), ['Tab', 'Tab']);
  });

  testWidgets('ticks changed in the terminal after the fill: the page does not go on', (tester) async {
    final view = promptMulti(checked: const [false, false, false]);
    final o = await _open(tester, view);
    final ticked = promptMulti(checked: const [true, false, false])
        .copyWith(input: const PromptInput(InputKind.answer, submit: false, text: '导出', checked: true));
    o.fake.fillReplies[_id] = [FakeFill.answered(ticked)];
    await tester.enterText(find.byType(EditableText), '导出');
    await tester.pump();
    await _tapText(tester, '下一步：核对回答');
    await _reply(tester);
    expect(o.fake.filled, hasLength(1));
    expect(_keys(o), isEmpty);
    expect(_shows('框刚重画了一下'), isTrue);
  });

  testWidgets('words in an unticked input are not an answer', (tester) async {
    final view = promptMulti(checked: const [false, false, false]);
    await _open(
      tester,
      view.copyWith(input: const PromptInput(InputKind.answer, submit: false, text: '导出', checked: false)),
    );
    expect(find.text('先勾至少一项'), findsOneWidget);
  });

  testWidgets("agy's file box: only its choices answer it, no words and no Esc", (tester) async {
    final o = await _open(tester, promptAgyEdit());
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('或者写别的回答…'), findsNothing);
    expect(find.text('先选一个回答'), findsOneWidget);

    await _tapText(tester, 'No, reject this change');
    await _tapText(tester, '回答“No, reject this change”');
    expect(_keys(o), ['2']);
    await _reply(tester);
    expect(o.ends.single.kind, PromptEndKind.answered);
    expect(o.ends.single.answer, 'No, reject this change');
    expect(o.fake.said, isEmpty);
  });

  testWidgets('words written for a box that turns into a file box are not sent with it', (tester) async {
    final o = await _open(tester, promptQuestion());
    await tester.enterText(find.byType(EditableText), '先只做游标');
    await tester.pump();
    expect(find.text('用这句话回答'), findsOneWidget);

    o.fake.show(_id, promptAgyEdit());
    await tester.pump();
    await settle(tester);
    expect(_shows('Accept this file edit?'), isTrue);
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('用这句话回答'), findsNothing);
    expect(find.text('发送这句话'), findsNothing);
    expect(find.text('先选一个回答'), findsOneWidget);
    expect(o.fake.said, isEmpty);
    expect(o.fake.pressed, isEmpty);
  });

  testWidgets('later folds it into a capsule that opens it again', (tester) async {
    await _open(tester, promptQuestion());
    await _tapText(tester, '稍后');
    await settle(tester);
    expect(find.byType(PromptPanel), findsNothing);
    expect(find.text('在等你回答'), findsOneWidget);
    await _tapText(tester, '在等你回答');
    await settle(tester);
    expect(find.byType(PromptPanel), findsOneWidget);
  });

  testWidgets('an unrecognized box: cursor keys move it, Enter answers', (tester) async {
    final o = await _open(tester, promptUnknown());
    expect(find.text('按回车'), findsOneWidget);
    // No digits: one might answer at once.
    expect(find.text('Yes'), findsNothing);

    await _tap(tester, find.bySemanticsLabel('下'));
    await _reply(tester);
    expect(_keys(o), ['Down']);
    expect(o.ends, isEmpty);

    // Moving the cursor did not start the 500 ms again.
    await _tapText(tester, '按回车');
    expect(_keys(o).last, 'Enter');
    await _reply(tester);
    expect(o.ends.single.kind, PromptEndKind.answered);
  });

  testWidgets('a dialog opened in the terminal is closed with Esc', (tester) async {
    final o = await _open(tester, promptDialog());
    expect(find.text('终端里开着一个对话框'), findsOneWidget);
    expect(find.text('收起'), findsOneWidget);
    await _tapText(tester, '按 Esc 关掉它');
    expect(_keys(o), ['Escape']);
    await _reply(tester);
    expect(find.byType(PromptPanel), findsNothing);
  });

  testWidgets('a long upper part opens and the raw box shows', (tester) async {
    await _open(tester, promptEdit());
    expect(find.text('展开全部 14 行'), findsOneWidget);
    await _tapText(tester, '展开全部 14 行');
    expect(find.text('收起'), findsOneWidget);
    await _tapText(tester, '展开终端里的原样');
    expect(_shows('Do you want to make this edit'), isTrue);
    expect(find.text('收起原样'), findsOneWidget);
  });

  testWidgets('the plan reads from the transcript, in Markdown', (tester) async {
    await _open(tester, promptPlan());
    expect(find.text('计划全文 · 22 行'), findsOneWidget);
    expect(find.text('展开计划全文'), findsOneWidget);
    expect(find.text('要改计划？写下要改的地方…'), findsOneWidget);
  });

  testWidgets('agy multiple choice write-in with submit=true fills and finishes or advances without extra Enter', (
    tester,
  ) async {
    final agyMulti = PromptView(
      kind: WaitKind.question,
      question: 'Question 1/2: Which features?',
      multi: true,
      input: const PromptInput(InputKind.answer, submit: true),
      next: const ['Enter'],
      options: const [
        PromptOption('Auth', keys: ['1'], current: true, checked: true),
        PromptOption('Export', keys: ['2'], checked: false),
      ],
    );

    // Case 1: last question — fill submits and closes the prompt immediately.
    final o1 = await _open(tester, agyMulti);
    final token1 = o1.fake.current(_id)!.token;
    await tester.enterText(find.byType(EditableText), 'CustomFeat');
    await tester.pump();
    expect(find.text('下一步'), findsOneWidget);
    await _tapText(tester, '下一步');
    await _reply(tester);
    expect(o1.fake.filled, [(_id, token1, 'CustomFeat')]);
    expect(o1.fake.pressed, isEmpty);
    expect(o1.ends.single.kind, PromptEndKind.answered);
    expect(o1.ends.single.answer, 'CustomFeat');

    // Case 2: multi-question — fill submits Question 1/2 and screen shows Question 2/2.
    await tester.pumpWidget(const SizedBox.shrink());
    final o2 = await _open(tester, agyMulti);
    o2.fake.fillReplies[_id] = [FakeFill.answered(promptQuestion())];
    await tester.enterText(find.byType(EditableText), 'CustomFeat');
    await tester.pump();
    await _tapText(tester, '下一步');
    await _reply(tester);
    expect(o2.fake.pressed, isEmpty);
    expect(o2.ends, isEmpty);
    expect(find.text('分页用哪种方式？'), findsOneWidget);
    expect(find.text('框刚刚变了，什么都没按'), findsNothing);
    expect(tester.widget<EditableText>(find.byType(EditableText)).controller.text, isEmpty);
  });
}
