import 'dart:ui' show lerpDouble;

import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart' show PredictiveBackEvent, SwipeEdge;
import 'package:material_ui/material_ui.dart';

import '../glass/glass.dart';
import '../theme/glass_style.dart';
import '../theme/tokens.dart';
import 'widgets.dart';

/// Where a page that grows out of a control sets out from (DESIGN-mobile
/// §12, §14.1): the control's pane, and the mark on it that flies over to
/// the page. The server capsule is one; settings grows out of it.
class GrowSource {
  GrowSource({this.radius = Floating.control / 2});

  /// The control's pane, and its corner.
  final pane = GlobalKey(debugLabel: 'grow pane');
  final double radius;

  /// The mark on it (the capsule's connection dot), and the mark as last
  /// built, for the copy that flies.
  final mark = GlobalKey(debugLabel: 'grow mark');
  Widget? markWidget;

  /// The control's own mark is away while its copy flies or the page covers
  /// it: there is one mark on the screen, never two.
  final away = ValueNotifier(false);
  bool _disposed = false;

  void _setAway(bool v) {
    if (!_disposed) away.value = v;
  }

  void dispose() {
    _disposed = true;
    away.dispose();
  }
}

/// The control's mark: it registers itself with [source], and is hidden
/// while it is away.
class GrowSourceMark extends StatelessWidget {
  const GrowSourceMark({super.key, required this.source, required this.child});
  final GrowSource source;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    source.markWidget = child;
    return KeyedSubtree(
      key: source.mark,
      child: ValueListenableBuilder<bool>(
        valueListenable: source.away,
        builder: (context, away, child) => Opacity(opacity: away ? 0 : 1, child: child),
        child: child,
      ),
    );
  }
}

/// Where the source's mark lands on the page (settings: the server card's
/// mark, §14.3). Hidden while the copy flies to it or from it.
class GrowLanding extends StatelessWidget {
  const GrowLanding({super.key, required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scope = context.dependOnInheritedWidgetOfExactType<_GrowScope>();
    if (scope == null) return child;
    scope.landing
      ..context = context
      ..mark = child;
    return Opacity(opacity: scope.landingAway ? 0 : 1, child: child);
  }
}

/// Glass on a growing page (its back button). Glass never fades (§9.2): it
/// is not drawn while the page fades in or out, and scales in once the page
/// is all there, out before it starts to go.
class GrowPageGlass extends StatelessWidget {
  const GrowPageGlass({super.key, required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scope = context.dependOnInheritedWidgetOfExactType<_GrowScope>();
    if (scope == null) return child;
    final s = scope.glass;
    return Opacity(
      opacity: s > 0 ? 1 : 0,
      child: Transform.scale(scale: s > 0 ? s : 1, child: child),
    );
  }
}

/// A page that grows out of the control that opens it and shrinks back into
/// it (DESIGN-mobile §12, §14.1). A solid sheet grows from the control's
/// pane to the screen, from the pane's look to the page's, and the page
/// fades in on it, laid out whole and clipped to the sheet; the control's
/// mark flies over to where it lands on the page. Back shrinks it into the
/// control again, faster at first.
///
/// Android's predictive back (an edge swipe) is followed: the page shrinks a
/// little and moves with the finger, the home showing round it, and let go
/// it shrinks from there into the control; cancelled, it grows back.
///
/// [still] (reduced motion): there at once, and gone at once (§12).
class GrowPageRoute<T> extends PageRoute<T> {
  GrowPageRoute({required this.builder, required this.source, this.still = false});

  final WidgetBuilder builder;
  final GrowSource source;
  final bool still;

  static const enter = Duration(milliseconds: 400);
  static const leave = Duration(milliseconds: 320);

  /// The mark in flight, for tests.
  @visibleForTesting
  static const flightKey = Key('grow flight');

  @override
  Color? get barrierColor => null;
  @override
  String? get barrierLabel => null;
  @override
  bool get maintainState => true;
  @override
  bool get opaque => true;
  @override
  Duration get transitionDuration => still ? Duration.zero : enter;
  @override
  Duration get reverseTransitionDuration => still ? Duration.zero : leave;

  @override
  void install() {
    super.install();
    animation!.addStatusListener(_status);
  }

  void _status(AnimationStatus s) {
    if (s == AnimationStatus.dismissed) source._setAway(false);
  }

  @override
  void dispose() {
    animation?.removeStatusListener(_status);
    // Removed without shrinking away (replaced, removed under another page):
    // the mark comes back after this frame.
    final source = this.source;
    SchedulerBinding.instance.addPostFrameCallback((_) => source._setAway(false));
    super.dispose();
  }

