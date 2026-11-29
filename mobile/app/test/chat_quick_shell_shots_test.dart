import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/shell_panel.dart';
import 'package:phroura/state/fake/fake_shell.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/shell.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// The quick shell in each look and language (ADR-0134, DESIGN-mobile §18),
// written to build/shots/shell-*.png: command mode empty and with words,
// the completion list's three groups, the capsule, and the panel in each
// state a run can be in.

Finder input() => find.descendant(of: find.byType(Composer), matching: find.byType(TextField));

void main() {
  for (final (look, theme, material) in looks) {
    for (final lang in const ['zh', 'en']) {
      final name = '$look-$lang';

      Future<void> open(WidgetTester tester, {Map<String, List<ShellRun>> seeds = const {}}) async {
        final shells = FakeShells(fixedNow, dirOf: (_) => '/home/u/atlas/api', seeds: seeds);
        addTearDown(shells.stopTimers);
        await pumpChat(
          tester,
          chatStore(theme: theme, material: material, shells: shells),
          r'$3',
          locale: Locale(lang),
        );
      }

      Future<void> type(WidgetTester tester, String text) async {
        await tester.enterText(input(), text);
        await settle(tester);
      }

      testWidgets('shell mode $name', (tester) async {
        await open(tester);
        await type(tester, '!');
        await shot(tester, 'shell-mode-empty-$name');
        await type(tester, 'g');
        await shot(tester, 'shell-pop-path-$name');
        await type(tester, 'cat s');
        await shot(tester, 'shell-pop-files-$name');
        await type(tester, 'npm run build');
        await shot(tester, 'shell-mode-text-$name');
      });

      testWidgets('shell chips $name', (tester) async {
        await open(tester, seeds: fakeShellSeeds(fixedNow));
        await shot(tester, 'shell-chip-running-$name');
      });

      testWidgets('shell chip ended $name', (tester) async {
        final runs = fakeShellRuns(fixedNow, dir: '/home/u/atlas/api');
        await open(
          tester,
          seeds: {
            r'$3': [runs['failed']!],
          },
        );
        await shot(tester, 'shell-chip-ended-$name');
      });

      testWidgets('shell panel running $name', (tester) async {
        await open(tester, seeds: fakeShellSeeds(fixedNow));
        await tester.tap(find.byType(ShellChip));
        await settle(tester);
        await shot(tester, 'shell-panel-running-$name');
      });

      for (final state in const [
        'ok',
        'failed',
        'timeout',
        'omitted',
        'lost',
        'canceled',
        'signal',
        'refused',
        'quiet',
      ]) {
        testWidgets('shell panel $state $name', (tester) async {
          final runs = fakeShellRuns(fixedNow, dir: '/home/u/atlas/api');
          await open(
            tester,
            seeds: {
              r'$3': [runs[state]!],
            },
          );
          await tester.tap(find.byType(ShellChip));
          await settle(tester);
          await shot(tester, 'shell-panel-$state-$name');
        });
      }
    }
  }
}
