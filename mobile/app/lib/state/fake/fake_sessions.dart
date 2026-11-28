import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart' show ChatRow, SearchScope;

import '../models.dart';
import '../prompt.dart';
import '../sessions.dart';
import 'fake_chat.dart' show fakeRecordRows, fakeSearchRows;
import 'fake_prompts.dart';
import 'scenario.dart';

// The lists' fixtures. Contents follow the design
// canvas's rows D, E and I (D1, D5, D6, E1, E2, I9), so the screenshots can be
// held against it.

class FakeSessions extends ChangeNotifier implements SessionsSource {
  FakeSessions(
    List<SessionView> sessions, {
    this.activity = const [],
    List<ProjectView> projects = const [],
    this.candidates = const [],
    this.olderHistory = const [],
    this.contents,
  }) : _sessions = sessions,
       _projects = List.of(projects);

  factory FakeSessions.scenario(Scenario s, DateTime now) {
    final all = typicalSessions(now);
    final events = typicalActivity(now);
    final projects = typicalProjects(now);
    final candidates = typicalCandidates(now);
    FakeSessions of(List<SessionView> list) => FakeSessions(
      list,
      activity: events,
      projects: projects,
      candidates: candidates,
      olderHistory: typicalOlderHistory(now),
      contents: typicalContents(now),
    );
    return switch (s) {
      Scenario.empty || Scenario.firstRun || Scenario.connecting => FakeSessions(const [], projects: projects),
      Scenario.quiet || Scenario.spawning => of([for (final x in all) x.id == r'$1' ? quietOrders(x, now) : x]),
      Scenario.many => of(manySessions(now)),
      Scenario.cards => of(cardsSessions(now)),
      Scenario.claudeRecap => FakeSessions([_recapSession(AgentKind.claude, now)], projects: projects),
      Scenario.codexRecap => FakeSessions([_recapSession(AgentKind.codex, now)], projects: projects),
      _ => of(all),
    };
  }

  List<SessionView> _sessions;

  @override
  List<SessionView> get sessions => _sessions;

  @override
  List<HistoryEntry> get history => [for (final p in _projects) ...p.history]..sort((a, b) => b.at.compareTo(a.at));

  /// Conversations older than 30 days: only the search finds them.
  final List<HistoryEntry> olderHistory;

  /// What each record holds, for the search; null: nothing is found.
  final List<ChatRow> Function(HistoryEntry)? contents;

  /// The searches asked for: the words, since, before and cursor.
  final contentSearches = <(String, DateTime?, DateTime?, String?)>[];

  /// While set, the search waits for it.
  Completer<void>? holdContent;

  /// Thrown by the search instead of answering.
  Object? contentError;

  /// While not empty, the search answers with these, one a call, instead of
  /// looking: a span the server searches a page at a time.
  final contentPages = <ContentPage>[];

  @override
  Future<ContentPage> searchContent(String text, {DateTime? since, DateTime? before, String? cursor}) async {
    contentSearches.add((text, since, before, cursor));
    await holdContent?.future;
    if (contentError != null) throw contentError!;
    if (contentPages.isNotEmpty) return contentPages.removeAt(0);
    final found = <ContentConversation>[];
    for (final e in [...history, ...olderHistory]) {
      if (e.agent?.searchable != true || e.path.isEmpty) continue;
      if (since != null && e.at.isBefore(since) || before != null && !e.at.isBefore(before)) continue;
      final hits = fakeSearchRows(contents?.call(e) ?? const [], text, SearchScope.conversation);
      if (hits.isEmpty) continue;
      found.add(ContentConversation(entry: e, hits: hits.take(3).toList(), more: hits.length > 3));
    }
    return ContentPage(conversations: found);
  }

  /// Stands for a new snapshot.
  set sessions(List<SessionView> v) {
    _sessions = v;
    notifyListeners();
  }

  @override
  final List<ActivityEvent> activity;

  List<ProjectView> _projects;

  @override
  List<ProjectView> get projects => _projects;

  final seen = <String>[];

  @override
  void markSeen(String sessionId) => seen.add(sessionId);

  @override
  final List<ProjectCandidate> candidates;

  void _set(List<ProjectView> v) {
    _projects = v;
    notifyListeners();
  }

  static ProjectView _copy(ProjectView p, {String? name, Object? pinned = _keep}) => ProjectView(
    name: name ?? p.name,
    path: p.path,
    branch: p.branch,
    pinned: identical(pinned, _keep) ? p.pinned : pinned as int?,
    history: p.history,
  );
  static const _keep = Object();

