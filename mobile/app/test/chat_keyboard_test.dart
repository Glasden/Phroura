import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/composer.dart';
import 'package:phroura/pages/chat/conversation.dart';
import 'package:phroura/pages/chat/format.dart';
import 'package:phroura/pages/chat/model_picker.dart';
import 'package:phroura/state/fake/scenario.dart';

import 'chat_support.dart';

// The keyboard moves the input every frame of its animation (DESIGN-mobile
// §5.4); the conversation under it must not be built again each time.

void main() {
  // As Android reports a keyboard of [k] over a gesture bar of [bar]: padding
  // loses what the keyboard covers, viewPadding keeps it.
  void keyboard(WidgetTester tester, double k, {double bar = 16}) {
    final dpr = tester.view.devicePixelRatio;
    tester.view.viewPadding = FakeViewPadding(bottom: bar * dpr);
    tester.view.padding = FakeViewPadding(top: 32 * dpr, bottom: (bar - k).clamp(0, bar) * dpr);
    tester.view.viewInsets = FakeViewPadding(bottom: k * dpr);
  }

  /// Raises the keyboard step by step; [bottom] must never go down, and must
  /// stay where it was while the keyboard is still under [still].
  Future<void> rise(WidgetTester tester, double Function() bottom, double still) async {
    final rest = bottom();
    var last = rest;
    for (final k in [2.0, 6.0, 12.0, 16.0, 24.0, 32.0, 40.0, 80.0, 300.0]) {
      keyboard(tester, k);
      await tester.pump(const Duration(milliseconds: 16));
      expect(bottom(), lessThanOrEqualTo(last + .01), reason: 'with the keyboard at $k it went down');
      if (k <= still) expect(bottom(), moreOrLessEquals(rest), reason: 'the keyboard is still under it at $k');
      last = bottom();
    }
    expect(last, lessThan(rest - 250), reason: 'it rode up on the keyboard');
  }

  void reset(WidgetTester tester) {
    addTearDown(tester.view.resetViewInsets);
    addTearDown(tester.view.resetPadding);
    addTearDown(tester.view.resetViewPadding);
  }

  testWidgets('the input stays put until the keyboard reaches it, then rides on it', (tester) async {
    reset(tester);
    await pumpChat(tester, chatStore(), r'$3');
    keyboard(tester, 0);
    await tester.pump();
    // It rests 24 above the bar and rides 8 above the keyboard.
    await rise(tester, () => tester.getBottomLeft(find.byType(TextField)).dy, 16 + 24 - 8);
  });

  testWidgets('so does the panel', (tester) async {
    reset(tester);
    await pumpChat(tester, chatStore(), r'$1');
    keyboard(tester, 0);
    await tester.pump();
    // 8 above the bar, then 8 above the keyboard.
    await rise(tester, () => tester.getBottomLeft(find.byType(TextField)).dy, 16);
  });

  testWidgets('the input opens and folds with the keyboard, frame by frame, not after it', (tester) async {
    reset(tester);
    await pumpChat(tester, chatStore(), r'$3');
    keyboard(tester, 0);
    await tester.pump();
    double width() => tester.getSize(find.byType(Composer)).width;
    final folded = width();
    // The first time up, the keyboard's height is learnt when it stops.
    await tester.tap(find.byType(TextField));
    await tester.pump();
    for (final k in [60.0, 160.0, 260.0, 300.0]) {
      keyboard(tester, k);
      await tester.pump(const Duration(milliseconds: 16));
    }
    for (var i = 0; i < 40; i++) {
      await tester.pump(const Duration(milliseconds: 16));
    }
    final open = width();
    expect(open, greaterThan(folded + 40));
    final words = find.descendant(of: find.byType(ModelButton), matching: find.byType(Text));
    expect(words, findsOneWidget, reason: 'open, the words in the gauge\'s place');
    expect(find.byType(EffortGauge), findsNothing);
    // From the input's right edge: past send, the gauge's middle and the words' end.
    const gaugeIn = ChatSize.inputPadding + ChatSize.inputButton + 4 + ChatSize.inputButton / 2;
    const wordsIn = ChatSize.inputPadding + ChatSize.inputButton + 4 + 8;
    double right() => tester.getRect(find.byType(Composer)).right;

    // The back gesture: the keyboard goes down, and the input folds with it.
    // The gauge comes back where it stands folded and the words go where they
    // stood, each moving only with the input's edge, never along the row.
    for (final k in [270.0, 200.0, 160.0, 120.0, 80.0, 40.0, 10.0]) {
      keyboard(tester, k);
      await tester.pump(const Duration(milliseconds: 16));
      expect(width(), moreOrLessEquals(folded + (open - folded) * k / 300, epsilon: 1), reason: 'falling, at $k');
      if (find.byType(EffortGauge).evaluate().isNotEmpty) {
        expect(
          right() - tester.getCenter(find.byType(EffortGauge)).dx,
          moreOrLessEquals(gaugeIn),
          reason: 'gauge at $k',
        );
      }
      if (words.evaluate().isNotEmpty) {
        expect(right() - tester.getRect(words).right, moreOrLessEquals(wordsIn), reason: 'words at $k');
      }
    }
    expect(find.byType(EffortGauge), findsOneWidget);
    keyboard(tester, 0);
    await tester.pump(const Duration(milliseconds: 16));
    expect(width(), moreOrLessEquals(folded, epsilon: .5));
    await tester.pump();
    expect(tester.widget<TextField>(find.byType(TextField)).focusNode?.hasFocus, isFalse, reason: 'no caret in it');

    // Up again: it opens as the keyboard rises.
    await tester.tap(find.byType(TextField));
    await tester.pump();
    for (final k in [30.0, 150.0, 240.0]) {
      keyboard(tester, k);
      await tester.pump(const Duration(milliseconds: 16));
      expect(width(), moreOrLessEquals(folded + (open - folded) * k / 300, epsilon: 1), reason: 'rising, at $k');
    }
    keyboard(tester, 300);
    await tester.pump(const Duration(milliseconds: 16));
    expect(width(), open);
  });

  testWidgets('without a keyboard coming the input opens by itself', (tester) async {
    reset(tester);
    await pumpChat(tester, chatStore(), r'$3');
    keyboard(tester, 0);
    await tester.pump();
    final folded = tester.getSize(find.byType(Composer)).width;
    await tester.tap(find.byType(TextField));
    await tester.pump();
    // Frame by frame, as the phone draws them: a timer fires in between.
    for (var i = 0; i < 40; i++) {
      await tester.pump(const Duration(milliseconds: 16));
    }
    expect(tester.getSize(find.byType(Composer)).width, greaterThan(folded + 40));
  });

  testWidgets('the keyboard moving, or the clock ticking, rebuilds no turn', (tester) async {
    addTearDown(tester.view.resetViewInsets);
    // A clock that moves on every look, across seconds too: the page reads
    // it on every build, and a tick must reach the timers alone.
    var looks = 0;
    final store = chatStore(clock: () => fixedNow.add(Duration(milliseconds: 400 * ++looks)));
    await pumpChat(tester, store, r'$3');
    final turn = find.byType(TurnView).last;
    List<Widget> built() =>
        tester.widgetList(find.descendant(of: turn, matching: find.byWidgetPredicate((_) => true))).toList();
    final before = built();
    expect(before, isNotEmpty);
    final input = tester.getTopLeft(find.byType(TextField));

    for (final inset in [300.0, 600.0, 900.0]) {
      tester.view.viewInsets = FakeViewPadding(bottom: inset);
      await tester.pump(const Duration(milliseconds: 16));
    }
    expect(tester.getTopLeft(find.byType(TextField)).dy, lessThan(input.dy), reason: 'the input rose with it');
    final after = built();
    expect(after.length, before.length);
    for (var i = 0; i < before.length; i++) {
      expect(identical(after[i], before[i]), isTrue, reason: '${before[i].runtimeType} was built again');
    }
  });
}
