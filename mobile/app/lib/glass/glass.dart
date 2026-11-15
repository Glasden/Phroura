import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/scheduler.dart';
import 'package:material_ui/material_ui.dart';

import '../theme/glass_style.dart';
import '../theme/tokens.dart';

/// Which material the floating layer is (docs/DESIGN-mobile.md §9).
enum GlassMaterial {
  /// The bevelled glass of ADR-0051 (shaders/bevel.frag).
  glass,

  /// The opaque fallback (§9.4): Overlay, a Border stroke, the same layout,
  /// corners and shadow.
  solid,
}

/// What every [Glass] under it draws with. The app puts one over everything;
/// glass falls back to solid when the program is missing or the device has no
/// shader filters.
class GlassScope extends InheritedWidget {
  const GlassScope({super.key, required super.child, required this.material, this.program, this.light});

  final GlassMaterial material;

  /// shaders/bevel.frag, loaded at start.
  final ui.FragmentProgram? program;

  /// Where the light is, from the phone's tilt ([restLight] until it says):
  /// x right, y down, z out of the screen, a unit vector.
  final ValueListenable<List<double>>? light;

  /// Whether panes are glass: chosen, and the device can.
  bool get shader => material == GlassMaterial.glass && program != null && ui.ImageFilter.isShaderFilterSupported;

  static GlassScope of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<GlassScope>() ??
      const GlassScope(material: GlassMaterial.solid, child: SizedBox());

  @override
  bool updateShouldNotify(GlassScope old) => old.material != material || old.program != program || old.light != light;
}

/// Where the light is before the phone says how it is held: upright, the sky
/// above the top of the screen and a little in front of it.
const restLight = [0.0, -.82, .57];

/// One pane of the floating layer (§9.1, §9.2): a dark, lightly frosted body
/// and a narrow rim that bends what is under the pane's middle out to its
/// edge, lit by a thin glow that follows the phone's tilt.
///
/// Panes under one [BackdropGroup] are drawn as one shader, filtered once
/// (§9.2: at most eight a group). Put the floating layer of a screen in one
/// group, and glass inside scrolling content in a group of its own.
///
/// The shader is given where the pane is on the screen, so a pane redraws
/// whenever it moves: with its route's transitions and the scroll views it
/// is in, and, a frame late, with anything else that moves it without
/// repainting it.
class Glass extends StatelessWidget {
  const Glass({
    super.key,
    required this.child,
    required this.radius,
    this.padding = EdgeInsets.zero,
    this.strong = false,
    this.warm = false,
    this.warmth,
    this.lift,
    this.moving,
    this.fade = 1,
    this.content,
  });

  final Widget child;
  final double radius;
  final EdgeInsets padding;

  /// How much of its material is there, 0 to 1: part way, what is under it
  /// shows through. Never fade glass with an Opacity above it: between 0 and
  /// 1 an Opacity is a layer of its own, and a pane inside it has nothing
  /// under it to filter, so its material is missing until the fade ends.
  /// Part way a pane filters on its own, which costs a frame's worth on a
  /// large one: big panes come and go by changing shape (DESIGN-mobile §9.2),
  /// and fade only all at once, 0 or 1, where another pane takes their place.
  final double fade;

  /// How much of the content shows, 0 to 1; [fade] when null. It fades with
  /// an Opacity inside the pane: glass in it would lose its material, so
  /// such glass goes beside the pane.
  final double? content;

  /// The panel's glass: denser, for paragraphs on it.
  final bool strong;

  /// Lit in kiln red: it waits for you (§10.2).
  final bool warm;

  /// How far its light has turned kiln red, 0 to 1, for a pane that turns
  /// warm or back while it shows (the activity strip peeking out); [warm]
  /// when null.
  final double? warmth;

  /// How far a pressed pane has risen, 0 to 1 ([Pressable]): its light grows.
  final ValueListenable<double>? lift;

