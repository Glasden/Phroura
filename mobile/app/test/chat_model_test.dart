import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/format.dart';
import 'package:phroura/pages/chat/model_picker.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/fake_backend.dart';
import 'support/prompt_host.dart';
import 'support/shots.dart';

// The input folded and open, and the model picker (DESIGN-mobile §5.4,
// ADR-0056, canvas J row).

Rect _composer(WidgetTester tester) => tester.getRect(find.byType(Composer));

/// Whether the input is painted after the picker's layer, over it.
bool _inputOverPicker(WidgetTester tester) {
  final picker = find.byKey(const ValueKey('picker'));
  final stack = tester.widget<Stack>(find.ancestor(of: picker, matching: find.byType(Stack)).first);
  final keys = [for (final c in stack.children) c.key];
  return keys.indexOf(const ValueKey('composer')) > keys.indexOf(const ValueKey('picker'));
}

/// The effort bar's stop [i] of [n], Claude's (after "auto") or Codex's.
Offset _stop(WidgetTester tester, int i, int n, {bool auto = true}) {
  final r = tester.getRect(find.byType(EffortSlider));
  final left = r.left + (auto ? 72 : 4);
  final track = r.width - (auto ? 76 : 8);
  return Offset(left + 26 + i * (track - 52) / (n - 1), r.center.dy);
}

/// A tap on the veil, well above the bar's title.
Future<void> _beside(WidgetTester tester) async {
  await tester.tapAt(const Offset(195, 300));
  await tester.pump();
}

List<String> _userRows(FakeChat chat) => [
  for (final r in chat.state.rows)
    if (r.kind == 'user' && (r.text ?? '').startsWith('/')) r.text!,
];

Future<void> _openBar(WidgetTester tester) async {
  await tester.tap(find.byType(ModelButton));
  await tester.pump();
  await settle(tester);
}

/// A handle that sends and never sees the result.
class _Silent extends FakeChat {
  _Silent() : super(const [], model: const {'id': 'claude-opus-5-5', 'name': 'Opus 5.5', 'effort': 'high'});
  int switches = 0;

  @override
  Future<ModelSent> switchModel(ModelChange change) async {
    switches++;
    return const ModelSent(Sent.ok(), command: '/effort low');
  }
}

