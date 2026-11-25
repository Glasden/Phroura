import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/model_picker.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/fake_backend.dart';
import 'support/shots.dart';

// agy's live picker on the phone (ADR-0090 batch 2, ADR-0100): its mode, /effort,
// and the Orchestrator's two roles (DESIGN-mobile §5.4).

const _session = 'ph-agy-web';
const _record =
    '/home/u/.gemini/antigravity-cli/brain/0f5c2a8e-1b2c-4d5e-8f90-a1b2c3d4e5f6/.system_generated/logs/transcript_full.jsonl';

const _models = [
  ChatModelOption(id: 'gemini-4-neon', name: 'Gemini 4 Neon', efforts: ['low', 'medium', 'high', 'xhigh']),
  ChatModelOption(id: 'orchestrator', name: 'Orchestrator', efforts: []),
  ChatModelOption(id: 'gemini-3.8-flash', name: 'Gemini 3.8 Flash', efforts: ['low', 'medium', 'high']),
  ChatModelOption(id: 'claude-sonnet-5-5', name: 'Claude Sonnet 5.5', efforts: []),
];

const _roles = ChatModelRoleOptions(
  planners: [
    ChatModelOption(id: 'gemini-4-neon', name: 'Gemini 4 Neon', efforts: ['low', 'medium', 'high', 'xhigh']),
    ChatModelOption(id: 'claude-opus-5-5', name: 'Claude Opus 5.5', efforts: ['low', 'medium', 'high']),
  ],
  executors: [
    ChatModelOption(id: 'gemini-4-hydrogen', name: 'Gemini 4 Hydrogen', efforts: ['low', 'medium', 'high', 'xhigh']),
    ChatModelOption(id: 'claude-sonnet-5-5', name: 'Claude Sonnet 5.5', efforts: ['low', 'medium', 'high']),
  ],
);