  /// What else moves or scales it without repainting it, so that its group
  /// redraws in the same frame: a transform above it that animates (the
  /// activity strip growing out of nothing).
  final Listenable? moving;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final s = GlassStyle.of(context);
    final scope = GlassScope.of(context);
    final rr = BorderRadius.circular(radius);
    final f = fade.clamp(0.0, 1.0);
    final shown = (this.content ?? f).clamp(0.0, 1.0);
    // Always the same shape, faded or not: the content keeps its elements
    // (the input's field, and so the keyboard).
    final content = Opacity(
      opacity: shown,
      child: Padding(padding: padding, child: child),
    );
    final w = (warmth ?? (warm ? 1.0 : 0.0)).clamp(0.0, 1.0);
    if (!scope.shader) {
      return DecoratedBox(
        decoration: BoxDecoration(
          color: _faded(t.color.overlay, f),
          borderRadius: rr,
          border: Border.all(color: _faded(Color.lerp(t.color.border, s.warmStroke(t.color), w)!, f)),
          boxShadow: [_fadedShadow(s.shadow, f)],
        ),
        child: content,
      );
    }
    final dpr = MediaQuery.devicePixelRatioOf(context);
    final slab = strong ? s.slabStrong : s.slab;
    return CustomPaint(
      painter: _OuterShadow(radius, [_fadedShadow(s.shadow, f)]),
      child: ClipRRect(
        borderRadius: rr,
        child: _BevelBackdrop(
          program: scope.program!,
          sigma: GlassStyle.sigma,
          fade: f,
          content: shown > 0,
          dpr: dpr,
          globals: [GlassStyle.saturation, s.spec, 0],
          light: scope.light,
          repaint: Listenable.merge([_moves(context), lift, moving, scope.light]),
          backdropKey: BackdropGroup.of(context)?.backdropKey,
          pane: (scale) => [
            radius * dpr * scale, GlassStyle.rim * dpr * scale, GlassStyle.reach * dpr * scale, 1, //
            s.warm.r, s.warm.g, s.warm.b, 1 + .8 * (lift?.value ?? 0).clamp(0.0, 1.2),
            slab.r, slab.g, slab.b, slab.a,
            w, 0, 0, 0,
          ],
          child: content,
        ),
      ),
    );
  }
}

/// The tabs' selection while it moves (§12): a clear lens over the bar that
/// shows what is under it larger, its light and bending growing with [lift].
/// Without the shader it is a lit pill.
class GlassLens extends StatelessWidget {
  const GlassLens({super.key, required this.radius, required this.lift, this.fade = 1});
  final double radius;
  final ValueListenable<double> lift;

  /// How much of it is there, as [Glass.fade].
  final double fade;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final s = GlassStyle.of(context);
    final scope = GlassScope.of(context);
    final rr = BorderRadius.circular(radius);
    final f = fade.clamp(0.0, 1.0);
    if (!scope.shader) {
      return DecoratedBox(
        decoration: BoxDecoration(
          color: _faded(s.lensSolid, f),
          borderRadius: rr,
          border: Border.all(color: _faded(t.color.border, f)),
        ),
      );
    }
    final dpr = MediaQuery.devicePixelRatioOf(context);
    return CustomPaint(
      painter: _OuterShadow(radius, [_fadedShadow(s.lensShadow, f)]),
      child: ClipRRect(
        borderRadius: rr,
        child: _BevelBackdrop(
          program: scope.program!,
          sigma: 0,
          fade: f,
          dpr: dpr,
          globals: [1.15, s.spec, 0],
          light: scope.light,
          repaint: Listenable.merge([_moves(context), lift, scope.light]),
          pane: (scale) {
            // A narrow rim that bends, a top that shows a little larger, no
            // tint: the lens is clear. Its rim reaches in only a little, or it
            // shows bits of the labels on its edge.
            final k = lift.value;
            return [
              radius * dpr * scale,
              6 * dpr * scale,
              5 * dpr * scale * k,
              1 + .18 * k,
              1,
              1,
              1,
              .5 + .7 * k,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
              0,
            ];
          },
          child: const SizedBox.expand(),
        ),
      ),
    );
  }
}

