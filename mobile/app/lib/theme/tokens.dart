import 'package:material_ui/material_ui.dart';

import 'palette.g.dart';

export 'palette.g.dart';

/// What the phone draws with (docs/DESIGN-mobile.md §10, §11): the desktop's
/// semantic colors, the phone's two aliases of them, and its type. Read them
/// with [Tokens.of]; colors are written nowhere else (test/sync_test.dart).
///
/// Sizes are logical pixels of the design canvas, a 390 × 844 phone.
@immutable
class Tokens extends ThemeExtension<Tokens> {
  const Tokens({required this.dark, required this.color, this.fallback});

  final bool dark;
  final Palette color;

  /// Families after the embedded ones: none on a phone, which falls back to
  /// its system font for Chinese (DESIGN §6.1); a CJK font in the tests.
  final List<String>? fallback;

  static const sans = 'Phroura Sans';
  static const mono = 'Phroura Mono';

  static const darkTokens = Tokens(dark: true, color: Palette.dark);
  static const lightTokens = Tokens(dark: false, color: Palette.light);

  static Tokens of(BuildContext context) => Theme.of(context).extension<Tokens>()!;

  // The phone's aliases (§10.1). Light is the other way round: the light
  // page is the brightest, and bubbles and cards are a step darker.

  /// The page under everything.
  Color get page => dark ? color.base : color.stage;

  /// Bubbles, avatars, code and solid cards: one step off the page.
  Color get surface => dark ? color.stage : color.base;

  /// A chip's fill on the page or on glass.
  Color get chip => color.text.withValues(alpha: dark ? .06 : .045);

  /// Over a picture (an upload's progress, "+n" on a thumbnail): a dark veil
  /// and light marks in both themes. What is under it is a picture, not the
  /// page, so the page's scrim and inverse ink do not hold their contrast.
  Color get veil => Palette.dark.base.withValues(alpha: .55);
  Color get onVeil => Palette.dark.text;

  // Type (§11). Weights are 400, 500 and 600 only; figures that change
  // (timers, counts, line counts) use [figures].

  /// The tab pages' big title: the largest text in the app.
  TextStyle get largeTitle => _sans(32, FontWeight.w600, 1.15, letterSpacing: -.32);

  /// A sub-page's centered title.
  TextStyle get title => _sans(17, FontWeight.w600, 1.3);

  /// The first line of a list row.
  TextStyle get rowTitle => _sans(15.5, FontWeight.w500, 1.3);

  /// Text of the interface.
  TextStyle get body => _sans(15, FontWeight.w400, 1.4);

  /// The Chat's text: a step larger than the desktop's Chat.
  TextStyle get chat => _sans(16, FontWeight.w400, 1.6);

  /// Capsules, buttons, segments.
  TextStyle get control => _sans(14, FontWeight.w500, 1.3);

  /// Second lines, counts, notes.
  TextStyle get callout => _sans(13.5, FontWeight.w400, 1.35);

  /// Small print.
  TextStyle get caption => _sans(12.5, FontWeight.w400, 1.4);

  /// The navigation's labels.
  TextStyle get label => _sans(11, FontWeight.w500, 1.2);

  /// Monospace, for code, paths and commands.
  TextStyle monoText(double size, {FontWeight weight = FontWeight.w400, double height = 1.45}) => TextStyle(
    fontFamily: mono,
    fontFamilyFallback: fallback,
    fontSize: size,
    fontWeight: weight,
    height: height,
    // Set, or Material's 0.25 comes through and code no longer lines up.
    letterSpacing: 0,
    color: color.text,
    fontFeatures: const [FontFeature.tabularFigures()],
  );

  /// Timers, counts and times in a row.
  TextStyle get figures => monoText(12, height: 1.3);

  TextStyle _sans(double size, FontWeight weight, double height, {double letterSpacing = 0}) => TextStyle(
    fontFamily: sans,
    fontFamilyFallback: fallback,
    fontSize: size,
    fontWeight: weight,
    height: height,
    letterSpacing: letterSpacing,
    color: color.text,
  );

  Tokens withFallback(List<String>? fallback) => Tokens(dark: dark, color: color, fallback: fallback);

  @override
  Tokens copyWith() => this;

  @override
  Tokens lerp(Tokens? other, double t) => t < .5 ? this : (other ?? this);
}

/// The floating layer's measures (§2.2, canvas row D). The shell places the
/// layer; pages read [FloatingInsets] to keep their content clear of it.
abstract final class Floating {
  /// Between the floating layer and the screen's edges.
  static const edge = 16.0;

  /// The least gap between two floating things, or one and the edge.
  static const gap = 12.0;

  /// Top controls: their row's top below the status bar, and their height.
  static const top = 12.0;
  static const control = 44.0;

  /// The navigation: width, height, inner padding, and its bottom above the
  /// gesture bar.
  static const navWidth = 288.0;
  static const navHeight = 62.0;
  static const navPadding = 4.0;
  static const navBottom = 28.0;

  /// The activity strip over the navigation (§4).
  static const stripHeight = 46.0;

  /// Anything tappable is at least this big (§1 principle 5).
  static const target = 44.0;
}

/// Lengths shared by pages.
abstract final class Space {
  /// A tab page's title block: its padding.
  static const titleTop = 6.0;
  static const titleSide = 20.0;
  static const titleBottom = 14.0;

  /// List rows and cards from the screen's edge.
  static const row = 16.0;

  /// Solid cards inset from the screen's edge.
  static const card = 12.0;
}

/// The ThemeData that carries [Tokens] and points Material at them.
ThemeData themeData(Tokens t) {
  final c = t.color;
  final scheme = ColorScheme(
    brightness: t.dark ? Brightness.dark : Brightness.light,
    primary: c.inverse,
    onPrimary: c.onInverse,
    secondary: c.inverse,
    onSecondary: c.onInverse,
    error: c.danger,
    onError: c.onInverse,
    surface: t.page,
    onSurface: c.text,
    outline: c.border,
    outlineVariant: c.hairline,
    surfaceContainerHighest: t.surface,
  );
  return ThemeData(
    useMaterial3: true,
    colorScheme: scheme,
    fontFamily: Tokens.sans,
    fontFamilyFallback: t.fallback,
    scaffoldBackgroundColor: t.page,
    splashFactory: NoSplash.splashFactory,
    highlightColor: c.stateActive,
    textSelectionTheme: TextSelectionThemeData(cursorColor: c.text, selectionColor: c.selection),
    dividerTheme: DividerThemeData(color: c.hairline, thickness: 1, space: 1),
    extensions: [t],
  );
}
