import 'dart:ui' as ui;

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/picture_flight.dart';
import 'package:phroura/pages/chat/viewer.dart';
import 'package:phroura/state/settings.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// A picture grows out of its thumbnail into the viewer and shrinks back into
// it; a swipe down takes it along; Android's predictive back is followed
// (DESIGN-mobile §5.2, §12).

final _thumbs = find.bySemanticsLabel(RegExp('^agent 读取的图片'));
Finder _spot(int i) => find.byType(PictureSpotBox, skipOffstage: false).at(i);
final _clip = find.byKey(PictureRoute.clipKey);
final _picture = find.descendant(of: find.byType(ImageViewer), matching: find.byType(Image)).first;
final _chat = find.text('再把导出加进后台的菜单');
final _homeTakesGesture = find.byWidgetPredicate(
  (w) => '${w.runtimeType}' == '_PredictiveBackSharedElementPageTransition',
);

/// How much of [spot]'s thumbnail shows.
double _thumbShown(WidgetTester tester, int i) =>
    tester.widget<Opacity>(find.descendant(of: _spot(i), matching: find.byType(Opacity)).first).opacity;

/// The rect the picture is seen through, or null when nothing clips it.
Rect? _clipRect(WidgetTester tester) {
  final w = tester.widget<ClipRRect>(_clip);
  if (w.clipBehavior == Clip.none) return null;
  return w.clipper!.getClip(Size.zero).outerRect;
}

void _near(Rect a, Rect b, double within, String reason) {
  expect(a.left, closeTo(b.left, within), reason: '$reason (left)');
  expect(a.top, closeTo(b.top, within), reason: '$reason (top)');
  expect(a.width, closeTo(b.width, within), reason: '$reason (width)');
  expect(a.height, closeTo(b.height, within), reason: '$reason (height)');
}

/// The page under the viewer never takes its gesture for its own (a white
/// frame on Android, see OwnBackGesture).
void _homeStill(WidgetTester tester, String when) {
  expect(tester.state<NavigatorState>(find.byType(Navigator).first).userGestureInProgress, isFalse, reason: when);
  expect(_homeTakesGesture, findsNothing, reason: when);
}

Future<void> _gesture(WidgetTester tester, String method, [Map<String, Object?>? args]) =>
    tester.binding.defaultBinaryMessenger.handlePlatformMessage(
      'flutter/backgesture',
      const StandardMethodCodec().encodeMethodCall(MethodCall(method, args)),
      (_) {},
    );

Map<String, Object?> _event(double progress, {double y = 400}) => {
  'touchOffset': [2 + 300 * progress, y],
  'progress': progress,
  'swipeEdge': 0,
};

/// The conversation with two pictures the agent read, decoded.
Future<void> _open(WidgetTester tester, {ThemeChoice theme = ThemeChoice.dark}) async {
  final store = chatStore(theme: theme);
  await fetchImages(tester, store, r'$6');
  await pumpChat(tester, store, r'$6');
  await decodeImages(tester);
}

/// Drags the picture down by [dy] in steps slow enough not to fling.
Future<TestGesture> _swipe(WidgetTester tester, double dy) async {
  final g = await tester.startGesture(tester.getCenter(_picture));
  const steps = 8;
  for (var i = 0; i < steps; i++) {
    await g.moveBy(Offset(0, dy / steps));
    await tester.pump(const Duration(milliseconds: 60));
  }
  return g;
}