Color _faded(Color c, double f) => c.withValues(alpha: c.a * f);

BoxShadow _fadedShadow(BoxShadow s, double f) => f >= 1 ? s : s.copyWith(color: _faded(s.color, f));

/// What moves a pane without repainting it, so that it is told: its route's
/// transitions (the page's layer slides as a whole) and the scroll views it
/// is in (a list's rows may be layers of their own).
Listenable _moves(BuildContext context) {
  final route = ModalRoute.of(context);
  final scrolls = <Listenable>[];
  var s = Scrollable.maybeOf(context);
  while (s != null) {
    scrolls.add(s.position);
    s = s.context.findAncestorStateOfType<ScrollableState>();
  }
  return Listenable.merge([route?.animation, route?.secondaryAnimation, ...scrolls]);
}

/// The selected tab or segment inside a pane at rest: a brighter patch.
class Lens extends StatelessWidget {
  const Lens({super.key, required this.child, required this.radius, this.fade = 1});
  final Widget child;
  final double radius;

  /// How much of it shows. Its colors fade instead of an Opacity: an Opacity
  /// between 0 and 1 is a layer of its own inside the glass, which may cost
  /// the group its shared filter.
  final double fade;

  @override
  Widget build(BuildContext context) {
    final s = GlassStyle.of(context);
    final solid = !GlassScope.of(context).shader;
    final f = fade.clamp(0.0, 1.0);
    Color faded(Color c) => c.withValues(alpha: c.a * f);
    return DecoratedBox(
      decoration: BoxDecoration(
        color: faded(solid ? Tokens.of(context).color.stateActive : s.lens),
        borderRadius: BorderRadius.circular(radius),
        boxShadow: solid ? null : [s.patchShadow.copyWith(color: faded(s.patchShadow.color))],
      ),
      child: child,
    );
  }
}

/// The page under the glass: Page with a faint neutral light at its top, so
/// there is something to see through (§9.5).
class GlassPage extends StatelessWidget {
  const GlassPage({super.key, required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final s = GlassStyle.of(context);
    // Color and gradient in one BoxDecoration: the gradient's shader replaces
    // the color, and the page would be transparent outside the light.
    return ColoredBox(
      color: Tokens.of(context).page,
      child: DecoratedBox(
        decoration: BoxDecoration(
          gradient: RadialGradient(
            center: const Alignment(0, -1.12),
            radius: 1.1,
            colors: [s.ambient, s.ambient.withValues(alpha: 0)],
            stops: const [0, .64],
          ),
        ),
        child: Material(type: MaterialType.transparency, child: child),
      ),
    );
  }
}

/// A shadow drawn only outside the pane: under a translucent pane, a shadow
/// inside would darken what the pane shows.
class _OuterShadow extends CustomPainter {
  _OuterShadow(this.radius, this.shadows);
  final double radius;
  final List<BoxShadow> shadows;

  @override
  void paint(Canvas canvas, Size size) {
    final rrect = RRect.fromRectAndRadius(Offset.zero & size, Radius.circular(radius));
    canvas.save();
    canvas.clipPath(
      Path.combine(
        PathOperation.difference,
        Path()..addRect((Offset.zero & size).inflate(80)),
        Path()..addRRect(rrect),
      ),
    );
    for (final s in shadows) {
      canvas.drawRRect(rrect.shift(s.offset).inflate(s.spreadRadius), s.toPaint());
    }
    canvas.restore();
  }

