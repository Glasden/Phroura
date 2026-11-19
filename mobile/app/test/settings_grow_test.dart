import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/settings/settings_page.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/ui/grow_page.dart';
import 'package:phroura/ui/widgets.dart';

import 'support/shots.dart';

// Settings grows out of the server capsule and shrinks back into it; the
// capsule's dot flies to the server card and back; Android's predictive back
// is followed (DESIGN-mobile §12, §14.1).

final _capsule = find.ancestor(of: find.text('dev-hk'), matching: find.byType(Glass)).first;
final _flight = find.byKey(GrowPageRoute.flightKey);
final _title = find.text('设置');
final _landing = find.descendant(of: find.byType(GrowLanding), matching: find.byType(Dot));
final _capsuleDot = find.descendant(of: find.byType(GrowSourceMark), matching: find.byType(Dot));
final _back = find.descendant(of: find.byType(GrowPageGlass), matching: find.byType(Glass));
final _homeTakesGesture = find.byWidgetPredicate(
  (w) => '${w.runtimeType}' == '_PredictiveBackSharedElementPageTransition',
);

/// The home under settings never takes its gesture for its own: it would
/// swap its transition and rebuild everything (a white frame on Android).
void _homeStill(WidgetTester tester, String when) {
  expect(tester.state<NavigatorState>(find.byType(Navigator).first).userGestureInProgress, isFalse, reason: when);
  expect(_homeTakesGesture, findsNothing, reason: when);
}

/// How much of [f] shows: the Opacity widgets above it, multiplied.
double _shown(WidgetTester tester, Finder f) {
  var o = 1.0;
  for (final w in tester.widgetList<Opacity>(find.ancestor(of: f, matching: find.byType(Opacity)))) {
    o *= w.opacity;
  }
  return o;
}

Future<void> _gesture(WidgetTester tester, String method, [Map<String, Object?>? args]) =>
    tester.binding.defaultBinaryMessenger.handlePlatformMessage(
      'flutter/backgesture',
      const StandardMethodCodec().encodeMethodCall(MethodCall(method, args)),
      (_) {},
    );

Map<String, Object?> _event(double progress, {double y = 400, int edge = 0}) => {
  'touchOffset': [edge == 0 ? 2 + 300 * progress : 388 - 300 * progress, y],
  'progress': progress,
  'swipeEdge': edge,
};