  @override
  void addProject(String path, {String? name}) {
    if (_projects.any((p) => p.path == path)) return;
    final folder = path.split('/').where((s) => s.isNotEmpty).lastOrNull ?? path;
    _set([..._projects, ProjectView(name: name ?? folder, path: path)]);
  }

  @override
  void renameProject(String path, String name) =>
      _set([for (final p in _projects) p.path == path ? _copy(p, name: name) : p]);

  @override
  void pinProject(String path, bool pinned) {
    final next = _projects.fold<int>(0, (n, p) => p.pinned != null && p.pinned! >= n ? p.pinned! + 1 : n);
    _set([for (final p in _projects) p.path == path ? _copy(p, pinned: pinned ? next : null) : p]);
  }

  @override
  void removeProject(String path) => _set([
    for (final p in _projects)
      if (p.path != path) p,
  ]);

  /// What [launching] says; tests change it.
  Launching launchingState = Launching.ready;

  @override
  Launching get launching => launchingState;

  @override
  List<Launcher> launchers = typicalLaunchers;

  /// What [start] answers; null: it starts.
  NotStarted? refuseStart;

  /// Each [start] asked: the agent, the folder, the conversation resumed.
  final started = <(AgentKind, String, String?)>[];

  /// A start that has not answered yet: the tests look at the sheet meanwhile.
  Completer<void>? holdStart;
  int _next = 100;

  @override
  Future<Started> start(AgentKind agent, String cwd, {String? resume, bool coordinator = false}) async {
    started.add((agent, cwd, resume));
    await holdStart?.future;
    if (refuseStart != null) return Started.not(refuseStart!);
    final id = '\$${_next++}';
    final folder = cwd.split('/').where((s) => s.isNotEmpty).lastOrNull ?? 'home';
    final name = 'ph-$folder-${_sessions.where((s) => s.name.startsWith('ph-$folder-')).length + 1}';
    sessions = [
      ..._sessions,
      SessionView(
        id: id,
        name: name,
        title: name,
        project: projectOf(cwd, _projects)?.name ?? folder,
        path: cwd,
        created: _launchedAt,
        launching: agent,
        coordinator: coordinator,
      ),
    ];
    return Started(id);
  }

  /// What [close] answers.
  Closed closeResult = Closed.closed;
  final closed = <String>[];

  @override
  Future<Closed> close(String sessionId) async {
    closed.add(sessionId);
    if (closeResult == Closed.closed) {
      sessions = [
        for (final s in _sessions)
          if (s.id != sessionId) s,
      ];
    }
    return closeResult;
  }
}

final _launchedAt = DateTime(2026, 11, 14, 14, 20);

/// A conversation of seven weeks ago, which only searching earlier finds.
List<HistoryEntry> typicalOlderHistory(DateTime now) => [
  HistoryEntry(
    title: '搜索结果页的标签筛选',
    at: now.subtract(const Duration(days: 47)),
    agent: AgentKind.claude,
    id: '0199a1b2-3c4d-7e5f-8a6b-000000009001',
    cwd: '/home/u/atlas/web',
    path: '/home/u/.claude/projects/-home-u-atlas-web/9001.jsonl',
  ),
];

/// What the search finds in the fixtures' records: the tag filter's
/// conversation in the search box's and the older one.
List<ChatRow> Function(HistoryEntry) typicalContents(DateTime now) =>
    (e) => e.title == '搜索框加上防抖' || e.title == '搜索结果页的标签筛选' ? fakeRecordRows(now, e.agent!) : const [];

/// What the desktop published (ADR-0068 §1), in its quick order.
const typicalLaunchers = [
  Launcher(agent: AgentKind.claude, command: 'claude', resumable: true, canCoordinate: true),
  Launcher(agent: AgentKind.codex, command: 'command codex --yolo', resumable: true),
  Launcher(agent: AgentKind.pi, command: 'pi', resumable: true),
  Launcher(agent: AgentKind.agy, command: 'agy', resumable: true),
];

/// Folders the fixtures offer when adding a project.
List<ProjectCandidate> typicalCandidates(DateTime now) => [
  ProjectCandidate(
    path: '/home/u/scratch',
    sessions: 1,
    conversations: 4,
    lastAt: now.subtract(const Duration(hours: 2)),
  ),
  ProjectCandidate(path: '/home/u/dotfiles', conversations: 2, lastAt: now.subtract(const Duration(days: 3))),
];