  @override
  bool shouldRepaint(_OuterShadow old) => old.radius != radius || !listEquals(old.shadows, shadows);
}

const _maxPanes = 8;

/// A pane in the bevel material. On its own it filters what is behind it;
/// with a [backdropKey] it draws with the other panes of its group as one
/// shader.
class _BevelBackdrop extends SingleChildRenderObjectWidget {
  const _BevelBackdrop({
    required super.child,
    required this.program,
    required this.sigma,
    required this.dpr,
    required this.globals,
    required this.pane,
    this.fade = 1,
    this.content = false,
    this.light,
    this.repaint,
    this.backdropKey,
  });

  final ui.FragmentProgram program;
  final double sigma, dpr;

  /// How much of the pane is there ([Glass.fade]). A pane part way filters on
  /// its own, its frost thinning with it; at 0 it draws no material.
  final double fade;

  /// Its content shows at 0 too (Glass.content).
  final bool content;

  /// u_sat, u_spec, u_debug.
  final List<double> globals;

  /// u_lx, u_ly, u_lz; [restLight] without it.
  final ValueListenable<List<double>>? light;

  /// This pane's u_shape, u_light, u_tint and u_warm, physical px, given how
  /// much it is scaled on the screen (a pressed button grows).
  final List<double> Function(double scale) pane;
  final Listenable? repaint;
  final BackdropKey? backdropKey;

  @override
  _RenderBevelBackdrop createRenderObject(BuildContext context) => _RenderBevelBackdrop(this);

