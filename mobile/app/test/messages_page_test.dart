import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_page.dart';
import 'package:phroura/pages/messages/session_bits.dart';
import 'package:phroura/pages/messages/waiting_card.dart';
import 'package:phroura/state/connection.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_servers.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/prompt.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';

import 'support/shots.dart';

PhoneStore _store(Scenario s, {ThemeChoice theme = ThemeChoice.dark, GlassMaterial m = GlassMaterial.solid}) =>
    storeFor(s, theme, m);

FakeSessions _sessions(PhoneStore s) => s.sessions as FakeSessions;
FakeConnection _link(PhoneStore s) => fakeLink(s);

/// The titles on screen, top to bottom.
List<String> _order(WidgetTester tester, List<String> titles) {
  final found = [
    for (final t in titles)
      if (find.text(t).evaluate().isNotEmpty) (t, tester.getTopLeft(find.text(t).first).dy),
  ]..sort((a, b) => a.$2.compareTo(b.$2));
  return [for (final f in found) f.$1];
}

void main() {
  group('order (§3.1)', () {
    test('who waits first by when they began, then by last event, then the eventless by creation', () {
      final now = fixedNow;
      final order = messagesOrder(manySessions(now)).map((s) => s.title).toList();
      expect(order.take(3), ['清理过期的 feature flag', '给 orders 表加索引', '给 /orders 加分页']);
      expect(order.skip(3).take(3), ['搜索页加上按标签过滤，再用 staging 的数据验一遍', '整理 API 的错误码', '给种子数据补上 tags 字段']);
      expect(order.last, 'ph-atlas-2');
    });

    test('a dialog opened in the terminal is not pinned (§6.6)', () {
      final now = fixedNow;
      final dialog = SessionView(
        id: 'd',
        name: 'd',
        title: 'dialog',
        project: 'p',
        path: '/p',
        created: now,
        state: SessionState.dialog,
        lastEventAt: now.subtract(const Duration(days: 3)),
      );
      final order = messagesOrder([...typicalSessions(now), dialog]);
      expect(order.first.title, '给 /orders 加分页');
      expect(order.indexOf(dialog), order.length - 2);
    });
  });

  group('text', () {
    test('a box on a card: its rows without blanks, rules or edges', () {
      const p = PromptView(
        kind: WaitKind.permission,
        question: 'Do you want to proceed?',
        frame: ['╭──────╮', ' Bash command', '', '   npm test', ' ──────', '▔▔▔▔▔▔▔▔'],
      );
      expect(boxLines(p).map(lineText), [' Bash command', '   npm test']);
    });

    testWidgets('untrusted text on a row goes through TextSafe', (tester) async {
      final store = _store(Scenario.typical);
      final s = typicalSessions(fixedNow)[2];
      _sessions(store).sessions = [
        SessionView(
          id: s.id,
          name: s.name,
          title: String.fromCharCodes([0x61, 0x202E, 0x62, 0x07, 0x0A, 0x63]),
          project: s.project,
          path: s.path,
          created: s.created,
          agent: s.agent,
          state: s.state,
          lastEventAt: s.lastEventAt,
          preview: s.preview,
        ),
      ];
      await pumpApp(tester, store);
      expect(find.text('ab c'), findsOneWidget);
    });

    test('a path under the home reads from ~', () {
      expect(homePath('/home/u/atlas/web', '/home/u'), '~/atlas/web');
      expect(homePath('/srv/x', '/home/u'), '/srv/x');
    });
  });

  group('interaction', () {
    testWidgets('the card opens the conversation; an option opens it with that option chosen', (tester) async {
      final store = _store(Scenario.typical);
      await pumpApp(tester, store);
      expect(find.textContaining('1 个在等你'), findsOneWidget);

      await tester.tap(find.text('偏移量'));
      await settle(tester);
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).preselect, 1);
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$1');
      expect(_sessions(store).seen, [r'$1']);
      await tester.tap(find.bySemanticsLabel('返回'));
      await settle(tester);

      await tester.tap(find.text('分页用哪种方式？'));
      await settle(tester);
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).preselect, isNull);
    });

    testWidgets('a row opens its conversation and clears its unread mark', (tester) async {
      final store = _store(Scenario.typical);
      await pumpApp(tester, store);
      expect(find.bySemanticsLabel(RegExp('有新回复')), findsOneWidget);
      await tester.tap(find.text('整理 API 的错误码'));
      await settle(tester);
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$3');
      expect(_sessions(store).seen, [r'$3']);
    });

    testWidgets('several waiting: the earliest unfolds, a folded one unfolds in its place (§3.5)', (tester) async {
      await pumpApp(tester, _store(Scenario.many));
      expect(find.textContaining('3 个在等你'), findsOneWidget);
      // The earliest is open with its options; the others are one line.
      expect(find.text('只删没人引用的'), findsOneWidget);
      expect(find.text('允许，这个会话不再问'), findsNothing);
      expect(find.text('9 分'), findsNothing);
      expect(find.text('5 分'), findsOneWidget);

      await tester.tap(find.text('给 orders 表加索引'));
      await settle(tester);
      expect(find.text('只删没人引用的'), findsNothing);
      expect(find.text('9 分'), findsOneWidget);
      // Its options fit in one row only partly: the rest fold into "n more".
      expect(find.text('允许'), findsOneWidget);
    });

    testWidgets('options that do not fit fold into "n more", which opens the conversation (§3.3)', (tester) async {
      await pumpApp(tester, _store(Scenario.cards));
      expect(find.textContaining('2 个在等你'), findsOneWidget);
      // The plan waited first: it is open, with its start from the transcript.
      expect(find.text('订单导出 CSV'), findsOneWidget);
      await tester.tap(find.text('给 /orders 加分页'));
      await settle(tester);
      expect(find.text('Yes'), findsOneWidget);
      expect(find.text('其余 3 项'), findsOneWidget);
      // In the panel's block; the box's edge and blank row are left out.
      expect(find.textContaining('Bash command', findRichText: true), findsOneWidget);
      expect(find.textContaining('───', findRichText: true), findsNothing);

      await tester.tap(find.text('其余 3 项'));
      await settle(tester);
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).sessionId, r'$1');
      expect(tester.widget<ChatPage>(find.byType(ChatPage)).preselect, isNull);
    });

    testWidgets('the list does not reorder under the finger (§3.1)', (tester) async {
      final store = _store(Scenario.typical);
      await pumpApp(tester, store);
      const titles = ['整理 API 的错误码', '升级 Terraform provider', 'README 的部署一节改成用 compose'];
      expect(_order(tester, titles), titles);

      // The README session ends a turn while the list is held.
      final gesture = await tester.startGesture(tester.getCenter(find.text('给 CLI 加 --json 输出')));
      await tester.pump();
      final now = fixedNow;
      _sessions(store).sessions = [
        for (final s in typicalSessions(now))
          if (s.id == r'$6')
            SessionView(
              id: s.id,
              name: s.name,
              title: s.title,
              project: s.project,
              path: s.path,
              created: s.created,
              agent: s.agent,
              state: SessionState.idle,
              lastEventAt: now,
              preview: '又改了一处',
              unread: true,
            )
          else
            s,
      ];
      await settle(tester);
      expect(_order(tester, titles), titles);

      await gesture.cancel();
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));
      // Moving, not there yet: it slides (§12).
      final mid = tester.getTopLeft(find.text('README 的部署一节改成用 compose')).dy;
      await settle(tester);
      final end = tester.getTopLeft(find.text('README 的部署一节改成用 compose')).dy;
      expect(_order(tester, titles), [titles[2], titles[0], titles[1]]);
      expect(mid, greaterThan(end));
    });

    testWidgets('reconnecting keeps the list still and offers to retry now', (tester) async {
      final store = _store(Scenario.reconnecting);
      await pumpApp(tester, store);
      expect(find.text('连接断了，正在重连'), findsOneWidget);
      expect(find.textContaining('第 3 次 · 8 秒后再试 · 下面是 14:19 断开前的样子'), findsOneWidget);
      // No card while it can not be answered; nothing turns.
      expect(find.text('游标（推荐）'), findsNothing);
      expect(find.text('atlas-api · 断开前在等你回答：分页用哪种方式？'), findsOneWidget);
      expect(find.text('atlas-web · 断开前在工作'), findsOneWidget);
      expect(find.bySemanticsLabel('正在工作'), findsNothing);
      await tester.tap(find.text('现在重试'));
      expect(_link(store).retries, 1);
    });

    testWidgets('stopped by the user: "connect" connects, retrying would not', (tester) async {
      final store = _store(Scenario.typical);
      await pumpApp(tester, store);
      _link(store).disconnect();
      await settle(tester);
      await tester.tap(find.text('连接').first);
      expect(_link(store).connects, 1);
      expect(_link(store).retries, 0);
    });

    testWidgets('a rejected key: copy the line, retry by hand', (tester) async {
      final store = _store(Scenario.authRejected);
      String? copied;
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
        if (call.method == 'Clipboard.setData') copied = (call.arguments as Map)['text'] as String;
        return null;
      });
      addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));
      await pumpApp(tester, store);
      expect(find.text('服务器没接受这台手机的钥匙'), findsOneWidget);
      await tester.tap(find.text('复制公钥'));
      await tester.pump();
      expect(copied, startsWith('restrict ssh-ed25519 '));
      expect(find.text('已复制'), findsOneWidget);
      await tester.pump(const Duration(seconds: 3));
      expect(find.text('复制公钥'), findsOneWidget);
      await tester.tap(find.text('重试'));
      expect(_link(store).retries, 1);
    });

    testWidgets('a changed host key is trusted only after asking again', (tester) async {
      final store = _store(Scenario.hostKeyChanged);
      await pumpApp(tester, store);
      await tester.tap(find.text('信任新指纹…'));
      await settle(tester);
      expect(find.text('信任新指纹？'), findsOneWidget);
      await tester.tap(find.text('取消'));
      await settle(tester);
      expect(_link(store).value.trustedHostKey, isNot(_link(store).value.seenHostKey));

      await tester.tap(find.text('信任新指纹…'));
      await settle(tester);
      await tester.tap(find.text('信任'));
      await settle(tester);
      expect(_link(store).value.trustedHostKey, _link(store).value.seenHostKey);

      await tester.tap(find.text('断开'));
      expect(_link(store).disconnects, 1);
    });

    testWidgets('first run: the fingerprint is checked before connecting (§3.5)', (tester) async {
      final store = _store(Scenario.firstRun);
      await pumpApp(tester, store);
      expect(find.text('消息'), findsNothing);
      expect(find.text('填好服务器、点“尝试连接”之后在这里核对'), findsOneWidget);
      // Nothing to try before the server is filled in.
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(_link(store).servers, 0);

      // Typing and moving on tries nothing: that is the button's.
      final fields = find.byType(TextField);
      await tester.enterText(fields.at(0), '203.0.113.10');
      await tester.enterText(fields.at(2), 'ubuntu');
      await tester.testTextInput.receiveAction(TextInputAction.next);
      await settle(tester);
      expect(_link(store).servers, 0);
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(_link(store).servers, 1);
      expect(_link(store).value.host, '203.0.113.10');
      expect(find.textContaining(fakeHostKey), findsOneWidget);
      expect(find.text('核对指纹之后才能连接'), findsOneWidget);

      // Step 3 has come up above the bar by itself.
      await tester.tap(find.text('一样，信任它'));
      await settle(tester);
      expect(find.text('已信任。以后这台服务器的指纹变了，会拒绝连接并告诉你。'), findsOneWidget);
      await tester.tap(find.text('撤回'));
      await settle(tester);
      expect(find.text('核对指纹之后才能连接'), findsOneWidget);
      await tester.drag(find.byType(Scrollable).first, const Offset(0, -400));
      await settle(tester);
      await tester.tap(find.text('一样，信任它'));
      await settle(tester);
      await tester.tap(find.text('连接'));
      await settle(tester);
      expect(_link(store).connects, 1);
      // Connecting: the tabs, with the placeholder.
      expect(find.text('正在连接 …'), findsOneWidget);
    });

    testWidgets('first run: a server set before the app closed, never read, is tried again by the button', (
      tester,
    ) async {
      final store = _store(Scenario.firstRun);
      _link(store).value = const ConnectionView(
        state: LinkState.firstRun,
        host: '203.0.113.10',
        user: 'ubuntu',
        publicKeyLine: 'restrict ssh-ed25519 AAAA phroura-phone',
      );
      await pumpApp(tester, store);
      expect(find.text('填好服务器、点“尝试连接”之后在这里核对'), findsOneWidget);
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(_link(store).servers, 1);
      expect(find.textContaining(fakeHostKey), findsOneWidget);
    });

    testWidgets('first run: a name of its own, shown in the capsule instead of the address', (tester) async {
      final store = _store(Scenario.firstRun);
      await pumpApp(tester, store);
      final fields = find.byType(TextField);
      await tester.enterText(fields.at(0), '203.0.113.10');
      await tester.pump();
      // Left empty, it is called by the address: the hint says so.
      expect(find.text('不填就显示 203.0.113.10'), findsOneWidget);
      await tester.enterText(fields.at(2), 'ubuntu');
      await tester.enterText(fields.at(3), '  香港开发机 ');
      // The keyboard's "done" on the last field tries too.
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await settle(tester);
      expect(_link(store).servers, 1);
      expect(_link(store).value.server, '香港开发机');
      await tester.tap(find.text('一样，信任它'));
      await settle(tester);
      await tester.tap(find.text('连接'));
      await settle(tester);
      expect(find.text('香港开发机 · 连接中'), findsOneWidget);
    });

    testWidgets('first run: a server that can\'t be reached is said so, and the button tries again', (tester) async {
      final store = _store(Scenario.firstRun);
      await pumpApp(tester, store);
      _link(store).reads = HostKeyRead.failed;
      final fields = find.byType(TextField);
      await tester.enterText(fields.at(0), '203.0.113.10');
      await tester.enterText(fields.at(2), 'ubuntu');
      await tester.pump();
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(find.text('连不上 203.0.113.10:22，读不到它的指纹。核对主机和端口，再点“尝试连接”。'), findsOneWidget);
      _link(store).reads = HostKeyRead.idle;
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(_link(store).servers, 2);
      expect(find.textContaining(fakeHostKey), findsOneWidget);

      // While it reads, the button waits; done, it is the next step again.
      _link(store).reads = HostKeyRead.reading;
      await tester.enterText(fields.at(0), '203.0.113.12');
      await tester.pump();
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(find.text('正在读取指纹…'), findsOneWidget);
      expect(find.text('正在连接…'), findsOneWidget);
      await tester.tap(find.text('正在连接…'));
      await settle(tester);
      expect(_link(store).servers, 3);
      _link(store).reads = HostKeyRead.idle;
      await tester.enterText(fields.at(0), '203.0.113.10');
      await tester.pump();
      await tester.tap(find.text('尝试连接'));
      await settle(tester);

      // Typed again: what step 3 showed is another server's.
      await tester.enterText(fields.at(0), '203.0.113.11');
      await settle(tester);
      expect(find.textContaining(fakeHostKey), findsNothing);
      expect(find.text('尝试连接'), findsOneWidget);
    });

    testWidgets('the waiting count says who waits, works and failed (§3.4)', (tester) async {
      await pumpApp(tester, _store(Scenario.quiet));
      expect(find.text('没有会话在等你 · 3 个在工作 · 1 个出错'), findsOneWidget);
    });
  });

  group('shots', () {
    final states = {
      'typical': Scenario.typical,
      'quiet': Scenario.quiet,
      'many': Scenario.many,
      'cards': Scenario.cards,
      'empty': Scenario.empty,
      'connecting': Scenario.connecting,
      'reconnecting': Scenario.reconnecting,
      'auth': Scenario.authRejected,
      'hostkey': Scenario.hostKeyChanged,
      'helper': Scenario.helperMissing,
    };
    for (final (look, theme, material) in looks) {
      for (final MapEntry(key: name, value: s) in states.entries) {
        testWidgets('messages $name $look', (tester) async {
          await pumpApp(tester, storeFor(s, theme, material));
          await shot(tester, 'messages-$name-$look');
        });
      }
      testWidgets('messages cards-permission $look', (tester) async {
        await pumpApp(tester, storeFor(Scenario.cards, theme, material));
        await tester.tap(find.text('给 /orders 加分页'));
        await settle(tester);
        await shot(tester, 'messages-cards-permission-$look');
      });
      testWidgets('messages first-run $look', (tester) async {
        final store = storeFor(Scenario.firstRun, theme, material);
        await pumpApp(tester, store);
        await shot(tester, 'messages-first-run-empty-$look');
        final page = find.byType(EditableText);
        for (final (i, text) in [(0, '203.0.113.10'), (2, 'ubuntu')]) {
          tester.widget<EditableText>(page.at(i)).controller.text = text;
        }
        await tester.tap(find.text('复制公钥'));
        await tester.pump(const Duration(seconds: 3));
        await settle(tester);
        await shot(tester, 'messages-first-run-filled-$look');
        await tester.tap(find.text('尝试连接'));
        await settle(tester);
        await shot(tester, 'messages-first-run-$look');
        await tester.tap(find.text('一样，信任它'));
        await settle(tester);
        await shot(tester, 'messages-first-run-trusted-$look');
      });
      testWidgets('messages first-run unreachable $look', (tester) async {
        final store = storeFor(Scenario.firstRun, theme, material);
        await pumpApp(tester, store);
        _link(store).reads = HostKeyRead.failed;
        final page = find.byType(EditableText);
        for (final (i, text) in [(0, '203.0.113.10'), (2, 'ubuntu'), (3, '香港开发机')]) {
          tester.widget<EditableText>(page.at(i)).controller.text = text;
        }
        await tester.pump();
        await tester.tap(find.text('尝试连接'));
        await settle(tester);
        await shot(tester, 'messages-first-run-unreachable-$look');
      });
    }
    testWidgets('messages typical large text', (tester) async {
      await pumpApp(tester, storeFor(Scenario.cards, ThemeChoice.dark, GlassMaterial.solid), textScale: 1.6);
      await shot(tester, 'messages-cards-text160-dark-solid');
    });
    testWidgets('messages typical english', (tester) async {
      await pumpApp(
        tester,
        storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid),
        locale: const Locale('en'),
      );
      await shot(tester, 'messages-typical-en-dark-solid');
    });
  });
}
