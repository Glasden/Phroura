// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/service_notices_test.dart
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/service/notices.dart';
import 'package:phroura/service/session_title.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura_core/phroura_core.dart';

AgentEvent event(AgentEventKind kind, [String session = 'ph-project-1']) => AgentEvent(
  kind: kind,
  sessionName: session,
  paneId: '%1',
  agent: 'claude',
  path: '/fixture',
  at: DateTime.utc(2026),
);
TmuxSnapshot snapshot(String waiting) => TmuxSnapshot(
  sessions: [
    TmuxSession(
      name: 'ph-project-1',
      windows: [
        TmuxWindow(
          panes: [
            TmuxPane(
              id: '%1',
              agent: PaneAgent(state: 'waiting', waiting: waiting),
            ),
            const TmuxPane(
              id: '%2',
              agent: PaneAgent(state: 'waiting', waiting: 'permission'),
            ),
          ],
        ),
      ],
    ),
  ],
);
NoticeServer server(String name, LinkPhase phase, [TmuxSnapshot? snapshot]) =>
    (name: name, status: LinkStatus(phase: phase), snapshot: snapshot, stopped: phase == LinkPhase.stopped);

void main() {
  final zh = lookupL10n(const Locale('zh')), en = lookupL10n(const Locale('en'));
  testWidgets('Codex and pi snapshot transitions notify with summary or generic reply', (tester) async {
    final settings = AppSettings(), posted = <AgentNotice>[];
    TmuxSnapshot snap(String kind, String state, {String? path, String? waiting}) => TmuxSnapshot(
      socket: 'same-server',
      sessions: [
        TmuxSession(
          name: 'ph-project-1',
          windows: [
            TmuxWindow(
              panes: [
                TmuxPane(
                  id: '%1',
                  agent: PaneAgent(kind: kind, pid: 10, state: state, waiting: waiting, transcriptPath: path),
                ),
              ],
            ),
          ],
        ),
      ],
    );
    var current = snap('codex', 'running', path: '/codex.jsonl');
    var turns = <String, PaneTurns>{
      '%1': const PaneTurns(path: '/codex.jsonl', turns: [TurnSummary()]),
    };
    final coordinator = NoticeCoordinator(
      server: 'dev',
      snapshot: () => current,
      turns: () => turns,
      settings: () => settings,
      l10n: () => zh,
      emit: posted.add,
    );
    coordinator.changed();
    final idle = snap('codex', 'idle', path: '/codex.jsonl');
    final ended = diffAgentStates(current, idle, at: DateTime.utc(2026)).single;
    expect(ended.agent, 'codex');
    expect(ended.kind, AgentEventKind.turnEnded);
    current = idle;
    coordinator.event(ended);
    turns = {
      '%1': PaneTurns(
        path: '/codex.jsonl',
        turns: [
          TurnSummary(
            startedAt: DateTime.utc(2026),
            endedAt: DateTime.utc(2026),
            end: TurnEnding.done,
            reply: '**Codex** completed.',
          ),
        ],
      ),
    };
    coordinator.changed();
    expect(posted.single.channel, endedChannel);
    expect(posted.single.body, 'Codex completed.');

    current = snap('pi', 'running');
    turns = {};
    final piIdle = snap('pi', 'idle');
    final piEnded = diffAgentStates(current, piIdle, at: DateTime.utc(2026, 1, 1, 0, 1)).single;
    expect(piEnded.agent, 'pi');
    expect(piEnded.kind, AgentEventKind.turnEnded);
    current = piIdle;
    coordinator.event(piEnded);
    await tester.pump(const Duration(seconds: 2));
    expect(posted.last.channel, endedChannel);
    expect(posted.last.body, '已回复');
    final waiting = snap('pi', 'waiting', waiting: 'question');
    final needsYou = diffAgentStates(current, waiting).single;
    expect(needsYou.kind, AgentEventKind.needsYou);
    current = waiting;
    coordinator.event(needsYou);
    expect(posted.last.channel, waitingChannel);
    expect(posted.last.body, '在等你回答');
    expect(posted.last.publicBody, '有会话在等你');
    expect(posted.length, 3);
    coordinator.dispose();
    settings.dispose();
  });
  test('title, question, approval, generic public body, dialog suppression and sanitization', () {
    final s = AppSettings();
    addTearDown(s.dispose);
    final n = agentNotice(event(AgentEventKind.needsYou), snapshot('question'), s, zh, server: 'dev')!;
    expect(n.title, 'ph-project-1');
    expect(n.body, '在等你回答');
    expect(n.channel, waitingChannel);
    expect(n.publicBody, '有会话在等你');
    expect(n.publicBody, isNot(contains('ph-project')));
    expect(n.session, 'ph-project-1');
    expect(agentNotice(event(AgentEventKind.needsYou), snapshot('permission'), s, zh, server: 'dev')!.body, '在等你批准');
    expect(agentNotice(event(AgentEventKind.needsYou), null, s, en, server: 'dev')!.body, 'Waiting for your approval');
    expect(agentNotice(event(AgentEventKind.needsYou), snapshot('dialog'), s, zh, server: 'dev'), null);
    final cleaned = agentNotice(event(AgentEventKind.needsYou, 'bad\nname\u001b[31m'), null, s, zh, server: 'dev')!;
    expect(cleaned.title, isNot(contains('\n')));
    expect(cleaned.title, isNot(contains('\u001b')));
  });
  test('the title calls the session what its row does: conversation title, child name, tmux name', () {
    final s = AppSettings();
    addTearDown(s.dispose);
    TmuxSnapshot snap({JsonMap? spawn}) => TmuxSnapshot(
      sessions: [
        TmuxSession(
          name: 'ph-project-1',
          spawn: spawn,
          windows: [
            TmuxWindow(
              panes: [
                TmuxPane(
                  id: '%1',
                  agent: PaneAgent(kind: 'claude', state: 'waiting', waiting: 'question', sessionId: 'conv-1'),
                ),
              ],
            ),
          ],
        ),
      ],
    );
    final titles = ConversationTitles(), waiting = event(AgentEventKind.needsYou);
    expect(agentNotice(waiting, snap(), s, zh, server: 'dev', titles: titles)!.title, 'ph-project-1');
    expect(
      agentNotice(
        waiting,
        snap(spawn: {'name': 'Child'}),
        s,
        zh,
        server: 'dev',
        titles: titles,
      )!.title,
      'Child',
    );
    titles.learn(const [
      SessionRecord(agent: 'codex', id: 'conv-1', title: 'Another agent'),
      SessionRecord(agent: 'claude', id: 'conv-1', title: 'Fix the\nlogin\u202e page'),
      SessionRecord(agent: 'claude', id: 'conv-1', title: 'Older listing'),
    ]);
    final named = agentNotice(
      waiting,
      snap(spawn: {'name': 'Child'}),
      s,
      zh,
      server: 'dev',
      titles: titles,
    )!;
    expect(named.title, TextSafe.line('Fix the\nlogin\u202e page', 120));
    expect(named.title, isNot(contains('\n')));
    expect(named.title, isNot(contains('\u202e')));
    expect(named.session, 'ph-project-1');
    // Without the session in the snapshot, tmux's name as the event gives it.
    expect(agentNotice(waiting, null, s, zh, server: 'dev', titles: titles)!.title, 'ph-project-1');
    // A listing that no longer gives the title takes it away.
    titles.learn(const [SessionRecord(agent: 'claude', id: 'conv-1')]);
    expect(agentNotice(waiting, snap(), s, zh, server: 'dev', titles: titles)!.title, 'ph-project-1');
  });
  test('independent switches, stopped silence and turnEndedBody fallback', () {
    final s = AppSettings(notifyWaiting: false);
    addTearDown(s.dispose);
    expect(agentNotice(event(AgentEventKind.needsYou), null, s, zh, server: 'dev'), null);
    final ended = agentNotice(event(AgentEventKind.turnEnded), null, s, zh, server: 'dev')!;
    expect(ended.body, '已回复');
    expect(ended.channel, endedChannel);
    s.notifyWaiting = true;
    s.notifyTurnEnded = false;
    expect(agentNotice(event(AgentEventKind.turnEnded), null, s, zh, server: 'dev'), null);
    expect(agentNotice(event(AgentEventKind.needsYou), null, s, zh, server: 'dev'), isNotNull);
    expect(agentNotice(event(AgentEventKind.needsYou), null, s, zh, server: 'dev', stopped: true), null);
    expect(turnEndedBody(en), 'Replied');
  });
  test('a spawned child ends its turns quietly unless sub-agents are asked for (ADR-0084)', () {
    final s = AppSettings();
    addTearDown(s.dispose);
    final child = TmuxSnapshot(
      sessions: [
        TmuxSession(
          name: 'ph-project-1',
          spawn: const {'name': 'auth'},
          windows: [
            TmuxWindow(
              panes: [
                TmuxPane(
                  id: '%1',
                  agent: PaneAgent(kind: 'codex', state: 'waiting', waiting: 'permission'),
                ),
              ],
            ),
          ],
        ),
      ],
    );
    expect(s.notifySubagents, isFalse);
    expect(agentNotice(event(AgentEventKind.turnEnded), child, s, zh, server: 'dev'), null);
    // Waiting is the user's to answer, child or not.
    expect(agentNotice(event(AgentEventKind.needsYou), child, s, zh, server: 'dev'), isNotNull);
    // Not a child: as before.
    expect(agentNotice(event(AgentEventKind.turnEnded), snapshot('permission'), s, zh, server: 'dev'), isNotNull);
    s.notifySubagents = true;
    expect(agentNotice(event(AgentEventKind.turnEnded), child, s, zh, server: 'dev')!.title, 'auth');
    s.notifyTurnEnded = false;
    expect(agentNotice(event(AgentEventKind.turnEnded), child, s, zh, server: 'dev'), null);
  });
  test('replacement ID stable per session and kind and distinct from service ID', () {
    final a = noticeId('dev', 'ph-project-1', AgentEventKind.needsYou);
    expect(noticeId('dev', 'ph-project-1', AgentEventKind.needsYou), a);
    expect(noticeId('dev', 'ph-project-2', AgentEventKind.needsYou), isNot(a));
    expect(noticeId('dev', 'ph-project-1', AgentEventKind.turnEnded), isNot(a));
    expect(noticeId('other', 'ph-project-1', AgentEventKind.needsYou), isNot(a));
    expect(a, isNot(linkServiceId));
  });
  test('turn body uses Markdown reply opening, sanitized error and interrupted suppression', () {
    expect(turnEndedBody(zh, const TurnSummary(end: TurnEnding.done, reply: '**好了**。下一句。')), '好了。下一句。');
    expect(turnEndedBody(zh, const TurnSummary(end: TurnEnding.done, reply: '```dart\nfoo()\n```')), '已回复');
    final body = turnEndedBody(zh, const TurnSummary(end: TurnEnding.error, error: 'bad\nerror\u001b[31m'))!;
    expect(body, startsWith('出错了：'));
    expect(body, isNot(contains('\n')));
    expect(body, isNot(contains('\u001b')));
    expect(turnEndedBody(zh, const TurnSummary(end: TurnEnding.interrupted)), null);
    // A swarm's coordinator parked on swarm_wait: no reply, no news (ADR-0127).
    expect(turnEndedBody(zh, const TurnSummary(end: TurnEnding.parked)), null);
  });
  // The session's directory, as core gives it; the transcript is the pane's.
  const transcript = '/home/u/.claude/projects/p/a.jsonl';
  TmuxSnapshot idleSnapshot(AgentEvent e) => TmuxSnapshot(
    sessions: [
      TmuxSession(
        name: e.sessionName,
        windows: [
          TmuxWindow(
            panes: [
              TmuxPane(
                id: e.paneId,
                agent: const PaneAgent(state: 'idle', transcriptPath: transcript),
              ),
            ],
          ),
        ],
      ),
    ],
  );
  AgentEvent at(AgentEvent e, Duration later) => AgentEvent(
    kind: e.kind,
    sessionName: e.sessionName,
    paneId: e.paneId,
    agent: e.agent,
    path: e.path,
    at: e.at.add(later),
  );

  testWidgets('waits for the pane\'s newest ended turn, whatever the clocks say, and posts once', (tester) async {
    final settings = AppSettings();
    final posted = <AgentNotice>[];
    final e = event(AgentEventKind.turnEnded);
    final snap = idleSnapshot(e);
    // The server's clock is an hour behind the phone's.
    final server = e.at.subtract(const Duration(hours: 1));
    final old = TurnSummary(startedAt: server, end: TurnEnding.done, endedAt: server, reply: 'Old reply');
    var turns = <String, PaneTurns>{
      e.paneId: PaneTurns(path: transcript, turns: [old]),
    };
    final coordinator = NoticeCoordinator(
      server: 'dev',
      snapshot: () => snap,
      turns: () => turns,
      settings: () => settings,
      l10n: () => zh,
      emit: posted.add,
    );
    coordinator.changed(); // the first summaries: the old turn is not news
    coordinator.event(e);
    expect(posted, isEmpty);
    await tester.pump(const Duration(milliseconds: 500));
    final started = server.add(const Duration(minutes: 1));
    turns = {
      e.paneId: PaneTurns(
        path: transcript,
        turns: [
          old,
          TurnSummary(startedAt: started),
        ],
      ),
    };
    coordinator.changed();
    expect(posted, isEmpty, reason: 'still running in the summary');
    turns = {
      e.paneId: PaneTurns(
        path: transcript,
        turns: [
          old,
          TurnSummary(startedAt: started, end: TurnEnding.done, endedAt: started, reply: '**Fresh** reply.'),
        ],
      ),
    };
    coordinator.changed();
    coordinator.changed();
    coordinator.event(e);
    expect(posted.single.body, 'Fresh reply.');
    await tester.pump(const Duration(seconds: 2));
    expect(posted.length, 1);

    // The summary can come first: the next event takes it at once.
    final next = started.add(const Duration(minutes: 1));
    turns = {
      e.paneId: PaneTurns(
        path: transcript,
        turns: [
          ...turns[e.paneId]!.turns,
          TurnSummary(startedAt: next, end: TurnEnding.done, endedAt: next, reply: 'Next.'),
        ],
      ),
    };
    coordinator.changed();
    coordinator.event(at(e, const Duration(seconds: 5)));
    expect(posted.last.body, 'Next.');
    expect(posted.length, 2);

    // No new turn: the same reply is not sent again; after the wait, the plain body.
    coordinator.event(at(e, const Duration(seconds: 10)));
    await tester.pump(const Duration(seconds: 2));
    expect(posted.last.body, '已回复');
    expect(posted.length, 3);

    // Another transcript's summary does not count.
    turns = {
      e.paneId: PaneTurns(
        path: '/wrong',
        turns: [TurnSummary(startedAt: next, end: TurnEnding.done, endedAt: e.at, reply: 'Wrong transcript')],
      ),
    };
    coordinator.event(at(e, const Duration(seconds: 15)));
    await tester.pump(const Duration(seconds: 2));
    expect(posted.last.body, '已回复');
    expect(posted.length, 4);
    coordinator.dispose();
    settings.dispose();
  });
  testWidgets('late interrupted turn and disabled switch suppress queued notices', (tester) async {
    final settings = AppSettings(), posted = <AgentNotice>[];
    final e = event(AgentEventKind.turnEnded);
    var turns = <String, PaneTurns>{};
    final snap = idleSnapshot(e);
    final coordinator = NoticeCoordinator(
      server: 'dev',
      snapshot: () => snap,
      turns: () => turns,
      settings: () => settings,
      l10n: () => zh,
      emit: posted.add,
    );
    coordinator.event(e);
    turns = {
      e.paneId: PaneTurns(
        path: transcript,
        turns: [TurnSummary(startedAt: e.at, end: TurnEnding.interrupted, endedAt: e.at)],
      ),
    };
    coordinator.changed();
    await tester.pump(const Duration(seconds: 2));
    expect(posted, isEmpty);
    coordinator.event(at(e, const Duration(seconds: 30)));
    settings.notifyTurnEnded = false;
    await tester.pump(const Duration(seconds: 2));
    expect(posted, isEmpty);
    coordinator.dispose();
    settings.dispose();
  });
  test('ongoing counts sessions once, ignores dialog and gives setup instructions', () {
    final s = ongoingNotice([server('cloud', LinkPhase.online, snapshot('question'))], zh);
    expect(s.title, 'Phroura · 已连接');
    expect(s.body, 'cloud · 1 个会话在等你');
    final run = TmuxSnapshot(
      sessions: [
        const TmuxSession(
          windows: [
            TmuxWindow(
              panes: [
                TmuxPane(agent: PaneAgent(state: 'running')),
                TmuxPane(agent: PaneAgent(state: 'running')),
              ],
            ),
          ],
        ),
        const TmuxSession(
          windows: [
            TmuxWindow(
              panes: [
                TmuxPane(
                  agent: PaneAgent(state: 'waiting', waiting: 'dialog'),
                ),
              ],
            ),
          ],
        ),
      ],
    );
    expect(ongoingNotice([server('cloud', LinkPhase.online, run)], zh).body, 'cloud · 1 个会话在工作');
    expect(ongoingNotice([], zh, configured: false).body, '打开应用，填写服务器并信任主机指纹');
    expect(ongoingNotice([server('cloud', LinkPhase.retrying)], en).title, 'Phroura · Reconnecting');
  });

  test('ongoing combines the online counts and prioritizes failed, connecting and retrying servers', () {
    final dev = server('dev-hk', LinkPhase.online, snapshot('question'));
    final box = server('box', LinkPhase.online, snapshot('question'));
    expect(ongoingNotice([dev, box], zh), (title: 'Phroura · 已连接 2 台服务器', body: '2 个会话在等你'));
    const run = TmuxSnapshot(
      sessions: [
        TmuxSession(
          windows: [
            TmuxWindow(
              panes: [TmuxPane(agent: PaneAgent(state: 'running'))],
            ),
          ],
        ),
      ],
    );
    expect(
      ongoingNotice([server('dev-hk', LinkPhase.online, run), server('box', LinkPhase.online, run)], zh).body,
      '2 个会话在工作',
    );
    final failed = server('bad\nbox', LinkPhase.failed, snapshot('question'));
    final retry = server('dev-hk', LinkPhase.retrying);
    final connecting = server('box', LinkPhase.connecting);
    expect(ongoingNotice([dev, failed], zh), (
      title: 'Phroura · ${TextSafe.line('bad\nbox', 120)} 连不上',
      body: '1 个会话在等你',
    ));
    expect(ongoingNotice([retry, connecting, failed], zh).title, 'Phroura · ${TextSafe.line('bad\nbox', 120)} 连不上');
    expect(ongoingNotice([retry, connecting], zh).title, 'Phroura · 正在连接 box');
    expect(ongoingNotice([retry, server('box', LinkPhase.retrying)], zh), (
      title: 'Phroura · dev-hk 等 2 台 正在重连',
      body: 'dev-hk · box',
    ));
    // Two set up, one disconnected: named as several still, as the capsule
    // does (§16.6); the one that wants knowing keeps its name in the title.
    expect(ongoingNotice([server('off', LinkPhase.stopped), dev], zh), (
      title: 'Phroura · 已连接 1 台服务器',
      body: '1 个会话在等你',
    ));
    expect(ongoingNotice([server('off', LinkPhase.stopped), retry], zh).title, startsWith('Phroura · dev-hk '));
    // All disconnected: as one.
    expect(
      ongoingNotice([server('off', LinkPhase.stopped), server('dev-hk', LinkPhase.stopped)], zh).title,
      'Phroura · 已断开',
    );
  });
}