  @override
  void updateRenderObject(BuildContext context, _RenderBevelBackdrop renderObject) => renderObject.config = this;
}

typedef _Made = (List<double>?, ui.ImageFilter?);

/// The filter for [panes], or [reuse]'s when nothing changed: the same filter
/// object every frame lets the engine see that it did not change.
(List<double>, ui.ImageFilter) _make(_BevelBackdrop c, List<_RenderBevelBackdrop> panes, {_Made reuse = (null, null)}) {
  final rects = <double>[], shapes = <double>[], lights = <double>[], tints = <double>[], warms = <double>[];
  for (final p in panes) {
    final f = p.paneFloats();
    p._drawn = Rect.fromLTRB(f[0], f[1], f[2], f[3]);
    rects.addAll(f.sublist(0, 4));
    shapes.addAll(f.sublist(4, 8));
    lights.addAll(f.sublist(8, 12));
    tints.addAll(f.sublist(12, 16));
    warms.addAll(f.sublist(16, 20));
  }
  for (final a in [rects, shapes, lights, tints, warms]) {
    a.addAll(List.filled(_maxPanes * 4 - a.length, 0.0));
  }
  final floats = [
    panes.length.toDouble(),
    ...c.globals,
    ...(c.light?.value ?? restLight),
    ...rects,
    ...shapes,
    ...lights,
    ...tints,
    ...warms,
  ];
  // Only a pane on its own fades (the group's are all there): its frost
  // thins with it, so that at the end nothing of it is left.
  final sigma = c.sigma * math.min(1.0, c.fade);
  final key = [...floats, sigma];
  if (reuse.$2 != null && listEquals(reuse.$1, key)) return (key, reuse.$2!);
  final shader = c.program.fragmentShader();
  // Index 0 and 1 are u_size, which the engine fills in.
  for (var i = 0; i < floats.length; i++) {
    shader.setFloat(2 + i, floats[i]);
  }
  final f = ui.ImageFilter.shader(shader, filterQuality: FilterQuality.low);
  final made = sigma <= 0 ? f : ui.ImageFilter.compose(outer: f, inner: GlassStyle.blur(sigma));
  assert(() {
    _debugDrawn[made] = [for (final p in panes) (p, p._drawn!)];
    return true;
  }());
  return (key, made);
}

final _debugDrawn = Expando<List<(_RenderBevelBackdrop, Rect)>>('drawn panes');

/// Panes some filter on the screen draws where they no longer are, in
/// physical px: "drawn ... is ...". Empty when every pane is drawn where it
/// is. Debug builds only.
@visibleForTesting
List<String> debugGlassOutOfPlace({double tolerance = .5}) {
  final out = <String>[];
  for (final p in _RenderBevelBackdrop._live) {
    final filter = p.layer?.filter;
    if (!p.attached || p.layer?.attached != true || filter == null) continue;
    for (final (q, drawn) in _debugDrawn[filter] ?? const <(_RenderBevelBackdrop, Rect)>[]) {
      if (!q.attached || !q.hasSize) continue;
      final now = q._onScreen();
      if (!_near(drawn, now, tolerance)) out.add('${q.size} drawn $drawn is $now');
    }
  }
  return out;
}

/// Panes faded part way by an Opacity above them: their material is missing
/// while it lasts, as an Opacity is a layer with nothing under the pane to
/// filter (Glass.fade). Debug builds only.
@visibleForTesting
List<String> debugGlassUnderOpacity() {
  final out = <String>[];
  for (final p in _RenderBevelBackdrop._live) {
    if (!p.attached || !p.hasSize || !p._onStage()) continue;
    for (var a = p.parent; a != null; a = a.parent) {
      final o = a is RenderOpacity
          ? a.opacity
          : a is RenderAnimatedOpacity
          ? a.opacity.value
          : null;
      if (o != null && o > 0 && o < 1) {
        out.add('${p.size} under $a');
        break;
      }
    }
  }
  return out;
}

/// Panes faded part way, each filtering on its own (Glass.fade), with their
/// sizes: fine for a small one, a frame's worth on a big one. Debug builds
/// only.
@visibleForTesting
List<Size> debugGlassFadingPanes() => [
  for (final p in _RenderBevelBackdrop._live)
    if (p.attached && p.hasSize && p._config.fade > 0 && p._config.fade < 1 && p._onStage()) p.size,
];

/// Panes a group's filter draws that are not drawn themselves (hidden, faded
/// out, fading on their own): each takes the edge of a pane it overlaps.
/// Debug builds only.
@visibleForTesting
List<String> debugGlassHiddenInGroups() {
  final out = <String>{};
  for (final p in _RenderBevelBackdrop._live) {
    final k = p._config.backdropKey;
    for (final q in (k == null ? null : _fields[k])?._used ?? const <_RenderBevelBackdrop>[]) {
      if (!q.attached || q._config.fade < 1 || !q._onStage()) {
        out.add('${q.hasSize ? q.size : null}, fade ${q._config.fade}');
      }
    }
  }
  return out.toList();
}

bool _near(Rect a, Rect b, [double tolerance = .5]) =>
    (a.left - b.left).abs() <= tolerance &&
    (a.top - b.top).abs() <= tolerance &&
    (a.right - b.right).abs() <= tolerance &&
    (a.bottom - b.bottom).abs() <= tolerance;

/// The panes of one BackdropGroup. Each pushes the same filter, made from all
/// their rects, so Impeller filters the group's capture once (a backdrop id
/// whose filters are all equal). Filtering pane by pane halves the frame rate
/// at 144 Hz (S23).
class _Field {
  final members = <_RenderBevelBackdrop>[];
  _Made _made = (null, null);

  /// The panes [_made] draws.
  List<_RenderBevelBackdrop> _used = const [];
  bool _checking = false;

  /// The panes the group's filter draws: those there whole and painted. The
  /// shader gives each pixel to the pane it is deepest in, so a pane that is
  /// not drawn (under an Opacity at 0, faded out, fading on its own) would
  /// still take the edge of one it overlaps: the sheet's rim went missing
  /// under the hidden model list.
  List<_RenderBevelBackdrop> panes() => [
    for (final m in members)
      if (m.attached && m.hasSize && m._config.fade >= 1 && m._onStage()) m,
  ].take(_maxPanes).toList();