void main() {
  test('agy exposes picker roles, immediate steering and a configurable fake mode', () {
    expect(AgentKind.values.where((agent) => agent.liveModels), [AgentKind.pi, AgentKind.agy, AgentKind.opencode]);
    expect(AgentKind.values.where((agent) => agent.modelRoles), [AgentKind.agy]);
    expect(AgentKind.values.where((agent) => agent.levelCommand), [AgentKind.claude, AgentKind.agy]);
    expect(AgentKind.values.where((agent) => agent.chatSteer), [AgentKind.claude, AgentKind.codex, AgentKind.agy]);
    expect(AgentKind.values.where((agent) => agent.chatSteerTurn), [AgentKind.codex]);
    expect(AgentKind.values.where((agent) => agent.steerNow), [AgentKind.agy]);
    final handle = FakeChat(const [], mode: 'plan');
    addTearDown(handle.close);
    expect(handle.mode, 'plan');
    var notifications = 0;
    handle.addListener(() => notifications++);
    handle.setMode('plan');
    handle.setMode('accept-edits');
    expect(handle.mode, 'accept-edits');
    expect(notifications, 1);
  });

  testWidgets('the input is short until the keyboard is wanted, and open while it holds words', (tester) async {
    await pumpChat(tester, chatStore(), 'attach');
    var r = _composer(tester);
    expect(r.left, 44);
    expect(r.width, 390 - 88);
    expect(r.height, 56);
    expect(find.text('发给 Claude Code'), findsOneWidget);
    expect(tester.getSize(find.byType(EffortGauge)), const Size.square(ChatSize.inputGauge));
    expect(
      tester.getSize(find.byType(ModelButton)).width,
      ChatSize.inputButton,
      reason: 'the room the placeholder leaves it',
    );

    await tester.tap(find.byType(TextField));
    await tester.pump();
    await settle(tester);
    r = _composer(tester);
    expect(r.left, 12);
    expect(r.width, 390 - 24);
    expect(r.height, 96);
    // Open, the model and level take the gauge's place.
    expect(find.text('Opus 5.5 高'), findsOneWidget);
    expect(find.byType(EffortGauge), findsNothing);

    await tester.enterText(find.byType(TextField), '再看一下');
    FocusManager.instance.primaryFocus?.unfocus();
    await tester.pump();
    await settle(tester);
    expect(_composer(tester).width, 390 - 24, reason: 'words keep it open');

    await tester.enterText(find.byType(TextField), '');
    FocusManager.instance.primaryFocus?.unfocus();
    await tester.pump();
    await settle(tester);
    expect(_composer(tester).width, 390 - 88);
  });

  testWidgets('on a narrow phone the short input comes nearer the sides; its placeholder keeps to one line', (
    tester,
  ) async {
    await pumpChat(tester, chatStore(), 'attach');
    // The phone the user has: 352 wide (390 is the reference).
    tester.view.physicalSize = const Size(352, 780) * tester.view.devicePixelRatio;
    await tester.pump();
    var r = _composer(tester);
    expect(r.left, lessThan(44));
    expect(r.left, greaterThan(12));
    expect(r.height, 56, reason: 'one line');
    // Large text: as near as the open input, and then an ellipsis.
    tester.platformDispatcher.textScaleFactorTestValue = 1.6;
    await tester.pump();
    r = _composer(tester);
    expect(r.left, 12);
    final hint = tester.renderObject<RenderParagraph>(
      find.descendant(of: find.byType(Composer), matching: find.text('发给 Claude Code')),
    );
    expect(hint.maxLines, 1);
  });

  testWidgets('the input and the picker fade their glass themselves, never under an Opacity', skip: !glassAvailable, (
    tester,
  ) async {
    await pumpChat(tester, chatStore(material: GlassMaterial.glass), 'attach');
    Future<void> frames(String what) async {
      for (var i = 0; i < 12; i++) {
        await tester.pump(const Duration(milliseconds: 30));
        final at = '$what, ${(i + 1) * 30} ms';
        expect(debugGlassUnderOpacity(), isEmpty, reason: at);
        expect(debugGlassHiddenInGroups(), isEmpty, reason: at);
        // Only the knob's lens fades part way; big panes change shape.
        for (final s in debugGlassFadingPanes()) {
          expect(s.longestSide, lessThanOrEqualTo(ModelSize.knob), reason: '$at: $s fades on its own');
        }
      }
    }

    await tester.tap(find.byType(ModelButton));
    await frames('the bar coming');
    await tester.tap(sliderTitle());
    await frames('the sheet coming');
    await tester.tap(find.text('模型'));
    await frames('the list opening');
    await tester.tap(find.text('模型'));
    await frames('the list closing');
    await tester.tap(find.text('完成'));
    await frames('the sheet going');
  });

  testWidgets("the bar's glass comes out of the input's: the same place on its first frame, the input's gone", (
    tester,
  ) async {
    await pumpChat(tester, chatStore(), 'attach');
    final input = _composer(tester);
    Glass inputGlass() =>
        tester.widget<Glass>(find.descendant(of: find.byType(Composer), matching: find.byType(Glass)));
    expect(inputGlass().fade, 1);
    await tester.tap(find.byType(ModelButton));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 1));
    final bar = find.descendant(of: find.byType(EffortSlider), matching: find.byType(Glass));
    final first = tester.getRect(bar);
    expect(first.left, moreOrLessEquals(input.left, epsilon: 1));
    expect(first.right, moreOrLessEquals(input.right, epsilon: 1));
    expect(first.bottom, moreOrLessEquals(input.bottom, epsilon: 1));
    expect(first.height, moreOrLessEquals(input.height, epsilon: 1));
    expect(inputGlass().fade, 0, reason: "one pane: the input's glass is the bar's now");
    expect(_inputOverPicker(tester), isTrue, reason: 'what goes on the pane is over it, not under it');
    await settle(tester);
    final r = tester.getRect(find.byType(EffortSlider));
    expect(tester.getRect(bar), r, reason: 'the bar, its own shape');
    // Back: it turns into the input again, which has its glass once more;
    // the input's words come back on the pane, not blurred under it.
    await _beside(tester);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 120));
    expect(find.byType(EffortSlider), findsOneWidget);
    expect(inputGlass().content, greaterThan(0));
    expect(_inputOverPicker(tester), isTrue);
    await settle(tester);
    expect(find.byType(EffortSlider), findsNothing);
    expect(inputGlass().fade, 1);
  });

  testWidgets('the gauge opens the effort bar; a tap beside it switches, then the record says so', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, 'attach');
    final chat = chatOf(store, 'attach');
    await _openBar(tester);
    expect(find.byType(EffortSlider), findsOneWidget);
    // The level big, the model under it (ADR-0113).
    expectSliderTitle('高', 'Opus 5.5');
    expect(find.text('自动'), findsOneWidget);

    await tester.tapAt(_stop(tester, 3, 5));
    await tester.pump();
    expectSliderTitle('很高', 'Opus 5.5');
    expect(flames(find.byType(EffortSlider)), findsNothing);
    expect(find.text('点空白处收起并切换'), findsOneWidget);

    await _beside(tester);
    expect(find.text('正在切换…'), findsOneWidget);
    await settle(tester);
    expect(_userRows(chat), ['/effort xhigh']);
    expect(chat.state.model?['effort'], 'xhigh');
    expect(find.text('正在切换…'), findsNothing);
  });

  testWidgets('Max says it is for this session; auto sits apart', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, 'attach');
    await _openBar(tester);
    await tester.tapAt(_stop(tester, 4, 5));
    await tester.pump();
    expect(find.text('最高只对本会话生效 · 点空白处收起并切换'), findsOneWidget);
    // The top level's knob has the flame (ADR-0113).
    expect(flames(find.byType(EffortSlider)), findsOneWidget);
    await tester.tap(find.descendant(of: find.byType(EffortSlider), matching: find.text('自动')));
    await tester.pump();
    expectSliderTitle('自动', 'Opus 5.5');
    expect(flames(find.byType(EffortSlider)), findsNothing);
    await _beside(tester);
    await settle(tester);
    expect(_userRows(chatOf(store, 'attach')), ['/effort auto']);
  });

  testWidgets(
    'on glass the knob is a disc at rest; a lens rises while it is held or slides, and settles after',
    skip: !glassAvailable,
    (tester) async {
      await pumpChat(tester, chatStore(material: GlassMaterial.glass), 'attach');
      await _openBar(tester);
      final lens = find.descendant(of: find.byType(EffortSlider), matching: find.byType(GlassLens));
      expect(lens, findsNothing, reason: 'at rest (ADR-0115)');

      // Held: up before it moves.
      final finger = await tester.startGesture(_stop(tester, 2, 5));
      await tester.pump(const Duration(milliseconds: 120));
      await tester.pump(const Duration(milliseconds: 160));
      expect(lens, findsOneWidget);
      expect(tester.getSize(lens).width, greaterThan(ModelSize.knob), reason: 'a little larger than the disc');
      // Dragged to the top level: up all the way, the flame over a halo.
      for (var i = 0; i < 8; i++) {
        await finger.moveBy(Offset((_stop(tester, 4, 5).dx - _stop(tester, 2, 5).dx) / 8, 0));
        await tester.pump(const Duration(milliseconds: 16));
      }
      await tester.pump(const Duration(milliseconds: 300));
      expectSliderTitle('最高', 'Opus 5.5');
      expect(lens, findsOneWidget, reason: 'still held');
      expect(flames(find.byType(EffortSlider)), findsNWidgets(2));
      await finger.up();
      await settle(tester);
      expect(lens, findsNothing, reason: 'settled');
      expect(flames(find.byType(EffortSlider)), findsOneWidget, reason: 'on the disc');

      // A tap: it rises, slides, and settles.
      await tester.tapAt(_stop(tester, 1, 5));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));
      expect(lens, findsOneWidget);
      await settle(tester);
      expect(lens, findsNothing);
      expectSliderTitle('中', 'Opus 5.5');

      // With reduced motion no lens rises (DESIGN-mobile §12).
      tester.platformDispatcher.accessibilityFeaturesTestValue = const FakeAccessibilityFeatures(
        disableAnimations: true,
      );
      addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
      await tester.pump();
      final held = await tester.startGesture(_stop(tester, 3, 5));
      await tester.pump(const Duration(milliseconds: 300));
      expect(lens, findsNothing);
      await held.up();
      await tester.pump();
      expect(lens, findsNothing);
    },
  );

  testWidgets('the sheet changes the model and Ultracode; they go one by one, each after the last shows', (
    tester,
  ) async {
    final store = chatStore();
    await pumpChat(tester, store, 'attach');
    final chat = chatOf(store, 'attach');
    await _openBar(tester);
    await tester.tap(sliderTitle());
    await tester.pump();
    await settle(tester);
    expect(find.byType(ModelSheet), findsOneWidget);
    expect(_inputOverPicker(tester), isFalse, reason: 'the sheet stands over the input');
    expect(find.text('Claude Code 会把模型、强度和快速模式存为新会话的默认值；最高和 Ultracode 只对本会话生效。'), findsOneWidget);

    await tester.tap(find.text('模型'));
    await tester.pump();
    await settle(tester);
    expect(find.text('Claude Code 推荐的模型'), findsOneWidget);
    await tester.tap(find.text('Sonnet'));
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('Ultracode').first);
    await tester.pump();
    await tester.tap(find.text('完成'));
    await tester.pump();

    expect(find.text('正在切换…'), findsOneWidget);
    await tester.pump(const Duration(milliseconds: 900));
    expect(_userRows(chat), ['/model sonnet'], reason: 'the next waits for the first to show');
    await settle(tester);
    expect(_userRows(chat), ['/model sonnet', '/effort ultracode on']);
    expect(chat.state.model?['name'], 'Sonnet 5.5');
    expect(chat.state.model?['ultracode'], true);
    expect(find.text('正在切换…'), findsNothing);
  });

  testWidgets('the sheet turns fast mode on after the rest, and the title says so (ADR-0103)', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, 'attach');
    final chat = chatOf(store, 'attach');
    await _openBar(tester);
    await tester.tap(sliderTitle());
    await tester.pump();
    await settle(tester);
    expect(find.text('快速模式'), findsOneWidget);
    expect(find.text('速度'), findsNothing, reason: "Claude's speed is the switch, not Codex's row");
    await tester.tap(find.text('Ultracode').first);
    await tester.pump();
    await tester.tap(find.text('快速模式'));
    await tester.pump();
    await tester.tap(find.text('完成'));
    await tester.pump();
    await settle(tester);
    await settle(tester);
    expect(_userRows(chat), ['/effort ultracode on', '/fast on']);
    expect(chat.state.model?['speed'], 'fast');
    final semantics = tester.ensureSemantics();
    expect(
      find.bySemanticsLabel(RegExp('Opus 5.5 高 · Ultracode · 快速')),
      findsOneWidget,
      reason: 'the model button says fast mode',
    );
    semantics.dispose();

    await _openBar(tester);
    expectSliderTitle('高', 'Opus 5.5 · Ultracode · 快速');
    await tester.tap(sliderTitle());
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('快速模式'));
    await tester.pump();
    await tester.tap(find.text('完成'));
    await tester.pump();
    await settle(tester);
    expect(_userRows(chat).last, '/fast off');
    expect(chat.state.model?['speed'], 'standard');
  });

  testWidgets("Codex: the sheet has the model's speeds and sends one only when it changed (ADR-0103)", (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$7');
    final chat = chatOf(store, r'$7');
    await _openBar(tester);
    await tester.tap(sliderTitle());
    await tester.pump();
    await settle(tester);
    // GPT-6-Astra has the priority tier only.
    expect(find.text('速度'), findsOneWidget);
    expect(find.text('标准'), findsOneWidget);
    expect(find.text('快速'), findsOneWidget);
    expect(find.text('极速'), findsNothing);
    expect(find.text('更改应用于当前 Codex 会话。快速和极速响应更快，用量按更高的倍率计。'), findsOneWidget);
    await tester.tap(find.text('快速'));
    await tester.pump();
    expect(find.text('· 快速'), findsNothing, reason: 'the sheet covers the title; it says it once back');

    await tester.tap(find.text('模型'));
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('GPT-6.1-Sol'));
    await tester.pump();
    await settle(tester);
    expect(find.text('极速'), findsOneWidget, reason: 'GPT-6.1-Sol has ultrafast too');
    await tester.tap(find.text('极速'));
    await tester.pump();
    await tester.tap(find.text('完成'));
    await tester.pump();
    await settle(tester);
    expect(chat.state.model?['id'], 'gpt-6.1-sol');
    expect(chat.state.model?['effort'], 'high');
    expect(chat.state.model?['speed'], 'ultrafast');
    expect(find.text('正在切换…'), findsNothing);

    // A model without tiers has no speed row.
    await _openBar(tester);
    expectSliderTitle('高', 'GPT-6.1-Sol · 极速');
    await tester.tap(sliderTitle());
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('模型'));
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('GPT-6.1-Terra'));
    await tester.pump();
    await settle(tester);
    expect(find.text('速度'), findsNothing);
  });

  testWidgets("Codex: the bar has the model's levels; a model takes its default level", (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$7');
    final chat = chatOf(store, r'$7');
    await _openBar(tester);
    expect(find.text('自动'), findsNothing);
    // GPT-6-Astra: low, medium, high, xhigh, max, ultra.
    await tester.tapAt(_stop(tester, 5, 6, auto: false));
    await tester.pump();
    expectSliderTitle('Ultra', 'GPT-6-Astra');
    expect(flames(find.byType(EffortSlider)), findsOneWidget, reason: 'Ultra is a top level');
    await tester.tap(sliderTitle());
    await tester.pump();
    await settle(tester);
    expect(find.text('更改应用于当前 Codex 会话。快速和极速响应更快，用量按更高的倍率计。'), findsOneWidget);
    expect(find.text('Ultracode'), findsNothing);
    await tester.tap(find.text('模型'));
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('GPT-6.1-Terra'));
    await tester.pump();
    await settle(tester);
    await tester.tap(find.text('完成'));
    await tester.pump();
    await settle(tester);
    expect(chat.state.model?['id'], 'gpt-6.1-terra');
    expect(chat.state.model?['effort'], 'medium');
    expect(find.text('正在切换…'), findsNothing);
  });

  testWidgets('Codex before a record shows its status line model and finishes a picker switch immediately', (
    tester,
  ) async {
    const id = r'$7';
    final backend = FakeBackend();
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(id: id, kind: 'codex', state: null, sessionId: null, transcript: null)],
    );
    backend.onLiveModels = (request) async => ChatModelsResult(
      current: const ChatModelSelection('gpt-6.1-sol', name: 'GPT-6.1-Sol', effort: 'high'),
      models: request.currentOnly
          ? const []
          : const [
              ChatModelOption(id: 'gpt-6.1-sol', name: 'GPT-6.1-Sol', efforts: ['high']),
              ChatModelOption(id: 'gpt-6.2-sol', name: 'GPT-6.2-Sol', efforts: ['xhigh']),
            ],
    );
    backend.onModel = (_) async => const ChatModelResult(
      sent: true,
      command: '/model gpt-6.2-sol --reasoning=xhigh',
      current: ChatModelSelection('gpt-6.2-sol', name: 'GPT-6.2-Sol', effort: 'xhigh'),
    );
    final chats = LiveChats(backend: backend);
    addTearDown(backend.dispose);
    addTearDown(chats.dispose);
    await pumpChat(tester, chatStore(chats: chats), id);
    await tester.tap(find.byType(TextField));
    await settle(tester);
    expect(find.text('GPT-6.1-Sol 高'), findsOneWidget);

    await _openBar(tester);
    // One level: nothing to say of it, the model big (ADR-0113).
    expectSliderTitle('GPT-6.1-Sol', '更多设置');
    await tester.tap(sliderTitle());
    await settle(tester);
    await tester.tap(find.text('模型'));
    await settle(tester);
    await tester.tap(find.text('GPT-6.2-Sol'));
    await settle(tester);
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests.single.model, 'gpt-6.2-sol');
    expect(backend.feeds, isEmpty);
    expect(find.text('正在切换…'), findsNothing);
    await tester.tap(find.byType(TextField));
    await settle(tester);
    expect(find.text('GPT-6.2-Sol 很高'), findsOneWidget);
  });

  testWidgets('/model typed in the input opens the bar instead of going', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, 'attach');
    final chat = chatOf(store, 'attach');
    final before = chat.state.rows.length;
    await tester.enterText(find.byType(TextField), '/model');
    await tester.pump();
    await tester.tap(find.bySemanticsLabel('发送'));
    await tester.pump();
    await settle(tester);
    expect(find.byType(EffortSlider), findsOneWidget);
    expect(chat.state.rows.length, before);
    expect(find.text('/model'), findsNothing);
  });

  testWidgets('while the agent works the bar says why and nothing changes', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, 'f2');
    await _openBar(tester);
    expect(find.text('Claude Code 空闲时才能切换'), findsOneWidget);
    await tester.tapAt(_stop(tester, 0, 5));
    await tester.pump();
    expectSliderTitle('高', 'Opus 5.5');
    await _beside(tester);
    await settle(tester);
    expect(_userRows(chatOf(store, 'f2')), isEmpty);
  });

  testWidgets('nothing shows in 10 s: lost; a box asking the user stops the clock', (tester) async {
    final h = _Silent();
    var dialog = false;
    final s = ModelSwitch(h, dialogOpen: () => dialog);
    addTearDown(s.dispose);
    s.run([const ModelChange.effort('low')]);
    await tester.pump();
    expect(s.phase, SwitchPhase.switching);
    dialog = true;
    await tester.pump(const Duration(seconds: 25));
    expect(s.phase, SwitchPhase.switching, reason: 'the box is open');
    dialog = false;
    await tester.pump(const Duration(seconds: 11));
    expect(s.phase, SwitchPhase.lost);
    await tester.pump(const Duration(seconds: 9));
    expect(s.phase, SwitchPhase.idle);
    expect(h.switches, 1);
  });

  testWidgets('a switch sends nothing: it says why and the rest do not go', (tester) async {
    final h = FakeChat(const [], model: const {'id': 'claude-opus-5-5'})..close();
    final s = ModelSwitch(h, dialogOpen: () => false);
    addTearDown(s.dispose);
    await s.run([const ModelChange.model('sonnet'), const ModelChange.effort('low')]);
    expect(s.phase, SwitchPhase.failed);
    expect(s.reason, NotSent.other);
    await tester.pump(const Duration(seconds: 9));
    expect(s.phase, SwitchPhase.idle);
  });

  test('a picked change becomes its commands', () {
    const fromPi = ModelPick(model: 'local/plain', effort: 'off');
    const smart = ModelPick(model: 'local/smart');
    expect(smart.changesFrom(fromPi, claude: false, binding: 'selection'), [
      const ModelChange.live('local/smart', null, 'selection'),
    ]);
    expect(smart.copyWith(effort: 'high').changesFrom(fromPi, claude: false, binding: 'selection'), [
      const ModelChange.live('local/smart', 'high', 'selection'),
    ]);
    const from = ModelPick(model: 'opus', effort: 'high');
    expect(const ModelPick(model: 'sonnet', effort: 'max', ultracode: true).changesFrom(from, claude: true), const [
      ModelChange.model('sonnet'),
      ModelChange.effort('max'),
      ModelChange.ultracode(true),
    ]);
    expect(from.changesFrom(from, claude: true), isEmpty);
    // Fast mode goes last: /fast on may change the model (ADR-0103).
    expect(const ModelPick(model: 'sonnet', ultracode: true, fast: true).changesFrom(from, claude: true), const [
      ModelChange.model('sonnet'),
      ModelChange.ultracode(true),
      ModelChange.fast(true),
    ]);
    const astra = ModelPick(model: 'gpt-6-astra', effort: 'high', speed: 'standard');
    expect(astra.copyWith(speed: 'priority').changesFrom(astra, claude: false), const [
      ModelChange.codex('gpt-6-astra', 'high', 'priority'),
    ]);
    expect(astra.copyWith(effort: 'max').changesFrom(astra, claude: false), const [
      ModelChange.codex('gpt-6-astra', 'max'),
    ], reason: 'an unchanged speed is not sent');
    expect(const ModelPick(model: 'gpt-6-astra', effort: 'max').changesFrom(astra, claude: false), const [
      ModelChange.codex('gpt-6-astra', 'max'),
    ], reason: 'nor an unknown one');
    expect(codexSpeeds(const ['priority', 'flex']), ['standard', 'priority']);
    expect(codexSpeeds(const ['ultrafast', 'priority']), ['standard', 'priority', 'ultrafast']);
    expect(codexSpeeds(const ['flex']), isEmpty, reason: 'flex is never offered');
    expect(codexSpeeds(const []), isEmpty);
    expect(
      const ModelPick(
        model: 'gpt-6.1-terra',
        effort: 'medium',
      ).changesFrom(const ModelPick(model: 'gpt-6-astra', effort: 'high'), claude: false),
      const [ModelChange.codex('gpt-6.1-terra', 'medium')],
    );
    expect(modelNameOfId('claude-opus-5-5'), 'Opus 5.5');
    expect(modelNameOfId('claude-3-5-sonnet-20241022'), 'Sonnet 3.5');
    expect(modelNameOfId('claude-opus-5-5[1m]'), 'Opus 5.5 [1m]');
    expect(modelNameOfId('gpt-6-astra'), 'gpt-6-astra');
    expect(modelNameOfId('openai/gpt-6.2-sol-ultrafast'), 'gpt-6.2-sol-ultrafast');
    expect(modelNameOfId('openrouter/meta/llama-5'), 'meta/llama-5');
    expect(modelNameOfId('local/'), 'local/');
    expect(gaugeAt(claudeCatalog.efforts, 'low'), 0);
    expect(gaugeAt(claudeCatalog.efforts, 'max'), 1);
    expect(gaugeAt(claudeCatalog.efforts, 'auto'), isNull);
  });

  testWidgets("the box the phone's own switch raised is answered like any box, without kiln red", (tester) async {
    final store = storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid);
    (store.prompts as FakePrompts).show(r'$1', promptSwitch());
    await pumpApp(
      tester,
      store,
      home: const PromptHost(sessionId: r'$1', switchTarget: 'Opus'),
    );
    await settle(tester);
    expect(find.text('刚才的切换要你确认'), findsOneWidget);
    expect(find.text('切到 Opus 时 Claude Code 弹出了确认，答完才生效。'), findsOneWidget);
    expect(find.text('Yes, switch to Opus 5.5'), findsOneWidget);
    expect(find.text('No, go back'), findsOneWidget);
    expect(find.text('按 Esc 关掉它'), findsNothing);
    final glass = tester.widget<Glass>(
      find.descendant(of: find.byType(PromptPanel), matching: find.byType(Glass)).first,
    );
    expect(glass.warm, isFalse);
  });

  for (final (look, theme, material) in looks) {
    Future<void> open(WidgetTester tester, String id) =>
        pumpChat(tester, chatStore(theme: theme, material: material), id);

    testWidgets('model j1 folded $look', (tester) async {
      await open(tester, 'attach');
      await shot(tester, 'model-j1-folded-$look');
    });

    testWidgets('model j2 open $look', (tester) async {
      await open(tester, 'attach');
      await tester.tap(find.byType(TextField));
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j2-open-$look');
    });

    testWidgets('model j3 bar $look', (tester) async {
      await open(tester, 'attach');
      await _openBar(tester);
      await tester.tapAt(_stop(tester, 3, 5));
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j3-bar-$look');
    });

    testWidgets('model j3 max $look', (tester) async {
      await open(tester, 'attach');
      await _openBar(tester);
      await tester.tapAt(_stop(tester, 4, 5));
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j3-max-$look');
    });

    testWidgets('model j3 codex $look', (tester) async {
      await open(tester, r'$7');
      await _openBar(tester);
      await shot(tester, 'model-j3-codex-$look');
    });

    testWidgets('model j4 sheet $look', (tester) async {
      await open(tester, 'attach');
      await _openBar(tester);
      await tester.tap(sliderTitle());
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j4-sheet-$look');
      await tester.tap(find.text('模型'));
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j4-list-$look');
    });

    testWidgets('model j6 speed $look', (tester) async {
      await open(tester, 'attach');
      await _openBar(tester);
      await tester.tap(sliderTitle());
      await tester.pump();
      await settle(tester);
      await tester.tap(find.text('快速模式'));
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j6-claude-fast-$look');
    });

    testWidgets('model j6 codex speed $look', (tester) async {
      await open(tester, r'$7');
      await _openBar(tester);
      await tester.tap(sliderTitle());
      await tester.pump();
      await settle(tester);
      await tester.tap(find.text('模型'));
      await tester.pump();
      await settle(tester);
      await tester.tap(find.text('GPT-6.1-Sol'));
      await tester.pump();
      await settle(tester);
      await tester.tap(find.text('极速'));
      await tester.pump();
      await settle(tester);
      await shot(tester, 'model-j6-codex-speed-$look');
    });

    testWidgets('model j5 switching $look', (tester) async {
      await open(tester, 'attach');
      await _openBar(tester);
      await tester.tapAt(_stop(tester, 1, 5));
      await tester.pump();
      await _beside(tester);
      await tester.pump(const Duration(milliseconds: 400));
      await shot(tester, 'model-j5-switching-$look');
      await settle(tester);
    });

    testWidgets('model j5 confirm $look', (tester) async {
      final store = storeFor(Scenario.typical, theme, material);
      (store.prompts as FakePrompts).show(r'$1', promptSwitch());
      await pumpApp(
        tester,
        store,
        home: const PromptHost(sessionId: r'$1', switchTarget: 'Opus'),
      );
      await settle(tester);
      await shot(tester, 'model-j5-confirm-$look');
    });
  }
  test('a live catalog groups by provider and every word of a search is to match (ADR-0081)', () {
    const models = [
      ModelOption(id: 'openai/a', name: 'A'),
      ModelOption(id: 'anthropic/b', name: 'B'),
      ModelOption(id: 'openai/c', name: 'Sol Fast'),
      ModelOption(id: 'openrouter/meta/llama', name: 'Llama'),
    ];
    final all = modelGroups(models, live: true);
    expect(all.many, isTrue);
    expect([for (final g in all.groups) g.provider], ['openai', 'anthropic', 'openrouter']);
    expect([for (final m in all.groups.first.models) m.id], ['openai/a', 'openai/c']);
    // Narrowed to one provider, the catalog still has several: the group keeps its name.
    final fast = modelGroups(models, live: true, query: ' FAST  sol ');
    expect(fast.many, isTrue);
    expect([for (final g in fast.groups) g.provider], ['openai']);
    expect(fast.groups.single.models.single.id, 'openai/c');
    expect(modelGroups(models, live: true, query: 'meta/ll').groups.single.models.single.name, 'Llama');
    expect(modelGroups(models, live: true, query: 'nothing').groups, isEmpty);
    expect(modelGroups(models.take(1).toList(), live: true).many, isFalse);
    final codex = modelGroups(const [
      ModelOption(id: 'gpt-6.2', name: 'gpt-6.2'),
      ModelOption(id: 'x/gpt-6.1', name: 'x'),
    ], live: false);
    expect(codex.many, isFalse);
    expect(codex.groups.single.provider, '');
  });
}
