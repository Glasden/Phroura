import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/pages/projects/projects_page.dart';
import 'package:phroura/pages/projects/history_page.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';

import 'support/shots.dart';

PhoneStore _store(Scenario s, [ThemeChoice theme = ThemeChoice.dark, GlassMaterial m = GlassMaterial.solid]) =>
    storeFor(s, theme, m);

FakeSessions _sessions(PhoneStore s) => s.sessions as FakeSessions;

/// Two sessions in no project, one of them at work.
void _addOthers(PhoneStore store) {
  final now = fixedNow;
  _sessions(store).sessions = [
    ..._sessions(store).sessions,
    SessionView(
      id: r'$20',
      name: 'ph-tmp-1',
      title: '看一下 nginx 的日志',
      project: 'tmp',
      path: '/var/log/nginx',
      created: now.subtract(const Duration(hours: 2)),
      agent: AgentKind.claude,
      state: SessionState.idle,
      lastEventAt: now.subtract(const Duration(hours: 1)),
      preview: '没看到 5xx',
    ),
    SessionView(
      id: r'$21',
      name: 'ph-tmp-2',
      title: '清一下 /tmp',
      project: 'tmp',
      path: '/tmp',
      created: now.subtract(const Duration(hours: 1)),
      agent: AgentKind.codex,
      state: SessionState.running,
      turnStartedAt: now.subtract(const Duration(seconds: 30)),
      lastEventAt: now.subtract(const Duration(seconds: 30)),
      step: const StepView('正在运行', 'du -sh /tmp/*', '运行'),
    ),
  ];
}

/// To the end of the page, where "other sessions" is.
Future<void> _toEnd(WidgetTester tester) async {
  await tester.drag(
    find.descendant(of: find.byType(ProjectsPage), matching: find.byType(Scrollable)).first,
    const Offset(0, -3000),
  );
  await settle(tester);
}

Future<void> _openProjects(WidgetTester tester, PhoneStore store) async {
  await pumpApp(tester, store);
  await tester.tap(find.text('项目').last);
  await settle(tester);
}

void main() {
  test('a session goes to the deepest project its path is in', () {
    final projects = [
      const ProjectView(name: 'atlas', path: '/home/u/atlas'),
      const ProjectView(name: 'api', path: '/home/u/atlas/api'),
    ];
    expect(projectOf('/home/u/atlas/api/cmd', projects)?.name, 'api');
    expect(projectOf('/home/u/atlas/apis', projects)?.name, 'atlas');
    expect(projectOf('/home/u/atlas', projects)?.name, 'atlas');
    expect(projectOf('/home/u', projects), isNull);
  });

  test('pinned projects first, in their order; then by name', () {
    final order = projectsOrder(typicalProjects(fixedNow)).map((p) => p.name).toList();
    expect(order, ['atlas-api', 'atlas-web', 'infra', 'docs', 'atlas-cli']);
  });

  testWidgets('groups as the desktop orders them, sessions by when they were made (§8)', (tester) async {
    await _openProjects(tester, _store(Scenario.typical));
    expect(find.text('5 个项目 · 8 个会话开着'), findsOneWidget);
    double y(String text) => tester.getTopLeft(find.text(text).first).dy;
    expect(y('atlas-api'), lessThan(y('atlas-web')));
    expect(y('给 /orders 加分页'), lessThan(y('整理 API 的错误码')));
    expect(y('整理 API 的错误码'), lessThan(y('给种子数据补上 tags 字段')));
    expect(y('给种子数据补上 tags 字段'), lessThan(y('历史（5）')));
    expect(y('历史（5）'), lessThan(y('atlas-web')));
    // No times at a row's end; the branch is in the header.
    expect(find.text('14:05'), findsNothing);
    expect(find.text('feat/search'), findsOneWidget);
  });

  testWidgets('a row opens its conversation', (tester) async {
    final store = _store(Scenario.typical);
    await _openProjects(tester, store);
    await tester.tap(find.text('整理 API 的错误码'));
    await settle(tester);
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$3');
    expect(_sessions(store).seen, [r'$3']);
  });

  testWidgets('history lists the conversations to resume elsewhere', (tester) async {
    await _openProjects(tester, _store(Scenario.typical));
    await tester.tap(find.text('历史（5）'));
    await settle(tester);
    expect(find.byType(HistoryPage), findsOneWidget);
    expect(find.text('atlas-api 的历史'), findsOneWidget);
    expect(find.text('给 /orders 的列表接口补上测试'), findsOneWidget);
    expect(find.text('整理 handlers 目录'), findsOneWidget);
    await tester.tap(find.bySemanticsLabel('返回'));
    await settle(tester);
    expect(find.byType(HistoryPage), findsNothing);
  });

  testWidgets('"other sessions" is folded, showing its most urgent mark (§8)', (tester) async {
    final store = _store(Scenario.typical);
    _addOthers(store);
    await _openProjects(tester, store);
    await _toEnd(tester);
    expect(find.text('清一下 /tmp'), findsNothing);
    await tester.tap(find.text('其他会话 · 2'));
    await settle(tester);
    expect(find.text('看一下 nginx 的日志'), findsOneWidget);
    expect(find.text('清一下 /tmp'), findsOneWidget);
    await tester.tap(find.text('其他会话 · 2'));
    await settle(tester);
    expect(find.text('清一下 /tmp'), findsNothing);
  });

  testWidgets('connecting: no groups yet', (tester) async {
    await _openProjects(tester, _store(Scenario.connecting));
    expect(find.text('正在连接 dev-hk…'), findsOneWidget);
    expect(find.text('atlas-api'), findsNothing);
  });

  group('shots', () {
    for (final (look, theme, material) in looks) {
      testWidgets('projects typical $look', (tester) async {
        await _openProjects(tester, _store(Scenario.typical, theme, material));
        await shot(tester, 'projects-typical-$look');
      });
      testWidgets('projects quiet $look', (tester) async {
        await _openProjects(tester, _store(Scenario.quiet, theme, material));
        await shot(tester, 'projects-quiet-$look');
      });
      testWidgets('projects others $look', (tester) async {
        final store = _store(Scenario.quiet, theme, material);
        _addOthers(store);
        await _openProjects(tester, store);
        await _toEnd(tester);
        await settle(tester);
        await shot(tester, 'projects-others-folded-$look');
        await tester.tap(find.text('其他会话 · 2'));
        await settle(tester);
        await _toEnd(tester);
        await shot(tester, 'projects-others-open-$look');
      });
      testWidgets('projects history $look', (tester) async {
        await _openProjects(tester, _store(Scenario.typical, theme, material));
        await tester.tap(find.text('历史（5）'));
        await settle(tester);
        await shot(tester, 'projects-history-$look');
      });
      testWidgets('projects failed $look', (tester) async {
        await _openProjects(tester, _store(Scenario.authRejected, theme, material));
        await shot(tester, 'projects-failed-$look');
      });
    }
  });
}
