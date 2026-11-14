import 'dart:ui' as ui;

import 'package:material_ui/material_ui.dart';

import 'tokens.dart';

/// The material tokens of DESIGN-mobile §9 (ADR-0049, ADR-0051): the phone's
/// own, not in the desktop's internal/ui/theme. Values from spike S23's
/// ninth build, which the user approved on the phone.
@immutable
class GlassStyle {
  const GlassStyle._({
    required this.isDark,
    required this.slab,
    required this.slabStrong,
    required this.lens,
    required this.lensSolid,
    required this.ambient,
    required this.shadow,
    required this.lensShadow,
    required this.patchShadow,
    required this.warm,
  });

  final bool isDark;

  /// A pane's body: its color, and in its alpha how much of the backdrop it
  /// holds back (shaders/bevel.frag tints with it). Strong is the panel's.
  final Color slab, slabStrong;

  /// The selected tab's patch, inside a pane; and the opaque fallback's.
  final Color lens, lensSolid;

  /// The faint light at the top of the page (§9.5).
  final Color ambient;

  /// Only one wide, soft shadow under a pane: a tight one is a dark outline
  /// on a dark page (§9.2, "不要的").
  final BoxShadow shadow;

  /// Under the moving lens of the tabs, and under the patch at rest.
  final BoxShadow lensShadow, patchShadow;

  /// The rim light on what waits for you: kiln red, in the dark lifted so it
  /// reads as light and not as paint. The approved values of S23's ninth build.
  final Color warm;

  static const dark = GlassStyle._(
    isDark: true,
    slab: Color(0xAD2B2A28),
    slabStrong: Color(0xD6282725),
    lens: Color(0x24F5F4EF),
    lensSolid: Color(0x16F5F4EF),
    ambient: Color(0x16F5F4EF),
    shadow: BoxShadow(color: Color(0x80000000), offset: Offset(0, 16), blurRadius: 36),
    lensShadow: BoxShadow(color: Color(0x38000000), offset: Offset(0, 6), blurRadius: 16),
    patchShadow: BoxShadow(color: Color(0x1F000000), offset: Offset(0, 1), blurRadius: 3),
    warm: Color(0xFFF0967D),
  );

  static const light = GlassStyle._(
    isDark: false,
    slab: Color(0xADFFFFFF),
    slabStrong: Color(0xD1FDFCFA),
    lens: Color(0x141A1918),
    lensSolid: Color(0x131A1918),
    ambient: Color(0xF2E5E2D9),
    shadow: BoxShadow(color: Color(0x29463C28), offset: Offset(0, 14), blurRadius: 32),
    lensShadow: BoxShadow(color: Color(0x24463C28), offset: Offset(0, 6), blurRadius: 16),
    patchShadow: BoxShadow(color: Color(0x14463C28), offset: Offset(0, 1), blurRadius: 3),
    warm: Color(0xFFBA5943),
  );

  static GlassStyle of(BuildContext context) => Tokens.of(context).dark ? dark : light;

  /// The opaque fallback's stroke on what waits for you (§9.4).
  Color warmStroke(Palette p) => p.accentDot.withValues(alpha: .5);

  // shaders/bevel.frag's parameters, logical px.

  /// How much the backdrop blurs: what is under a pane is soft but still text.
  static const sigma = 1.6;
  static const saturation = 1.6;

  /// The rim: how wide, and how far in it reaches for what it shows.
  static const rim = 3.4;
  static const reach = 26.0;

  /// The rim light's strength, dark and light.
  double get spec => isDark ? .16 : .5;

  static ui.ImageFilter blur(double sigma) =>
      ui.ImageFilter.blur(sigmaX: sigma, sigmaY: sigma, tileMode: TileMode.clamp);
}
