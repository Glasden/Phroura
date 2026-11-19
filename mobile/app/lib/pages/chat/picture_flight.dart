import 'dart:math' as math;
import 'dart:ui' show lerpDouble;

import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart' show PredictiveBackEvent;
import 'package:material_ui/material_ui.dart';

import '../../theme/tokens.dart';
import '../../ui/back_motion.dart';

/// A thumbnail that a picture grows out of into the viewer, and shrinks back
/// into (DESIGN-mobile §5.2, §12). Whoever draws the thumbnail keeps one for
/// as long as it does.
class PictureSpot {
  /// The thumbnail's box.
  final key = GlobalKey(debugLabel: 'picture spot');

  /// Its corner.
  double radius = 0;

  /// What it shows, decoded for it; null while it shows nothing. The viewer
  /// has the picture, and its shape, from its first frame.
  ImageProvider? shown;

  /// What it draws over the picture ("+n"): over the picture in flight too,
  /// near the thumbnail.
  Widget? cover;

  /// Away while its picture is out of it, in flight or in the viewer: one
  /// picture on the screen, never two.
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

/// The thumbnail's box: registers it with [spot], and hides it while away.
class PictureSpotBox extends StatelessWidget {
  const PictureSpotBox({super.key, required this.spot, required this.child});
  final PictureSpot? spot;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final s = spot;
    if (s == null) return child;
    return KeyedSubtree(
      key: s.key,
      child: ValueListenableBuilder<bool>(
        valueListenable: s.away,
        builder: (context, away, child) => Opacity(opacity: away ? 0 : 1, child: child),
        child: child,
      ),
    );
  }
}

/// The viewer's route (DESIGN-mobile §5.2, §12). The picture grows out of its
/// thumbnail to its place on the screen as the page comes up behind it, and
/// shrinks into the thumbnail of the picture showing when it goes.
///
/// A swipe down takes the picture along, smaller as it goes down and the
/// page clearing behind it; let go far or fast enough, it goes into its
/// thumbnail from there, or else settles back. Android's predictive back (an
/// edge swipe) shrinks the whole page with the finger, as other pages do;
/// let go, the picture goes into its thumbnail from there.
///
/// A picture with no thumbnail on the screen (folded into "+n", scrolled
/// away) fades, a little smaller. [still] (reduced motion): there at once
/// and gone at once; a swipe down still closes it.
class PictureRoute<T> extends PageRoute<T> with OwnBackGesture<T> {
  PictureRoute({required this.spots, required this.initial, required this.builder, this.still = false});

  /// Each picture's thumbnail, by its place in the viewer.
  final List<PictureSpot?> spots;
  final int initial;
  final WidgetBuilder builder;
  final bool still;

  static const enter = Duration(milliseconds: 320);
  static const leave = Duration(milliseconds: 280);

  /// The clip over the picture, for tests.
  @visibleForTesting
  static const clipKey = Key('picture clip');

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

  /// While a swipe takes the picture along, the conversation shows through
  /// the clearing page: not opaque then, though the page is all there.
  void _seeThrough(bool v) {
    if (overlayEntries.isEmpty) return;
    overlayEntries.first.opaque = !v && opaque && animation!.isCompleted;
  }

  @override
  void dispose() {
    // Removed without going (replaced, removed under another page): the
    // thumbnails come back after this frame.
    final spots = this.spots;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      for (final s in spots) {
        s?._setAway(false);
      }
    });
    super.dispose();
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
  ) => _PictureTransition(route: this, animation: animation, child: child);
}

/// What the viewer tells the flight, and asks of it.
class PictureFlight {
  PictureFlight._(this._state, this.index);
  final _PictureTransitionState _state;

  /// The picture showing (its thumbnail is the one to go back into), and
  /// its box.
  int index;
  GlobalKey? box;

  /// A swipe on the picture: where it started, where it is now, and how
  /// fast it went down when let go.
  void swipeStart(Offset global) => _state._swipeStart(global);
  void swipeUpdate(Offset global) => _state._swipeUpdate(global);
  void swipeEnd(double velocity) => _state._swipeEnd(velocity);
  void swipeCancel() => _state._swipeEnd(0, cancelled: true);

