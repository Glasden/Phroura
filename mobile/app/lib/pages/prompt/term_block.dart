import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show ChatColor, ChatSpan, TextSafe;

import '../../state/prompt.dart';
import '../../theme/tokens.dart';

/// The rows of a box, in a solid block (DESIGN-mobile §6.2): Base, the
/// terminal's monospace, colors mapped to the phone's terminal palette. Long
/// rows wrap and their continuations are indented two cells, never scrolled
/// sideways: a command's tail must not hide off screen. Full-width rules are
/// hairlines. [collapsed] shows the start and fades out at the bottom.
class TermBlock extends StatelessWidget {
  const TermBlock(this.lines, {super.key, this.collapsed = false, this.semanticLabel});

  final List<TermLine> lines;
  final bool collapsed;
  final String? semanticLabel;

  /// Rows past this many collapse (§6.2: "多于七八行").
  static const collapseAfter = 8;

  /// How much of a collapsed block shows, and how much of it fades.
  static const collapsedHeight = 168.0;
  static const fade = .45;

  static const size = 12.0;
  static const lineHeight = 1.55;
  static const radius = 16.0;
  static const padding = EdgeInsets.fromLTRB(12, 10, 12, 10);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final rows = dedent(lines);
    Widget body = Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: [for (final l in rows) _Row(l)]);
    if (collapsed) {
      body = ConstrainedBox(
        constraints: const BoxConstraints(maxHeight: collapsedHeight),
        child: ClipRect(
          child: Stack(
            children: [
              SingleChildScrollView(physics: const NeverScrollableScrollPhysics(), child: body),
              Positioned(
                left: 0,
                right: 0,
                bottom: 0,
                height: collapsedHeight * fade,
                child: IgnorePointer(
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      gradient: LinearGradient(
                        begin: Alignment.topCenter,
                        end: Alignment.bottomCenter,
                        colors: [t.color.base.withValues(alpha: 0), t.color.base],
                      ),
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      );
    }
    return Semantics(
      container: true,
      label: semanticLabel,
      child: DecoratedBox(
        decoration: BoxDecoration(color: t.color.base, borderRadius: BorderRadius.circular(radius)),
        child: Padding(padding: padding, child: body),
      ),
    );
  }

  /// The rows that count for "expand all n rows": rules aside.
  static int countRows(List<TermLine> lines) => lines.where((l) => !isRule(lineText(l))).length;
}

/// The block's monospace at [TermBlock.size].
TextStyle termStyle(Tokens t) =>
    t.monoText(TermBlock.size, height: TermBlock.lineHeight).copyWith(color: t.color.textSecondary, letterSpacing: 0);

class _Row extends StatelessWidget {
  const _Row(this.line);
  final TermLine line;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final text = lineText(line);
    if (isRule(text)) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 5),
        child: SizedBox(height: 1, child: ColoredBox(color: t.color.border)),
      );
    }
    final base = termStyle(t);
    if (text.trim().isEmpty) return _Hanging(TextSpan(style: base, text: ' '));
    // A row whose runs share one background (a diff's) is painted across its
    // width, not behind the glyphs only.
    final bgs = {
      for (final s in line)
        if (s.text.trim().isNotEmpty) s.reverse ? null : s.bg,
    };
    final rowBg = bgs.length == 1 && bgs.first != null ? termColor(bgs.first, t.color, background: true) : null;
    final span = TextSpan(
      style: base,
      children: [for (final s in line) TextSpan(text: _cell(s.text), style: _style(s, t, rowBg == null))],
    );
    final row = _Hanging(span);
    return rowBg == null ? row : ColoredBox(color: rowBg, child: row);
  }

  /// A run's words, untrusted: layout kept (the terminal's alignment is
  /// content), invisible characters out, all on its row.
  static String _cell(String s) => TextSafe.reading(s).replaceAll(_breaks, ' ');
  static final _breaks = RegExp('[\n\t]');

  static TextStyle _style(ChatSpan s, Tokens t, bool ownBg) {
    final p = t.color;
    final fg = termColor(s.fg, p, background: false);
    var color = s.dim ? p.textMuted : (fg ?? (s.bold ? p.text : null));
    Color? bg = ownBg ? termColor(s.bg, p, background: true) : null;
    if (s.reverse) {
      bg = color ?? p.textSecondary;
      color = p.base;
    }
    return TextStyle(
      color: color,
      backgroundColor: bg,
      fontWeight: s.bold ? FontWeight.w700 : null,
      fontStyle: s.italic ? FontStyle.italic : null,
      decoration: s.underline ? TextDecoration.underline : null,
      decorationColor: color,
    );
  }
}

/// A row that wraps with a hanging indent of two cells (§6.2: "续行缩进两格").
class _Hanging extends StatelessWidget {
  const _Hanging(this.span);
  final TextSpan span;

