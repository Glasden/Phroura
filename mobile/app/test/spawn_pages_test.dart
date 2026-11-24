import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/settings/settings_page.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/fake/fake_spawns.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/spawns.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// DESIGN-mobile §17.1, §17.2 and §17.4 in the pages around the panel.

void main() {
  for (final (name, theme, material) in looks) {
    testWidgets('spawn card on the Messages page, panel and settings $name', (tester) async {
      final store = storeFor(Scenario.spawning, theme, material);
      await pumpApp(tester, store);
      expect(find.text('要派 2 个子 agent'), findsOneWidget);
      expect(find.textContaining('1 个在等你', findRichText: true), findsOneWidget);
      await shot(tester, 'spawn-messages-$name');

      await tester.tap(find.text('允许…'));
      await settle(tester);
      expect(find.text('允许派 2 个子 agent'), findsOneWidget);
      await shot(tester, 'spawn-chat-$name');
    });

    testWidgets('spawn settings $name', (tester) async {
      final store = storeFor(Scenario.spawning, theme, material);
      await pumpApp(tester, store, home: const SettingsPage());
      // In the server's detail (§17.4, ADR-0105).
      await tester.tap(find.byType(ServerRow).first);
      await settle(tester);
      expect(find.text('由手机接派活'), findsOneWidget);
      await Scrollable.ensureVisible(tester.element(find.text('允许的位置')), alignment: .55);
      await settle(tester);
      await shot(tester, 'spawn-settings-$name');
      await tester.tap(find.text('允许的位置'));
      await settle(tester);
      expect(find.text('/srv/scratch'), findsOneWidget);
      await shot(tester, 'spawn-places-$name');
    });
  }

  testWidgets('a card answered on the desktop folds the panel into a chip', (tester) async {
    final store = storeFor(Scenario.spawning, ThemeChoice.dark, GlassMaterial.solid);
    final spawns = store.spawns as FakeSpawns;
    await pumpChat(tester, store, r'$2');
    expect(find.text('先选允许或拒绝'), findsOneWidget);
    spawns.end(spawns.cards.single.requestId, SpawnEnd.desktop);
    await tester.pump();
    await settle(tester);
    expect(find.text('先选允许或拒绝'), findsNothing);
    expect(find.text('桌面上已处理'), findsOneWidget);
    await tester.pump(const Duration(seconds: 5));
    expect(find.text('桌面上已处理'), findsNothing);
  });

  testWidgets('revoking an allowed place empties the list', (tester) async {
    final store = storeFor(Scenario.spawning, ThemeChoice.dark, GlassMaterial.solid);
    await pumpApp(tester, store, home: const SettingsPage());
    await tester.tap(find.byType(ServerRow).first);
    await settle(tester);
    // Which presets ask follows the desktop: no list of them here (ADR-0097).
    expect(find.text('免确认的预设'), findsNothing);
    await tester.ensureVisible(find.text('允许的位置'));
    await tester.tap(find.text('允许的位置'));
    await settle(tester);
    await tester.tap(find.text('撤销'));
    await tester.pump();
    expect(find.text('/srv/scratch'), findsNothing);
    expect(find.textContaining('之后出现在这里'), findsOneWidget);
  });

  testWidgets('a session with a spawn card waits, before the running ones', (tester) async {
    final store = storeFor(Scenario.spawning, ThemeChoice.dark, GlassMaterial.solid);
    final first = store.sessions.sessions.where((s) => s.waiting).single;
    expect(first.id, r'$2');
    expect(first.waitingSince, store.spawns.cards.single.came);
    (store.spawns as FakeSpawns).end(store.spawns.cards.single.requestId, SpawnEnd.expired);
    expect(store.sessions.sessions.where((s) => s.waiting), isEmpty);
  });
}
