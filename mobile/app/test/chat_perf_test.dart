import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/follow_list.dart';
import 'package:phroura/pages/chat/markdown.dart';
import 'package:phroura/shell/routes.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_device.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/shots.dart';

// What a long conversation costs to show (DESIGN-mobile §5): how much of it
// is built when it opens, and what is built again when something in it
// changes. These count widgets, not time: a session's step changes several
// times a second while its agent works, and rows arrive as fast, so whatever
// is built for one of them is built that often.

class _OneChat implements ChatSource {
  _OneChat(this.chat);
  final FakeChat chat;
  @override
  ChatHandle open(String sessionId) => chat;
}

var _offset = 0;
ChatRow _row(String kind, Map<String, Object?> f) {
  _offset += 700;
  return ChatRow.fromJson({'offset': _offset, 'kind': kind, 'at': fixedNow.toUtc().toIso8601String(), ...f});
}

/// One turn: the user's words, [steps] calls with their results, a reply.
List<ChatRow> _turn(int n, {int steps = 6, bool ended = true}) => [
  _row('user', {'text': '第 $n 轮的问题'}),
  for (var i = 0; i < steps; i++) ...[
    _row('toolUse', {'toolId': 't${n}_$i', 'tool': 'Bash', 'summary': 'run ${n}_$i'}),
    _row('toolResult', {'toolId': 't${n}_$i', 'text': 'const a = 1;\nconst b = 2;'}),
  ],
  if (ended) _row('text', {'text': '第 $n 轮改完了。\n\n- **原因**：~ref~ 不触发重渲染\n- 改成了 state'}),
  if (ended) _row('notice', {'notice': 'turnEnd', 'durationMs': 94000}),
];

SessionView _session({String object = 'SearchPage.tsx'}) => SessionView(
  id: 'long',
  name: 'ph-web-1',
  title: '长会话',
  project: 'web',
  path: '/home/u/web',
  created: DateTime(2026, 11, 14, 9),
  agent: AgentKind.claude,
  state: SessionState.running,
  turnStartedAt: fixedNow.subtract(const Duration(minutes: 2)),
  step: StepView('正在读取', object),
);

/// What was built since [reset], by the widget's type: every build, and
/// those of elements that had been built before.
class _Builds {
  final all = <String, int>{}, again = <String, int>{};
  void reset() {
    all.clear();
    again.clear();
  }

  void listen() {
    debugOnRebuildDirtyWidget = (e, builtOnce) {
      final type = e.widget.runtimeType.toString();
      all[type] = (all[type] ?? 0) + 1;
      if (builtOnce) again[type] = (again[type] ?? 0) + 1;
    };
    addTearDown(() => debugOnRebuildDirtyWidget = null);
  }
}

typedef _Page = ({FakeChat chat, FakeSessions sessions, _Builds builds});

/// The conversation of [rows] pushed over a blank home, as the shell opens
/// it. [older] is what chat.history returns next.
Future<_Page> _open(WidgetTester tester, List<ChatRow> rows, {List<ChatRow>? older, DateTime Function()? clock}) async {
  final chat = FakeChat(rows, older: older, olderAfter: null);
  final sessions = FakeSessions([_session()]);
  final store = PhoneStore(
    connection: FakeConnection(fakeConnection(Scenario.typical, fixedNow)),
    sessions: sessions,
    chats: _OneChat(chat),
    prompts: FakePrompts(sessions),
    settings: AppSettings(theme: ThemeChoice.dark, material: GlassMaterial.solid),
    device: FakeDevice(fixedNow),
    now: clock ?? () => fixedNow,
  );
  await pumpApp(tester, store, home: const SizedBox());
  openChat(tester.element(find.byType(SizedBox).first), 'long');
  await settle(tester);
  final builds = _Builds()..listen();
  return (chat: chat, sessions: sessions, builds: builds);
}

void _add(FakeChat chat, List<ChatRow> rows) {
  chat.state.apply(ChatUpdate(rows: rows));
  // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
  chat.notifyListeners();
}

int _built(String type) =>
    find.byElementPredicate((e) => e.widget.runtimeType.toString() == type, skipOffstage: false).evaluate().length;