  // Predictive back, driven here rather than through TransitionRoute's
  // handleStartBackGesture and the rest: those mark a user gesture on the
  // whole navigator (didStartUserGesture) until the shrink has finished. The
  // home under this page, a MaterialPageRoute, reads that as its own pop
  // gesture whenever it rebuilds, and the first frame after letting go it
  // does (it is the current route again): it swaps its transition for the
  // predictive back one and rebuilds everything, and Android 16 shows a white
  // frame. Nothing here needs the mark: the sheet takes every tap.

  void _dragTo(double progress) => controller!.value = 1 - progress;

  void _settleBack() {
    if (!controller!.isCompleted) controller!.forward();
  }

  void _letGo() {
    navigator?.pop();
    // From the top, as TransitionRoute does: the transition shrinks from
    // where the gesture left the page, not from the animation's value.
    if (controller!.isAnimating) controller!.reverse(from: controller!.upperBound);
  }

  @override
  Widget buildPage(BuildContext context, Animation<double> animation, Animation<double> secondaryAnimation) =>
      builder(context);

  @override
  Widget buildTransitions(
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) => _GrowTransition(route: this, animation: animation, child: child);
}

/// What the landing registered: where it is, and its mark for the copy.
class _Landing {
  BuildContext? context;
  Widget? mark;
}

class _GrowScope extends InheritedWidget {
  const _GrowScope({required this.glass, required this.landingAway, required this.landing, required super.child});

  /// How far the page's own glass has scaled in, 0 to 1 (a touch past on
  /// the way in).
  final double glass;
  final bool landingAway;
  final _Landing landing;

  @override
  bool updateShouldNotify(_GrowScope old) => old.glass != glass || old.landingAway != landingAway;
}

enum _Phase {
  /// Growing, at rest, or shrinking after back.
  idle,

  /// A predictive back gesture is under way, or settling back after it was
  /// cancelled.
  drag,

  /// The gesture let go: shrinking into the control from where it left the
  /// page.
  commit,
}

/// One frame of the transition: the sheet, the page on it, and the mark in
/// flight.
typedef _Frame = ({
  Rect rect,
  double radius,
  Color sheet,
  Matrix4 content,
  double shown,
  double glass,
  bool landingAway,
  ({Offset at, Widget? from, Widget? to, double turn})? flight,
  bool done,
});

class _GrowTransition extends StatefulWidget {
  const _GrowTransition({required this.route, required this.animation, required this.child});
  final GrowPageRoute<dynamic> route;
  final Animation<double> animation;
  final Widget child;

  @override
  State<_GrowTransition> createState() => _GrowTransitionState();
}

class _GrowTransitionState extends State<_GrowTransition> with WidgetsBindingObserver {
  /// Growing: the container transform's curve (Material's OpenContainer),
  /// spread over most of the time rather than all at the start. Shrinking
  /// back: fast at first, a curve of its own rather than this one backwards
  /// (§12).
  static const _growCurve = Curves.fastOutSlowIn;
  static const _shrinkCurve = Curves.easeOutCubic;

  /// Android's predictive back (developer.android.com, predictive back's
  /// motion specs): the page shrinks to 90 %, moves toward the side the
  /// swipe came from and with the finger's height, and rounds its corners
  /// to the screen's.
  static const _minScale = .9;
  static const _margin = 8.0;
  static const _division = 20.0;
  static const _corner = 32.0;

  final _page = GlobalKey(debugLabel: 'grow page');
  final _landing = _Landing();
  var _phase = _Phase.idle;
  PredictiveBackEvent? _start, _now;

  /// The finger is on the screen: the gesture has started and not ended.
  bool _held = false;

  /// Where the gesture left the page when it let go: how far it had shrunk
  /// and how far it had moved.
  double _p0 = 0;
  Offset _shift0 = Offset.zero;

  /// Popped while still growing: it shrinks the way it came.
  bool _mirror = false;

  /// What the control's mark was last asked to be.
  bool? _away;

