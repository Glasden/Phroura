import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/state/fake/fake_prompts.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/prompt.dart';
import 'package:phroura/state/settings.dart';

import 'support/prompt_host.dart';
import 'support/shots.dart';

// Reference shots of the waiting-for-you panel (DESIGN-mobile §6), each
// state in each look. Run with --enable-impeller for the glass ones.

const _id = r'$1';

Future<FakePrompts> _open(
  WidgetTester tester,
  ThemeChoice theme,
  GlassMaterial material,
  PromptView? view, {
  double textScale = 1,
  int? preselect,
  bool folded = false,
}) async {
  final store = storeFor(Scenario.typical, theme, material);
  final fake = store.prompts as FakePrompts;
  if (view != null) fake.show(_id, view);
  await pumpApp(
    tester,
    store,
    home: PromptHost(sessionId: _id, preselect: preselect, folded: folded),
    textScale: textScale,
  );
  return fake;
}

Future<void> _tapText(WidgetTester tester, String text) async {
  final f = find.text(text).last;
  await tester.ensureVisible(f);
  await tester.pump();
  await tester.tap(f);
  await tester.pump();
}

void main() {
  for (final (look, theme, material) in looks) {
    group(look, () {
      testWidgets('question', (tester) async {
        await _open(tester, theme, material, promptQuestion());
        await shot(tester, 'prompt-question-$look');
        await _tapText(tester, '游标（推荐）');
        await shot(tester, 'prompt-question-chosen-$look');
      });

      testWidgets('arming', (tester) async {
        await _open(tester, theme, material, promptQuestion(), folded: true, preselect: 0);
        await shot(tester, 'prompt-later-$look');
        await tester.tap(find.text('在等你回答'));
        await tester.pump();
        // Risen (280 ms), not yet answering the finger (500 ms).
        await tester.pump(const Duration(milliseconds: 300));
        await shot(tester, 'prompt-arming-$look');
        await settle(tester);
      });

      testWidgets('bash', (tester) async {
        await _open(tester, theme, material, promptBash(), preselect: 0);
        await shot(tester, 'prompt-bash-$look');
        await _tapText(tester, '回答“Yes”');
        await tester.pump(const Duration(milliseconds: 100));
        await shot(tester, 'prompt-bash-sending-$look');
        await settle(tester);
        await settle(tester);
        await shot(tester, 'prompt-bash-answered-$look');
      });

      testWidgets('edit', (tester) async {
        await _open(tester, theme, material, promptEdit());
        await shot(tester, 'prompt-edit-$look');
      });

      testWidgets('agy edit', (tester) async {
        await _open(tester, theme, material, promptAgyEdit(), preselect: 0);
        await shot(tester, 'prompt-agy-edit-$look');
      });

      testWidgets('multi', (tester) async {
        await _open(tester, theme, material, promptMulti());
        await shot(tester, 'prompt-multi-$look');
        await _tapText(tester, promptMulti().options[1].label);
        await tester.pump(const Duration(milliseconds: 100));
        await shot(tester, 'prompt-multi-syncing-$look');
        await settle(tester);
      });

      testWidgets('review', (tester) async {
        await _open(tester, theme, material, promptReview());
        await shot(tester, 'prompt-review-$look');
      });

      testWidgets('plan', (tester) async {
        await _open(tester, theme, material, promptPlan());
        await shot(tester, 'prompt-plan-$look');
      });

      testWidgets('plan cut', (tester) async {
        await _open(tester, theme, material, promptPlan(cut: true));
        await shot(tester, 'prompt-plan-cut-$look');
      });

      testWidgets('words', (tester) async {
        await _open(tester, theme, material, promptQuestion(), preselect: 0);
        await tester.enterText(find.byType(EditableText), '先只做游标，偏移量以后再说');
        await tester.pump();
        await shot(tester, 'prompt-words-$look');
      });

      testWidgets('words deny', (tester) async {
        await _open(tester, theme, material, promptBash());
        await tester.enterText(find.byType(EditableText), '先别跑测试，先把 lint 修了');
        await tester.pump();
        await shot(tester, 'prompt-words-deny-$look');
      });

      testWidgets('draft', (tester) async {
        final fake = await _open(tester, theme, material, promptQuestion());
        fake.fillReplies[_id] = [FakeFill.failed(NotSent.draft)];
        await tester.enterText(find.byType(EditableText), '先只做游标');
        await tester.pump();
        await _tapText(tester, '用这句话回答');
        await settle(tester);
        await settle(tester);
        await shot(tester, 'prompt-draft-$look');
      });

      testWidgets('changed', (tester) async {
        final fake = await _open(tester, theme, material, promptBash(), preselect: 0);
        fake.keyReplies[_id] = [FakeKeys.failed(NotSent.changed, screen: promptMigrate())];
        await _tapText(tester, '回答“Yes”');
        await settle(tester);
        await settle(tester);
        await shot(tester, 'prompt-changed-$look');
      });

      testWidgets('busy', (tester) async {
        final fake = await _open(tester, theme, material, promptQuestion(), preselect: 0);
        fake.keyReplies[_id] = [FakeKeys.failed(NotSent.busy)];
        await _tapText(tester, '回答“游标（推荐）”');
        await settle(tester);
        await shot(tester, 'prompt-busy-$look');
      });

      testWidgets('unknown', (tester) async {
        await _open(tester, theme, material, promptUnknown());
        await shot(tester, 'prompt-unknown-$look');
      });

      testWidgets('dialog', (tester) async {
        await _open(tester, theme, material, promptDialog());
        await shot(tester, 'prompt-dialog-$look');
      });

      testWidgets('elsewhere', (tester) async {
        final fake = await _open(tester, theme, material, promptQuestion());
        fake.show(_id, null);
        await tester.pump();
        await settle(tester);
        await shot(tester, 'prompt-elsewhere-$look');
        await tester.pump(const Duration(seconds: 5));
      });
    });
  }

  testWidgets('large text', (tester) async {
    await _open(tester, ThemeChoice.dark, GlassMaterial.solid, promptBash(), textScale: 1.6, preselect: 1);
    await shot(tester, 'prompt-bash-large');
  });

  testWidgets('large text, unknown', (tester) async {
    await _open(tester, ThemeChoice.light, GlassMaterial.solid, promptUnknown(), textScale: 1.6);
    await shot(tester, 'prompt-unknown-large');
  });
}