  static PictureFlight? maybeOf(BuildContext context) => context.getInheritedWidgetOfExactType<_FlightScope>()?.flight;
}

/// The viewer's picture layer: it fills the screen, and moves, scales and is
/// clipped with the flight.
class PictureFlightLayer extends StatelessWidget {
  const PictureFlightLayer({super.key, required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scope = context.dependOnInheritedWidgetOfExactType<_FlightScope>();
    if (scope == null) return child;
    final f = scope.frame;
    // One shape every frame: the layer's key never moves, the pages keep
    // their place. At rest it has no clipper: a clipper also bounds where a
    // touch can land, and the picture, pinched larger, outgrows the box it
    // was laid out in (as the empty band beside it is outside that box).
    return ClipRRect(
      key: PictureRoute.clipKey,
      clipper: f.done ? null : _Clip(f.clip, f.clipRadius),
      clipBehavior: f.done ? Clip.none : Clip.antiAlias,
      child: Transform(
        transform: scope.picture,
        child: Opacity(
          opacity: f.pictureAlpha,
          child: KeyedSubtree(key: scope.layer, child: child),
        ),
      ),
    );
  }
}

/// The viewer's header: it fades with the flight, and shrinks with the page
/// under predictive back.
class PictureFlightChrome extends StatelessWidget {
  const PictureFlightChrome({super.key, required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final scope = context.dependOnInheritedWidgetOfExactType<_FlightScope>();
    if (scope == null) return child;
    final f = scope.frame;
    return Transform(
      transform: f.chrome,
      child: Opacity(opacity: f.chromeAlpha, child: child),
    );
  }
}

class _FlightScope extends InheritedWidget {
  const _FlightScope({
    required this.flight,
    required this.frame,
    required this.picture,
    required this.layer,
    required super.child,
  });
  final PictureFlight flight;
  final _Frame frame;

  /// Takes the picture from where it is laid out to where the frame has it.
  final Matrix4 picture;
  final GlobalKey layer;

  @override
  bool updateShouldNotify(_FlightScope old) => old.frame != frame || old.picture != picture;
}

enum _Phase {
  /// Growing, or at rest.
  idle,

  /// Predictive back is under way, or settling back after it was cancelled.
  back,

  /// A swipe has the picture.
  swipe,

  /// Let go short of closing: the picture settles back.
  settle,

  /// Going: from where the last frame had everything, into the thumbnail.
  leave,
}

/// One frame of the flight, in the transition's space (the screen's).
typedef _Frame = ({
  /// The page under the picture: its rect and corner (shrunk by predictive
  /// back), and how much of it there is.
  Rect screen,
  double screenRadius,
  double backdrop,

  /// The header's transform and opacity.
  Matrix4 chrome,
  double chromeAlpha,

  /// The picture as laid out on the page, where it is drawn this frame, the
  /// clip it is seen through, and its opacity.
  Rect laid,
  Rect picture,
  Rect clip,
  double clipRadius,
  double pictureAlpha,

  /// How much of the thumbnail's own look (its hairline, its "+n") is over
  /// the picture.
  double cover,

  /// The thumbnail to keep away this frame.
  PictureSpot? away,
  bool done,
});

class _PictureTransition extends StatefulWidget {
  const _PictureTransition({required this.route, required this.animation, required this.child});
  final PictureRoute<dynamic> route;
  final Animation<double> animation;
  final Widget child;

