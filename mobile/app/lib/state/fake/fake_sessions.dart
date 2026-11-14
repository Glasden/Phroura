import 'package:flutter/foundation.dart';

import '../models.dart';
import '../prompt.dart';
import '../sessions.dart';
import 'scenario.dart';

// Track A owns this file: the lists' fixtures. Contents follow the design
// canvas's row D (D1), so the screenshots can be held against it.

class FakeSessions extends ChangeNotifier implements SessionsSource {
  FakeSessions(this.sessions, {this.activity = const []});

  factory FakeSessions.scenario(Scenario s, DateTime now) {
    final all = typicalSessions(now);
    return switch (s) {
      Scenario.empty || Scenario.firstRun || Scenario.connecting => FakeSessions(const []),
      Scenario.quiet => FakeSessions([for (final x in all) if (x.state != SessionState.waiting) x]),
      _ => FakeSessions(all),
    };
  }

  @override
  final List<SessionView> sessions;

  @override
  final List<ActivityEvent> activity;

  final seen = <String>[];

  @override
  void markSeen(String sessionId) => seen.add(sessionId);
}

/// The sessions of canvas D1: one waiting, two running, one error, the rest
/// idle, one with no agent.
List<SessionView> typicalSessions(DateTime now) {
  DateTime ago(int minutes) => now.subtract(Duration(minutes: minutes));
  final created = DateTime(2026, 11, 13, 9);
  return [
    SessionView(
      id: r'$1',
      name: 'ph-atlas-api-1',
      title: '给 /orders 加分页',
      project: 'atlas-api',
      path: '/home/u/atlas/api',
      created: created,
      agent: AgentKind.claude,
      state: SessionState.waiting,
      waitingSince: ago(2),
      lastEventAt: ago(2),
      prompt: const PromptView(
        kind: WaitKind.question,
        question: '分页用哪种方式？',
        options: [PromptOption('游标（推荐）'), PromptOption('偏移量'), PromptOption('两种都支持')],
      ),
    ),
    SessionView(
      id: r'$2',
      name: 'ph-atlas-web-1',
      title: '搜索页加上按标签过滤，再用 staging 的数据验一遍',
      project: 'atlas-web',
      path: '/home/u/atlas/web',
      created: created,
      agent: AgentKind.claude,
      state: SessionState.running,
      turnStartedAt: now.subtract(const Duration(seconds: 12)),
      lastEventAt: now.subtract(const Duration(seconds: 12)),
      step: const StepView('正在读取', 'SearchPage.tsx'),
    ),
    SessionView(
      id: r'$3',
      name: 'ph-atlas-api-2',
      title: '整理 API 的错误码',
      project: 'atlas-api',
      path: '/home/u/atlas/api',
      created: created,
      agent: AgentKind.claude,
      state: SessionState.idle,
      lastEventAt: DateTime(2026, 11, 14, 14, 5),
      preview: '错误码整理完了：42 处改成了统一的 ApiError，对外的响应格式没动',
      unread: true,
    ),
    SessionView(
      id: r'$4',
      name: 'ph-atlas-api-3',
      title: '给种子数据补上 tags 字段',
      project: 'atlas-api',
      path: '/home/u/atlas/api',
      created: created,
      agent: AgentKind.codex,
      state: SessionState.running,
      turnStartedAt: now.subtract(const Duration(minutes: 4, seconds: 31)),
      lastEventAt: now.subtract(const Duration(minutes: 4, seconds: 31)),
      step: const StepView('正在运行', 'go test ./seed/...'),
    ),
    SessionView(
      id: r'$5',
      name: 'ph-infra-1',
      title: '升级 Terraform provider',
      project: 'infra',
      path: '/home/u/infra',
      created: created,
      agent: AgentKind.claude,
      state: SessionState.error,
      lastEventAt: DateTime(2026, 11, 14, 13, 56),
      preview: '因错误停止：API 错误 529',
    ),
    SessionView(
      id: r'$6',
      name: 'ph-docs-1',
      title: 'README 的部署一节改成用 compose',
      project: 'docs',
      path: '/home/u/docs',
      created: created,
      agent: AgentKind.claude,
      state: SessionState.idle,
      lastEventAt: DateTime(2026, 11, 13, 18, 40),
      preview: '改好了，顺手删了过期的端口说明',
    ),
    SessionView(
      id: r'$7',
      name: 'ph-atlas-cli-1',
      title: '给 CLI 加 --json 输出',
      project: 'atlas-cli',
      path: '/home/u/atlas/cli',
      created: created,
      agent: AgentKind.codex,
      state: SessionState.idle,
      lastEventAt: DateTime(2026, 11, 13, 16, 2),
      preview: '加好了，所有子命令都支持，补了快照测试',
    ),
    SessionView(
      id: r'$8',
      name: 'ph-atlas-2',
      title: 'ph-atlas-2',
      project: 'atlas-web',
      path: '/home/u/atlas/web',
      created: DateTime(2026, 11, 14, 8),
    ),
  ];
}