  /// After a frame: a pane came or went without the others repainting (an
  /// Opacity above it reached 0 or left it), so the filter they drew with
  /// has the wrong panes: they repaint. When none of them is on the screen
  /// there is nothing to redraw.
  void recheck() {
    final now = panes();
    if (listEquals(now, _used)) return;
    var woke = false;
    for (final m in members) {
      if (m.attached && m.layer?.attached == true) {
        m.markNeedsPaint();
        woke = true;
      }
    }
    if (!woke) _used = now;
  }

  ui.ImageFilter filterFor(_RenderBevelBackdrop asking) {
    final panes = this.panes();
    if (!panes.contains(asking)) return _make(asking._config, [asking]).$2;
    final before = _made.$2;
    _made = _make(asking._config, panes, reuse: _made);
    _used = panes;
    if (!identical(_made.$2, before) && !_checking) {
      // A pane that does not repaint this frame keeps the old filter and the
      // group would be filtered pane by pane again: have it repaint.
      _checking = true;
      SchedulerBinding.instance.addPostFrameCallback((_) {
        _checking = false;
        for (final m in members) {
          if (m.attached && !identical(m._painted, _made.$2)) m.markNeedsPaint();
        }
      });
    }
    return _made.$2!;
  }
}

final _fields = Expando<_Field>('bevel panes');

class _RenderBevelBackdrop extends RenderProxyBox {
  _RenderBevelBackdrop(this._config);

  _BevelBackdrop _config;
  ui.ImageFilter? _painted;
  _Made _own = (null, null);

  /// Where the last filter made with this pane draws it, and where it was at
  /// the end of the last frame; physical px. Woken: told to repaint by
  /// [_afterFrame] and not painted since.
  Rect? _drawn, _seen;
  bool _woken = false;

  /// The panes attached, for [_afterFrame].
  static final _live = <_RenderBevelBackdrop>{};
  static bool _watching = false;

  /// Asks for [_afterFrame] after each frame: a persistent callback runs
  /// before the frame is done, when marking a pane does not ask for the next
  /// one.
  static void _everyFrame(Duration _) =>
      SchedulerBinding.instance.addPostFrameCallback(_afterFrame, debugLabel: 'glass in place');

  /// After every frame. A pane can move without being repainted, its filter
  /// still drawing it where it was: a layer above it reused at a new offset
  /// (a page sliding in, rows that are layers of their own) or a transform
  /// above a repaint boundary. [_moves] covers the known ones; this catches
  /// the rest. A pane drawn out of place, or one that moved during the frame
  /// and probably goes on moving, repaints in the next. Only panes on the
  /// screen: one whose layer is out of the tree (a hidden tab, a covered
  /// page) would never paint and keep asking.
  static void _afterFrame(Duration _) {
    final fields = <_Field>{};
    for (final p in _live) {
      final k = p._config.backdropKey;
      final field = k == null ? null : _fields[k];
      if (field != null) fields.add(field);
      if (!p.attached || !p.hasSize || p.layer?.attached != true) {
        p._seen = null;
        continue;
      }
      final now = p._onScreen();
      final moved = p._seen != null && !_near(now, p._seen!);
      p._seen = now;
      final stale = p._drawn != null && !_near(now, p._drawn!);
      if ((moved || stale) && !p._woken) {
        p._woken = true;
        p._wake();
      }
    }
    for (final f in fields) {
      f.recheck();
    }
  }

  set config(_BevelBackdrop value) {
    final old = _config;
    if (attached && !identical(value.repaint, old.repaint)) {
      old.repaint?.removeListener(_wake);
      value.repaint?.addListener(_wake);
    }
    if (attached && value.backdropKey != old.backdropKey) {
      _leave();
      _config = value;
      _join();
    } else {
      _config = value;
    }
    markNeedsPaint();
    // Come whole into its group or gone out of it: the group's filter has
    // other panes, and all of it repaints in this frame.
    if (attached && ((old.fade >= 1) != (value.fade >= 1) || (old.fade > 0) != (value.fade > 0))) _wake();
  }