  @override
  State<_PictureTransition> createState() => _PictureTransitionState();
}

class _PictureTransitionState extends State<_PictureTransition>
    with WidgetsBindingObserver, SingleTickerProviderStateMixin {
  /// Growing: Material's standard curve. Going: fast at first, a curve of
  /// its own rather than this one backwards (§12).
  static const _grow = Cubic(.2, 0, 0, 1);
  static const _shrink = Curves.easeOutCubic;

  /// A swipe this far down, or this fast down, closes. Half a screen down,
  /// the picture is this small; this far down, the page has cleared.
  static const _swipeFar = 88.0;
  static const _swipeFast = 800.0;
  static const _swipeSmallest = .72;
  static const _swipeClear = .4;
  static const _settleTime = Duration(milliseconds: 240);

  static final _identity = Matrix4.identity();

  final _layer = GlobalKey(debugLabel: 'picture layer');
  late final flight = PictureFlight._(this, widget.route.initial);
  late final _settle = AnimationController(vsync: this, duration: _settleTime);
  late Listenable _ticks = Listenable.merge([widget.animation, _settle]);

  var _phase = _Phase.idle;
  _Frame? _last, _from;

  /// Where the animation was when going started: going from a picture still
  /// growing takes that share of the time.
  double _v0 = 1;

  PredictiveBackEvent? _start, _now;

  /// The finger is on the screen: the gesture has started and not ended.
  bool _held = false;

  /// A swipe: how far it has gone, where it started (and how far it had
  /// gone then, caught on its way back), where it was let go.
  Offset _drag = Offset.zero, _anchor = Offset.zero, _released = Offset.zero;
  Offset _startGlobal = Offset.zero, _dragBase = Offset.zero;

  /// The thumbnail last asked to be away, and the one that is.
  PictureSpot? _awayWanted, _awayNow;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    widget.animation.addStatusListener(_status);
  }

  @override
  void didUpdateWidget(_PictureTransition old) {
    super.didUpdateWidget(old);
    if (old.animation != widget.animation) {
      old.animation.removeStatusListener(_status);
      widget.animation.addStatusListener(_status);
      _ticks = Listenable.merge([widget.animation, _settle]);
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.animation.removeStatusListener(_status);
    _settle.dispose();
    super.dispose();
  }

  void _status(AnimationStatus s) {
    switch (s) {
      case AnimationStatus.reverse:
        // Closed (the X, back): it goes from where it is, still growing or
        // not. A gesture that let go has set this already.
        if (_phase != _Phase.leave) {
          _from = _last;
          _v0 = widget.animation.value;
          _phase = _Phase.leave;
        }
      case AnimationStatus.dismissed:
        // Landed: the thumbnail is back the frame the picture goes.
        _awayWanted = null;
        _setAwayNow(null);
      case AnimationStatus.completed:
        // Settled back after a cancelled gesture. Not while the finger is
        // back at the edge, nor as letting go restarts the animation from
        // the top on its way down.
        if (_phase == _Phase.back && !_held) _phase = _Phase.idle;
      case AnimationStatus.forward:
        break;
    }
  }

  /// The thumbnail goes away once the picture over it is drawn (the route's
  /// first frame is offstage, measured for heroes) and comes back once the
  /// picture has landed on it. Asked from build, so after the frame.
  void _markAway(PictureSpot? spot) {
    if (_awayWanted == spot) return;
    _awayWanted = spot;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      if (_awayWanted == spot) _setAwayNow(spot);
    });
  }

  void _setAwayNow(PictureSpot? spot) {
    if (_awayNow == spot) return;
    _awayNow?._setAway(false);
    _awayNow = spot;
    spot?._setAway(true);
  }

  // Predictive back (WidgetsBindingObserver). A button's back (three-button
  // navigation) is not followed: it closes as any back does.

  bool get _gestures =>
      widget.route.isCurrent && widget.route.popGestureEnabled && !widget.route.still && _phase == _Phase.idle;

  @override
  bool handleStartBackGesture(PredictiveBackEvent backEvent) {
    if (backEvent.isButtonEvent || !mounted || !_gestures) return false;
    setState(() {
      _phase = _Phase.back;
      _held = true;
      _start = _now = backEvent;
    });
    widget.route.followBack(backEvent.progress);
    return true;
  }

  @override
  void handleUpdateBackGestureProgress(PredictiveBackEvent backEvent) {
    if (_phase != _Phase.back) return;
    setState(() => _now = backEvent);
    widget.route.followBack(backEvent.progress);
  }

  @override
  void handleCancelBackGesture() {
    if (_phase != _Phase.back) return;
    _held = false;
    widget.route.settleBack();
    // Already all there (it never moved): no animation will say so.
    if (widget.animation.isCompleted) setState(() => _phase = _Phase.idle);
  }

  @override
  void handleCommitBackGesture() {
    if (_phase != _Phase.back) return;
    _held = false;
    _leaveFromHere();
  }

  /// Goes from the last frame, the animation restarting from the top.
  void _leaveFromHere() {
    setState(() {
      _from = _last;
      _v0 = 1;
      _phase = _Phase.leave;
    });
    widget.route.leaveFromTop();
  }

