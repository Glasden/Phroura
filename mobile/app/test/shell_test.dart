import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/shell/strip.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/fake_servers.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';

import 'support/shots.dart';

void main() {
  testWidgets('the tabs switch, and the capsule opens settings', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    expect(find.text('消息'), findsWidgets);
    expect(find.text('dev-hk'), findsOneWidget);

    await tester.tap(find.text('动态').last);
    await settle(tester);
    expect(find.text('所有会话，按时间，最新的在上面'), findsOneWidget);
    expect(find.bySemanticsLabel('搜索'), findsOneWidget);

    await tester.tap(find.text('dev-hk'));
    await settle(tester);
    expect(find.text('设置'), findsOneWidget);
    await tester.tap(find.bySemanticsLabel('返回'));
    await settle(tester);
    expect(find.text('设置'), findsNothing);
  });

  testWidgets('a row opens its conversation', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    await tester.tap(find.text('整理 API 的错误码'));
    await settle(tester);
    expect(find.bySemanticsLabel('返回'), findsOneWidget);
  });

  testWidgets('the capsule says how the connection is', (tester) async {
    await pumpApp(tester, storeFor(Scenario.reconnecting, ThemeChoice.dark, GlassMaterial.solid));
    expect(find.text('dev-hk · 重连中'), findsOneWidget);
  });

  testWidgets('the capsule calls the server by the name the user gave it', (tester) async {
    final store = storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid);
    fakeLink(store).rename('香港开发机');
    await pumpApp(tester, store);
    expect(find.text('香港开发机'), findsOneWidget);
    expect(find.text('dev-hk'), findsNothing);
  });

  testWidgets('the first run has no navigation', (tester) async {
    await pumpApp(tester, storeFor(Scenario.firstRun, ThemeChoice.dark, GlassMaterial.solid));
    expect(find.text('连上你的服务器'), findsOneWidget);
    expect(find.text('动态'), findsNothing);
  });

  group('the strip (§4)', () {
    final now = fixedNow;

    test('shown only online, never on Activity; peeking out where you are not answering', () {
      final typical = typicalSessions(now);
      final quiet = [for (final s in typical) s.id == r'$1' ? quietOrders(s, now) : s];
      final idle = [
        for (final s in quiet)
          if (s.state != SessionState.running) s,
      ];
      expect(stripMode(online: true, tab: 0, sessions: typical), StripMode.working);
      expect(stripMode(online: true, tab: 1, sessions: typical), StripMode.hidden);
      expect(stripMode(online: true, tab: 2, sessions: typical), StripMode.peek);
      expect(stripMode(online: true, tab: 2, sessions: quiet), StripMode.working);
      expect(stripMode(online: true, tab: 0, sessions: idle), StripMode.hidden);
      expect(stripMode(online: false, tab: 0, sessions: typical), StripMode.hidden);
    });

    testWidgets('working: who and what, and a tap opens Activity', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
      expect(find.text('2 个在工作'), findsOneWidget);
      await tester.tap(find.text('2 个在工作'));
      await settle(tester);
      expect(find.text('所有会话，按时间，最新的在上面'), findsOneWidget);
      expect(find.text('2 个在工作'), findsNothing);
    });

    testWidgets('peeking out: "answer" ignores the finger for half a second', (tester) async {
      final store = storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid);
      await pumpApp(tester, store);
      await tester.tap(find.text('项目').last);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 250));
      expect(find.text('给 /orders 加分页 · 分页用哪种方式？'), findsOneWidget);
      await tester.tap(find.text('去回答'), warnIfMissed: false);
      await tester.pump(const Duration(milliseconds: 100));
      expect(find.byType(ChatPage), findsNothing);

      // Armed at half a second; the button fades in from the next frame.
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pump(const Duration(milliseconds: 200));
      await tester.tap(find.text('去回答'));
      await settle(tester);
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$1');
      expect((store.sessions as FakeSessions).seen, [r'$1']);
    });

    testWidgets('one pane that changes shape between working and peeking out, never faded (§12)', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
      final glass = find.descendant(of: find.byType(ActivityStrip), matching: find.byType(Glass));
      final faded = find.descendant(
        of: find.byType(ActivityStrip),
        matching: find.ancestor(
          of: glass,
          matching: find.byWidgetPredicate((w) => w is FadeTransition || w is Opacity),
        ),
      );
      double height() => tester.getSize(glass).height;
      double warmth() => tester.widget<Glass>(glass).warmth!;
      expect(height(), StripSize.working);
      expect(warmth(), 0);

      await tester.tap(find.text('项目').last);
      await tester.pump();
      var last = (height(), warmth());
      var between = false;
      for (var i = 0; i < 10; i++) {
        await tester.pump(const Duration(milliseconds: 32));
        expect(glass, findsOneWidget);
        expect(faded, findsNothing);
        final now = (height(), warmth());
        expect(now.$1, greaterThanOrEqualTo(last.$1));
        expect(now.$2, greaterThanOrEqualTo(last.$2));
        between |= now.$1 > StripSize.working && now.$1 < StripSize.peek && now.$2 > 0 && now.$2 < 1;
        last = now;
      }
      expect(between, isTrue, reason: 'it changes shape and color over frames, not at once');
      await settle(tester);
      expect(height(), StripSize.peek);
      expect(warmth(), 1);

      // On Activity it shrinks away into the bottom middle and is gone.
      final rest = tester.getRect(glass);
      await tester.tap(find.text('动态').last);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));
      final shrinking = tester.getRect(glass);
      expect(shrinking.width, lessThan(rest.width));
      expect(shrinking.bottom, closeTo(rest.bottom, .01));
      expect(shrinking.center.dx, closeTo(rest.center.dx, .01));
      expect(faded, findsNothing);
      await settle(tester);
      expect(glass, findsNothing);

      // Back on Messages it grows out again, lit as it will be from the start.
      await tester.tap(find.text('消息').last);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 32));
      expect(glass, findsOneWidget);
      expect(tester.getRect(glass).width, lessThan(rest.width));
      expect(warmth(), 0);
      await settle(tester);
      expect(tester.getRect(glass).width, rest.width);
      expect(find.text('2 个在工作'), findsOneWidget);
    });

    testWidgets('switching tabs faster than the strip changes leaves it right', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
      final glass = find.descendant(of: find.byType(ActivityStrip), matching: find.byType(Glass));
      for (final tab in ['动态', '项目', '消息', '项目', '动态', '消息', '项目']) {
        await tester.tap(find.text(tab).last);
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 60));
        expect(glass.evaluate().length, lessThanOrEqualTo(1));
      }
      await settle(tester);
      expect(tester.getSize(glass).height, StripSize.peek);
      expect(find.text('给 /orders 加分页 · 分页用哪种方式？'), findsOneWidget);
      expect(find.text('2 个在工作'), findsNothing);
      expect(find.bySemanticsLabel(RegExp('1 个在等你')), findsOneWidget);
    });

    testWidgets('the navigation marks Messages while someone waits, never with a number', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
      expect(find.bySemanticsLabel(RegExp('^消息, ')), findsOneWidget);
      await pumpApp(tester, storeFor(Scenario.quiet, ThemeChoice.dark, GlassMaterial.solid));
      expect(find.bySemanticsLabel(RegExp('^消息, ')), findsNothing);
    });
  });

  for (final (name, theme, material) in looks) {
    testWidgets('shell shot $name', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, theme, material));
      await shot(tester, 'shell-$name');
    });
    testWidgets('shell peek $name', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, theme, material));
      await tester.tap(find.text('项目').last);
      await settle(tester);
      await shot(tester, 'shell-peek-$name');
    });
  }
}