  /// The control's own mark hides once the copy over it is drawn (the
  /// route's first frame is offstage, measured for heroes), and comes back
  /// once the copy has landed on it, before the copy goes: never a frame
  /// with no mark, never two apart. Asked from build, so after the frame.
  void _markAway(bool away) {
    if (_away == away) return;
    _away = away;
    final source = widget.route.source;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      if (_away == away) source._setAway(away);
    });
  }

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    widget.animation.addStatusListener(_status);
  }

  @override
  void didUpdateWidget(_GrowTransition old) {
    super.didUpdateWidget(old);
    if (old.animation != widget.animation) {
      old.animation.removeStatusListener(_status);
      widget.animation.addStatusListener(_status);
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.animation.removeStatusListener(_status);
    super.dispose();
  }

  void _status(AnimationStatus s) {
    switch (s) {
      case AnimationStatus.reverse:
        if (_phase != _Phase.commit) {
          _mirror = _phase == _Phase.idle && widget.animation.value < 1;
          _phase = _Phase.idle;
        }
        // Nothing to fly back: the capsule's own mark is there under the
        // sheet as it goes.
        if (_mirror ? !_landingSeen : _landingRect() == null) {
          _away = false;
          widget.route.source._setAway(false);
        }
      case AnimationStatus.completed:
        // Settled back after a cancelled gesture. Not while the finger is
        // back at the edge, nor as the commit restarts the animation from
        // the top on its way down.
        if (_phase == _Phase.drag && !_held) _phase = _Phase.idle;
        _mirror = false;
      case AnimationStatus.forward || AnimationStatus.dismissed:
        break;
    }
  }

  bool get _landingSeen => _landing.context?.mounted ?? false;

  // Predictive back (WidgetsBindingObserver). A button's back (three-button
  // navigation) is not followed: it pops as any back does.

  bool get _gestures =>
      widget.route.isCurrent && widget.route.popGestureEnabled && !widget.route.still && _phase == _Phase.idle;

  @override
  bool handleStartBackGesture(PredictiveBackEvent backEvent) {
    if (backEvent.isButtonEvent || !mounted || !_gestures) return false;
    setState(() {
      _phase = _Phase.drag;
      _held = true;
      _start = _now = backEvent;
    });
    widget.route._dragTo(backEvent.progress);
    return true;
  }

  @override
  void handleUpdateBackGestureProgress(PredictiveBackEvent backEvent) {
    if (_phase != _Phase.drag) return;
    setState(() => _now = backEvent);
    widget.route._dragTo(backEvent.progress);
  }

  @override
  void handleCancelBackGesture() {
    if (_phase != _Phase.drag) return;
    _held = false;
    widget.route._settleBack();
    // Already all there (it never moved): no animation will say so.
    if (widget.animation.isCompleted) setState(() => _phase = _Phase.idle);
  }

  @override
  void handleCommitBackGesture() {
    if (_phase != _Phase.drag) return;
    final size = MediaQuery.sizeOf(context);
    _held = false;
    setState(() {
      _p0 = (1 - widget.animation.value).clamp(0.0, 1.0);
      _shift0 = _dragShift(size, _p0);
      _phase = _Phase.commit;
    });
    widget.route._letGo();
  }

  /// How far the gesture has moved the page: toward the side it came from,
  /// and with the finger's height, eased.
  Offset _dragShift(Size size, double p) {
    final side = _now?.swipeEdge == SwipeEdge.right ? -1.0 : 1.0;
    final x = (size.width / _division - _margin) * p * side;
    final most = size.height / _division - _margin;
    final dy = (_now?.touchOffset?.dy ?? 0) - (_start?.touchOffset?.dy ?? 0);
    final y = Curves.easeOut.transform((dy.abs() / size.height).clamp(0.0, 1.0)) * dy.sign * most;
    return Offset(x, y.clamp(-most, most));
  }

  /// Where [key]'s render box is in this transition, from the last layout.
  Rect? _rectOf(GlobalKey key) {
    final box = key.currentContext?.findRenderObject();
    if (box is! RenderBox || !box.attached || !box.hasSize) return null;
    final global = MatrixUtils.transformRect(box.getTransformTo(null), Offset.zero & box.size);
    final me = context.findRenderObject();
    if (me is! RenderBox || !me.attached || !me.hasSize) return global;
    return global.shift(-me.localToGlobal(Offset.zero));
  }

  /// Where the landing is on the page as laid out, before the transition
  /// moves the page; null when there is none, or it is scrolled under the
  /// top or off the screen (then nothing flies).
  Rect? _landingRect() {
    final c = _landing.context;
    if (c == null || !c.mounted) return null;
    final box = c.findRenderObject();
    final page = _page.currentContext?.findRenderObject();
    if (box is! RenderBox || page is! RenderBox || !box.attached || !box.hasSize || !page.attached) return null;
    final r = MatrixUtils.transformRect(box.getTransformTo(page), Offset.zero & box.size);
    final pad = MediaQuery.paddingOf(context);
    final size = MediaQuery.sizeOf(context);
    if (r.top < pad.top + Floating.top + Floating.control || r.bottom > size.height) return null;
    return r;
  }

  /// Whether the control's mark should be away for this frame.
  bool _wantsAway(_Frame f) {
    final route = widget.route;
    if (route.still || route.offstage) return false;
    final v = widget.animation.value;
    final popping =
        widget.animation.status == AnimationStatus.reverse || widget.animation.status == AnimationStatus.dismissed;
    if (!popping || _phase == _Phase.drag) return true;
    if (f.flight == null) return false;
    // The copy is on the mark from here to the end.
    return _mirror ? v > .1 : (1 - v) < .9;
  }

  static Matrix4 _onto(Rect r, Size size) {
    final k = size.width > 0 ? r.width / size.width : 1.0;
    return Matrix4.translationValues(r.left, r.top, 0)..scaleByDouble(k, k, 1, 1);
  }

  _Frame _frame(BuildContext context) {
    final route = widget.route;
    final size = MediaQuery.sizeOf(context);
    final full = Offset.zero & size;
    final status = widget.animation.status;
    if (route.still || (status == AnimationStatus.completed && _phase == _Phase.idle)) {
      return (
        rect: full,
        radius: 0,
        sheet: Colors.transparent,
        content: Matrix4.identity(),
        shown: 1,
        glass: 1,
        landingAway: false,
        flight: null,
        done: true,
      );
    }

    final t = Tokens.of(context);
    final page = t.page;
    // The control's look: its glass over the page, or the opaque pane.
    final pane = GlassScope.of(context).shader ? Color.alphaBlend(GlassStyle.of(context).slab, page) : t.color.overlay;
    final corner = MediaQuery.displayCornerRadiiOf(context)?.topLeft.x ?? _corner;
    final v = widget.animation.value;
    final pad = MediaQuery.paddingOf(context);
    final origin =
        _rectOf(route.source.pane) ??
        Rect.fromLTWH(Floating.edge, pad.top + Floating.top, Floating.control * 3, Floating.control);
    final dot = _rectOf(route.source.mark)?.center ?? origin.centerLeft + const Offset(17, 0);
    final landing = _landingRect();
    Widget? sourceMark = route.source.markWidget, landingMark = _landing.mark;

    if (_phase == _Phase.drag) {
      final p = (1 - v).clamp(0.0, 1.0);
      final s = 1 - (1 - _minScale) * p;
      final rect = Rect.fromCenter(
        center: full.center + _dragShift(size, p),
        width: size.width * s,
        height: size.height * s,
      );
      return (
        rect: rect,
        radius: corner * p,
        sheet: page,
        content: _onto(rect, size),
        shown: 1,
        glass: 1,
        landingAway: false,
        flight: null,
        done: false,
      );
    }

    final popping = status == AnimationStatus.reverse || status == AnimationStatus.dismissed;
    if (popping && !_mirror) {
      final q = (1 - v).clamp(0.0, 1.0);
      final g = _shrinkCurve.transform(q);
      final p0 = _phase == _Phase.commit ? _p0 : 0.0;
      final s0 = 1 - (1 - _minScale) * p0;
      final from = Rect.fromCenter(
        center: full.center + (_phase == _Phase.commit ? _shift0 : Offset.zero),
        width: size.width * s0,
        height: size.height * s0,
      );
      final rect = Rect.lerp(from, origin, g)!;
      final f = const Interval(0, .9, curve: Curves.easeInOutCubic).transform(q);
      final away = 1 - const Interval(.8, 1).transform(q);
      return (
        rect: rect,
        radius: lerpDouble(corner * p0, route.source.radius, g)!,
        sheet: Color.lerp(page, pane, const Interval(.5, .9).transform(q))!.withValues(alpha: away),
        content: _onto(rect, size),
        // The glass is gone before the page starts to fade.
        shown: 1 - const Interval(.12, .45).transform(q),
        glass: 1 - const Interval(0, .12).transform(q),
        landingAway: landing != null,
        flight: landing == null
            ? null
            : (
                at: MaterialPointArcTween(begin: from.topLeft + landing.center * s0, end: dot).transform(f),
                from: landingMark,
                to: sourceMark,
                turn: const Interval(.3, .7).transform(f),
              ),
        done: false,
      );
    }

    // Growing; or, popped before it was all there, shrinking the way it came.
    final g = _growCurve.transform(v);
    final rect = Rect.lerp(origin, full, g)!;
    final f = const Interval(0, .7, curve: Curves.easeInOutCubic).transform(v);
    // Before the page is first laid out its landing is not known yet: the
    // copy waits on the capsule.
    final laid = _page.currentContext?.findRenderObject();
    final flies = landing != null || !(laid is RenderBox && laid.hasSize);
    return (
      rect: rect,
      radius: lerpDouble(route.source.radius, corner, g)!,
      // Opaque while it is still the capsule's size: it never shows the
      // home through it.
      sheet: Color.lerp(
        pane,
        page,
        const Interval(0, .3).transform(v),
      )!.withValues(alpha: const Interval(0, .08).transform(v)),
      content: _onto(rect, size),
      shown: const Interval(.15, .55, curve: Curves.easeOut).transform(v),
      // In once the page is all there; a touch past, as a pressed pane
      // springs back (§12).
      glass: const Interval(.7, 1, curve: Curves.easeOutBack).transform(v),
      landingAway: true,
      flight: !flies
          ? null
          : (
              at: landing == null ? dot : MaterialPointArcTween(begin: dot, end: landing.center).transform(f),
              from: sourceMark,
              to: landingMark,
              turn: const Interval(.3, .7).transform(f),
            ),
      done: false,
    );
  }

  @override
  Widget build(BuildContext context) => AnimatedBuilder(
    animation: widget.animation,
    child: KeyedSubtree(key: _page, child: widget.child),
    builder: (context, page) {
      final f = _frame(context);
      final flight = f.flight;
      _markAway(_wantsAway(f));
      return Stack(
        fit: StackFit.expand,
        children: [
          // Under the page, and over the one it leaves while it grows or
          // shrinks: no tap gets through to that one.
          CustomPaint(painter: _Sheet(f.rect, f.radius, f.sheet, GlassStyle.of(context).shadow)),
          ClipRRect(
            clipper: _Clip(f.rect, f.radius),
            clipBehavior: f.done ? Clip.none : Clip.antiAlias,
            child: Transform(
              transform: f.content,
              child: Opacity(
                opacity: f.shown,
                child: _GrowScope(glass: f.glass, landingAway: f.landingAway, landing: _landing, child: page!),
              ),
            ),
          ),
          if (flight == null)
            const SizedBox.shrink()
          else
            Positioned(
              key: GrowPageRoute.flightKey,
              left: flight.at.dx - _Mark.box / 2,
              top: flight.at.dy - _Mark.box / 2,
              width: _Mark.box,
              height: _Mark.box,
              child: IgnorePointer(
                child: _Mark(from: flight.from, to: flight.to, turn: flight.turn),
              ),
            ),
        ],
      );
    },
  );
}