  // A swipe on the picture.

  void _swipeStart(Offset global) {
    final route = widget.route;
    if (!mounted || !route.isCurrent || !widget.animation.isCompleted) return;
    if (_phase != _Phase.idle && _phase != _Phase.settle) return;
    final me = context.findRenderObject();
    final at = me is RenderBox && me.hasSize ? me.globalToLocal(global) : global;
    setState(() {
      if (_phase == _Phase.settle) {
        // Caught on its way back: from where it is.
        _drag = _dragBase = _settled;
        _settle.stop();
      } else {
        _drag = _dragBase = Offset.zero;
        _anchor = at;
      }
      _startGlobal = global;
      _phase = _Phase.swipe;
    });
    if (!route.still) route._seeThrough(true);
  }

  void _swipeUpdate(Offset global) {
    if (_phase != _Phase.swipe) return;
    setState(() => _drag = _dragBase + global - _startGlobal);
  }

  void _swipeEnd(double velocity, {bool cancelled = false}) {
    if (_phase != _Phase.swipe) return;
    final down = _drag.dy;
    final closes = !cancelled && down > 0 && (down > _swipeFar && velocity > -_swipeFast / 2 || velocity > _swipeFast);
    if (closes && widget.route.still) {
      _phase = _Phase.idle;
      widget.route.navigator?.pop();
      return;
    }
    if (closes) return _leaveFromHere();
    setState(() {
      _released = _drag;
      _phase = _Phase.settle;
    });
    _settle.forward(from: 0).whenCompleteOrCancel(() {
      if (!mounted || _phase != _Phase.settle) return;
      setState(() => _phase = _Phase.idle);
      widget.route._seeThrough(false);
    });
  }

  /// Where a swipe let go short of closing has got to on its way back.
  Offset get _settled => _released * (1 - _shrink.transform(_settle.value));

  // Geometry.

  PictureSpot? get _spot {
    final spots = widget.route.spots;
    final i = flight.index;
    return i >= 0 && i < spots.length ? spots[i] : null;
  }

  /// Where [spot]'s thumbnail is, from the last layout; null when there is
  /// none, or it is off the screen.
  Rect? _spotRect(PictureSpot? spot) {
    final c = spot?.key.currentContext;
    if (c == null || !c.mounted) return null;
    final box = c.findRenderObject();
    if (box is! RenderBox || !box.attached || !box.hasSize) return null;
    var r = MatrixUtils.transformRect(box.getTransformTo(null), Offset.zero & box.size);
    final me = context.findRenderObject();
    if (me is RenderBox && me.attached && me.hasSize) r = r.shift(-me.localToGlobal(Offset.zero));
    if (r.isEmpty || !(Offset.zero & MediaQuery.sizeOf(context)).overlaps(r)) return null;
    return r;
  }

  /// Where the picture showing is laid out on the page (zoomed, as it is
  /// seen), before the flight moves it; null before the page is laid out.
  Rect? _laid() {
    final box = flight.box?.currentContext?.findRenderObject();
    final layer = _layer.currentContext?.findRenderObject();
    if (box is! RenderBox || layer is! RenderBox) return null;
    if (!box.attached || !box.hasSize || !layer.attached || !layer.hasSize) return null;
    final r = MatrixUtils.transformRect(box.getTransformTo(layer), Offset.zero & box.size);
    return r.isEmpty ? null : r;
  }

  /// [r] scaled by [k] about [about].
  static Rect _scaled(Rect r, double k, [Offset? about]) {
    final a = about ?? r.center;
    return Rect.fromLTRB(
      a.dx + (r.left - a.dx) * k,
      a.dy + (r.top - a.dy) * k,
      a.dx + (r.right - a.dx) * k,
      a.dy + (r.bottom - a.dy) * k,
    );
  }

  /// A rect of [shape]'s proportions covering [box], about its center: the
  /// picture as the thumbnail crops it.
  static Rect _covering(Rect box, Size shape) {
    if (shape.isEmpty) return box;
    final k = math.max(box.width / shape.width, box.height / shape.height);
    return Rect.fromCenter(center: box.center, width: shape.width * k, height: shape.height * k);
  }

