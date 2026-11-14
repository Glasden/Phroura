import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';

import 'support/shots.dart';

// The glass is drawn where it is (DESIGN-mobile §9.2). Its shader is given
// the pane's place on the screen; Flutter moves whole layers without
// repainting what is in them. Run with --enable-impeller: without it the
// glass is solid and has no place to get wrong.

void main() {
  final skip = !glassAvailable;

  testWidgets('a page sliding in and out draws its glass where it is', skip: skip, (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.glass));
    expect(debugGlassOutOfPlace(), isEmpty);

    await tester.tap(find.text('整理 API 的错误码'));
    await tester.pump();
    for (var i = 0; i < 8; i++) {
      await tester.pump(const Duration(milliseconds: 40));
      expect(debugGlassOutOfPlace(), isEmpty, reason: 'pushing, ${(i + 1) * 40} ms');
    }
    await settle(tester);
    expect(debugGlassOutOfPlace(), isEmpty);

    await tester.tap(find.bySemanticsLabel('返回'));
    await tester.pump();
    for (var i = 0; i < 6; i++) {
      await tester.pump(const Duration(milliseconds: 40));
      expect(debugGlassOutOfPlace(), isEmpty, reason: 'popping, ${(i + 1) * 40} ms');
    }
    await settle(tester);
    expect(debugGlassOutOfPlace(), isEmpty);
  });

  testWidgets('the strip changing shape, growing and shrinking draws its glass where it is', skip: skip, (
    tester,
  ) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.glass));
    for (final tab in ['项目', '消息', '动态', '项目']) {
      await tester.tap(find.text(tab).last);
      await tester.pump();
      for (var i = 0; i < 10; i++) {
        await tester.pump(const Duration(milliseconds: 32));
        expect(debugGlassOutOfPlace(), isEmpty, reason: 'to $tab, ${(i + 1) * 32} ms');
      }
      await settle(tester);
    }
  });

  testWidgets('glass moved without being told is in place a frame later', skip: skip, (tester) async {
    final shift = ValueNotifier(0.0);
    addTearDown(shift.dispose);
    await pumpApp(
      tester,
      storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.glass),
      home: ValueListenableBuilder(
        valueListenable: shift,
        // The pane's own layer moves with the transform; nothing repaints it.
        builder: (context, dx, child) => Transform.translate(offset: Offset(dx, 0), child: child),
        child: const Center(
          child: RepaintBoundary(
            child: SizedBox(width: 120, height: 60, child: Glass(radius: 30, child: SizedBox.expand())),
          ),
        ),
      ),
    );
    expect(debugGlassOutOfPlace(), isEmpty);
    shift.value = 40;
    await tester.pump();
    await tester.pump();
    expect(debugGlassOutOfPlace(), isEmpty);
  });

  testWidgets('lists bounce at their ends: no stretch to draw the cards into a layer', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.glass));
    expect(find.byType(StretchingOverscrollIndicator), findsNothing);
    expect(find.byType(GlowingOverscrollIndicator), findsNothing);
    await tester.fling(find.byType(CustomScrollView), const Offset(0, -300), 3000);
    await tester.pump(const Duration(milliseconds: 16));
    expect(find.byType(ImageFiltered), findsNothing);
    await settle(tester);
    expect(debugGlassOutOfPlace(), isEmpty);
  });
}