final _created = DateTime(2026, 11, 13, 9);
DateTime _at(int minutes) => _created.add(Duration(minutes: minutes));

/// The sessions of canvas D1: one waiting, two running, one error, the rest
/// idle, one with no agent.
List<SessionView> typicalSessions(DateTime now) {
  DateTime ago(int minutes, [int seconds = 0]) => now.subtract(Duration(minutes: minutes, seconds: seconds));
  final today = DateTime(now.year, now.month, now.day);
  return [
    SessionView(
      id: r'$1',
      name: 'ph-atlas-api-1',
      title: '给 /orders 加分页',
      project: 'atlas-api',
      path: '/home/u/atlas/api',
      created: _at(0),
      agent: AgentKind.claude,
      state: SessionState.waiting,
      waitingSince: ago(2),
      lastEventAt: ago(2),
      // The panel's own fixture (D4), so a card's option and the panel's
      // agree on what is chosen.
      prompt: promptQuestion(),
    ),
    SessionView(
      id: r'$2',
      name: 'ph-atlas-web-1',
      title: '搜索页加上按标签过滤，再用 staging 的数据验一遍',
      project: 'atlas-web',
      path: '/home/u/atlas/web',
      created: _at(5),
      agent: AgentKind.claude,
      state: SessionState.running,
      turnStartedAt: ago(0, 12),
      lastEventAt: ago(0, 12),
      step: const StepView('正在读取', 'SearchPage.tsx', '读取'),
      stepAt: ago(0, 3),
      steps: 3,
    ),
    SessionView(
      id: r'$3',
      name: 'ph-atlas-api-2',
      title: '整理 API 的错误码',
      project: 'atlas-api',
      path: '/home/u/atlas/api',
      created: _at(10),
      agent: AgentKind.claude,
      state: SessionState.idle,
      lastEventAt: today.add(const Duration(hours: 14, minutes: 5)),
      preview: '错误码整理完了：42 处改成了统一的 ApiError，对外的响应格式没动',
      filesChanged: 9,
      unread: true,
    ),
    SessionView(
      id: r'$4',
      name: 'ph-atlas-api-3',
      title: '给种子数据补上 tags 字段',
      project: 'atlas-api',
      path: '/home/u/atlas/api',
      created: _at(20),
      agent: AgentKind.codex,
      state: SessionState.running,
      // A turn the agent started by itself (a background task came back):
      // not a turn-level event, so the row keeps its place (§3.1).
      turnStartedAt: ago(4, 31),
      lastEventAt: today.add(const Duration(hours: 14, minutes: 2)),
      step: const StepView('正在运行', 'go test ./seed/...', '运行'),
      stepAt: ago(0, 40),
      steps: 11,
    ),
    SessionView(
      id: r'$5',
      name: 'ph-infra-1',
      title: '升级 Terraform provider',
      project: 'infra',
      path: '/home/u/infra',
      created: _at(30),
      agent: AgentKind.claude,
      state: SessionState.error,
      lastEventAt: today.add(const Duration(hours: 13, minutes: 56)),
      preview: '因错误停止：API 错误 529',
    ),
    SessionView(
      id: r'$6',
      name: 'ph-docs-1',
      title: 'README 的部署一节改成用 compose',
      project: 'docs',
      path: '/home/u/docs',
      created: _at(40),
      agent: AgentKind.claude,
      coordinator: true,
      state: SessionState.idle,
      lastEventAt: today.subtract(const Duration(hours: 5, minutes: 20)),
      preview: '改好了，顺手删了过期的端口说明',
      filesChanged: 1,
    ),
    SessionView(
      id: r'$7',
      name: 'ph-atlas-cli-1',
      title: '给 CLI 加 --json 输出',
      project: 'atlas-cli',
      path: '/home/u/atlas/cli',
      created: _at(50),
      agent: AgentKind.codex,
      state: SessionState.idle,
      lastEventAt: today.subtract(const Duration(hours: 7, minutes: 58)),
      preview: '加好了，所有子命令都支持，补了快照测试',
      filesChanged: 14,
    ),
    SessionView(
      id: r'$8',
      name: 'ph-atlas-2',
      title: 'ph-atlas-2',
      project: 'atlas-web',
      path: '/home/u/atlas/web',
      created: today.add(const Duration(hours: 10)),
    ),
  ];
}

