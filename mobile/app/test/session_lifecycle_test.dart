// Starting, resuming and closing sessions from the phone (ADR-0068).
import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/pages/chat/close_session.dart';
import 'package:phroura/pages/projects/new_session.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/ui/glass_menu.dart';
import 'package:phroura/ui/icons.dart';

import 'support/shots.dart';

FakeSessions _sessions(PhoneStore s) => s.sessions as FakeSessions;

SessionView _session(PhoneStore s, String id) => _sessions(s).sessions.firstWhere((x) => x.id == id);

/// Puts [s] in place of the session with its id.
void _put(PhoneStore store, SessionView s) {
  final f = _sessions(store);
  f.sessions = [for (final x in f.sessions) x.id == s.id ? s : x];
}

SessionView _like(
  SessionView s, {
  AgentKind? agent,
  SessionState state = SessionState.noAgent,
  bool stateKnown = true,
  AgentKind? launching,
  bool stalled = false,
  bool attached = false,
  bool spawned = false,
}) => SessionView(
  id: s.id,
  name: s.name,
  title: s.title,
  project: s.project,
  path: s.path,
  created: s.created,
  agent: agent,
  state: state,
  stateKnown: stateKnown,
  launching: launching,
  stalled: stalled,
  attached: attached,
  spawned: spawned,
);

/// A fresh app: what an earlier pump pushed goes.
Future<void> _fresh(WidgetTester tester, PhoneStore store) async {
  await tester.pumpWidget(const SizedBox());
  await pumpApp(tester, store);
}

Future<void> _openProjects(WidgetTester tester, PhoneStore store) async {
  await _fresh(tester, store);
  await tester.tap(find.text('项目').last);
  await settle(tester);
}

Future<void> _openSheet(WidgetTester tester) async {
  await tester.tap(find.bySemanticsLabel('新建会话').first);
  await settle(tester);
}

Finder _inSheet(String text) => find.descendant(of: find.byType(NewSessionSheet), matching: find.text(text));

/// Opens the session from Messages.
Future<void> _openChat(WidgetTester tester, PhoneStore store, String id) async {
  await _fresh(tester, store);
  await tester.tap(find.text(_session(store, id).title).first);
  await settle(tester);
}

final _menuButton = find.bySemanticsLabel('会话菜单');
final _menuPane = find.descendant(of: find.byType(GrowingMenu), matching: find.byType(Glass));
final _ellipsis = find.byWidgetPredicate((w) => w is PhIconView && w.icon == PhIcon.ellipsis);

/// Opens the session from Messages, then its menu's "close".
Future<void> _askToClose(WidgetTester tester, PhoneStore store, String id) async {
  await pumpApp(tester, store);
  await tester.tap(find.text(_session(store, id).title).first);
  await settle(tester);
  await tester.tap(find.bySemanticsLabel('会话菜单'));
  await settle(tester);
  await tester.tap(find.text('关闭会话…'));
  // The dialog's entrance, and no more: the count starts once it is all there.
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 300));
}

