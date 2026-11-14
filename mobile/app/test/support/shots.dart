import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/app.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';

/// The design canvas's phone, and a density near the user's.
const phone = Size(390, 844);
const dpr = 3.0;

/// The status bar and gesture bar a phone reserves.
const phonePadding = EdgeInsets.only(top: 32, bottom: 16);

/// Where shots go: PHROURA_SHOTS, or build/shots.
String get shotDir => Platform.environment['PHROURA_SHOTS'] ?? 'build/shots';

bool _fontsLoaded = false;
ui.FragmentProgram? _program;

/// The test engine draws text in boxes. Load the app's own fonts, a CJK font
/// for what a phone takes from its system font, and Material's icons.
Future<void> loadFonts(WidgetTester tester) async {
  if (_fontsLoaded) return;
  // The futures are made inside runAsync: one made in the test's fake-async
  // zone never completes for a listener in the real one.
  Future<void> load(String family, List<String> paths) => tester.runAsync(() {
    final loader = FontLoader(family);
    for (final path in paths) {
      loader.addFont(Future.value(ByteData.view(File(path).readAsBytesSync().buffer)));
    }
    return loader.load();
  });
  await load('Phroura Sans', [
    'assets/fonts/phroura-sans-regular.ttf',
    'assets/fonts/phroura-sans-medium.ttf',
    'assets/fonts/phroura-sans-semibold.ttf',
  ]);
  await load('Phroura Mono', ['assets/fonts/phroura-mono-regular.ttf', 'assets/fonts/phroura-mono-bold.ttf']);
  await load('TestCJK', [_cjkFont]);
  final sdk = Platform.environment['FLUTTER_ROOT'] ?? '${Platform.environment['HOME']}/sdk/flutter';
  await load('MaterialIcons', ['$sdk/bin/cache/artifacts/material_fonts/MaterialIcons-Regular.otf']);
  _fontsLoaded = true;
}

const _cjkFont = '/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc';
const testFallback = ['TestCJK'];

/// shaders/bevel.frag, when the test engine can run it (flutter test
/// --enable-impeller); null otherwise, and the glass is solid.
Future<ui.FragmentProgram?> loadProgram(WidgetTester tester) async {
  if (!ui.ImageFilter.isShaderFilterSupported) return null;
  return _program ??= await tester.runAsync(() => ui.FragmentProgram.fromAsset('shaders/bevel.frag'));
}

/// Whether this run draws real glass: run with --enable-impeller.
bool get glassAvailable => ui.ImageFilter.isShaderFilterSupported;

/// Sets the view to a phone and pumps the app over [store].
Future<void> pumpApp(
  WidgetTester tester,
  PhoneStore store, {
  Widget? home,
  Locale locale = const Locale('zh'),
  Size size = phone,
  double textScale = 1,
}) async {
  tester.view.devicePixelRatio = dpr;
  tester.view.physicalSize = size * dpr;
  tester.view.padding = FakeViewPadding(top: phonePadding.top * dpr, bottom: phonePadding.bottom * dpr);
  // As on a phone: viewPadding is the bars themselves, padding what the
  // keyboard leaves of them.
  tester.view.viewPadding = FakeViewPadding(top: phonePadding.top * dpr, bottom: phonePadding.bottom * dpr);
  tester.platformDispatcher.textScaleFactorTestValue = textScale;
  addTearDown(tester.view.reset);
  addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
  await loadFonts(tester);
  final program = await loadProgram(tester);
  await tester.pumpWidget(
    PhrouraApp(store: store, program: program, locale: locale, fallback: testFallback, home: home),
  );
  await settle(tester);
}

/// Lets transitions finish. Not pumpAndSettle: spinners never settle.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 6; i++) {
    await tester.pump(const Duration(milliseconds: 200));
  }
}

/// Writes what the app draws now to `$shotDir/<name>.png`.
///
/// Tests draw shadows without blur (debugDisableShadows); a shot turns the
/// blur on for one frame, and back off before the test's own checks.
Future<void> shot(WidgetTester tester, String name) async {
  debugDisableShadows = false;
  void repaint(RenderObject o) {
    o.markNeedsPaint();
    o.visitChildren(repaint);
  }

  repaint(tester.binding.renderViews.first);
  await tester.pump();
  try {
    await _capture(tester, name);
  } finally {
    debugDisableShadows = true;
  }
}

Future<void> _capture(WidgetTester tester, String name) async {
  await tester.runAsync(() async {
    // The root layer is in physical pixels: it carries the view's scale.
    final view = tester.binding.renderViews.first;
    final layer = view.debugLayer! as OffsetLayer;
    final image = await layer.toImage(Offset.zero & view.size * dpr);
    final data = (await image.toByteData(format: ui.ImageByteFormat.png))!;
    File('$shotDir/$name.png')
      ..createSync(recursive: true)
      ..writeAsBytesSync(data.buffer.asUint8List());
  });
}

/// Each combination the reference shots cover (DESIGN-mobile §9.4, §10.1):
/// dark and light, glass (with --enable-impeller) and solid.
List<(String, ThemeChoice, GlassMaterial)> get looks => [
  for (final theme in [ThemeChoice.dark, ThemeChoice.light])
    for (final m in [if (glassAvailable) GlassMaterial.glass, GlassMaterial.solid])
      ('${theme.name}-${m.name}', theme, m),
];

/// A fake store with these settings.
PhoneStore storeFor(Scenario s, ThemeChoice theme, GlassMaterial material) => fakeStore(
  s,
  settings: AppSettings(theme: theme, material: material),
);