SessionView _recapSession(AgentKind agent, DateTime now) => SessionView(
  id: '${agent.name}-recap',
  name: 'ph-atlas-web-1',
  title: '搜索结果页的标签筛选',
  project: 'atlas-web',
  path: '/home/u/atlas/web',
  created: now.subtract(const Duration(hours: 1)),
  agent: agent,
  state: SessionState.idle,
);

/// Canvas E1: nobody waits; the session that asked in D1 is working again.
SessionView quietOrders(SessionView s, DateTime now) => SessionView(
  id: s.id,
  name: s.name,
  title: s.title,
  project: s.project,
  path: s.path,
  created: s.created,
  agent: s.agent,
  state: SessionState.running,
  turnStartedAt: now.subtract(const Duration(minutes: 1, seconds: 5)),
  lastEventAt: now.subtract(const Duration(minutes: 1, seconds: 5)),
  step: const StepView('正在编辑', 'orders/handler.go', '编辑'),
  stepAt: now.subtract(const Duration(seconds: 1)),
  steps: 5,
);

/// Canvas E2: three wait at once.
List<SessionView> manySessions(DateTime now) => [
  ...typicalSessions(now),
  SessionView(
    id: r'$9',
    name: 'ph-atlas-api-4',
    title: '给 orders 表加索引',
    project: 'atlas-api',
    path: '/home/u/atlas/api',
    created: _at(60),
    agent: AgentKind.claude,
    state: SessionState.waiting,
    waitingSince: now.subtract(const Duration(minutes: 5)),
    lastEventAt: now.subtract(const Duration(minutes: 5)),
    prompt: const PromptView(
      kind: WaitKind.permission,
      question: '允许运行 psql 执行 migrations/0042_orders_idx.sql 吗？',
      options: [PromptOption('允许'), PromptOption('允许，这个会话不再问'), PromptOption('不允许')],
    ),
  ),
  SessionView(
    id: r'$10',
    name: 'ph-atlas-web-2',
    title: '清理过期的 feature flag',
    project: 'atlas-web',
    path: '/home/u/atlas/web',
    created: _at(70),
    agent: AgentKind.claude,
    state: SessionState.waiting,
    waitingSince: now.subtract(const Duration(minutes: 9)),
    lastEventAt: now.subtract(const Duration(minutes: 9)),
    prompt: const PromptView(
      kind: WaitKind.question,
      question: '有 3 个 flag 还被测试引用，一起删吗？',
      options: [PromptOption('一起删'), PromptOption('只删没人引用的'), PromptOption('先别动')],
    ),
  ),
];

/// Canvas I9: a permission with its command, and a plan to approve; the
/// panel's fixtures, read the way PromptView.fromPrompt reads a screen.
List<SessionView> cardsSessions(DateTime now) => [
  for (final s in typicalSessions(now))
    if (s.id == r'$1')
      SessionView(
        id: s.id,
        name: s.name,
        title: s.title,
        project: s.project,
        path: s.path,
        created: s.created,
        agent: s.agent,
        state: SessionState.waiting,
        waitingSince: s.waitingSince,
        lastEventAt: s.lastEventAt,
        prompt: promptBash(),
      )
    else
      s,
  SessionView(
    id: r'$11',
    name: 'ph-atlas-api-5',
    title: '订单导出成 CSV',
    project: 'atlas-api',
    path: '/home/u/atlas/api',
    created: _at(80),
    agent: AgentKind.claude,
    state: SessionState.waiting,
    waitingSince: now.subtract(const Duration(minutes: 5)),
    lastEventAt: now.subtract(const Duration(minutes: 5)),
    prompt: promptPlan(),
  ),
];