void main() {
  testWidgets('agy: plan mode in the input, /effort opens the bar, the Orchestrator\'s roles go together', (
    tester,
  ) async {
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: _session, name: _session, kind: 'agy', transcript: _record, steer: 'ready')],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    var current = const ChatModelSelection('gemini-4-neon', name: 'Gemini 4 Neon', effort: 'high');
    final binding = 'b' * 64;
    backend.onLiveModels = (p) async => ChatModelsResult(
      binding: binding,
      current: current,
      mode: 'plan',
      models: p.currentOnly ? const [] : _models,
      orchestrator: p.currentOnly ? null : _roles,
    );
    backend.onModel = (p) async {
      final planner = p.planner, executor = p.executor;
      current = planner != null && executor != null
          ? ChatModelSelection(
              'orchestrator',
              name: 'Orchestrator',
              planner: ChatModelRole(id: planner.id, name: 'Claude Opus 5.5', effort: planner.effort),
              executor: ChatModelRole(id: executor.id, name: 'Claude Sonnet 5.5', effort: executor.effort),
            )
          : ChatModelSelection(p.model!, name: p.model, effort: p.effort);
      return ChatModelResult(sent: true, current: current);
    };
    final store = chatStore(
      chats: chats,
      sessions: [
        SessionView(
          id: _session,
          name: _session,
          title: '登录页',
          project: 'web',
          path: '/home/u/web',
          created: fixedNow,
          agent: AgentKind.agy,
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, _session);
    backend.feeds.single.add(const ChatUpdate(reset: true));
    await settle(tester);

    // Plan mode: the placeholder says so, and open, a chip by the "+".
    expect(find.text('发给 Antigravity（计划模式）'), findsOneWidget);
    await tester.tap(find.byType(TextField));
    await settle(tester);
    expect(find.descendant(of: find.byType(ModeChip), matching: find.text('计划模式')), findsOneWidget);
    expect(find.text('Gemini 4 Neon 高'), findsOneWidget);
    await shot(tester, 'agy-mode-plan');

    // /effort raises agy's own picker in the terminal: the phone's opens.
    await tester.enterText(find.byType(TextField), '/effort');
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('发送'));
    await settle(tester);
    expect(find.byType(EffortSlider), findsOneWidget);
    expect(composerText(tester), isEmpty);
    expect(backend.sendRequests, isEmpty);

    // The Orchestrator, from the sheet's list: two roles, each a model and its levels.
    expectSliderTitle('高', 'Gemini 4 Neon');
    await tester.tap(sliderTitle());
    await settle(tester);
    await tester.tap(find.text('模型'));
    await settle(tester);
    await tester.tap(find.text('Orchestrator').hitTestable());
    await settle(tester);
    expect(find.text('规划'), findsOneWidget);
    expect(find.text('执行'), findsOneWidget);
    expect(find.textContaining('规划模型拆解任务'), findsOneWidget);
    // The first candidates at their top levels, as agy itself (ADR-0090), on a
    // bar each with the level after the model's name (ADR-0113).
    expect(find.bySemanticsLabel('规划 · 很高'), findsOneWidget);
    expect(tester.getSemantics(find.bySemanticsLabel('规划 · 很高')), isSemantics(isSelected: true));
    expect(find.byType(LevelBar), findsNWidgets(2));
    expect(find.text(' · 很高'), findsWidgets);
    await shot(tester, 'agy-orchestrator-sheet');

    await tester.tap(find.text('规划'));
    await settle(tester);
    await tester.tap(find.text('Claude Opus 5.5').hitTestable());
    await settle(tester);
    // It has no "very high": its top one.
    expect(tester.getSemantics(find.bySemanticsLabel('规划 · 高')), isSemantics(isSelected: true));
    expect(find.bySemanticsLabel('规划 · 很高'), findsNothing);
    await tester.tap(find.bySemanticsLabel('规划 · 低'));
    await settle(tester);
    expect(tester.getSemantics(find.bySemanticsLabel('规划 · 低')), isSemantics(isSelected: true));
    expect(find.text(' · 低'), findsOneWidget);
    await tester.tap(find.text('执行'));
    await settle(tester);
    await shot(tester, 'agy-orchestrator-executors');
    await tester.tap(find.text('Claude Sonnet 5.5').hitTestable());
    await settle(tester);
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests.single.toJson(), {
      'session': _session,
      'agent': 'agy',
      'transcriptPath': _record,
      'model': 'orchestrator',
      'binding': binding,
      'planner': {'id': 'claude-opus-5-5', 'effort': 'low'},
      'executor': {'id': 'claude-sonnet-5-5', 'effort': 'high'},
    });
    // By its planner, as the desktop's button.
    expect(find.text('Orchestrator · Claude Opus 5.5'), findsOneWidget);

    // On the Orchestrator, the picker opens at the sheet: it has no one level.
    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    expect(find.byType(EffortSlider), findsNothing);
    expect(tester.getSemantics(find.bySemanticsLabel('规划 · 低')), isSemantics(isSelected: true));
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests, hasLength(1));

    // A model of one level: the bar has nothing to pick, and says so.
    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    await tester.tap(find.text('模型'));
    await settle(tester);
    await tester.tap(
      find.descendant(of: find.byType(ModelList), matching: find.text('Claude Sonnet 5.5')).hitTestable(),
    );
    await settle(tester);
    expect(find.text('规划'), findsNothing);
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests.last.toJson(), {
      'session': _session,
      'agent': 'agy',
      'transcriptPath': _record,
      'model': 'claude-sonnet-5-5',
      'binding': binding,
    });
    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    expect(find.byType(EffortSlider), findsOneWidget);
    expect(find.text('这个型号只有一档 · 点上面的字换型号'), findsOneWidget);
    // No level to say: the model big, and more settings under it (ADR-0113).
    expectSliderTitle('Claude Sonnet 5.5', '更多设置');
    await shot(tester, 'agy-one-level');
    await tester.pumpWidget(const SizedBox.shrink());
  });
}

/// The chat's own input.
String composerText(WidgetTester tester) => tester
    .widget<TextField>(find.descendant(of: find.byType(Composer), matching: find.byType(TextField)))
    .controller!
    .text;
