import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/spawn/spawn_panel.dart';
import 'package:phroura/state/fake/fake_spawns.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/spawns.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/theme/tokens.dart';

import 'support/shots.dart';

PhoneStore _store(
  FakeSpawns spawns, {
  ThemeChoice theme = ThemeChoice.dark,
  GlassMaterial material = GlassMaterial.solid,
}) {
  final base = fakeStore(
    Scenario.typical,
    settings: AppSettings(theme: theme, material: material),
  );
  return PhoneStore(
    servers: base.servers,
    sessions: base.sessions,
    chats: base.chats,
    prompts: base.prompts,
    settings: base.settings,
    device: base.device,
    spawns: spawns,
    now: base.now,
  );
}

SpawnCard _card({List<SpawnChild>? children, bool offered = true}) => fakeSpawnCard(
  session: 'ph-proj-2',
  offered: offered,
  children: children,
  expiresAt: fixedNow.add(const Duration(minutes: 8)),
);

/// The panel over a plain page, as the chat page places it.
Widget _home(SpawnCard card, {bool? preselect}) => Builder(
  builder: (context) => GlassPage(
    child: Stack(
      children: [
        Positioned(
          left: Floating.gap,
          right: Floating.gap,
          top: 60,
          bottom: 24,
          child: Align(
            alignment: Alignment.bottomCenter,
            child: SpawnPanel(card: card, preselect: preselect, onLater: () {}),
          ),
        ),
      ],
    ),
  ),
);

Future<void> _tap(WidgetTester tester, Finder f) async {
  await tester.ensureVisible(f);
  await tester.pump();
  await tester.tap(f);
}

void main() {
  for (final (name, theme, material) in looks) {
    testWidgets('spawn panel looks $name', (tester) async {
      final card = _card();
      final spawns = FakeSpawns(cards: [card]);
      await pumpApp(
        tester,
        _store(spawns, theme: theme, material: material),
        home: _home(card),
      );
      await tester.pump(const Duration(milliseconds: 700));
      await shot(tester, 'spawn-panel-$name');
      await _tap(tester, find.text('允许'));
      await tester.pump();
      await _tap(tester, find.text('以后这个预设免确认'));
      await tester.pump();
      await tester.drag(find.byType(SingleChildScrollView).first, const Offset(0, -2000));
      await settle(tester);
      await shot(tester, 'spawn-panel-chosen-$name');
    });
  }

  testWidgets('a trustable child lists everything trusting it covers', (tester) async {
    final card = _card();
    final spawns = FakeSpawns(cards: [card]);
    await pumpApp(tester, _store(spawns), home: _home(card));
    await tester.pump(const Duration(milliseconds: 700));
    // Only the first child is trustable.
    expect(find.textContaining('免确认管到的命令'), findsOneWidget);
    expect(find.textContaining('resume {id}', findRichText: true), findsNothing);
    await _tap(tester, find.textContaining('免确认管到的命令'));
    await tester.pump();
    expect(find.textContaining('resume {id}', findRichText: true), findsOneWidget);
    expect(find.text('传给 agent 的系统提示词'), findsOneWidget);
    await shot(tester, 'spawn-panel-covers');
  });

  testWidgets('spawn panel answers with the ticks that apply', (tester) async {
    final card = _card();
    final spawns = FakeSpawns(cards: [card]);
    await pumpApp(tester, _store(spawns), home: _home(card));
    await tester.pump(const Duration(milliseconds: 700));
    expect(find.text('先选允许或拒绝'), findsOneWidget);
    await _tap(tester, find.text('拒绝').first);
    await tester.pump();
    // Denying greys the ticks out: a tick does nothing.
    await _tap(tester, find.text('以后这个预设免确认'));
    await tester.pump();
    await _tap(tester, find.text('允许'));
    await tester.pump();
    expect(find.text('允许派 2 个子 agent'), findsOneWidget);
    await _tap(tester, find.text('总是允许这个位置'));
    await tester.pump();
    await _tap(tester, find.text('允许派 2 个子 agent'));
    await tester.pump();
    expect(find.text('正在提交…'), findsOneWidget);
    await tester.pump(const Duration(seconds: 1));
    expect(spawns.answers.single, (requestId: card.requestId, allow: true, trust: false, allowPlaces: true));
    expect(spawns.cards, isEmpty);
    expect(spawns.places('').single.path, '/srv/scratch/login-spike');
  });

  testWidgets('spawn panel ignores taps for 500 ms and keeps the card when sending fails', (tester) async {
    final card = _card(offered: false);
    final spawns = FakeSpawns(cards: [card])..nextAnswer = SpawnAnswer.failed;
    await pumpApp(tester, _store(spawns), home: _home(card, preselect: false));
    // pumpApp settles 1.2 s: a new card under the panel arms it again.
    expect(find.text('桌面上也有这张卡，先答的算'), findsNothing);
    await _tap(tester, find.text('拒绝').last);
    await tester.pump(const Duration(seconds: 1));
    expect(spawns.answers.single.allow, isFalse);
    expect(find.text('没能提交，连上之后再试'), findsOneWidget);
    expect(spawns.cards, hasLength(1));
  });
}