/// The events of canvas D5, newest first.
List<ActivityEvent> typicalActivity(DateTime now) {
  final today = DateTime(now.year, now.month, now.day);
  DateTime at(int h, int m) => today.add(Duration(hours: h, minutes: m));
  return [
    ActivityEvent(
      sessionId: r'$2',
      kind: ActivityKind.turnStarted,
      at: now.subtract(const Duration(seconds: 12)),
      text: '再把筛选条件同步到 URL，刷新和分享链接都要保得住。',
    ),
    ActivityEvent(
      sessionId: r'$1',
      kind: ActivityKind.waiting,
      at: now.subtract(const Duration(minutes: 2)),
      text: '分页用哪种方式？',
    ),
    ActivityEvent(
      sessionId: r'$4',
      kind: ActivityKind.turnStarted,
      at: now.subtract(const Duration(minutes: 4, seconds: 31)),
    ),
    ActivityEvent(sessionId: r'$1', kind: ActivityKind.turnStarted, at: at(14, 12), text: '给 /orders 加分页'),
    ActivityEvent(
      sessionId: r'$3',
      kind: ActivityKind.turnEnded,
      at: at(14, 5),
      text: '错误码整理完了：42 处改成了统一的 ApiError，对外的响应格式没有动，旧的错误码留了映射表。',
      took: const Duration(minutes: 6, seconds: 41),
      added: 212,
      removed: 148,
      files: 9,
    ),
    ActivityEvent(
      sessionId: r'$2',
      kind: ActivityKind.turnEnded,
      at: at(14, 0),
      text: '修好了，搜索相关的 14 个测试都通过。',
      took: const Duration(minutes: 1, seconds: 34),
    ),
    ActivityEvent(sessionId: r'$5', kind: ActivityKind.error, at: at(13, 56), text: '因错误停止：API 错误 529'),
    ActivityEvent(
      sessionId: r'$6',
      kind: ActivityKind.turnEnded,
      at: today.subtract(const Duration(hours: 5, minutes: 20)),
      text: '改好了，顺手删了过期的端口说明。',
      took: const Duration(minutes: 2, seconds: 10),
      added: 18,
      removed: 31,
      files: 1,
    ),
    ActivityEvent(
      sessionId: r'$7',
      kind: ActivityKind.turnEnded,
      at: today.subtract(const Duration(hours: 7, minutes: 58)),
      text: '加好了，所有子命令都支持 --json，补了快照测试。',
      took: const Duration(minutes: 12, seconds: 3),
      added: 640,
      removed: 52,
      files: 14,
    ),
  ];
}

/// The projects of canvas D6, as the desktop's left column orders them.
List<ProjectView> typicalProjects(DateTime now) {
  // [key] keeps each project's ids apart.
  List<HistoryEntry> history(
    List<String> titles,
    AgentKind agent, {
    required String cwd,
    required int key,
    String? openIn,
    bool coordinator = false,
  }) => [
    for (var i = 0; i < titles.length; i++)
      HistoryEntry(
        title: titles[i],
        at: now.subtract(Duration(days: i + 1, hours: i * 3)),
        agent: agent,
        id: '0199a1b2-3c4d-7e5f-8a6b-${(key * 100 + i).toString().padLeft(12, '0')}',
        cwd: cwd,
        openIn: i == 0 ? openIn : null,
        coordinator: i == 0 && coordinator,
        path: '/home/u/.claude/projects/${cwd.replaceAll('/', '-')}/${key * 100 + i}.jsonl',
      ),
  ];
  return [
    ProjectView(
      name: 'atlas-api',
      path: '/home/u/atlas/api',
      branch: 'main',
      pinned: 0,
      history: history(
        ['给 /orders 的列表接口补上测试', '把日志换成结构化的 slog', '修掉并发下单时的重复扣款', '升级到 Go 1.27', '整理 handlers 目录'],
        AgentKind.claude,
        cwd: '/home/u/atlas/api',
        key: 17,
        openIn: r'$1',
      ),
    ),
    ProjectView(
      name: 'atlas-web',
      path: '/home/u/atlas/web',
      branch: 'feat/search',
      pinned: 1,
      history: history(['搜索框加上防抖', '把表格换成虚拟列表', '暗色模式下的对比度'], AgentKind.claude, cwd: '/home/u/atlas/web', key: 27),
    ),
    ProjectView(
      name: 'infra',
      path: '/home/u/infra',
      branch: 'main',
      pinned: 2,
      history: history(['staging 的数据库加只读副本', '把告警接到飞书'], AgentKind.claude, cwd: '/home/u/infra', key: 37),
    ),
    ProjectView(
      name: 'docs',
      path: '/home/u/docs',
      branch: 'main',
      pinned: 3,
      history: history(
        ['API 文档换成从注释生成', '补上部署的排错一节', '统一术语表', '修死链'],
        AgentKind.claude,
        cwd: '/home/u/docs',
        key: 47,
        coordinator: true,
      ),
    ),
    ProjectView(
      name: 'atlas-cli',
      path: '/home/u/atlas/cli',
      branch: 'main',
      history: history(['子命令的补全脚本'], AgentKind.codex, cwd: '/home/u/atlas/cli', key: 57),
    ),
  ];
}