  /// Takes [from] onto [to], which has its proportions.
  static Matrix4 _onto(Rect from, Rect to) {
    if (from.width <= 0) return Matrix4.identity();
    final k = to.width / from.width;
    return Matrix4.translationValues(to.left - from.left * k, to.top - from.top * k, 0)..scaleByDouble(k, k, 1, 1);
  }

  _Frame _frame(BuildContext context) {
    final route = widget.route;
    final size = MediaQuery.sizeOf(context);
    final pad = MediaQuery.paddingOf(context);
    final full = Offset.zero & size;
    final area = Rect.fromLTRB(0, pad.top + Floating.top + Floating.control, size.width, size.height - pad.bottom);
    final measured = _laid();
    final laid = measured ?? area;
    final spot = _spot;
    final v = widget.animation.value;

    _Frame rest() => (
      screen: full,
      screenRadius: 0,
      backdrop: 1,
      chrome: _identity,
      chromeAlpha: 1,
      laid: laid,
      picture: laid,
      clip: laid.intersect(area),
      clipRadius: 0,
      pictureAlpha: 1,
      cover: 0,
      away: route.still || route.offstage ? null : spot,
      done: true,
    );

    if (route.still) return rest();
    switch (_phase) {
      case _Phase.idle:
        if (widget.animation.isCompleted) return rest();
        if (measured == null) {
          // Before the page is laid out: nothing yet, the thumbnail still
          // there under it.
          return (
            screen: full,
            screenRadius: 0,
            backdrop: 0,
            chrome: _identity,
            chromeAlpha: 0,
            laid: laid,
            picture: laid,
            clip: laid,
            clipRadius: 0,
            pictureAlpha: 0,
            cover: 0,
            away: null,
            done: false,
          );
        }
        final g = _grow.transform(v);
        final thumb = _spotRect(spot);
        final backdrop = const Interval(0, .5, curve: Curves.easeOut).transform(v);
        final chrome = const Interval(.6, 1).transform(v);
        final away = route.offstage ? null : spot;
        if (thumb == null) {
          final p = _scaled(laid, lerpDouble(.9, 1, g)!);
          return (
            screen: full,
            screenRadius: 0,
            backdrop: backdrop,
            chrome: _identity,
            chromeAlpha: chrome,
            laid: laid,
            picture: p,
            clip: p,
            clipRadius: 0,
            pictureAlpha: const Interval(0, .4).transform(v),
            cover: 0,
            away: away,
            done: false,
          );
        }
        return (
          screen: full,
          screenRadius: 0,
          backdrop: backdrop,
          chrome: _identity,
          chromeAlpha: chrome,
          laid: laid,
          picture: Rect.lerp(_covering(thumb, laid.size), laid, g)!,
          clip: Rect.lerp(thumb, laid, g)!,
          clipRadius: lerpDouble(spot!.radius, 0, g)!,
          pictureAlpha: 1,
          cover: 1 - const Interval(0, .3).transform(v),
          away: away,
          done: false,
        );

      case _Phase.back:
        final p = (1 - v).clamp(0.0, 1.0);
        final s = BackMotion.scale(p);
        final r = Rect.fromCenter(
          center: full.center + BackMotion.shift(size, p, _start, _now),
          width: size.width * s,
          height: size.height * s,
        );
        final m = _onto(full, r);
        final corner = BackMotion.corner(context) * p;
        return (
          screen: r,
          screenRadius: corner,
          backdrop: 1,
          chrome: m,
          chromeAlpha: 1,
          laid: laid,
          picture: MatrixUtils.transformRect(m, laid),
          clip: r,
          clipRadius: corner,
          pictureAlpha: 1,
          cover: 0,
          away: spot,
          done: false,
        );

      case _Phase.swipe || _Phase.settle:
        final d = _phase == _Phase.swipe ? _drag : _settled;
        // Up, it gives a little and goes nowhere.
        final y = d.dy >= 0 ? d.dy : d.dy / 3;
        final s = lerpDouble(1, _swipeSmallest, (y / (size.height / 2)).clamp(0.0, 1.0))!;
        final p = _scaled(laid, s, _anchor).shift(Offset(d.dx, y));
        return (
          screen: full,
          screenRadius: 0,
          backdrop: 1 - Curves.easeOut.transform((y / (size.height * _swipeClear)).clamp(0.0, 1.0)),
          chrome: _identity,
          chromeAlpha: 1 - (Offset(d.dx, y).distance / 48).clamp(0.0, 1.0),
          laid: laid,
          picture: p,
          clip: p,
          clipRadius: 0,
          pictureAlpha: 1,
          cover: 0,
          away: spot,
          done: false,
        );

      case _Phase.leave:
        final from = _from ?? rest();
        final q = _v0 > 0 ? (1 - v / _v0).clamp(0.0, 1.0) : 1.0;
        final g = _shrink.transform(q);
        // Nothing was drawn yet (closed on the first frame): nothing to fly.
        final thumb = from.pictureAlpha > 0 ? _spotRect(spot) : null;
        final backdrop = from.backdrop * (1 - const Interval(0, .6, curve: Curves.easeOut).transform(q));
        final chrome = from.chromeAlpha * (1 - const Interval(0, .25).transform(q));
        if (thumb == null) {
          final k = lerpDouble(1, .9, g)!;
          final about = from.picture.center;
          return (
            screen: from.screen,
            screenRadius: from.screenRadius,
            backdrop: backdrop,
            chrome: from.chrome,
            chromeAlpha: chrome,
            laid: laid,
            picture: _scaled(from.picture, k, about),
            clip: _scaled(from.clip, k, about),
            clipRadius: from.clipRadius * k,
            pictureAlpha: from.pictureAlpha * (1 - const Interval(0, .7).transform(q)),
            cover: 0,
            away: null,
            done: false,
          );
        }
        return (
          screen: from.screen,
          screenRadius: from.screenRadius,
          backdrop: backdrop,
          chrome: from.chrome,
          chromeAlpha: chrome,
          laid: laid,
          picture: Rect.lerp(from.picture, _covering(thumb, from.picture.size), g)!,
          clip: Rect.lerp(from.clip, thumb, g)!,
          clipRadius: lerpDouble(from.clipRadius, spot!.radius, g)!,
          pictureAlpha: 1,
          cover: lerpDouble(from.cover, 1, const Interval(.6, 1).transform(q))!,
          away: spot,
          done: false,
        );
    }
  }

