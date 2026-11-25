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
import 'package:phroura/pages/chat/markdown.dart';
import 'package:phroura/pages/chat/model_picker.dart';
import 'package:phroura/pages/chat/viewer.dart';
import 'package:phroura/pages/prompt/prompt_panel.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_servers.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_device.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/theme/tokens.dart';
import 'package:phroura/ui/widgets.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/shots.dart';
import 'support/fake_backend.dart';

int side(WidgetTester tester) => tester.widget<IndexedStack>(find.byType(IndexedStack)).index!;

Finder semantics(String label) => find.bySemanticsLabel(label);

/// The chat's own input, not the panel's "another answer".
String composerText(WidgetTester tester) => tester
    .widget<TextField>(find.descendant(of: find.byType(Composer), matching: find.byType(TextField)))
    .controller!
    .text;

void main() {
  testWidgets('Pi picker reads live choices and applies model and effort while preserving the draft', (tester) async {
    const session = 'ph-pi-api';
    const record = '/home/u/.pi/agent/sessions/api/chat.jsonl';
    const draft = '请检查这个接口的返回值';
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: session, name: session, kind: 'pi', transcript: record)],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    var current = const ChatModelSelection('local/plain', name: 'Plain', effort: 'off');
    final catalogReads = <ChatModelsParams>[];
    final binding = 'a' * 64;
    backend.onLiveModels = (p) async {
      catalogReads.add(p);
      return ChatModelsResult(
        binding: binding,
        current: current,
        models: p.currentOnly
            ? []
            : const [
                ChatModelOption(id: 'local/plain', name: 'Plain', efforts: ['off']),
                ChatModelOption(id: 'local/smart', name: 'Smart', efforts: ['off', 'medium', 'high']),
              ],
      );
    };
    backend.onModel = (p) async {
      current = ChatModelSelection('local/smart', name: 'Smart', effort: p.effort ?? 'medium');
      return ChatModelResult(sent: true, current: current);
    };
    final store = chatStore(
      chats: chats,
      sessions: [
        SessionView(
          id: session,
          name: session,
          title: '接口返回值',
          project: 'api',
          path: '/home/u/api',
          created: fixedNow,
          agent: AgentKind.pi,
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, session);
    backend.feeds.single.add(const ChatUpdate(reset: true));
    await tester.enterText(find.byType(TextField), draft);
    await settle(tester);
    expect(find.text('Plain 关闭'), findsOneWidget);
    expect(catalogReads, isNotEmpty);
    expect(catalogReads.every((p) => p.currentOnly), isTrue);

    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    // One level: the model big (ADR-0113).
    expectSliderTitle('Plain', '更多设置');
    await tester.tap(sliderTitle());
    await settle(tester);
    expect(find.text('更改应用于当前 Pi 会话。'), findsOneWidget);
    await tester.tap(find.text('模型'));
    await settle(tester);
    // One provider: no groups, the rows by their names alone (ADR-0081).
    final list = find.byType(ModelList);
    expect(find.descendant(of: list, matching: find.text('Plain')), findsOneWidget);
    expect(find.descendant(of: list, matching: find.text('Smart')), findsOneWidget);
    expect(find.text('local/plain'), findsNothing);
    expect(find.descendant(of: list, matching: find.text('local')), findsNothing);
    expect(find.descendant(of: list, matching: find.byType(TextField)), findsNothing);
    await shot(tester, 'pi-model-catalog');
    await tester.tap(find.text('Smart'));
    await settle(tester);
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests.single.toJson(), {
      'agent': 'pi',
      'session': session,
      'transcriptPath': record,
      'model': 'local/smart',
      'binding': binding,
    });
    expect(find.text('Smart 中'), findsOneWidget);
    expect(composerText(tester), draft);

    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    final bar = tester.getRect(find.byType(EffortSlider));
    await tester.tapAt(Offset(bar.right - 30, bar.center.dy)); // Last of Smart's three stops.
    await settle(tester);
    expectSliderTitle('高', 'Smart');
    await shot(tester, 'pi-model-effort');
    await tester.tapAt(const Offset(195, 300));
    await settle(tester);
    expect(backend.modelRequests, hasLength(2));
    expect(backend.modelRequests.last.toJson(), {
      'agent': 'pi',
      'session': session,
      'transcriptPath': record,
      'model': 'local/smart',
      'effort': 'high',
      'binding': binding,
    });
    expect(find.text('Smart 高'), findsOneWidget);
    expect(composerText(tester), draft);
    expect(backend.sendRequests, isEmpty);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('OpenCode adopts the terminal\'s model from the capsule (ADR-0080)', (tester) async {
    const session = 'ph-opencode-web';
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: session, name: session, kind: 'opencode', sessionId: 'ses_abc', transcript: null)],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    final binding = 'c' * 64;
    const told = ChatModelSelection('local/deep', name: 'Deep', effort: 'review');
    var conflict = true;
    backend.onLiveModels = (p) async =>
        ChatModelsResult(reason: conflict ? 'modelConflict' : null, binding: binding, current: told, models: const []);
    backend.onModel = (p) async {
      conflict = false;
      return const ChatModelResult(sent: true, current: told);
    };
    final store = chatStore(
      chats: chats,
      sessions: [
        SessionView(
          id: session,
          name: session,
          title: '搜索页的标签过滤',
          project: 'web',
          path: '/home/u/web',
          created: fixedNow,
          agent: AgentKind.opencode,
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, session);
    backend.feeds.single.add(
      const ChatUpdate(
        reset: true,
        state: 'idle',
        rows: [
          ChatRow(offset: 0, kind: 'user', text: '把标签过滤也写进 URL'),
          ChatRow(offset: 1, kind: 'text', text: '好了：过滤条件现在会同步到地址栏，刷新后保留。'),
        ],
      ),
    );
    await settle(tester);
    expect(find.text('终端里选了 Deep review，还没生效'), findsOneWidget);
    await shot(tester, 'opencode-model-conflict');
    await tester.tap(find.text('使用'));
    await settle(tester);
    expect(backend.modelRequests.single.toJson(), {
      'session': session,
      'agent': 'opencode',
      'agentSessionId': 'ses_abc',
      'model': 'local/deep',
      'effort': 'review',
      'binding': binding,
    });
    expect(find.text('使用'), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('An OpenCode session sends and interrupts by the state its subscription tells (ADR-0080)', (
    tester,
  ) async {
    const session = 'ph-opencode-busy';
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: session, name: session, kind: 'opencode', sessionId: 'ses_abc', transcript: null)],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    final store = chatStore(
      chats: chats,
      sessions: [
        SessionView(
          id: session,
          name: session,
          title: '搜索页的标签过滤',
          project: 'web',
          path: '/home/u/web',
          created: fixedNow,
          agent: AgentKind.opencode,
          // The snapshot lags behind the session.
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, session);
    // Before the first rows, the session's state is not told: nothing goes.
    await tester.enterText(find.byType(TextField), '先别发');
    await tester.pump();
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(backend.sendRequests, isEmpty);
    await tester.enterText(find.byType(TextField), '');
    await tester.pump();
    backend.feeds.single.add(
      const ChatUpdate(
        reset: true,
        state: 'running',
        rows: [ChatRow(offset: 0, kind: 'user', text: '把标签过滤也写进 URL')],
      ),
    );
    await settle(tester);
    await tester.tap(semantics('打断'));
    await settle(tester);
    expect(backend.interruptRequests.single.toJson(), {
      'session': session,
      'agent': 'opencode',
      'agentSessionId': 'ses_abc',
    });

    await tester.enterText(find.byType(TextField), '顺便加个测试');
    await tester.pump();
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(backend.sendRequests, isEmpty);

    backend.feeds.single.add(const ChatUpdate(start: 1, state: 'idle'));
    await settle(tester);
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(backend.sendRequests.single.agentSessionId, 'ses_abc');
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('OpenCode\'s home picker switches to any model, its default variant first', (tester) async {
    const session = 'ph-opencode-home';
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [
          testSession(id: session, name: session, kind: 'opencode', sessionId: null, transcript: null, pid: 4712),
        ],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    final binding = 'b' * 64;
    var current = const ChatModelSelection('local/smart', name: 'Smart');
    backend.onLiveModels = (p) async => ChatModelsResult(
      binding: binding,
      current: current,
      models: p.currentOnly
          ? const []
          : const [
              ChatModelOption(id: 'local/smart', name: 'Smart', efforts: ['fast']),
              ChatModelOption(id: 'local/deep', name: 'Deep', efforts: []),
            ],
    );
    backend.onModel = (p) async {
      current = const ChatModelSelection('local/deep', name: 'Deep');
      return ChatModelResult(sent: true, current: current);
    };
    final store = chatStore(
      chats: chats,
      sessions: [
        SessionView(
          id: session,
          name: session,
          title: 'web',
          project: 'web',
          path: '/home/u/web',
          created: fixedNow,
          agent: AgentKind.opencode,
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, session);
    await tester.enterText(find.byType(TextField), '看看这个仓库的结构');
    await settle(tester);
    expect(find.text('Smart'), findsOneWidget);
    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    expectSliderTitle('默认', 'Smart');
    await tester.tap(sliderTitle());
    await settle(tester);
    await tester.tap(find.text('模型'));
    await settle(tester);
    await shot(tester, 'opencode-home-model');
    await tester.tap(find.text('Deep'));
    await settle(tester);
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests.single.toJson(), {
      'session': session,
      'agent': 'opencode',
      'agentPid': 4712,
      'model': 'local/deep',
      'binding': binding,
    });
    expect(find.text('Deep'), findsOneWidget);
    expect(composerText(tester), '看看这个仓库的结构');
    expect(backend.sendRequests, isEmpty);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('OpenCode\'s long catalog shows its providers as groups and searches by words (ADR-0081)', (
    tester,
  ) async {
    const session = 'ph-opencode-many';
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [
          testSession(id: session, name: session, kind: 'opencode', sessionId: null, transcript: null, pid: 4712),
        ],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    addTearDown(tester.view.resetViewInsets);
    final binding = 'b' * 64;
    const models = [
      ChatModelOption(id: 'openai/gpt-6.2-sol-ultrafast', name: 'GPT-6.2 Sol Ultrafast', efforts: ['low', 'high']),
      ChatModelOption(id: 'openai/gpt-6.2-sol', name: 'GPT-6.2 Sol', efforts: []),
      ChatModelOption(id: 'openai/gpt-6.2-sol-fast', name: 'GPT-6.2 Sol Fast', efforts: []),
      ChatModelOption(id: 'openai/gpt-6.2-astra', name: 'GPT-6.2 Astra', efforts: []),
      ChatModelOption(id: 'anthropic/claude-opus-5-5', name: 'Claude Opus 5.5', efforts: []),
      ChatModelOption(id: 'anthropic/claude-sonnet-5-5', name: 'Claude Sonnet 5.5', efforts: []),
      ChatModelOption(id: 'openrouter/deepseek/deepseek-v4', name: 'DeepSeek V4', efforts: []),
      ChatModelOption(id: 'openrouter/qwen/qwen-4-coder', name: 'Qwen 4 Coder', efforts: []),
      ChatModelOption(id: 'openai/gpt-6.2-astra-fast', name: 'GPT-6.2 Astra Fast', efforts: []),
    ];
    backend.onLiveModels = (p) async => ChatModelsResult(
      binding: binding,
      current: const ChatModelSelection('openai/gpt-6.2-sol-ultrafast', name: 'GPT-6.2 Sol Ultrafast'),
      models: p.currentOnly ? const [] : models,
    );
    backend.onModel = (p) async => ChatModelResult(
      sent: true,
      current: const ChatModelSelection('openai/gpt-6.2-sol-fast', name: 'GPT-6.2 Sol Fast'),
    );
    final store = chatStore(
      chats: chats,
      sessions: [
        SessionView(
          id: session,
          name: session,
          title: 'web',
          project: 'web',
          path: '/home/u/web',
          created: fixedNow,
          agent: AgentKind.opencode,
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, session);
    await settle(tester);
    await tester.tap(find.byType(ModelButton));
    await settle(tester);
    expectSliderTitle('默认', 'GPT-6.2 Sol Ultrafast');
    await tester.tap(sliderTitle());
    await settle(tester);
    await tester.tap(find.text('模型'));
    await settle(tester);
    await shot(tester, 'opencode-model-groups');
    final list = find.byType(ModelList);
    for (final provider in ['openai', 'anthropic', 'openrouter']) {
      expect(find.descendant(of: list, matching: find.text(provider)), findsOneWidget);
    }
    expect(find.text('openai/gpt-6.2-sol'), findsNothing);
    final field = find.descendant(of: list, matching: find.byType(TextField));
    final input = find.byType(Composer);
    final inputAt = tester.getRect(input);
    await tester.tap(field);
    // The keyboard rises: the list goes over it, the results in sight.
    const keyboard = 300.0;
    tester.view.viewInsets = const FakeViewPadding(bottom: keyboard * dpr);
    await tester.enterText(field, 'sol fast');
    await settle(tester);
    await shot(tester, 'opencode-model-search');
    expect(tester.getRect(list).bottom, lessThanOrEqualTo(phone.height - keyboard - 8 + .5));
    // The input stays under the sheet: the keyboard is the search's.
    expect(tester.getRect(input), inputAt);
    expect(find.descendant(of: list, matching: find.text('GPT-6.2 Sol Fast')), findsOneWidget);
    expect(find.descendant(of: list, matching: find.text('GPT-6.2 Astra')), findsNothing);
    expect(find.descendant(of: list, matching: find.text('anthropic')), findsNothing);
    await tester.enterText(field, 'nothing like it');
    await settle(tester);
    expect(find.descendant(of: list, matching: find.text('没有匹配的型号')), findsOneWidget);
    await tester.enterText(field, 'sol fast');
    await settle(tester);
    await tester.tap(find.descendant(of: list, matching: find.text('GPT-6.2 Sol Fast')));
    tester.view.resetViewInsets();
    await settle(tester);
    expect(tester.testTextInput.isVisible, isFalse);
    // Opened again, the search is empty.
    await tester.tap(find.text('模型'));
    await settle(tester);
    expect(find.descendant(of: list, matching: find.text('Claude Opus 5.5')), findsOneWidget);
    expect(tester.widget<TextField>(field).controller!.text, isEmpty);
    await tester.tap(find.text('模型'));
    await settle(tester);
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(backend.modelRequests.single.toJson(), {
      'session': session,
      'agent': 'opencode',
      'agentPid': 4712,
      'model': 'openai/gpt-6.2-sol-fast',
      'binding': binding,
    });
    await tester.pumpWidget(const SizedBox.shrink());
  });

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

  testWidgets('a side shows once its list is in place, never a frame at another place', (tester) async {
    await pumpChat(tester, chatStore(), r'$2');
    ScrollPosition of(int s) => tester
        .widget<CustomScrollView>(
          find
              .descendant(
                of: find.byKey(ValueKey('side $s'), skipOffstage: false),
                matching: find.byType(CustomScrollView, skipOffstage: false),
              )
              .first,
        )
        .controller!
        .position;
    // Where the list of side [s] is in the first frame it shows.
    Future<double> shows(int s) async {
      for (var i = 0; i < 10 && side(tester) != s; i++) {
        await tester.pump();
      }
      expect(side(tester), s);
      return of(s).pixels;
    }

    // Built just now: it lays itself out under the conversation first.
    await tester.tap(find.text('动态').first);
    await tester.pump();
    expect(side(tester), 0);
    var first = await shows(1);
    await settle(tester);
    expect(of(1).pixels, first);

    await tester.tap(find.text('对话').first);
    await settle(tester);
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 300));
    await settle(tester);
    // To a turn's steps: there at once, not at the newest first.
    await tester.tap(find.text('已完成 · 用时 1 分 34 秒 · 5 步'));
    first = await shows(1);
    await settle(tester);
    expect(of(1).pixels, first);
    // And back to the turn.
    await tester.tap(find.text('回复 · 这一轮 1:34'));
    first = await shows(0);
    await settle(tester);
    expect(of(0).pixels, first);
  });

  testWidgets('opened before its rows came: nothing in the middle, then the newest line from their first frame', (
    tester,
  ) async {
    final backend = FakeBackend()..snapshot.value = TmuxSnapshot(sessions: [testSession(id: 'empty')]);
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    await pumpChat(tester, chatStore(chats: chats), 'empty');
    // Asked for, not answered: not the mark of an empty conversation.
    expect(backend.feeds, hasLength(1));
    expect(find.byType(AgentMark), findsNothing);

    final reply = [for (var i = 1; i <= 40; i++) '第 $i 段：两处都已改好，文件也重新命名了。'].join('\n\n');
    backend.feeds.single.add(
      ChatUpdate(
        reset: true,
        rows: [
          const ChatRow(offset: 0, kind: 'user', text: '把文档里的问题改一下'),
          ChatRow(offset: 1, kind: 'text', text: reply),
        ],
      ),
    );
    // Where the last line is in each frame painted: as laid out for it, not
    // where a jump after the frame has the list now.
    final last = find.textContaining('第 40 段', findRichText: true, skipOffstage: false);
    double at() => tester.getBottomLeft(last).dy;
    final painted = <double>[];
    for (var i = 0; i < 10; i++) {
      await tester.pump();
      if (tester.widget<IndexedStack>(find.byType(IndexedStack)).index != null) painted.add(at());
    }
    await settle(tester);
    expect(last.hitTestable(), findsOneWidget);
    expect(find.text('把文档里的问题改一下', findRichText: true).hitTestable(), findsNothing);
    expect(painted, isNotEmpty);
    expect(painted, everyElement(at()));
  });

  testWidgets('an empty first answer is an empty conversation: its mark', (tester) async {
    final backend = FakeBackend()..snapshot.value = TmuxSnapshot(sessions: [testSession(id: 'empty')]);
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    await pumpChat(tester, chatStore(chats: chats), 'empty');
    expect(find.byType(AgentMark), findsNothing);
    backend.feeds.single.add(const ChatUpdate(reset: true));
    await settle(tester);
    expect(find.byType(AgentMark), findsOneWidget);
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

  testWidgets('an unconfirmed Pi send keeps the draft and tells the user', (tester) async {
    const name = 'ph-pi-1';
    final store = chatStore(
      sessions: [
        SessionView(
          id: name,
          name: name,
          title: 'Pi Chat',
          project: 'test',
          path: '/home/u/test',
          created: fixedNow,
          agent: AgentKind.pi,
          state: SessionState.idle,
        ),
      ],
    );
    await pumpChat(tester, store, name);
    final chat = chatOf(store, name)..nextSent = const Sent.not(NotSent.unknown);
    await tester.enterText(find.byType(TextField), '第一条消息');
    await tester.pump();
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(chat.sent, ['第一条消息']);
    expect(composerText(tester), '第一条消息');
    expect(find.text('无法确认消息是否送达，请先查看对话再重发'), findsOneWidget);
    await shot(tester, 'chat-pi-send-unconfirmed');
  });

  testWidgets('agy without a record shows the empty chat and sends its first message', (tester) async {
    final backend = FakeBackend()
      ..snapshot.value = TmuxSnapshot(
        sessions: [testSession(id: 'agy-empty', kind: 'agy', sessionId: null, transcript: null)],
      );
    final chats = LiveChats(backend: backend);
    addTearDown(() {
      chats.dispose();
      backend.dispose();
    });
    await pumpChat(tester, chatStore(chats: chats), 'agy-empty');
    expect(find.byType(TextField), findsOneWidget);
    expect(find.byType(AgentMark), findsOneWidget);
    expect(find.text('读不了这段对话'), findsNothing);
    expect(find.byType(Spinner), findsNothing);
    expect(backend.feeds, isEmpty);
    await shot(tester, 'chat-agy-before-record');
    await tester.enterText(find.byType(TextField), '第一条消息');
    await tester.pump();
    await tester.tap(semantics('发送'));
    await settle(tester);
    expect(backend.sendRequests.single.text, '第一条消息');
    expect(backend.sendRequests.single.transcriptPath, isNull);
    expect(composerText(tester), isEmpty);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(id: 'agy-empty', kind: 'agy')],
    );
    backend.feeds.single.add(
      const ChatUpdate(
        reset: true,
        rows: [ChatRow(offset: 0, kind: 'user', text: '第一条消息')],
      ),
    );
    await settle(tester);
    expect(find.text('第一条消息', findRichText: true), findsOneWidget);
    expect(find.byType(TextField), findsOneWidget);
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
      servers: FakeServers.one(FakeConnection(fakeConnection(Scenario.typical, now)), s),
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

  testWidgets('a turn under way ends in what it does now; the warm capsule opens who waits', (tester) async {
    final store = chatStore();
    await pushChat(tester, store, r'$2');
    // No line above, no capsule over the input: the call, its object, its time.
    expect(find.textContaining('工作中'), findsNothing);
    final line = find.byType(LiveLine);
    expect(find.descendant(of: line, matching: find.text('读取')), findsOneWidget);
    expect(find.descendant(of: line, matching: find.text('src/search/SearchPage.tsx')), findsOneWidget);
    expect(find.descendant(of: line, matching: find.text('0:12')), findsOneWidget);
    // Under what it said last, and what it dispatched.
    final said = find.textContaining('读 query 参数的只有两处', findRichText: true);
    expect(said, findsOneWidget);
    expect(tester.getTopLeft(line).dy, greaterThan(tester.getBottomLeft(said).dy));
    expect(tester.getTopLeft(line).dy, greaterThan(tester.getBottomLeft(find.byType(SubagentRow)).dy));
    await tester.tap(semantics('另 1 个在等你'));
    await settle(tester);
    expect(find.text('给 /orders 加分页 · atlas-api'), findsOneWidget);
    expect(find.byType(ChatPage, skipOffstage: false), findsNWidgets(2));
    expect((store.sessions as FakeSessions).seen, [r'$1']);
  });

  testWidgets('waiting on a delegation, the last line says so', (tester) async {
    await pumpChat(tester, chatStore(), 'f2');
    final line = find.byType(LiveLine);
    expect(find.descendant(of: line, matching: find.text('在等委派')), findsOneWidget);
    expect(find.descendant(of: line, matching: find.text('orders-export')), findsOneWidget);
    expect(find.textContaining('phroura await'), findsNothing);
  });

  testWidgets('what it says next takes the place of what it said, until the reply', (tester) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$2');
    final chat = chatOf(store, r'$2');
    var offset = 90000000;
    Future<void> add(String kind, Map<String, Object?> fields) async {
      chat.state.apply(
        ChatUpdate(
          rows: [
            ChatRow.fromJson({
              'offset': offset += 10,
              'kind': kind,
              'at': fixedNow.toUtc().toIso8601String(),
              ...fields,
            }),
          ],
        ),
      );
      // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
      chat.notifyListeners();
      await settle(tester);
    }

    final line = find.byType(LiveLine);
    Finder says(String words) => find.textContaining(words, findRichText: true);

    // The call returned and nothing runs: it works. What it said stays.
    await add('toolResult', {'toolId': 'toolu_r3', 'text': 'x'});
    expect(find.descendant(of: line, matching: find.text('工作中')), findsOneWidget);
    expect(says('读 query 参数的只有两处'), findsOneWidget);

    // It says something else: that stands, alone.
    await add('text', {'text': '解析函数可以直接用，筛选条件加进 `parseQuery` 就行。'});
    expect(says('解析函数可以直接用'), findsOneWidget);
    expect(says('读 query 参数的只有两处'), findsNothing);

    // A call after it: the words stay over the line.
    await add('toolUse', {'toolId': 'e9', 'tool': 'Edit', 'summary': '/home/u/atlas/web/src/router/query.ts'});
    expect(says('解析函数可以直接用'), findsOneWidget);
    expect(find.descendant(of: line, matching: find.text('编辑')), findsOneWidget);
    expect(find.descendant(of: line, matching: find.text('src/router/query.ts')), findsOneWidget);

    // The reply, then the end: the line goes, the turn's line is back above.
    await add('toolResult', {'toolId': 'e9', 'text': 'Updated', 'added': 4, 'removed': 1});
    await add('text', {'text': '筛选条件现在跟着 URL 走了。'});
    expect(says('筛选条件现在跟着 URL 走了'), findsOneWidget);
    expect(says('解析函数可以直接用'), findsNothing);
    expect(line, findsOneWidget);
    await add('notice', {'notice': 'turnEnd', 'durationMs': 95000});
    expect(line, findsNothing);
    expect(says('筛选条件现在跟着 URL 走了'), findsOneWidget);
    expect(find.text('已完成 · 用时 1 分 35 秒 · 4 步'), findsOneWidget);
  });

  testWidgets('a note among the steps opens whole', (tester) async {
    await pumpChat(tester, chatStore(), r'$2');
    await tester.tap(find.text('动态').first);
    await settle(tester);
    final note = find.textContaining('读 query 参数的只有两处');
    expect(tester.widget<Text>(note).maxLines, 2);
    await tester.tap(note);
    await settle(tester);
    expect(find.textContaining('再决定筛选条件怎么并进去', findRichText: true).hitTestable(), findsOneWidget);
    expect(find.byType(ChatMarkdown), findsOneWidget);
  });

  testWidgets('Code Mode on the steps: the code that runs says its words, then gives way to the steps it took', (
    tester,
  ) async {
    final store = chatStore();
    await pumpChat(tester, store, r'$2');
    final chat = chatOf(store, r'$2');
    var offset = 90000000;
    Future<void> add(List<Map<String, Object?>> rows) async {
      chat.state.apply(
        ChatUpdate(
          rows: [
            for (final r in rows)
              ChatRow.fromJson({'offset': offset += 10, 'at': fixedNow.toUtc().toIso8601String(), ...r}),
          ],
        ),
      );
      // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
      chat.notifyListeners();
      await settle(tester);
    }

    await tester.tap(find.text('动态').first);
    await settle(tester);
    // Background code: its call returned at once, Poll waits for it.
    await add([
      {'kind': 'toolResult', 'toolId': 'toolu_r3', 'text': 'x'},
      {
        'kind': 'toolUse',
        'toolId': 'r1',
        'tool': 'REPL',
        'script': true,
        'title': 'Run the tests',
        'text': r'await $`go test ./...`',
      },
      {'kind': 'toolResult', 'toolId': 'r1', 'text': '(dispatched #1)'},
      {'kind': 'toolUse', 'toolId': 'p1', 'tool': 'Poll', 'script': true, 'text': '{}'},
    ]);
    final code = find.text('Run the tests');
    expect(code, findsOneWidget);
    expect(find.text('Poll'), findsNothing);
    expect(find.text('REPL'), findsNothing);
    final lane = find.ancestor(of: code, matching: find.byType(Row)).last;
    final spinner = find.descendant(of: lane, matching: find.byType(Spinner));
    expect(spinner, findsOneWidget);
    // Round, though the slot on the line is narrower than it with its ring.
    expect(tester.getSize(spinner), const Size.square(12));
    // Tapped, the code.
    await tester.tap(code);
    await settle(tester);
    expect(find.text(r'await $`go test ./...`'), findsOneWidget);

    // It returned, and the calls it made came.
    await add([
      {'kind': 'toolResult', 'toolId': 'p1', 'text': 'done'},
      {
        'kind': 'toolUse',
        'toolId': 'n1',
        'tool': 'Bash',
        'nested': true,
        'summary': 'go test ./...',
        'text': 'go test ./...',
      },
      {'kind': 'toolResult', 'toolId': 'n1', 'text': 'ok  14 passed'},
    ]);
    expect(find.text('Run the tests'), findsNothing);
    final step = find.ancestor(of: find.text('go test ./...'), matching: find.byType(Row)).first;
    expect(find.descendant(of: step, matching: find.text('运行')), findsOneWidget);

    // Code without words of its own, and a tool of no known kind.
    await add([
      {'kind': 'toolUse', 'toolId': 'r2', 'tool': 'REPL', 'script': true, 'text': 'const a = 1;\nawait sleep(9)'},
      {'kind': 'toolUse', 'toolId': 'm1', 'tool': 'mcp__codegraph__codegraph_explore', 'summary': 'FollowList'},
    ]);
    expect(find.text('代码'), findsOneWidget);
    expect(find.text('const a = 1;'), findsOneWidget);
    expect(find.text('codegraph_explore'), findsOneWidget);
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
  ChatHandle openRecord({required agent, required path, server = ''}) => chat;
  @override
  ChatHandle open(String sessionId) => chat;
}
