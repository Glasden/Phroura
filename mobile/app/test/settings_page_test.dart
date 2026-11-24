import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/settings/appearance_page.dart';
import 'package:phroura/pages/settings/keep_alive_page.dart';
import 'package:phroura/pages/settings/keys_page.dart';
import 'package:phroura/pages/settings/parts.dart';
import 'package:phroura/pages/settings/server_page.dart';
import 'package:phroura/pages/settings/settings_page.dart';
import 'package:phroura/state/connection.dart';
import 'package:phroura/state/device.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_servers.dart';
import 'package:phroura/state/fake/fake_device.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/ui/switch.dart';

import 'support/shots.dart';

const _key = 'restrict ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIK7tQm2v9Rk4wHcY0pLx3sJdN8fUq6aZbE1rG5yTn0Wc phroura-ace6';

/// The typical store with a connection that has everything settings shows:
/// the phone's key and the fingerprint trusted on the first run (canvas G1,
/// G2).
PhoneStore _store({
  ThemeChoice theme = ThemeChoice.dark,
  GlassMaterial material = GlassMaterial.solid,
  LinkState state = LinkState.online,
}) {
  final base = fakeStore(
    Scenario.typical,
    settings: AppSettings(theme: theme, material: material),
  );
  return PhoneStore(
    servers: FakeServers.one(
      FakeConnection(
        ConnectionView(
          state: state,
          server: 'dev-hk',
          address: 'ubuntu@dev-hk.example:22',
          onlineSince: state == LinkState.online
              ? fixedNow.subtract(const Duration(hours: 2, minutes: 14, seconds: 8))
              : null,
          downSince: state == LinkState.online ? null : fixedNow.subtract(const Duration(minutes: 4)),
          publicKeyLine: _key,
          trustedHostKey: fakeHostKey,
          seenHostKey: fakeHostKey,
        ),
      ),
      base.sessions,
    ),
    sessions: base.sessions,
    chats: base.chats,
    prompts: base.prompts,
    settings: base.settings,
    device: base.device,
    now: base.now,
  );
}

FakeConnection _link(PhoneStore s) => fakeLink(s);
FakeDevice _device(PhoneStore s) => s.device as FakeDevice;

Finder _button(String label) => find.widgetWithText(SettingsButton, label);

/// Opens the only server's detail from the home page (§16.5, ADR-0105).
Future<void> _openServer(WidgetTester tester) async {
  await tester.tap(find.byType(ServerRow));
  await settle(tester);
  expect(find.byType(ServerPage), findsOneWidget);
}

/// Scrolls the page's list until [finder] shows.
Future<void> _reach(WidgetTester tester, Finder finder) async {
  await tester.scrollUntilVisible(finder, 200, scrollable: find.byType(Scrollable).first);
  await settle(tester);
}

/// The switch on the row titled [title].
Finder _switchOf(String title) => find.descendant(
  of: find.ancestor(of: find.text(title), matching: find.byType(SwitchRow)),
  matching: find.byType(PhSwitch),
);

Future<void> _toEnd(WidgetTester tester) async {
  await tester.drag(find.byType(Scrollable).first, const Offset(0, -3000));
  await settle(tester);
}