void main() {
  setUp(() => _offset = 0);

  testWidgets('opening a long conversation builds what is near the screen', (tester) async {
    await _open(tester, [for (var n = 0; n < 60; n++) ..._turn(n), ..._turn(60, ended: false)]);
    expect(find.text('第 60 轮的问题'), findsOneWidget);
    expect(_built('TurnView'), lessThan(8));
    // The steps are built when they are first asked for.
    expect(find.byType(FollowList, skipOffstage: false), findsOneWidget);
  });

  testWidgets('a step that changes builds the capsule over the input alone', (tester) async {
    final page = await _open(tester, [for (var n = 0; n < 6; n++) ..._turn(n), ..._turn(6, ended: false)]);
    expect(find.text('SearchPage.tsx'), findsOneWidget);
    page.builds.reset();
    page.sessions.sessions = [_session(object: 'go test ./...')];
    await tester.pump();
    expect(find.text('go test ./...'), findsOneWidget);
    expect(page.builds.all['ActivityCapsule'], 1);
    for (final type in ['ChatPage', 'ChatView', 'FollowList', 'TurnView', 'Composer']) {
      expect(page.builds.all[type], isNull, reason: type);
    }
  });

  testWidgets('a second that goes by builds the timers alone', (tester) async {
    var now = fixedNow;
    final page = await _open(tester, [
      for (var n = 0; n < 6; n++) ..._turn(n),
      ..._turn(6, ended: false),
    ], clock: () => now);
    expect(find.text('2:00'), findsOneWidget);
    page.builds.reset();
    now = now.add(const Duration(seconds: 1));
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('2:01'), findsOneWidget);
    for (final type in ['ChatPage', 'ChatView', 'FollowList', 'TurnView', 'Composer']) {
      expect(page.builds.all[type], isNull, reason: type);
    }
  });

  testWidgets('a row that arrives builds the turn it is in, and no other', (tester) async {
    final page = await _open(tester, [for (var n = 0; n < 6; n++) ..._turn(n), ..._turn(6, ended: false)]);
    page.builds.reset();
    _add(page.chat, [
      _row('toolUse', {'toolId': 'new', 'tool': 'Bash', 'summary': 'run new'}),
    ]);
    await tester.pump();
    await tester.pump();
    expect(page.builds.all['TurnView'], 1);
    expect(page.builds.all['ChatMarkdown'], isNull);
  });

  testWidgets('earlier rows build nothing of the turns that were there', (tester) async {
    final older = [for (var n = 0; n < 20; n++) ..._turn(n)];
    final page = await _open(tester, [for (var n = 20; n < 30; n++) ..._turn(n)], older: older);
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 5000));
    await settle(tester);
    await tester.pump();
    expect(page.chat.loadingOlder, isTrue);
    final top = tester.getTopLeft(find.text('第 20 轮的问题')).dy;
    page.builds.reset();
    page.chat.finishOlder();
    await settle(tester);
    expect(tester.getTopLeft(find.text('第 20 轮的问题')).dy, moreOrLessEquals(top, epsilon: 1));
    expect(find.text('第 19 轮的问题'), findsOneWidget);
    expect(page.builds.again['TurnView'], isNull);
    // Of the twenty that came, those near the screen.
    expect(page.builds.all['TurnView'], lessThan(8));
  });

  testWidgets('earlier rows that join a turn leave its reply as it was', (tester) async {
    // The page loaded first begins in the middle of a turn.
    final turn = _turn(0, steps: 12);
    final page = await _open(tester, [
      ...turn.skip(9),
      for (var n = 1; n < 6; n++) ..._turn(n),
    ], older: turn.take(9).toList());
    await tester.drag(find.byType(CustomScrollView).first, const Offset(0, 5000));
    await settle(tester);
    await tester.pump();
    final reply = find.ancestor(
      of: find.textContaining('第 0 轮改完了', findRichText: true),
      matching: find.byType(ChatMarkdown),
    );
    final had = tester.element(reply);
    final top = tester.getTopLeft(reply).dy;
    page.builds.reset();
    page.chat.finishOlder();
    await settle(tester);
    expect(find.text('第 0 轮的问题'), findsOneWidget);
    expect(tester.element(reply), same(had));
    expect(tester.getTopLeft(reply).dy, moreOrLessEquals(top, epsilon: 1));
    expect(page.builds.all['TurnView'], 1);
    expect(page.builds.all['ChatMarkdown'], isNull);
  });

  testWidgets('a hidden side is not built until it shows again', (tester) async {
    final page = await _open(tester, [for (var n = 0; n < 6; n++) ..._turn(n), ..._turn(6, ended: false)]);
    await tester.tap(find.text('动态').first);
    await settle(tester);
    expect(find.byType(FollowList, skipOffstage: false), findsNWidgets(2));
    expect(find.text('run 6_5'), findsOneWidget);

    // On the steps: the conversation under them stands still.
    page.builds.reset();
    _add(page.chat, [
      _row('toolUse', {'toolId': 'new', 'tool': 'Bash', 'summary': 'run new'}),
    ]);
    await tester.pump();
    await tester.pump();
    expect(find.text('run new'), findsOneWidget);
    expect(page.builds.all['TurnView'], isNull);
    expect(page.builds.all['FollowList'], 1);
    // One step came: its line is built, and the one that was the last.
    expect(page.builds.all['_Lane'], 2);

    // Back on the conversation: it has the row, and the steps stand still.
    await tester.tap(find.text('对话').first);
    await settle(tester);
    expect(find.text('工作中 · 7 步'), findsOneWidget);
    page.builds.reset();
    _add(page.chat, [
      _row('toolResult', {'toolId': 'new', 'text': 'x'}),
    ]);
    await tester.pump();
    await tester.pump();
    expect(page.builds.all['TurnView'], 1);
    expect(page.builds.all['_Lane'], isNull);
  });

  testWidgets('the steps of a long turn are built as far as they show', (tester) async {
    await _open(tester, _turn(0, steps: 300, ended: false));
    await tester.tap(find.text('动态').first);
    await settle(tester);
    expect(find.text('run 0_299'), findsOneWidget);
    expect(_built('_Lane'), lessThan(60));
  });
}