void main() {
  testWidgets('it grows out of the capsule, the dot flies to the server card, and back', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    final capsule = tester.getRect(_capsule);
    final from = tester.getCenter(_capsuleDot);
    expect(_shown(tester, _capsuleDot), 1);

    await tester.tap(find.text('dev-hk'));
    // The route's first frame is offstage (measured for heroes): the capsule
    // keeps its dot there.
    await tester.pump();
    expect(_shown(tester, _capsuleDot), 1, reason: 'never a frame with no dot');
    await tester.pump(const Duration(milliseconds: 8));
    // Its first frame on the screen: the sheet is the capsule, the copy of
    // the dot on the dot; the next, the dot itself has gone. The pressed
    // capsule is still springing back, and the copy reads where it was a
    // frame ago: within a pixel.
    final under = tester.getCenter(_capsuleDot);
    expect(tester.getCenter(_flight).dx, closeTo(under.dx, 1));
    expect(tester.getCenter(_flight).dy, closeTo(under.dy, 1));
    await tester.pump(const Duration(milliseconds: 8));
    expect(_shown(tester, _capsuleDot), 0, reason: 'one dot on the screen, not two');

    var lastWidth = 0.0, lastY = from.dy;
    var between = false;
    for (var i = 0; i < 11; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      final title = tester.getRect(_title);
      expect(title.width, greaterThanOrEqualTo(lastWidth - .01), reason: 'the page grows, ${i * 32} ms');
      lastWidth = title.width;
      final y = tester.getCenter(_flight).dy;
      expect(y, greaterThanOrEqualTo(lastY - .01), reason: 'the dot goes down to the card');
      lastY = y;
      // The back button's glass never fades: none of it while the page does.
      if (_shown(tester, _title) < 1) expect(_shown(tester, _back), 0, reason: 'glass under a fade, ${i * 32} ms');
      between |= _shown(tester, _title) > 0 && _shown(tester, _title) < 1;
    }
    expect(between, isTrue, reason: 'the page fades in over frames');
    await settle(tester);
    expect(_flight, findsNothing);
    expect(_shown(tester, _landing), 1);
    expect(_shown(tester, _back), 1);
    expect(_shown(tester, _title), 1);
    final landing = tester.getCenter(_landing);
    expect(landing.dy, greaterThan(capsule.bottom));

    await tester.tap(find.bySemanticsLabel('返回'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    expect(_shown(tester, _landing), 0);
    lastY = tester.getCenter(_flight).dy;
    expect(lastY, closeTo(landing.dy, 4));
    for (var i = 0; i < 9; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      if (_flight.evaluate().isEmpty) break;
      final y = tester.getCenter(_flight).dy;
      expect(y, lessThanOrEqualTo(lastY + .01), reason: 'the dot goes back up to the capsule');
      lastY = y;
      if (_shown(tester, _back) > 0) expect(_shown(tester, _title), 1, reason: 'glass under a fade');
    }
    // Landed: the dot is back under the copy before the copy goes.
    while (find.byType(SettingsPage).evaluate().isNotEmpty) {
      if (_flight.evaluate().isEmpty) {
        expect(_shown(tester, _capsuleDot), 1, reason: 'never a frame with no dot');
      }
      await tester.pump(const Duration(milliseconds: 16));
    }
    expect(_shown(tester, _capsuleDot), 1);
    expect(tester.getCenter(_capsuleDot), from);
  });

  testWidgets('predictive back: the page follows the finger, cancelled it comes back, let go it shrinks home', (
    tester,
  ) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    await tester.tap(find.text('dev-hk'));
    await settle(tester);
    final rest = tester.getRect(_title);
    // Covered by settings, the home is offstage.
    expect(find.text('整理 API 的错误码'), findsNothing);

    await _gesture(tester, 'startBackGesture', _event(0));
    await _gesture(tester, 'updateBackGestureProgress', _event(.5, y: 460));
    await tester.pump();
    _homeStill(tester, 'while the finger holds it');
    final dragged = tester.getRect(_title);
    expect(dragged.width, closeTo(rest.width * .95, .5), reason: 'half way: 95 %');
    expect(dragged.left, greaterThan(rest.left), reason: 'from the left edge it moves right');
    expect(find.text('整理 API 的错误码'), findsOneWidget, reason: 'the home shows round it');
    expect(find.byType(SettingsPage), findsOneWidget);
    expect(_flight, findsNothing);
    expect(_shown(tester, _landing), 1, reason: 'the dot stays on the card while the finger holds it');

    await _gesture(tester, 'cancelBackGesture');
    await settle(tester);
    expect(tester.getRect(_title), rest);
    expect(find.text('整理 API 的错误码'), findsNothing);

    await _gesture(tester, 'startBackGesture', _event(0, edge: 1));
    await _gesture(tester, 'updateBackGestureProgress', _event(.6, edge: 1));
    await tester.pump();
    expect(
      tester.getRect(_title).left,
      lessThan(rest.left * .9 + 195 * .06 + 1),
      reason: 'from the right it moves left',
    );
    final at = tester.getCenter(_landing);
    await _gesture(tester, 'commitBackGesture');
    await tester.pump();
    _homeStill(tester, 'the frame after letting go');
    await tester.pump(const Duration(milliseconds: 16));
    _homeStill(tester, 'shrinking');
    // It shrinks from where the finger left it: the dot sets out from there.
    expect(tester.getCenter(_flight).dy, closeTo(at.dy, 4));
    await settle(tester);
    expect(find.byType(SettingsPage), findsNothing);
    expect(_shown(tester, _capsuleDot), 1);
  });

  testWidgets("a button's back is not followed: it pops as any back does", (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    await tester.tap(find.text('dev-hk'));
    await settle(tester);
    await _gesture(tester, 'startBackGesture', {'touchOffset': null, 'progress': 0.0, 'swipeEdge': 0});
    await tester.pump();
    expect(find.text('整理 API 的错误码'), findsNothing);
    await _gesture(tester, 'commitBackGesture');
    await settle(tester);
    expect(find.byType(SettingsPage), findsNothing);
    expect(_shown(tester, _capsuleDot), 1);
  });

  testWidgets('reduced motion: there at once, gone at once, nothing flies', (tester) async {
    tester.platformDispatcher.accessibilityFeaturesTestValue = const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    await tester.tap(find.text('dev-hk'));
    await tester.pump();
    await tester.pump();
    expect(_flight, findsNothing);
    expect(_shown(tester, _title), 1);
    expect(_shown(tester, _back), 1);
    await tester.tap(find.bySemanticsLabel('返回'));
    await tester.pump();
    await tester.pump();
    expect(find.byType(SettingsPage), findsNothing);
    expect(_shown(tester, _capsuleDot), 1);
  });

  testWidgets('scrolled away from the server card, nothing flies back', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    await tester.tap(find.text('dev-hk'));
    await settle(tester);
    await tester.drag(find.byType(ListView), const Offset(0, -600));
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('返回'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    expect(_flight, findsNothing);
    expect(_shown(tester, _capsuleDot), 1, reason: 'the capsule has its own dot under the sheet');
    await settle(tester);
    expect(find.byType(SettingsPage), findsNothing);
  });

  testWidgets('the glass is drawn where it is, never under a fade', skip: !glassAvailable, (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.glass));
    void check(String when) {
      expect(debugGlassOutOfPlace(), isEmpty, reason: when);
      expect(debugGlassUnderOpacity(), isEmpty, reason: when);
      expect(debugGlassHiddenInGroups(), isEmpty, reason: when);
    }

    await tester.tap(find.text('dev-hk'));
    await tester.pump();
    for (var i = 0; i < 13; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      check('growing, ${(i + 1) * 32} ms');
    }
    await settle(tester);
    check('settings');

    await _gesture(tester, 'startBackGesture', _event(0));
    for (final p in [.2, .5, .8]) {
      await _gesture(tester, 'updateBackGestureProgress', _event(p, y: 400 + 80 * p));
      await tester.pump();
      await tester.pump();
      check('dragged $p');
    }
    await _gesture(tester, 'commitBackGesture');
    await tester.pump();
    for (var i = 0; i < 11; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      check('shrinking, ${(i + 1) * 32} ms');
    }
    await settle(tester);
    check('home');
  });

  group('shots', () {
    for (final (name, theme, material) in looks) {
      testWidgets('grow $name', (tester) async {
        await pumpApp(tester, storeFor(Scenario.typical, theme, material));
        await tester.tap(find.text('dev-hk'));
        await tester.pump();
        var at = 0;
        for (final ms in [40, 90, 150, 230, 330]) {
          await tester.pump(Duration(milliseconds: ms - at));
          at = ms;
          await shot(tester, 'grow-$name-in-$ms');
        }
        await settle(tester);
        await _gesture(tester, 'startBackGesture', _event(0));
        await _gesture(tester, 'updateBackGestureProgress', _event(.7, y: 470));
        await tester.pump();
        await tester.pump();
        await shot(tester, 'grow-$name-drag');
        await _gesture(tester, 'commitBackGesture');
        await tester.pump();
        at = 0;
        for (final ms in [40, 100, 170, 250]) {
          await tester.pump(Duration(milliseconds: ms - at));
          at = ms;
          await shot(tester, 'grow-$name-out-$ms');
        }
        await settle(tester);
      });
    }
  });
}
