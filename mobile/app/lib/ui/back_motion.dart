import 'package:flutter/services.dart' show PredictiveBackEvent, SwipeEdge;
import 'package:material_ui/material_ui.dart';

/// Android's predictive back (developer.android.com, predictive back's
/// motion specs): the page shrinks to 90 %, moves toward the side the swipe
/// came from and with the finger's height, and rounds its corners to the
/// screen's.
abstract final class BackMotion {
  static const minScale = .9;
  static const _margin = 8.0;
  static const _division = 20.0;
  static const _corner = 32.0;

  /// How far the page has shrunk at [progress] (0 to 1).
  static double scale(double progress) => 1 - (1 - minScale) * progress;

  /// How far the gesture has moved the page at [progress]: toward the side
  /// it came from, and with the finger's height, eased.
  static Offset shift(Size size, double progress, PredictiveBackEvent? start, PredictiveBackEvent? now) {
    final side = now?.swipeEdge == SwipeEdge.right ? -1.0 : 1.0;
    final x = (size.width / _division - _margin) * progress * side;
    final most = size.height / _division - _margin;
    final dy = (now?.touchOffset?.dy ?? 0) - (start?.touchOffset?.dy ?? 0);
    final y = Curves.easeOut.transform((dy.abs() / size.height).clamp(0.0, 1.0)) * dy.sign * most;
    return Offset(x, y.clamp(-most, most));
  }

  /// The screen's corner, which the shrunk page takes.
  static double corner(BuildContext context) => MediaQuery.displayCornerRadiiOf(context)?.topLeft.x ?? _corner;
}

/// A route that follows predictive back by driving its own animation,
/// rather than through TransitionRoute's handleStartBackGesture and the
/// rest: those mark a user gesture on the whole navigator
/// (didStartUserGesture) until the page has gone. The page under this one,
/// a MaterialPageRoute, reads that as its own pop gesture whenever it
/// rebuilds, and the first frame after letting go it does (it is the
/// current route again): it swaps its transition for the predictive back
/// one and rebuilds everything, and Android 16 shows a white frame. Nothing
/// here needs the mark: these pages take every tap while they move.
mixin OwnBackGesture<T> on TransitionRoute<T> {
  /// The gesture has gone [progress] of the way (0 to 1).
  void followBack(double progress) => controller!.value = 1 - progress;

  /// Cancelled: the page settles back.
  void settleBack() {
    if (!controller!.isCompleted) controller!.forward();
  }

  /// Let go: pops, the transition running from the top, as TransitionRoute
  /// does: the page leaves from where the gesture left it, not from the
  /// animation's value.
  void leaveFromTop() {
    navigator?.pop();
    if (controller!.isAnimating) controller!.reverse(from: controller!.upperBound);
  }
}