void main() {
  group('home (§14.1)', () {
    testWidgets('the switches change AppSettings', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      final s = store.settings;
      expect(find.text('设置'), findsOneWidget);
      expect(find.text('ED25519 · SHA256:4kPqZ…9wLm'), findsOneWidget);
      // The server is a row however many there are; its fingerprint, helper
      // and spawn settings are in its detail (ADR-0105).
      expect(find.byType(ServerRow), findsOneWidget);
      expect(find.byType(ServerCard), findsNothing);
      expect(find.text('主机指纹'), findsNothing);
      expect(find.text('由手机接派活'), findsNothing);

      await _reach(tester, find.text('子代理一轮结束时'));
      await tester.tap(find.text('在等你时'));
      await settle(tester);
      expect(s.notifyWaiting, isFalse);
      await tester.tap(_switchOf('一轮结束时'));
      await settle(tester);
      expect(s.notifyTurnEnded, isFalse);
      expect(s.notifySubagents, isFalse);
      await tester.tap(find.text('子代理一轮结束时'));
      await settle(tester);
      expect(s.notifySubagents, isTrue);

      await _reach(tester, find.text('显示读到的图片'));
      await tester.tap(find.text('完整显示卡片'));
      await settle(tester);
      expect(s.fullCards, isTrue);
      await tester.tap(find.text('显示读到的图片'));
      await settle(tester);
      expect(s.showImages, isFalse);
      // Toggled back from the switch itself.
      await tester.tap(find.byType(PhSwitch).last);
      await settle(tester);
      expect(s.showImages, isTrue);
    });

    testWidgets('a switch tells a screen reader it is a toggle', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      final handle = tester.ensureSemantics();
      expect(
        tester.getSemantics(_switchOf('在等你时')),
        matchesSemantics(
          label: '在等你时\nagent 停下来问你、要你批准',
          hasToggledState: true,
          isToggled: true,
          hasEnabledState: true,
          isEnabled: true,
          isFocusable: true,
          hasTapAction: true,
          hasFocusAction: true,
        ),
      );
      handle.dispose();
    });

    testWidgets('disconnect and connect call the source (§14.3)', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      await _openServer(tester);
      expect(find.text('已连接 · 2:14:08'), findsOneWidget);
      await tester.tap(_button('断开'));
      await settle(tester);
      expect(_link(store).disconnects, 1);
      expect(find.text('已断开 · 不会自己重连，也收不到通知'), findsOneWidget);
      expect(_button('断开'), findsNothing);
      await tester.tap(_button('连接'));
      await settle(tester);
      expect(_link(store).connects, 1);
      expect(find.text('正在连接…'), findsOneWidget);
      expect(_button('断开'), findsOneWidget);
    });

    testWidgets('the row of §14.5 says what wants the user, without kiln red', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      expect(find.text('有 1 项要你去系统设置里确认'), findsOneWidget);
      store.device.confirm(SystemSwitch.background, true);
      await settle(tester);
      expect(find.text('系统开关都放行了'), findsOneWidget);
    });

    testWidgets('it checks the switches when it opens', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      expect(_device(store).refreshes, 1);
    });

    testWidgets('changing the server: the first run\'s form, the fingerprint checked again (§14.3)', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      await _openServer(tester);
      await tester.tap(_button('修改服务器…'));
      await settle(tester);
      expect(find.text('修改服务器'), findsOneWidget);
      // Nothing changed: the form just closes.
      expect(find.text('完成'), findsOneWidget);
      expect(find.text('撤回'), findsNothing);

      final fields = find.byType(TextField);
      await tester.enterText(fields.at(0), '203.0.113.24');
      await tester.pump();
      // Typed, not yet tried: the server it is connected to is left alone.
      expect(_link(store).value.host, 'dev-hk.example');
      expect(find.text('尝试连接'), findsOneWidget);
      await tester.tap(find.text('尝试连接'));
      await settle(tester);
      expect(_link(store).value.host, '203.0.113.24');
      expect(find.text('核对指纹之后才能连接'), findsOneWidget);
      await tester.drag(find.byType(Scrollable).first, const Offset(0, -400));
      await settle(tester);
      await tester.tap(find.text('一样，信任它'));
      await settle(tester);
      await tester.tap(find.text('连接'));
      await settle(tester);
      expect(_link(store).connects, 1);
      expect(find.byType(ServerPage), findsOneWidget);
    });
  });

  testWidgets('naming the server: the same form, and nothing reconnects (§14.3)', (tester) async {
    final store = _store();
    await pumpApp(tester, store, home: const SettingsPage());
    await _openServer(tester);
    await tester.tap(_button('修改服务器…'));
    await settle(tester);
    await tester.enterText(find.byType(TextField).at(3), '香港开发机');
    await tester.pump();
    await tester.tap(find.text('完成'));
    await settle(tester);
    expect(find.byType(ServerPage), findsOneWidget);
    expect(_link(store).value.server, '香港开发机');
    expect(find.text('香港开发机'), findsWidgets);
    expect(find.text('ubuntu@dev-hk.example:22'), findsOneWidget);
    expect((_link(store).servers, _link(store).connects, _link(store).disconnects), (0, 0, 0));

    // Back without "done": the name typed is not kept.
    await tester.tap(_button('修改服务器…'));
    await settle(tester);
    await tester.enterText(find.byType(TextField).at(3), '别的名字');
    await tester.tap(find.bySemanticsLabel('返回'));
    await settle(tester);
    expect(_link(store).value.server, '香港开发机');
  });

  group('key and fingerprint (§14.4)', () {
    testWidgets('a new key and forgetting the fingerprint ask once more', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      await tester.tap(find.text('这台手机的钥匙'));
      await settle(tester);
      // The key's page alone (ADR-0105): its title names it.
      expect(find.byType(KeysPage), findsOneWidget);
      expect(find.byType(HostKeyCard), findsNothing);

      await tester.tap(_button('复制这一行'));
      await tester.pump();
      expect(find.text('已复制'), findsOneWidget);
      await tester.pump(const Duration(seconds: 3));

      await tester.tap(_button('换一把新钥匙…'));
      await settle(tester);
      expect(find.text('换一把新钥匙？'), findsOneWidget);
      await tester.tap(find.text('取消'));
      await settle(tester);
      expect(_link(store).newKeys, 0);
      await tester.tap(_button('换一把新钥匙…'));
      await settle(tester);
      await tester.tap(find.text('换新钥匙'));
      await settle(tester);
      expect(_link(store).newKeys, 1);
      expect(find.textContaining('phroura-phone-2', findRichText: true), findsWidgets);

      // The fingerprint is in the server's detail.
      await tester.tap(find.bySemanticsLabel('返回'));
      await settle(tester);
      await _openServer(tester);
      await tester.scrollUntilVisible(
        _button('忘掉这个指纹…'),
        200,
        scrollable: find.descendant(of: find.byType(ServerPage), matching: find.byType(Scrollable)).first,
      );
      await settle(tester);
      await tester.tap(_button('忘掉这个指纹…'));
      await settle(tester);
      expect(find.text('忘掉 dev-hk 的指纹？'), findsOneWidget);
      await tester.tap(find.text('取消'));
      await settle(tester);
      expect(_link(store).value.trustedHostKey, fakeHostKey);
      await tester.tap(_button('忘掉这个指纹…'));
      await settle(tester);
      await tester.tap(find.text('忘掉'));
      await settle(tester);
      expect(_link(store).value.trustedHostKey, isNull);
      expect(find.text('还没有信任的指纹。下次连接时核对。'), findsOneWidget);
      expect(_button('忘掉这个指纹…'), findsNothing);
    });
  });

  group('staying connected when locked (§14.5)', () {
    testWidgets('it checks again when it shows and when the app comes back', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const KeepAlivePage());
      expect(_device(store).refreshes, 1);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
      await settle(tester);
      expect(_device(store).refreshes, 2);
    });

    testWidgets('opened from the home row, it checks again', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const SettingsPage());
      final before = _device(store).refreshes;
      await _reach(tester, find.text('锁屏后保持连接'));
      await tester.tap(find.text('锁屏后保持连接'));
      await settle(tester);
      expect(_device(store).refreshes, before + 1);
    });

    testWidgets('a switch the system does not tell: confirmed, and taken back', (tester) async {
      final store = _store();
      await pumpApp(tester, store, home: const KeepAlivePage());
      expect(find.text('断开 2 次，最长 48 秒，都自己连回来了。'), findsOneWidget);
      expect(find.text('最长连续息屏 3 小时 12 分'), findsOneWidget);
      expect(find.text('要你确认'), findsOneWidget);

      await tester.tap(_button('去系统设置'));
      expect(_device(store).opened, ['background']);
      await tester.tap(_button('已经打开了'));
      await settle(tester);
      expect(store.device.value.switches[2].state, SwitchState.confirmed);
      expect(find.text('你确认过'), findsOneWidget);
      expect(_button('去系统设置'), findsNothing);
      await tester.tap(_button('撤回'));
      await settle(tester);
      expect(store.device.value.switches[2].state, SwitchState.unknown);
      expect(find.text('要你确认'), findsOneWidget);

      await _reach(tester, _button('通知渠道设置'));
      await tester.tap(_button('通知渠道设置'));
      expect(_device(store).opened, ['background', 'channel']);
    });
  });

  group('appearance (§14.6)', () {
    testWidgets('theme and material apply at once', (tester) async {
      final store = _store(material: GlassMaterial.glass);
      await pumpApp(tester, store, home: const SettingsPage());
      await _reach(tester, find.text('外观'));
      expect(find.text('深色 · 流体玻璃'), findsOneWidget);
      await tester.tap(find.text('外观'));
      await settle(tester);
      await tester.tap(find.text('浅色'));
      await settle(tester);
      expect(store.settings.theme, ThemeChoice.light);
      await tester.tap(find.text('跟随系统'));
      await settle(tester);
      expect(store.settings.theme, ThemeChoice.system);
      await tester.tap(find.text('不透明'));
      await settle(tester);
      expect(store.settings.material, GlassMaterial.solid);

      await _reach(tester, find.text('动画'));
      await tester.tap(_button('系统设置').first);
      await tester.tap(_button('系统设置').last);
      expect(_device(store).opened, ['textSize', 'animations']);
    });
  });

  group('shots', () {
    for (final (look, theme, material) in looks) {
      testWidgets('settings home $look', (tester) async {
        await pumpApp(
          tester,
          _store(theme: theme, material: material),
          home: const SettingsPage(),
        );
        await shot(tester, 'settings-home-$look');
        await _toEnd(tester);
        await shot(tester, 'settings-home-end-$look');
      });
      testWidgets('settings home stopped $look', (tester) async {
        await pumpApp(
          tester,
          _store(theme: theme, material: material, state: LinkState.stopped),
          home: const SettingsPage(),
        );
        await shot(tester, 'settings-home-stopped-$look');
      });
      testWidgets('settings keys $look', (tester) async {
        await pumpApp(
          tester,
          _store(theme: theme, material: material),
          home: const KeysPage(),
        );
        await shot(tester, 'settings-keys-$look');
        await _toEnd(tester);
        await shot(tester, 'settings-keys-end-$look');
      });
      testWidgets('settings keep-alive $look', (tester) async {
        final store = _store(theme: theme, material: material);
        await pumpApp(tester, store, home: const KeepAlivePage());
        await shot(tester, 'settings-keepalive-$look');
        await _toEnd(tester);
        await shot(tester, 'settings-keepalive-end-$look');
      });
      testWidgets('settings keep-alive confirmed $look', (tester) async {
        final store = _store(theme: theme, material: material);
        store.device.confirm(SystemSwitch.background, true);
        await pumpApp(tester, store, home: const KeepAlivePage());
        await shot(tester, 'settings-keepalive-confirmed-$look');
      });
      testWidgets('settings appearance $look', (tester) async {
        await pumpApp(
          tester,
          _store(theme: theme, material: material),
          home: const AppearancePage(),
        );
        await shot(tester, 'settings-appearance-$look');
        await _toEnd(tester);
        await shot(tester, 'settings-appearance-end-$look');
      });
      testWidgets('settings server form $look', (tester) async {
        final store = _store(theme: theme, material: material);
        await pumpApp(tester, store, home: const SettingsPage());
        await _openServer(tester);
        await tester.tap(_button('修改服务器…'));
        await settle(tester);
        await shot(tester, 'settings-server-form-$look');
      });
      // The only server's detail (§16.5, ADR-0105): what was on the home page.
      testWidgets('settings server $look', (tester) async {
        final store = _store(theme: theme, material: material);
        await pumpApp(tester, store, home: const SettingsPage());
        await _openServer(tester);
        await shot(tester, 'settings-server-$look');
        await tester.drag(
          find.descendant(of: find.byType(ServerPage), matching: find.byType(Scrollable)).first,
          const Offset(0, -3000),
        );
        await settle(tester);
        await shot(tester, 'settings-server-end-$look');
      });
    }

    // §11: the largest system font size, buttons taller and wrapping.
    for (final (name, page) in [
      ('home', const SettingsPage()),
      ('keepalive', const KeepAlivePage()),
      ('appearance', const AppearancePage()),
    ]) {
      testWidgets('settings $name largest text', (tester) async {
        await pumpApp(tester, _store(), home: page, textScale: 2);
        await shot(tester, 'settings-$name-text200-dark-solid');
        await _toEnd(tester);
        await shot(tester, 'settings-$name-text200-end-dark-solid');
      });
    }
  });
}