void main() {
  testWidgets('a picture grows out of its thumbnail and shrinks back into it', (tester) async {
    await _open(tester);
    final thumb = tester.getRect(_spot(0));

    await tester.tap(_thumbs.first);
    // The route's first frame is offstage: the thumbnail is still there.
    await tester.pump();
    expect(_thumbShown(tester, 0), 1, reason: 'never a frame with no picture');
    await tester.pump(const Duration(milliseconds: 16));
    // Its first frame on the screen: the picture is where the thumbnail is,
    // cut as it cuts it.
    final first = _clipRect(tester)!;
    expect(first.center.dx, closeTo(thumb.center.dx, 12));
    expect(first.center.dy, closeTo(thumb.center.dy, 12));
    expect(first.width, lessThan(thumb.width + 24));
    expect(tester.getRect(_picture).contains(first.center), isTrue);
    await tester.pump(const Duration(milliseconds: 16));
    expect(_thumbShown(tester, 0), 0, reason: 'one picture on the screen, not two');

    var last = first.width;
    for (var i = 0; i < 8; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      final w = _clipRect(tester)?.width ?? double.infinity;
      expect(w, greaterThanOrEqualTo(last), reason: 'it only grows');
      last = w;
    }
    await settle(tester);
    expect(_clipRect(tester), isNull, reason: 'at rest nothing clips it');
    final rest = tester.getRect(_picture);
    expect(rest.width, closeTo(tester.getSize(find.byType(ImageViewer)).width, 1), reason: 'as wide as the screen');
    expect(find.text('1 / 2'), findsOneWidget);

    await tester.tap(find.bySemanticsLabel('关闭'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    expect(_chat, findsOneWidget, reason: 'the conversation shows as it goes');
    last = double.infinity;
    for (var i = 0; i < 7; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      final w = _clipRect(tester)!.width;
      expect(w, lessThanOrEqualTo(last), reason: 'it only shrinks');
      last = w;
    }
    await tester.pump(const Duration(milliseconds: 30));
    _near(_clipRect(tester)!, thumb, 2, 'it lands on its thumbnail');
    expect(_thumbShown(tester, 0), 0);
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
    expect(_thumbShown(tester, 0), 1, reason: 'the thumbnail is back');
  });

  testWidgets('turned to the next, it goes back into that one', (tester) async {
    await _open(tester);
    final second = tester.getRect(_spot(1));
    await tester.tap(_thumbs.first);
    await settle(tester);
    await tester.fling(find.byType(PageView), const Offset(-300, 0), 1000);
    await settle(tester);
    expect(find.text('2 / 2'), findsOneWidget);

    await tester.tap(find.bySemanticsLabel('关闭'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    await tester.pump(const Duration(milliseconds: 16));
    expect(_thumbShown(tester, 0), 1, reason: 'the first is back where it was');
    expect(_thumbShown(tester, 1), 0);
    await tester.pump(const Duration(milliseconds: 230));
    _near(_clipRect(tester)!, second, 2, 'it lands on the second thumbnail');
    await settle(tester);
    expect(_thumbShown(tester, 1), 1);
  });

  testWidgets('a swipe down takes it along: short, it settles back; far, it goes home', (tester) async {
    await _open(tester);
    // As on an Android phone: its own touch slop, the zoom's pan slop twice
    // that. The swipe must still win over the zoom.
    tester.view.gestureSettings = ui.GestureSettings(physicalTouchSlop: 8 * tester.view.devicePixelRatio);
    addTearDown(tester.view.resetGestureSettings);
    await tester.pump();
    final thumb = tester.getRect(_spot(0));
    await tester.tap(_thumbs.first);
    await settle(tester);
    final rest = tester.getRect(_picture);
    expect(_chat, findsNothing, reason: 'covered, the conversation is offstage');

    var g = await _swipe(tester, 60);
    final held = tester.getRect(_picture);
    // Past the touch slop, it moves with the finger.
    expect(held.center.dy, greaterThan(rest.center.dy + 30), reason: 'it follows the finger');
    expect(held.width, lessThan(rest.width), reason: 'smaller as it goes down');
    expect(_chat, findsOneWidget, reason: 'the conversation shows through');
    await g.up();
    await settle(tester);
    expect(tester.getRect(_picture), rest, reason: 'short of closing, it settles back');
    expect(find.byType(ImageViewer), findsOneWidget);
    expect(_chat, findsNothing, reason: 'covered again');

    g = await _swipe(tester, 200);
    await g.up();
    await tester.pump();
    _homeStill(tester, 'let go');
    await tester.pump(const Duration(milliseconds: 270));
    _near(_clipRect(tester)!, thumb, 2, 'from where it was let go into its thumbnail');
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
    expect(_thumbShown(tester, 0), 1);
  });

  testWidgets('it pinches anywhere, again and again: in the empty band beside it, and grown past its box', (
    tester,
  ) async {
    await _open(tester);
    tester.view.gestureSettings = ui.GestureSettings(physicalTouchSlop: 8 * tester.view.devicePixelRatio);
    addTearDown(tester.view.resetGestureSettings);
    await tester.tap(_thumbs.first);
    await settle(tester);
    double scale() => tester
        .widget<InteractiveViewer>(find.ancestor(of: _picture, matching: find.byType(InteractiveViewer)))
        .transformationController!
        .value
        .getMaxScaleOnAxis();
    final box = tester.getRect(_picture);
    final c = box.center;
    var pointer = 20;
    Future<void> pinch(Offset axis, double from, double by) async {
      final a = await tester.startGesture(c - axis * from, pointer: pointer++);
      await tester.pump(const Duration(milliseconds: 30));
      final b = await tester.startGesture(c + axis * from, pointer: pointer++);
      for (var i = 0; i < 10; i++) {
        await a.moveBy(-axis * by / 10);
        await b.moveBy(axis * by / 10);
        await tester.pump(const Duration(milliseconds: 16));
      }
      await b.up();
      await a.up();
      await tester.pump();
    }

    // Fingers above and below the picture, in the band it leaves empty.
    final band = box.height / 2 + 30;
    var was = scale();
    for (final (what, axis, from, by, gap) in [
      ('on the picture', const Offset(.6, .8), 50.0, 40.0, 500),
      ('in the empty band', const Offset(0, 1), band, 40.0, 500),
      ('a while after', const Offset(1, 0), 50.0, 40.0, 2000),
      ('grown past its box', const Offset(0, 1), band, 40.0, 500),
      ('smaller again', const Offset(.6, .8), band, -band + 10, 500),
    ]) {
      await pinch(axis, from, by);
      await tester.pump(Duration(milliseconds: gap));
      final now = scale();
      expect(by > 0 ? now > was + .1 : now < was - .1, isTrue, reason: '$what: $was -> $now');
      expect(find.byType(ImageViewer), findsOneWidget, reason: what);
      was = now;
    }
    expect(scale(), closeTo(1, .01));

    // And a swipe down from the empty band takes it home.
    final g = await tester.startGesture(c + Offset(0, band));
    for (var i = 0; i < 8; i++) {
      await g.moveBy(const Offset(0, 25));
      await tester.pump(const Duration(milliseconds: 60));
    }
    await g.up();
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
  });

  testWidgets('a page just turned takes a pinch as soon as it is in place', (tester) async {
    await _open(tester);
    tester.view.gestureSettings = ui.GestureSettings(physicalTouchSlop: 8 * tester.view.devicePixelRatio);
    addTearDown(tester.view.resetGestureSettings);
    await tester.tap(_thumbs.first);
    await settle(tester);
    // Let go past the middle, and flicked.
    for (final (dx, ms) in [(-240.0, 400), (-120.0, 100)]) {
      // Anew each time: zoomed, the pages take other physics, and a new
      // position.
      final pos = tester.widget<PageView>(find.byType(PageView)).controller!.position;
      final width = pos.viewportDimension;
      final from = (pos.pixels / width).round();
      final g = await tester.startGesture(tester.getCenter(find.byType(PageView)));
      const steps = 24;
      for (var i = 0; i < steps; i++) {
        await g.moveBy(Offset(dx / steps, 0), timeStamp: Duration(milliseconds: ms * (i + 1) ~/ steps));
        await tester.pump(Duration(milliseconds: ms ~/ steps));
      }
      await g.up(timeStamp: Duration(milliseconds: ms + 1));
      // The scroll view keeps touches from the pictures while it settles.
      // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
      bool settling() => (pos as dynamic).activity?.shouldIgnorePointer as bool? ?? false;
      var t = 0;
      while (settling() && t < 2000) {
        await tester.pump(const Duration(milliseconds: 8));
        t += 8;
      }
      expect(pos.pixels / width, from + 1, reason: 'turned by $dx');
      expect(t, lessThanOrEqualTo(350), reason: 'turned by $dx, it took $t ms to settle');
      // A pinch right then zooms the picture turned to.
      final scale = tester
          .widget<InteractiveViewer>(find.byType(InteractiveViewer).hitTestable().first)
          .transformationController!;
      final c = tester.getCenter(find.byType(PageView));
      final a = await tester.startGesture(c - const Offset(0, 50), pointer: 40 + t);
      final b = await tester.startGesture(c + const Offset(0, 50), pointer: 41 + t);
      for (var i = 0; i < 10; i++) {
        await a.moveBy(const Offset(0, -4));
        await b.moveBy(const Offset(0, 4));
        await tester.pump(const Duration(milliseconds: 16));
      }
      await a.up();
      await b.up();
      await tester.pump();
      expect(scale.value.getMaxScaleOnAxis(), greaterThan(1.2), reason: 'pinched after turning by $dx');
      scale.value = Matrix4.identity();
      await settle(tester);
      tester.widget<PageView>(find.byType(PageView)).controller!.jumpToPage(0);
      await settle(tester);
    }
  });

  testWidgets('pinched larger and moved all the way to a side, the next drag past it turns the page', (tester) async {
    await _open(tester);
    tester.view.gestureSettings = ui.GestureSettings(physicalTouchSlop: 8 * tester.view.devicePixelRatio);
    addTearDown(tester.view.resetGestureSettings);
    await tester.tap(_thumbs.first);
    await settle(tester);
    final view = find.byType(PageView);
    final size = tester.getSize(view);
    PageController pages() => tester.widget<PageView>(view).controller!;
    TransformationController zoom() =>
        tester.widget<InteractiveViewer>(find.byType(InteractiveViewer).hitTestable().first).transformationController!;
    Offset moved() {
      final t = zoom().value.getTranslation();
      return Offset(t.x, t.y);
    }

    Future<void> drag(Offset by) async {
      final g = await tester.startGesture(tester.getCenter(view));
      const steps = 24;
      for (var i = 0; i < steps; i++) {
        await g.moveBy(by / steps.toDouble(), timeStamp: Duration(milliseconds: 16 * (i + 1)));
        await tester.pump(const Duration(milliseconds: 16));
      }
      await g.up(timeStamp: const Duration(milliseconds: 16 * steps + 1));
      await settle(tester);
    }

    // Twice as large, about its middle; moved to its right side, the drag
    // stops there, the page with it.
    zoom().value = Matrix4.diagonal3Values(2, 2, 1)..setTranslationRaw(-size.width / 2, -size.height / 2, 0);
    await tester.pump();
    await drag(Offset(-size.width, 0));
    expect(moved().dx, closeTo(-size.width, 1));
    expect(pages().page, 0);

    // Back into it, or up and down: the picture moves, the page stays.
    await drag(const Offset(80, 0));
    expect(moved().dx, greaterThan(-size.width + 40));
    await drag(const Offset(-120, 0));
    expect(moved().dx, closeTo(-size.width, 1));
    final y = moved().dy;
    await drag(const Offset(-10, 100));
    expect(moved().dy, greaterThan(y + 40));
    expect(pages().page, 0);

    // Past it, even a short flick: the next picture.
    await drag(const Offset(-80, 0));
    expect(pages().page, 1);
    expect(find.text('2 / 2'), findsOneWidget);

    // And from its left side, back to the one before; the one turned away
    // from is whole again.
    zoom().value = Matrix4.diagonal3Values(2, 2, 1)..setTranslationRaw(0, -size.height / 2, 0);
    await tester.pump();
    // (Farther than a page: the page it started on is gone from under it.)
    await drag(Offset(size.width + 40, 0));
    expect(pages().page, 0);
    expect(find.text('1 / 2'), findsOneWidget);
    pages().jumpToPage(1);
    await settle(tester);
    expect(zoom().value.getMaxScaleOnAxis(), closeTo(1, .01));
    // Whole, the pages turn as ever.
    await drag(const Offset(240, 0));
    expect(pages().page, 0);
  });

  testWidgets('pinched larger, one finger moves it about and does not take it away', (tester) async {
    await _open(tester);
    await tester.tap(_thumbs.first);
    await settle(tester);
    tester.widget<InteractiveViewer>(find.byType(InteractiveViewer).first).transformationController!.value =
        Matrix4.diagonal3Values(2, 2, 1);
    await tester.pump();
    final g = await _swipe(tester, 200);
    await g.up();
    await settle(tester);
    expect(find.byType(ImageViewer), findsOneWidget);
    expect(_chat, findsNothing);
    // Nor does it turn the page.
    final h = await tester.startGesture(tester.getCenter(find.byType(PageView)));
    for (var i = 0; i < 8; i++) {
      await h.moveBy(const Offset(-30, 0));
      await tester.pump(const Duration(milliseconds: 30));
    }
    await h.up();
    await settle(tester);
    expect(tester.widget<PageView>(find.byType(PageView)).controller!.page, 0);
  });

  testWidgets('predictive back: the page shrinks with the finger; let go, the picture goes home', (tester) async {
    await _open(tester);
    final thumb = tester.getRect(_spot(0));
    await tester.tap(_thumbs.first);
    await settle(tester);
    final rest = tester.getRect(_picture);

    await _gesture(tester, 'startBackGesture', _event(0));
    await _gesture(tester, 'updateBackGestureProgress', _event(.5, y: 460));
    await tester.pump();
    _homeStill(tester, 'while the finger holds it');
    expect(tester.getRect(_picture).width, closeTo(rest.width * .95, .5), reason: 'half way: 95 %');
    expect(_chat, findsOneWidget, reason: 'the conversation shows round it');

    await _gesture(tester, 'cancelBackGesture');
    await settle(tester);
    expect(tester.getRect(_picture), rest);

    await _gesture(tester, 'startBackGesture', _event(0));
    await _gesture(tester, 'updateBackGestureProgress', _event(.6));
    await tester.pump();
    final at = tester.getRect(_picture);
    await _gesture(tester, 'commitBackGesture');
    await tester.pump();
    _homeStill(tester, 'the frame after letting go');
    _near(tester.getRect(_picture), at, 1, 'it goes from where it was let go');
    await tester.pump(const Duration(milliseconds: 16));
    _homeStill(tester, 'going');
    await tester.pump(const Duration(milliseconds: 250));
    _near(_clipRect(tester)!, thumb, 2, 'into its thumbnail');
    await settle(tester);
    expect(find.byType(ImageViewer), findsNothing);
    expect(_thumbShown(tester, 0), 1);
  });

  testWidgets('reduced motion: there at once, gone at once; a swipe down still closes', (tester) async {
    tester.platformDispatcher.accessibilityFeaturesTestValue = const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await _open(tester);
    await tester.tap(_thumbs.first);
    await tester.pump();
    await tester.pump();
    expect(_clipRect(tester), isNull);
    final rest = tester.getRect(_picture);
    final g = await _swipe(tester, 200);
    expect(tester.getRect(_picture), rest, reason: 'it does not follow the finger');
    await g.up();
    await tester.pump();
    await tester.pump();
    expect(find.byType(ImageViewer), findsNothing);
    expect(_thumbShown(tester, 0), 1);
  });

  testWidgets('the glass is drawn where it is, never under a fade', skip: !glassAvailable, (tester) async {
    final store = chatStore(material: GlassMaterial.glass);
    await fetchImages(tester, store, r'$6');
    await pumpChat(tester, store, r'$6');
    await decodeImages(tester);
    void check(String when) {
      expect(debugGlassOutOfPlace(), isEmpty, reason: when);
      expect(debugGlassUnderOpacity(), isEmpty, reason: when);
      expect(debugGlassHiddenInGroups(), isEmpty, reason: when);
    }

    await tester.tap(_thumbs.first);
    await tester.pump();
    for (var i = 0; i < 10; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      check('growing, ${(i + 1) * 32} ms');
    }
    await settle(tester);
    final g = await _swipe(tester, 120);
    check('swiped');
    await g.up();
    await settle(tester);
    await _gesture(tester, 'startBackGesture', _event(0));
    await _gesture(tester, 'updateBackGestureProgress', _event(.5));
    await tester.pump();
    check('predictive back');
    await _gesture(tester, 'commitBackGesture');
    for (var i = 0; i < 9; i++) {
      await tester.pump(const Duration(milliseconds: 32));
      check('going, ${(i + 1) * 32} ms');
    }
    await settle(tester);
    check('back in the conversation');
  });

  for (final (look, theme, _) in looks.where((l) => l.$3 == GlassMaterial.solid)) {
    testWidgets('shots viewer flight $look', (tester) async {
      await _open(tester, theme: theme);
      await tester.tap(_thumbs.first);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 100));
      await shot(tester, 'chat-viewer-grow-$look');
      await settle(tester);
      final g = await _swipe(tester, 160);
      await shot(tester, 'chat-viewer-swipe-$look');
      await g.up();
      await settle(tester);
    });
  }
}
