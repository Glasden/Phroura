import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/composer.dart' show OthersWaitingCapsule;
import 'package:phroura/pages/messages/first_run.dart';
import 'package:phroura/pages/search/search_page.dart';
import 'package:phroura/pages/settings/keep_alive_page.dart';
import 'package:phroura/pages/settings/keys_page.dart';
import 'package:phroura/pages/settings/server_page.dart';
import 'package:phroura/pages/settings/settings_page.dart';
import 'package:phroura/state/connection.dart';
import 'package:phroura/state/fake/fake_two.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/ui/servers.dart';
import 'package:phroura_core/phroura_core.dart' show LinkFailure;

import 'support/shots.dart';

FakeTwo _two({Scenario first = Scenario.typical, Scenario second = Scenario.typical}) => FakeTwo(
  first: first,
  second: second,
  settings: AppSettings(theme: ThemeChoice.dark, material: GlassMaterial.solid),
);

void main() {
  group('two servers (DESIGN-mobile §16)', () {
    testWidgets('the capsule: a dot each; the one that most wants knowing by name', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store);
      expect(find.byType(ServerMark), findsNWidgets(2));
      expect(find.text('2 台服务器'), findsOneWidget);
      two.links[1].value = fakeSecondConnection(Scenario.authRejected, fixedNow);
      await settle(tester);
      expect(find.text('gpu-sg · 连不上'), findsOneWidget);
      two.links[0].value = fakeConnection(Scenario.reconnecting, fixedNow);
      await settle(tester);
      // Can't connect comes before reconnecting.
      expect(find.text('gpu-sg · 连不上'), findsOneWidget);
    });

    testWidgets('one list of both, waiting first; rows say their server', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store);
      expect(find.textContaining('gpu-sg · eval'), findsWidgets);
      expect(find.textContaining('dev-hk · atlas-api'), findsWidgets);
      expect(find.text('评测集补上中文样本'), findsOneWidget);
      expect(find.text('把训练脚本改成断点续训'), findsOneWidget);
      await shot(tester, 'servers/messages-dark-solid');
    });

    testWidgets('a server that cannot connect: a line with "view", its rows gone, the others go on', (tester) async {
      final two = _two(second: Scenario.authRejected);
      await pumpApp(tester, two.store);
      expect(find.textContaining('连不上 · 钥匙没被接受'), findsOneWidget);
      expect(find.text('把训练脚本改成断点续训'), findsNothing);
      expect(find.text('整理 API 的错误码'), findsOneWidget);
      await shot(tester, 'servers/messages-failed-dark-solid');
      // "View" opens its detail, the failure card under its card (§16.5).
      await tester.tap(find.text('查看'));
      await settle(tester);
      expect(find.byType(ServerPage), findsOneWidget);
      expect(find.text('服务器没接受这台手机的钥匙'), findsOneWidget);
      expect(find.text('连不上 · 钥匙没被接受'), findsOneWidget);
      // Retrying is the failure card's; the server's card offers "disconnect".
      expect(find.text('断开'), findsOneWidget);
      await shot(tester, 'servers/detail-failed-dark-solid');
      // Connected again, the detail stays without the failure card.
      two.links[1].value = fakeSecondConnection(Scenario.typical, fixedNow);
      await settle(tester);
      expect(find.byType(ServerPage), findsOneWidget);
      expect(find.text('服务器没接受这台手机的钥匙'), findsNothing);
      Navigator.of(tester.element(find.byType(ServerPage))).pop();
      await settle(tester);
      expect(find.text('把训练脚本改成断点续训'), findsOneWidget);
    });

    testWidgets('reconnecting keeps its rows under a line with "retry now"; disconnected says "connect"', (
      tester,
    ) async {
      final two = _two(second: Scenario.reconnecting);
      await pumpApp(tester, two.store);
      expect(find.text('现在重试'), findsOneWidget);
      expect(find.text('把训练脚本改成断点续训'), findsOneWidget);
      await shot(tester, 'servers/messages-reconnecting-dark-solid');
      two.links[1].value = ConnectionView(state: LinkState.stopped, server: 'gpu-sg', address: fakeSecondAddress);
      await settle(tester);
      expect(find.textContaining('gpu-sg · 已断开'), findsOneWidget);
      expect(find.text('连接'), findsOneWidget);
      expect(find.text('把训练脚本改成断点续训'), findsNothing);
    });

    testWidgets('both unable: a card each', (tester) async {
      final two = _two(first: Scenario.helperMissing, second: Scenario.authRejected);
      await pumpApp(tester, two.store);
      expect(find.text('先用桌面端连一次'), findsOneWidget);
      expect(find.text('服务器没接受这台手机的钥匙', skipOffstage: false), findsOneWidget);
      await shot(tester, 'servers/messages-both-failed-dark-solid');
    });

    testWidgets('projects: a section each, under its name, mark and address', (tester) async {
      final two = _two(second: Scenario.reconnecting);
      await pumpApp(tester, two.store);
      await tester.tap(find.text('项目').last);
      await settle(tester);
      expect(find.text('ubuntu@dev-hk.example:22'), findsOneWidget);
      await shot(tester, 'servers/projects-top-dark-solid');
      await tester.drag(find.byType(Scrollable).first, const Offset(0, -2400));
      await settle(tester);
      expect(find.text(fakeSecondAddress), findsOneWidget);
      expect(find.text('trainer'), findsOneWidget);
      await shot(tester, 'servers/projects-dark-solid');
    });

    testWidgets('settings: a row each into its detail, one more to add; the detail removes, asking first', (
      tester,
    ) async {
      final two = _two();
      two.links[1].value = fakeSecondConnection(Scenario.reconnecting, fixedNow);
      await pumpApp(tester, two.store, home: const SettingsPage());
      expect(find.byType(ServerRow), findsNWidgets(2));
      expect(find.byType(ServerCard), findsNothing);
      expect(find.text('移除这台服务器…'), findsNothing);
      expect(find.text('添加服务器'), findsOneWidget);
      // The fingerprints and helpers are in the details.
      expect(find.text('主机指纹'), findsNothing);
      await shot(tester, 'servers/settings-dark-solid');
      two.links[1].value = fakeSecondConnection(Scenario.typical, fixedNow);
      await settle(tester);

      await tester.tap(find.text('gpu-sg'));
      await settle(tester);
      expect(find.byType(ServerPage), findsOneWidget);
      expect(find.byType(ServerCard), findsOneWidget);
      expect(find.text(fakeSecondAddress), findsOneWidget);
      expect(find.text('过去 24 小时'), findsOneWidget);
      // Its own track: no screen-off line, which is the keep-alive page's.
      expect(find.textContaining('最长连续息屏'), findsNothing);
      await shot(tester, 'servers/detail-dark-solid');
      final scrollable = find.descendant(of: find.byType(ServerPage), matching: find.byType(Scrollable)).first;
      await tester.scrollUntilVisible(find.text('移除这台服务器…'), 200, scrollable: scrollable);
      await settle(tester);
      expect(find.text('忘掉这个指纹…'), findsOneWidget);
      expect(find.text('服务器上的 helper'), findsOneWidget);
      await shot(tester, 'servers/detail-end-dark-solid');
      await tester.tap(find.text('移除这台服务器…'));
      await settle(tester);
      expect(find.text('移除 gpu-sg？'), findsOneWidget);
      await tester.tap(find.text('移除').last);
      await settle(tester);
      expect(two.servers.removed, ['sg']);
      expect(find.byType(ServerPage), findsNothing);
      // One left: still a row into its detail (ADR-0105).
      expect(find.byType(ServerRow), findsOneWidget);
      expect(find.byType(ServerCard), findsNothing);
      expect(find.text('主机指纹'), findsNothing);
    });

    testWidgets('the other one removed: this detail stays, without "remove"', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store, home: const SettingsPage());
      await tester.tap(find.text('dev-hk'));
      await settle(tester);
      expect(find.byType(ServerPage), findsOneWidget);
      two.servers.remove('sg');
      await settle(tester);
      final scrollable = find.descendant(of: find.byType(ServerPage), matching: find.byType(Scrollable)).first;
      await tester.scrollUntilVisible(find.text('服务器上的 helper'), 200, scrollable: scrollable);
      expect(find.text('移除这台服务器…'), findsNothing);
      expect(find.byType(ServerPage), findsOneWidget);
    });

    testWidgets('a conversation says its server under its title', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store);
      await tester.tap(find.text('把训练脚本改成断点续训'));
      await settle(tester);
      expect(find.textContaining('把训练脚本改成断点续训 · gpu-sg · trainer'), findsOneWidget);
    });

    testWidgets('the search says which server it could not ask', (tester) async {
      final two = _two();
      two.second.contentError = const LinkFailure('stream closed');
      await pumpApp(tester, two.store);
      await tester.tap(find.bySemanticsLabel('搜索'));
      await settle(tester);
      await tester.enterText(find.byType(TextField), '分页');
      await tester.pump(const Duration(milliseconds: 350));
      await settle(tester);
      await tester.scrollUntilVisible(
        find.text('gpu-sg 没连上，没有搜它'),
        200,
        scrollable: find.descendant(of: find.byType(SearchPage), matching: find.byType(Scrollable)).first,
      );
      expect(find.text('gpu-sg 没连上，没有搜它'), findsOneWidget);
      await shot(tester, 'servers/search-dark-solid');
    });

    testWidgets('another server waits under the same tmux name: the capsule opens that one', (tester) async {
      SessionView s(String id, String name, String title, {bool waiting = false}) => SessionView(
        id: id,
        name: name,
        title: title,
        project: 'web',
        path: '/w',
        created: fixedNow.subtract(const Duration(hours: 1)),
        agent: AgentKind.claude,
        state: waiting ? SessionState.waiting : SessionState.idle,
        waitingSince: waiting ? fixedNow.subtract(const Duration(minutes: 3)) : null,
      );
      final two = FakeTwo(
        firstList: [s(r'$1', 'ph-web-1', '这台同名的'), s(r'$2', 'ph-api-1', '正在看的')],
        secondList: [s(r'$1', 'ph-web-1', '那台在等的', waiting: true)],
        settings: AppSettings(theme: ThemeChoice.dark, material: GlassMaterial.solid),
      );
      await pumpApp(tester, two.store);
      await tester.tap(find.text('正在看的'));
      await settle(tester);
      await tester.tap(find.byType(OthersWaitingCapsule));
      await settle(tester);
      expect(two.second.seen, contains(r'$1'));
      expect(two.first.seen, isNot(contains(r'$1')));
      expect(find.textContaining('那台在等的 · gpu-sg'), findsOneWidget);
    });

    testWidgets('nothing found, and a server not searched: the empty page says so', (tester) async {
      final two = _two();
      two.second.contentError = const LinkFailure('stream closed');
      await pumpApp(tester, two.store);
      await tester.tap(find.bySemanticsLabel('搜索'));
      await settle(tester);
      await tester.enterText(find.byType(TextField), 'zqxj');
      await tester.pump(const Duration(milliseconds: 350));
      await settle(tester);
      expect(find.text('gpu-sg 没连上，没有搜它'), findsOneWidget);
    });

    testWidgets('"add a server" left blank and gone back from: nothing half added stays', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store, home: const SettingsPage());
      await tester.tap(find.text('添加服务器'));
      await settle(tester);
      expect(two.servers.adding, isNotNull);
      Navigator.of(tester.element(find.byType(FirstRunPage))).pop();
      await settle(tester);
      expect(tester.takeException(), isNull);
      expect(two.servers.adding, isNull);
      expect(find.text('添加服务器'), findsOneWidget);
    });

    testWidgets('the only server back to being set up under its keys page: settings stands', (tester) async {
      final two = _two();
      two.servers.remove('sg');
      await pumpApp(tester, two.store, home: const SettingsPage());
      unawaited(openKeys(tester.element(find.byType(SettingsPage))));
      await settle(tester);
      two.servers.backToSettingUp();
      await settle(tester);
      expect(tester.takeException(), isNull);
      Navigator.of(tester.element(find.byType(KeysPage))).pop();
      await settle(tester);
      expect(tester.takeException(), isNull);
      expect(find.byType(ServerRow), findsOneWidget);
    });

    testWidgets('keep-alive: a track each under its name; the screen-off line once', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store, home: const KeepAlivePage());
      expect(find.text('dev-hk'), findsOneWidget);
      expect(find.text('gpu-sg'), findsOneWidget);
      expect(find.textContaining('最长连续息屏'), findsOneWidget);
      await shot(tester, 'servers/keep-alive-dark-solid');
    });

    testWidgets('keys: the one key alone; the fingerprints are in the details', (tester) async {
      final two = _two();
      await pumpApp(tester, two.store, home: const KeysPage());
      expect(find.text('这台手机的钥匙'), findsWidgets);
      expect(find.byType(HostKeyCard, skipOffstage: false), findsNothing);
      expect(find.text('忘掉这个指纹…', skipOffstage: false), findsNothing);
      await shot(tester, 'servers/keys-dark-solid');
    });
  });
}
