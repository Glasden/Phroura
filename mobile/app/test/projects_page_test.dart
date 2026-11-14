import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/pages/projects/project_edit.dart';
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

/// A store whose phone has no projects yet.
PhoneStore _noProjects(PhoneStore store) {
  for (final p in List.of(_sessions(store).projects)) {
    _sessions(store).removeProject(p.path);
  }
  return store;
}

/// Opens the actions of the [index]th project ("…" in its header).
Future<void> _openActions(WidgetTester tester, {bool last = false}) async {
  final more = find.bySemanticsLabel('项目的操作');
  final one = last ? more.last : more.first;
  await tester.ensureVisible(one);
  await settle(tester);
  await tester.tap(one);
  await settle(tester);
}

Future<void> _openAdd(WidgetTester tester) async {
  await _toEnd(tester);
  final add = find.text('添加项目');
  await tester.ensureVisible(add);
  await settle(tester);
  await tester.tap(add);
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

  test('a typed path: absolute, ~ is the server home, no ..', () {
    expect(projectPath(' /srv/app/ ', null), (path: '/srv/app', problem: null));
    expect(projectPath('/srv//app/./api', null), (path: '/srv/app/api', problem: null));
    expect(projectPath('~/code/web', '/home/u'), (path: '/home/u/code/web', problem: null));
    expect(projectPath('~', '/home/u'), (path: '/home/u', problem: null));
    expect(projectPath('~/code', null), (path: null, problem: PathProblem.noHome));
    expect(projectPath('code/web', '/home/u'), (path: null, problem: PathProblem.relative));
    expect(projectPath('~u/code', '/home/u'), (path: null, problem: PathProblem.relative));
    expect(projectPath('/srv/../etc', null), (path: null, problem: PathProblem.dots));
    expect(projectPath('/', null), (path: '/', problem: null));
    expect(folderName('/home/u/code/web'), 'web');
  });

  testWidgets('a project renames from its "…" (§8)', (tester) async {
    final store = _store(Scenario.typical);
    await _openProjects(tester, store);
    await _openActions(tester);
    expect(find.text('/home/u/atlas/api'), findsNothing); // shown from ~
    expect(find.text('~/atlas/api'), findsOneWidget);
    expect(find.text('取消置顶'), findsOneWidget);
    await tester.tap(find.text('改名'));
    await settle(tester);
    expect(find.text('给项目改名'), findsOneWidget);
    await tester.enterText(find.byKey(const ValueKey('project-name')), '  ');
    await tester.pump();
    await tester.tap(find.text('改名').last);
    await settle(tester);
    expect(find.text('给项目改名'), findsOneWidget, reason: 'an empty name does nothing');
    await tester.enterText(find.byKey(const ValueKey('project-name')), ' 订单服务 ');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await settle(tester);
    expect(find.text('给项目改名'), findsNothing);
    expect(_sessions(store).projects.first.name, '订单服务');
    expect(find.text('订单服务'), findsOneWidget);
  });

  testWidgets('pinning puts a project after the pinned ones; unpinning back (§8)', (tester) async {
    final store = _store(Scenario.typical);
    await _openProjects(tester, store);
    final last = projectsOrder(_sessions(store).projects).last;
    expect(last.pinned, isNull);
    await _openActions(tester, last: true);
    await tester.tap(find.text('置顶'));
    await settle(tester);
    // After the ones pinned before it.
    final pinned = _sessions(store).projects.firstWhere((p) => p.path == last.path);
    expect(pinned.pinned, isNotNull);
    expect(projectsOrder(_sessions(store).projects).where((p) => p.pinned != null).last.path, last.path);
    await _openActions(tester, last: true);
    await tester.tap(find.text('取消置顶'));
    await settle(tester);
    expect(_sessions(store).projects.firstWhere((p) => p.path == last.path).pinned, isNull);
  });

  testWidgets('removing asks first, and only forgets the project (§8)', (tester) async {
    final store = _store(Scenario.typical);
    await _openProjects(tester, store);
    await _openActions(tester);
    await tester.tap(find.text('移除项目…'));
    await settle(tester);
    expect(find.text('移除 atlas-api？'), findsOneWidget);
    await tester.tap(find.text('取消'));
    await settle(tester);
    expect(_sessions(store).projects.any((p) => p.name == 'atlas-api'), isTrue);
    await _openActions(tester);
    await tester.tap(find.text('移除项目…'));
    await settle(tester);
    await tester.tap(find.text('移除'));
    await settle(tester);
    expect(_sessions(store).projects.any((p) => p.name == 'atlas-api'), isFalse);
    // Its sessions are still there, in another project or "other sessions".
    expect(_sessions(store).sessions.where((s) => s.path.startsWith('/home/u/atlas/api')), isNotEmpty);
  });

  testWidgets('adding: the folders seen, then a typed path (§8)', (tester) async {
    final store = _store(Scenario.typical);
    await _openProjects(tester, store);
    await _openAdd(tester);
    expect(find.byType(AddProjectPage), findsOneWidget);
    expect(find.text('scratch'), findsOneWidget);
    expect(find.text('~/scratch'), findsOneWidget);
    expect(find.text(' · 1 个会话开着 · 4 段对话'), findsOneWidget);
    await tester.tap(find.text('scratch'));
    await settle(tester);
    expect(_sessions(store).projects.last.path, '/home/u/scratch');
    expect(find.text('scratch'), findsOneWidget, reason: 'the row stays, checked');
    expect(find.bySemanticsLabel(RegExp('^已添加')), findsOneWidget);

    final field = find.byKey(const ValueKey('project-path'));
    await tester.enterText(field, 'code/web');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pump();
    expect(find.text('要从 / 或 ~/ 开头'), findsOneWidget);
    await tester.enterText(field, '~/atlas/api/');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pump();
    expect(find.text('atlas-api 已经是项目了'), findsOneWidget);
    await tester.enterText(field, '~/code/web');
    await tester.tap(find.text('添加').last);
    await tester.pump();
    expect(find.text('加好了：web'), findsOneWidget);
    expect(_sessions(store).projects.last.path, '/home/u/code/web');
    expect(tester.widget<TextField>(field).controller!.text, isEmpty);

    await tester.tap(find.bySemanticsLabel('返回'));
    await settle(tester);
    expect(find.byType(AddProjectPage), findsNothing);
    expect(_sessions(store).projects, hasLength(7));
  });

  testWidgets('no projects yet: what they are, a few folders, and every session open (§8)', (tester) async {
    final store = _noProjects(_store(Scenario.typical));
    await _openProjects(tester, store);
    expect(find.text('把常用的目录加成项目'), findsOneWidget);
    expect(find.text('添加别的目录…'), findsOneWidget);
    expect(find.text('添加项目'), findsNothing, reason: 'the card is the way to add');
    // "Other sessions" is everything, and open.
    expect(find.text('给 /orders 加分页'), findsOneWidget);
    await tester.tap(find.text('scratch'));
    await settle(tester);
    expect(_sessions(store).projects.single.path, '/home/u/scratch');
    expect(find.text('把常用的目录加成项目'), findsNothing);
    expect(find.text('添加项目'), findsOneWidget);
  });

  group('shots', () {
    for (final (look, theme, material) in looks) {
      testWidgets('projects actions $look', (tester) async {
        await _openProjects(tester, _store(Scenario.typical, theme, material));
        await _openActions(tester);
        await shot(tester, 'projects-actions-$look');
        await tester.tap(find.text('改名'));
        await settle(tester);
        await shot(tester, 'projects-rename-$look');
      });
      testWidgets('projects remove $look', (tester) async {
        await _openProjects(tester, _store(Scenario.typical, theme, material));
        await _openActions(tester);
        await tester.tap(find.text('移除项目…'));
        await settle(tester);
        await shot(tester, 'projects-remove-$look');
      });
      testWidgets('projects add $look', (tester) async {
        await _openProjects(tester, _store(Scenario.typical, theme, material));
        await _openAdd(tester);
        await tester.tap(find.text('scratch'));
        await settle(tester);
        await tester.enterText(find.byKey(const ValueKey('project-path')), 'code/web');
        await tester.testTextInput.receiveAction(TextInputAction.done);
        await settle(tester);
        await shot(tester, 'projects-add-$look');
      });
      testWidgets('projects start $look', (tester) async {
        await _openProjects(tester, _noProjects(_store(Scenario.typical, theme, material)));
        await shot(tester, 'projects-start-$look');
      });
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