  @override
  Widget build(BuildContext context) => AnimatedBuilder(
    animation: _ticks,
    child: widget.child,
    builder: (context, page) {
      final f = _frame(context);
      _last = f;
      _markAway(f.away);
      final t = Tokens.of(context);
      final spot = _spot;
      final cover = spot?.cover;
      final corner = BorderRadius.circular(f.clipRadius);
      return _FlightScope(
        flight: flight,
        frame: f,
        picture: f.done ? _identity : _onto(f.laid, f.picture),
        layer: _layer,
        child: Stack(
          fit: StackFit.expand,
          children: [
            // Under the page, and over the conversation it leaves while it
            // comes and goes: no tap gets through to that.
            CustomPaint(painter: _Backdrop(f.screen, f.screenRadius, t.page.withValues(alpha: t.page.a * f.backdrop))),
            page!,
            if (f.cover > 0 && !f.done && spot != null)
              Positioned.fromRect(
                rect: f.clip,
                child: IgnorePointer(
                  child: Opacity(
                    opacity: f.cover,
                    child: ClipRRect(
                      borderRadius: corner,
                      child: Stack(
                        fit: StackFit.expand,
                        children: [
                          ?cover,
                          DecoratedBox(
                            decoration: BoxDecoration(
                              borderRadius: corner,
                              border: Border.all(color: t.color.hairline),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
          ],
        ),
      );
    },
  );
}

/// The page under the picture. It takes every tap the page does not.
class _Backdrop extends CustomPainter {
  const _Backdrop(this.rect, this.radius, this.color);
  final Rect rect;
  final double radius;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    if (color.a == 0) return;
    canvas.drawRRect(RRect.fromRectAndRadius(rect, Radius.circular(radius)), Paint()..color = color);
  }

  @override
  bool hitTest(Offset position) => true;

  @override
  bool shouldRepaint(_Backdrop old) => old.rect != rect || old.radius != radius || old.color != color;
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
