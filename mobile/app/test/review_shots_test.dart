// The review and the coordinator on the phone (ADR-0129, ADR-0130): the
// reference shots, and what they show.
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/projects/new_session.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura/ui/icons.dart';

import 'support/shots.dart';

PhoneStore _store(ThemeChoice theme, GlassMaterial material, {bool full = false}) => fakeStore(
  Scenario.review,
  settings: AppSettings(theme: theme, material: material, fullCards: full),
);

Future<void> _fresh(WidgetTester tester, PhoneStore store) async {
  await tester.pumpWidget(const SizedBox());
  await pumpApp(tester, store);
}

Future<void> _openCoordinator(WidgetTester tester, PhoneStore store) async {
  await _fresh(tester, store);
  final s = store.sessions.sessions.singleWhere((x) => x.coordinator);
  await tester.tap(find.text(s.title).first);
  await settle(tester);
}

void main() {
  testWidgets('a coordinator says so on Messages, in its conversation and in the sheet', (tester) async {
    final store = _store(ThemeChoice.light, GlassMaterial.solid);
    await pumpApp(tester, store);
    expect(find.byWidgetPredicate((w) => w is PhIconView && w.icon == PhIcon.network), findsOneWidget);
    await _openCoordinator(tester, store);
    expect(find.textContaining('协调者 · '), findsOneWidget);
    // Held blocks show the review's verdict on them; the review its own.
    expect(find.text('要修'), findsWidgets);
    expect(find.text('复核通过'), findsWidgets);
    await _fresh(tester, store);
    await tester.tap(find.text('项目').last);
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('新建会话').first);
    await settle(tester);
    final row = find.descendant(of: find.byType(NewSessionSheet), matching: find.text('Claude Code 协调者'));
    expect(row, findsOneWidget);
  });

  for (final (name, theme, material) in looks) {
    testWidgets('review shots $name', (tester) async {
      final store = _store(theme, material);
      await pumpApp(tester, store);
      await shot(tester, 'review/messages-$name');
      await _openCoordinator(tester, store);
      await shot(tester, 'review/chat-$name');
      final full = _store(theme, material, full: true);
      await _openCoordinator(tester, full);
      await shot(tester, 'review/chat-full-$name');
      await tester.drag(find.byType(Scrollable).first, const Offset(0, 600));
      await settle(tester);
      await shot(tester, 'review/chat-full-up-$name');
      await _fresh(tester, _store(theme, material));
      await tester.tap(find.text('项目').last);
      await settle(tester);
      await tester.tap(find.bySemanticsLabel('新建会话').first);
      await settle(tester);
      await shot(tester, 'review/new-sheet-$name');
    });
  }
}