void main() {
  testWidgets('"+" starts an agent in the project and opens its conversation (§3)', (tester) async {
    final store = fakeStore(Scenario.typical);
    await _openProjects(tester, store);
    await _openSheet(tester);
    expect(find.byType(NewSessionSheet), findsOneWidget);
    expect(_inSheet('atlas-api'), findsOneWidget);
    expect(_inSheet('~/atlas/api'), findsOneWidget);
    for (final command in ['claude', 'command codex --yolo', 'pi', 'agy']) {
      expect(_inSheet(command), findsOneWidget);
    }
    expect(find.textContaining('默认命令'), findsNothing);
    await tester.tap(_inSheet('Codex'));
    await settle(tester);
    expect(_sessions(store).started.single, (AgentKind.codex, '/home/u/atlas/api', null));
    expect(find.byType(NewSessionSheet), findsNothing);
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$100');
    expect(_sessions(store).seen, [r'$100']);
    expect(find.text('正在启动 Codex…'), findsOneWidget);
    expect(find.text('认出 Codex 之后，这里会自己换成对话。'), findsOneWidget);
    // Its pane shows Codex: the conversation comes, empty.
    _put(store, _like(_session(store, r'$100'), agent: AgentKind.codex, state: SessionState.idle));
    await settle(tester);
    expect(find.text('正在启动 Codex…'), findsNothing);
    expect(find.bySemanticsLabel(RegExp('Codex')), findsWidgets);
  });

  testWidgets('one agent starts at a time; a failed start stays in the sheet and says why', (tester) async {
    final store = fakeStore(Scenario.typical);
    final f = _sessions(store)
      ..launchers = [
        for (final x in typicalLaunchers)
          Launcher(agent: x.agent, command: x.command, resumable: x.resumable, fromDesktop: false),
      ]
      ..refuseStart = NotStarted.noFolder
      ..holdStart = Completer();
    await _openProjects(tester, store);
    await _openSheet(tester);
    expect(find.textContaining('还没收到桌面端的启动设置'), findsOneWidget);
    await tester.tap(_inSheet('Claude Code'));
    await tester.pump();
    expect(find.bySemanticsLabel(RegExp('正在新建')), findsOneWidget);
    await tester.tap(_inSheet('pi'));
    await tester.pump();
    expect(f.started.length, 1);
    f.holdStart!.complete();
    await settle(tester);
    expect(find.byType(NewSessionSheet), findsOneWidget);
    expect(find.text('服务器上没有这个目录'), findsOneWidget);
    expect(find.byType(ChatPage), findsNothing);
  });

  testWidgets('an old helper: no "+", no resume, and a card that says why', (tester) async {
    final store = fakeStore(Scenario.typical);
    _sessions(store).launchingState = Launching.oldHelper;
    await _openProjects(tester, store);
    expect(find.bySemanticsLabel('新建会话'), findsNothing);
    expect(find.textContaining('helper 是旧版'), findsOneWidget);
    await tester.tap(find.text('历史（5）'));
    await settle(tester);
    expect(find.text('恢复'), findsNothing);
    expect(find.text('打开'), findsOneWidget, reason: 'opening a live session needs no launch');
    expect(find.textContaining('helper 是旧版'), findsOneWidget);
  });

  testWidgets('history resumes in the conversation\'s folder, or opens where it already is (§4)', (tester) async {
    final store = fakeStore(Scenario.typical);
    await _openProjects(tester, store);
    await tester.tap(find.text('历史（5）'));
    await settle(tester);
    expect(find.text('打开'), findsOneWidget);
    expect(find.text('恢复'), findsNWidgets(4));
    await tester.tap(find.text('打开'));
    await settle(tester);
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$1');
    await tester.tap(find.bySemanticsLabel('返回').last);
    await settle(tester);
    await tester.tap(find.text('恢复').first);
    await settle(tester);
    expect(_sessions(store).started.single, (
      AgentKind.claude,
      '/home/u/atlas/api',
      '0199a1b2-3c4d-7e5f-8a6b-000000001701',
    ));
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$100');
    expect(find.text('正在启动 Claude Code…'), findsOneWidget);
  });

  testWidgets('the session menu grows out of the "…" and shrinks back into it (§5.1)', (tester) async {
    final store = fakeStore(Scenario.typical);
    await _openChat(tester, store, r'$2');
    final button = tester.getRect(_menuButton);
    expect(_menuPane, findsNothing);
    await tester.tap(_menuButton);
    await settle(tester);
    expect(find.text('搜索对话'), findsOneWidget);
    expect(find.text('新建会话…'), findsOneWidget);
    expect(find.text('关闭会话…'), findsOneWidget);
    // Nearest the "…", the search (§5.1).
    expect(tester.getRect(find.text('搜索对话')).top, lessThan(tester.getRect(find.text('新建会话…')).top));
    // One pane from the "…"'s corner, which has no glass of its own meanwhile.
    final pane = tester.getRect(_menuPane);
    expect(pane.topRight, button.topRight);
    expect(pane.left, 12 + 44 + 12, reason: 'it covers the switch, and leaves the back button');
    expect(pane.height, MenuSize.height(3));
    expect(find.descendant(of: _menuButton, matching: find.byType(Glass)), findsNothing);
    expect(_ellipsis, findsNothing);

    // Beside it: it shrinks into the "…", carrying its glyph, and the "…" is back.
    await tester.tapAt(const Offset(200, 500));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 170));
    expect(find.descendant(of: find.byType(GrowingMenu), matching: _ellipsis), findsOneWidget);
    expect(tester.getRect(_menuPane).width, lessThan(pane.width / 2));
    await settle(tester);
    expect(_menuPane, findsNothing);
    expect(find.descendant(of: _menuButton, matching: find.byType(Glass)), findsOneWidget);

    // Back closes it too; the page stays.
    await tester.tap(_menuButton);
    await settle(tester);
    await tester.binding.handlePopRoute();
    await settle(tester);
    expect(find.text('关闭会话…'), findsNothing);
    expect(find.byType(ChatPage), findsOneWidget);
  });

  testWidgets('"New session…" starts one in the session\'s project, in place of this page (§5.1)', (tester) async {
    final store = fakeStore(Scenario.typical);
    await _openChat(tester, store, r'$2');
    await tester.tap(_menuButton);
    await settle(tester);
    await tester.tap(find.text('新建会话…'));
    await settle(tester);
    expect(find.text('新建会话…'), findsNothing, reason: 'the menu shrank away');
    expect(_inSheet('atlas-web'), findsOneWidget);
    expect(_inSheet('~/atlas/web'), findsOneWidget);
    await tester.tap(_inSheet('Codex'));
    await settle(tester);
    expect(_sessions(store).started.single, (AgentKind.codex, '/home/u/atlas/web', null));
    expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$100');
    expect(find.text('正在启动 Codex…'), findsOneWidget);
    // Back goes where the page it replaced would have: the list.
    await tester.binding.handlePopRoute();
    await settle(tester);
    expect(find.byType(ChatPage), findsNothing);
  });

  testWidgets('a session in no project, or an old helper: the menu only closes', (tester) async {
    for (final old in [false, true]) {
      final store = fakeStore(Scenario.typical);
      if (old) {
        _sessions(store).launchingState = Launching.oldHelper;
      } else {
        _sessions(store).removeProject('/home/u/atlas/web');
      }
      await _openChat(tester, store, r'$2');
      await tester.tap(_menuButton);
      await settle(tester);
      expect(find.text('新建会话…'), findsNothing, reason: old ? 'old helper' : 'no project');
      expect(find.text('关闭会话…'), findsOneWidget);
      expect(tester.getRect(_menuPane).height, MenuSize.height(2), reason: 'the search and closing');
    }
  });

  testWidgets('closing counts down five seconds, then closes and goes back (§5)', (tester) async {
    final store = fakeStore(Scenario.typical);
    final s = _session(store, r'$2');
    _put(store, _like(s, agent: s.agent, state: SessionState.running, attached: true));
    await _askToClose(tester, store, r'$2');
    expect(find.byType(CloseDialog), findsOneWidget);
    expect(find.text('关闭 ${s.title}？'), findsOneWidget);
    expect(find.text('会结束这个会话里正在运行的程序，包括 agent。'), findsOneWidget);
    expect(find.text('Claude Code 正在工作，这一轮会被打断。'), findsOneWidget);
    expect(find.text('桌面端正开着它。'), findsOneWidget);
    expect(find.text('派它的 agent 会看到它被关掉。'), findsNothing);
    expect(find.text('关闭（5）'), findsOneWidget);
    await tester.tap(find.text('关闭（5）'));
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('关闭（4）'), findsOneWidget);
    // Away from the app and back: from five again.
    for (final state in [AppLifecycleState.inactive, AppLifecycleState.hidden, AppLifecycleState.paused]) {
      tester.binding.handleAppLifecycleStateChanged(state);
    }
    await tester.pump(const Duration(seconds: 3));
    expect(find.text('关闭（5）'), findsOneWidget);
    for (final state in [AppLifecycleState.hidden, AppLifecycleState.inactive, AppLifecycleState.resumed]) {
      tester.binding.handleAppLifecycleStateChanged(state);
    }
    await tester.pump(const Duration(seconds: 4));
    expect(find.text('关闭（1）'), findsOneWidget);
    expect(_sessions(store).closed, isEmpty);
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('关闭'), findsOneWidget);
    await tester.tap(find.text('关闭'));
    await settle(tester);
    expect(_sessions(store).closed, [r'$2']);
    expect(find.byType(CloseDialog), findsNothing);
    expect(find.byType(ChatPage), findsNothing);
  });

  testWidgets('the session going while the dialog is open closes it, and says so', (tester) async {
    final store = fakeStore(Scenario.typical);
    await _askToClose(tester, store, r'$3');
    expect(find.byType(CloseDialog), findsOneWidget);
    _sessions(store).sessions = [
      for (final x in _sessions(store).sessions)
        if (x.id != r'$3') x,
    ];
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.byType(CloseDialog), findsNothing);
    expect(find.text('会话已经不在了'), findsOneWidget);
    for (var i = 0; i < 20; i++) {
      await tester.pump(const Duration(milliseconds: 200));
    }
    expect(find.text('会话已经不在了'), findsNothing);
    expect(_sessions(store).closed, isEmpty);
  });

  testWidgets('a name taken by another session by now: nothing closed, the page stays', (tester) async {
    final store = fakeStore(Scenario.typical);
    _sessions(store).closeResult = Closed.gone;
    await _askToClose(tester, store, r'$3');
    await tester.pump(const Duration(seconds: 5));
    await tester.tap(find.text('关闭'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.text('会话已经不在了，或者已经换成了别的会话，没有关'), findsOneWidget);
    expect(find.byType(ChatPage), findsOneWidget);
  });

  testWidgets('offline, the dialog cannot close', (tester) async {
    final store = fakeStore(Scenario.typical);
    await _askToClose(tester, store, r'$3');
    (store.connection as FakeConnection).value = fakeConnection(Scenario.reconnecting, fixedNow);
    await tester.pump(const Duration(seconds: 6));
    expect(find.text('没连上服务器'), findsOneWidget);
    expect(find.text('关闭'), findsNothing);
  });

  testWidgets('an agent that never showed: why it may be, and a way to close', (tester) async {
    final store = fakeStore(Scenario.typical);
    _put(store, _like(_session(store, r'$3'), launching: AgentKind.claude, stalled: true));
    await pumpApp(tester, store);
    await tester.tap(find.text(_session(store, r'$3').title).first);
    await settle(tester);
    expect(find.text('没看到 Claude Code 起来'), findsOneWidget);
    expect(find.textContaining('信任目录、登录'), findsOneWidget);
    await tester.tap(find.text('关闭会话…'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    expect(find.byType(CloseDialog), findsOneWidget);
  });

  testWidgets('pi shows its state when the conversation is unavailable', (tester) async {
    final store = fakeStore(Scenario.typical);
    final s = _session(store, r'$5'); // The fake transcript is unavailable.
    _put(store, _like(s, agent: AgentKind.pi, state: SessionState.running));
    await pumpApp(tester, store);
    await tester.tap(find.text(s.title).first);
    await settle(tester);
    expect(find.text('Pi 正在工作'), findsOneWidget);
    expect(find.textContaining('手机暂时读不到 Pi 的这次对话'), findsOneWidget);
    expect(find.byType(EditableText), findsNothing);
    _put(store, _like(s, agent: AgentKind.pi, state: SessionState.waiting));
    await settle(tester);
    expect(find.text('Pi 在等你处理'), findsOneWidget);
    // Without its extension pi says nothing: idle is then only the default.
    _put(store, _like(s, agent: AgentKind.pi, state: SessionState.idle, stateKnown: false));
    await settle(tester);
    expect(find.text('Pi 在这个会话里'), findsOneWidget);
    expect(find.text('Pi 这一轮做完了'), findsNothing);
  });

  testWidgets('no sessions: a way to Projects', (tester) async {
    await pumpApp(tester, fakeStore(Scenario.empty));
    expect(find.textContaining('在项目页里新建一个'), findsOneWidget);
    await tester.tap(find.text('去项目页'));
    await settle(tester);
    expect(find.text('atlas-api').hitTestable(), findsOneWidget);
  });

  for (final (name, theme, material) in looks) {
    testWidgets('lifecycle shots $name', (tester) async {
      PhoneStore store() => storeFor(Scenario.typical, theme, material);
      // The sheet.
      var s = store();
      await _openProjects(tester, s);
      await shot(tester, 'lifecycle/projects-$name');
      await _openSheet(tester);
      await shot(tester, 'lifecycle/new-sheet-$name');
      // Starting.
      await tester.tap(_inSheet('Claude Code'));
      await settle(tester);
      await shot(tester, 'lifecycle/starting-$name');
      // Never showed.
      _put(s, _like(_session(s, r'$100'), launching: AgentKind.claude, stalled: true));
      await settle(tester);
      await shot(tester, 'lifecycle/stalled-$name');
      // History.
      s = store();
      await _openProjects(tester, s);
      await tester.tap(find.text('历史（5）'));
      await settle(tester);
      await shot(tester, 'lifecycle/history-$name');
      // The menu, and the dialog counting, then ready.
      s = store();
      final two = _session(s, r'$2');
      _put(s, _like(two, agent: two.agent, state: SessionState.running, attached: true, spawned: true));
      await _fresh(tester, s);
      await tester.tap(find.text(two.title).first);
      await settle(tester);
      await tester.tap(find.bySemanticsLabel('会话菜单'));
      await settle(tester);
      await shot(tester, 'lifecycle/menu-$name');
      await tester.tap(find.text('关闭会话…'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 300));
      await shot(tester, 'lifecycle/close-counting-$name');
      await tester.pump(const Duration(seconds: 5));
      await shot(tester, 'lifecycle/close-ready-$name');
      // pi.
      s = store();
      final unavailable = _session(s, r'$5');
      _put(s, _like(unavailable, agent: AgentKind.pi, state: SessionState.running));
      await _fresh(tester, s);
      await tester.tap(find.text(unavailable.title).first);
      await settle(tester);
      await shot(tester, 'lifecycle/pi-$name');
      // Old helper; no sessions.
      s = store();
      _sessions(s).launchingState = Launching.oldHelper;
      await _openProjects(tester, s);
      await shot(tester, 'lifecycle/old-helper-$name');
      await _fresh(tester, storeFor(Scenario.empty, theme, material));
      await shot(tester, 'lifecycle/empty-$name');
    });
  }
}
