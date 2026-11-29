import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/pages/chat/format.dart';
import 'package:phroura/pages/chat/model_picker.dart';
import 'package:phroura/pages/chat/turns.dart';
import 'package:phroura/shell/routes.dart';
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
import 'package:phroura/state/shell.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/ui/icons.dart';

import 'support/shots.dart';

// What the chat tests share: the typical sessions and two of their own, and
// a page pumped on its own or pushed over a launcher.

List<SessionView> chatSessions(DateTime now) => [
  ...typicalSessions(now),
  SessionView(
    id: 'f2',
    name: 'ph-atlas-api-4',
    title: '给 /orders 加导出',
    project: 'atlas-api',
    path: '/home/u/atlas/api',
    created: DateTime(2026, 11, 14, 9),
    agent: AgentKind.claude,
    state: SessionState.running,
    turnStartedAt: now.subtract(const Duration(minutes: 10)),
    lastEventAt: now.subtract(const Duration(minutes: 10)),
    step: const StepView('正在运行', 'phroura await orders-export'),
  ),
  SessionView(
    id: 'attach',
    name: 'ph-atlas-web-3',
    title: '登录页的键盘遮挡',
    project: 'atlas-web',
    path: '/home/u/atlas/web',
    created: DateTime(2026, 11, 14, 13),
    agent: AgentKind.claude,
    state: SessionState.idle,
  ),
  SessionView(
    id: 'empty',
    name: 'ph-atlas-web-2',
    title: '新会话',
    project: 'atlas-web',
    path: '/home/u/atlas/web',
    created: DateTime(2026, 11, 14, 14),
    agent: AgentKind.claude,
    state: SessionState.idle,
  ),
  SessionView(
    id: 'agy-empty',
    name: 'ph-atlas-web-3',
    title: '新会话',
    project: 'atlas-web',
    path: '/home/u/atlas/web',
    created: DateTime(2026, 11, 14, 14),
    agent: AgentKind.agy,
    state: SessionState.idle,
  ),
];

/// An idle Claude session with a recap in its record and a suggested prompt,
/// and an idle Codex one with a recap on its screen (ADR-0119).
SessionView recapSession(String id, AgentKind agent, {SessionState state = SessionState.idle}) => SessionView(
  id: id,
  name: 'ph-atlas-web-1',
  title: '搜索结果页的标签筛选',
  project: 'atlas-web',
  path: '/home/u/atlas/web',
  created: DateTime(2026, 11, 14, 13),
  agent: agent,
  state: state,
  turnStartedAt: state == SessionState.running ? fixedNow.subtract(const Duration(minutes: 1)) : null,
);

List<SessionView> recapSessions({SessionState claude = SessionState.idle}) => [
  recapSession('claude-recap', AgentKind.claude, state: claude),
  recapSession('codex-recap', AgentKind.codex),
];

PhoneStore chatStore({
  ThemeChoice theme = ThemeChoice.dark,
  GlassMaterial material = GlassMaterial.solid,
  Duration? olderAfter,
  List<SessionView>? sessions,
  Picker? picker,
  DateTime Function()? clock,
  ChatSource? chats,
  ShellSource? shells,
}) {
  final now = fixedNow;
  final s = FakeSessions(sessions ?? chatSessions(now));
  return PhoneStore(
    servers: FakeServers.one(FakeConnection(fakeConnection(Scenario.typical, now)), s),
    sessions: s,
    chats: chats ?? FakeChats(now, olderAfter: olderAfter),
    prompts: FakePrompts(s),
    settings: AppSettings(theme: theme, material: material),
    device: FakeDevice(now),
    picker: picker ?? const NoPicker(),
    shells: shells,
    now: clock ?? () => now,
  );
}

/// The page alone, as home, with the two settings of §5 as given.
Future<void> pumpChat(
  WidgetTester tester,
  PhoneStore store,
  String id, {
  bool fullCards = false,
  bool showImages = true,
  int? preselect,
  ValueChanged<Uri>? onOpenLink,
  Locale locale = const Locale('zh'),
}) {
  store.settings
    ..fullCards = fullCards
    ..showImages = showImages;
  return pumpApp(
    tester,
    store,
    locale: locale,
    home: ChatHooks(
      onOpenLink: onOpenLink,
      child: ChatPage(sessionId: id, preselect: preselect),
    ),
  );
}

/// The page pushed over a blank home, the way the shell opens it.
Future<void> pushChat(WidgetTester tester, PhoneStore store, String id) async {
  await pumpApp(tester, store, home: const _Launcher());
  openChat(tester.element(find.byType(_Launcher)), id);
  await settle(tester);
}

class _Launcher extends StatelessWidget {
  const _Launcher();
  @override
  Widget build(BuildContext context) => const SizedBox.expand();
}

FakeChat chatOf(PhoneStore store, String id) => (store.chats as FakeChats).opened[id]!;

/// Fetches the pictures [id]'s turns carry in the real zone, so the page
/// finds them ready: the fakes draw them with the engine.
Future<void> fetchImages(WidgetTester tester, PhoneStore store, String id) async {
  final h = store.chats.open(id);
  final s = h.state;
  final tr = Transcript(s.rows, agents: s.agents, delegations: s.delegations);
  await tester.runAsync(() async {
    for (final t in tr.turns) {
      for (final r in t.images) {
        await h.image(offset: r.offset, toolId: r.toolId, index: r.index);
      }
    }
  });
  h.close();
}

/// Decodes the pictures on screen into the image cache.
Future<void> decodeImages(WidgetTester tester) async {
  // The bytes' futures were made in the real zone, and call back there.
  await tester.runAsync(() => Future<void>.delayed(const Duration(milliseconds: 20)));
  await tester.pump();
  final images = find.byType(Image).evaluate().toList();
  await tester.runAsync(() async {
    for (final e in images) {
      await precacheImage((e.widget as Image).image, e);
    }
  });
  await tester.pump();
}

/// The effort bar's title, which opens the sheet (ADR-0113).
Finder sliderTitle() => find.descendant(of: find.byType(SliderTitle), matching: find.byType(GestureDetector)).first;

/// The effort bar's title says [big] over [small].
void expectSliderTitle(String big, String small) {
  expect(
    find.descendant(of: find.byType(SliderTitle), matching: find.text(big)),
    findsOneWidget,
    reason: 'big',
  );
  expect(
    find.descendant(of: find.byType(SliderTitle), matching: find.text(small)),
    findsOneWidget,
    reason: 'small',
  );
}

/// The flames in the knobs of [of] (ADR-0113).
Finder flames(Finder of) =>
    find.descendant(of: of, matching: find.byWidgetPredicate((w) => w is PhIconView && w.icon == PhIcon.flame));