  void _join() {
    final k = _config.backdropKey;
    if (k != null) (_fields[k] ??= _Field()).members.add(this);
  }

  void _leave() {
    final k = _config.backdropKey;
    if (k != null) _fields[k]?.members.remove(this);
  }

  /// A pane that moves or brightens changes the group's one filter: the whole
  /// group repaints in the same frame, or while one animates the group's
  /// filters never match and the engine filters pane by pane.
  void _wake() {
    final k = _config.backdropKey;
    final field = k == null ? null : _fields[k];
    if (field == null) return markNeedsPaint();
    for (final m in field.members) {
      if (m.attached) m.markNeedsPaint();
    }
  }

  @override
  void attach(PipelineOwner owner) {
    super.attach(owner);
    _config.repaint?.addListener(_wake);
    _join();
    _live.add(this);
    if (!_watching) {
      _watching = true;
      SchedulerBinding.instance.addPersistentFrameCallback(_everyFrame);
    }
  }

  @override
  void detach() {
    _config.repaint?.removeListener(_wake);
    _leave();
    _live.remove(this);
    _seen = null;
    super.detach();
  }

  /// A pane that grows or shrinks (the activity strip changing shape) changes
  /// the group's one filter like one that moves: the whole group repaints in
  /// the same frame.
  @override
  void performLayout() {
    final before = hasSize ? size : null;
    super.performLayout();
    if (before != null && before != size) _wake();
  }

  @override
  bool get alwaysNeedsCompositing => true;

  /// Faded out, the pane is not drawn, nor what is in it unless asked.
  @override
  bool paintsChild(RenderBox child) => _config.fade > 0 || _config.content;

  /// Whether every render object above it paints it: one under an Opacity at
  /// 0, an Offstage or a faded-out pane is not drawn.
  bool _onStage() {
    RenderObject child = this;
    for (var p = parent; p != null; p = p.parent) {
      if (!p.paintsChild(child)) return false;
      child = p;
    }
    return true;
  }

  @override
  BackdropFilterLayer? get layer => super.layer as BackdropFilterLayer?;

  /// Where the pane is on the screen and its u_shape, u_light, u_tint, u_warm. Asked
  /// by the first pane of a group to paint, so after layout, for all of them.
  List<double> paneFloats() {
    final r = MatrixUtils.transformRect(getTransformTo(null), Offset.zero & size);
    final scale = size.width > 0 ? r.width / size.width : 1.0;
    final d = _config.dpr;
    // u_warm.y: how far the pane has faded out.
    final pane = _config.pane(scale)..[13] = 1 - _config.fade.clamp(0.0, 1.0);
    return [r.left * d, r.top * d, r.right * d, r.bottom * d, ...pane];
  }

  /// Where the pane is on the screen now, physical px.
  Rect _onScreen() {
    final r = MatrixUtils.transformRect(getTransformTo(null), Offset.zero & size);
    final d = _config.dpr;
    return Rect.fromLTRB(r.left * d, r.top * d, r.right * d, r.bottom * d);
  }

  @override
  void paint(PaintingContext context, Offset offset) {
    _woken = false;
    if (_config.fade <= 0) {
      _painted = null;
      _drawn = null;
      layer = null;
      if (_config.content) super.paint(context, offset);
      return;
    }
    // Part way in or out it filters on its own, its frost with it.
    final k = _config.fade >= 1 ? _config.backdropKey : null;
    final ui.ImageFilter filter;
    if (k == null) {
      _own = _make(_config, [this], reuse: _own);
      filter = _own.$2!;
    } else {
      filter = (_fields[k] ??= _Field()).filterFor(this);
    }
    _painted = filter;
    layer ??= BackdropFilterLayer();
    layer!
      ..filter = filter
      ..backdropKey = k;
    context.pushLayer(layer!, super.paint, offset);
  }
}