/// The mark in flight: the one it leaves turning into the one it lands as.
/// The same mark (most of the time) is one, never two half-faded.
class _Mark extends StatelessWidget {
  const _Mark({required this.from, required this.to, required this.turn});
  final Widget? from, to;
  final double turn;

  static const box = 16.0;

  static bool _same(Widget? a, Widget? b) =>
      (a is Dot && b is Dot && a.color == b.color && a.size == b.size) ||
      (a is Spinner && b is Spinner && a.size == b.size);

  @override
  Widget build(BuildContext context) {
    final a = from, b = to;
    if (a == null || b == null || _same(a, b)) return Center(child: b ?? a);
    return Stack(
      alignment: Alignment.center,
      children: [
        Opacity(opacity: 1 - turn, child: a),
        Opacity(opacity: turn, child: b),
      ],
    );
  }
}

/// The sheet the page grows on: the control's look turning into the page's,
/// with the glass's one wide, soft shadow outside it. It takes every tap
/// the page does not.
class _Sheet extends CustomPainter {
  const _Sheet(this.rect, this.radius, this.color, this.shadow);
  final Rect rect;
  final double radius;
  final Color color;
  final BoxShadow shadow;

  @override
  void paint(Canvas canvas, Size size) {
    if (color.a == 0) return;
    final rr = RRect.fromRectAndRadius(rect, Radius.circular(radius));
    final shade = shadow.copyWith(color: shadow.color.withValues(alpha: shadow.color.a * color.a));
    canvas.save();
    canvas.clipPath(Path.combine(PathOperation.difference, Path()..addRect(rect.inflate(120)), Path()..addRRect(rr)));
    canvas.drawRRect(rr.shift(shade.offset).inflate(shade.spreadRadius), shade.toPaint());
    canvas.restore();
    canvas.drawRRect(rr, Paint()..color = color);
  }

  @override
  bool hitTest(Offset position) => true;

  @override
  bool shouldRepaint(_Sheet old) =>
      old.rect != rect || old.radius != radius || old.color != color || old.shadow != shadow;
}

class _Clip extends CustomClipper<RRect> {
  const _Clip(this.rect, this.radius);
  final Rect rect;
  final double radius;

  @override
  RRect getClip(Size size) => RRect.fromRectAndRadius(rect, Radius.circular(radius));

  @override
  bool shouldReclip(_Clip old) => old.rect != rect || old.radius != radius;
}