  @override
  Widget build(BuildContext context) {
    final scaler = MediaQuery.textScalerOf(context);
    final locale = Localizations.maybeLocaleOf(context);
    return LayoutBuilder(
      builder: (context, box) {
        Widget rich(TextSpan s, {bool wrap = true}) =>
            RichText(text: s, textScaler: scaler, locale: locale, softWrap: wrap);
        final tp = TextPainter(text: span, textDirection: TextDirection.ltr, textScaler: scaler, locale: locale)
          ..layout(maxWidth: box.maxWidth);
        final lines = tp.computeLineMetrics();
        if (lines.length <= 1) {
          tp.dispose();
          return rich(span);
        }
        final cut = tp.getLineBoundary(const TextPosition(offset: 0)).end;
        final cell = TextPainter(
          text: TextSpan(text: '00', style: span.style),
          textDirection: TextDirection.ltr,
          textScaler: scaler,
        )..layout();
        final indent = cell.width;
        tp.dispose();
        cell.dispose();
        final (head, tail) = _split(span, cut);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            rich(head, wrap: false),
            Padding(
              padding: EdgeInsets.only(left: indent),
              child: rich(tail),
            ),
          ],
        );
      },
    );
  }

  /// [root]'s runs before and after [at], the tail without its leading spaces.
  static (TextSpan, TextSpan) _split(TextSpan root, int at) {
    final head = <InlineSpan>[], tail = <InlineSpan>[];
    var pos = 0;
    for (final c in root.children ?? const <InlineSpan>[]) {
      final s = c as TextSpan;
      final text = s.text ?? '';
      if (pos + text.length <= at) {
        head.add(s);
      } else if (pos >= at) {
        tail.add(s);
      } else {
        head.add(TextSpan(text: text.substring(0, at - pos), style: s.style));
        tail.add(TextSpan(text: text.substring(at - pos), style: s.style));
      }
      pos += text.length;
    }
    while (tail.isNotEmpty) {
      final first = tail.first as TextSpan;
      final trimmed = (first.text ?? '').trimLeft();
      if (trimmed.isNotEmpty) {
        tail[0] = TextSpan(text: trimmed, style: first.style);
        break;
      }
      tail.removeAt(0);
    }
    return (TextSpan(style: root.style, children: head), TextSpan(style: root.style, children: tail));
  }
}

/// A color read off the pane, on the phone's terminal palette (§6.2). The
/// sixteen colors map to theirs; the rest go by hue to the nearest of them,
/// grays to the block's own text. Backgrounds are a faint wash of the color.
Color? termColor(ChatColor? c, Palette p, {required bool background}) {
  if (c == null) return null;
  const wash = .16;
  final i = c.index;
  // Out of range, or not #rrggbb: the default color.
  if (i != null && (i < 0 || i > 255)) return null;
  final hex = c.rgb;
  if (i == null && (hex == null || !_hex.hasMatch(hex))) return null;
  if (i != null && i < 16) {
    // Black and white mean the terminal's own colors on either theme.
    if (background) return (i == 0 || i == 7 || i == 8 || i == 15) ? null : p.ansi[i].withValues(alpha: wash);
    if (i == 7 || i == 15) return null;
    return i == 8 ? p.textMuted : p.ansi[i];
  }
  final rgb = i != null ? _xterm(i) : int.parse(hex!.substring(1), radix: 16);
  final r = (rgb >> 16) & 255, g = (rgb >> 8) & 255, b = rgb & 255;
  final hi = math.max(r, math.max(g, b)), lo = math.min(r, math.min(g, b)), d = hi - lo;
  final saturated = background ? d >= 14 : d >= 24 && d / hi >= .25;
  if (!saturated) {
    if (background) return null;
    final v = hi / 255;
    return v > .8 || v < .25 ? null : p.textMuted;
  }
  double hue;
  if (hi == r) {
    hue = 60 * (((g - b) / d) % 6);
  } else if (hi == g) {
    hue = 60 * ((b - r) / d + 2);
  } else {
    hue = 60 * ((r - g) / d + 4);
  }
  if (hue < 0) hue += 360;
  final n = hue < 20 || hue >= 330
      ? 1
      : hue < 70
      ? 3
      : hue < 160
      ? 2
      : hue < 200
      ? 6
      : hue < 260
      ? 4
      : 5;
  return background ? p.ansi[n].withValues(alpha: wash) : p.ansi[n];
}

final _hex = RegExp(r'^#[0-9a-fA-F]{6}$');

/// xterm's 256 colors past the sixteen, as 0xRRGGBB.
int _xterm(int i) {
  if (i >= 232) {
    final v = 8 + 10 * (i - 232);
    return v << 16 | v << 8 | v;
  }
  final n = i - 16;
  int level(int x) => x == 0 ? 0 : 55 + 40 * x;
  return level(n ~/ 36) << 16 | level((n ~/ 6) % 6) << 8 | level(n % 6);
}
