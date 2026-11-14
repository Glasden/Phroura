import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'glass.dart' show restLight;

/// Where the light is for the glass, from how the phone is held
/// (DESIGN-mobile §9.2: the light follows how the phone is held; §12: it is
/// not motion, and stops while the app is in the background). MainActivity's tilt channel sends gravity in screen axes (x
/// right, y toward the top of the screen, z out of it, the way it points
/// up); the value is [restLight]'s kind: x right, y down, z out, a unit
/// vector toward the light.
class TiltLight extends ValueNotifier<List<double>> {
  TiltLight() : super(restLight);

  static const _ch = EventChannel('dev.phroura.mobile/tilt');

  /// A turn of the wrist moves the light this many times as far, or held
  /// upright the light would barely leave the top.
  static const rollGain = 2.5;

  /// Smoothing per reading (about 50 a second) and the least change that
  /// repaints: hand tremor should not repaint the glass every frame.
  static const _ease = .2, _step = .012;

  StreamSubscription<Object?>? _sub;
  List<double>? _up;

  void start() => _sub ??= _ch.receiveBroadcastStream().listen(_reading, onError: (Object _) {});

  void stop() {
    _sub?.cancel();
    _sub = null;
  }

  void _reading(Object? event) {
    if (event is! List || event.length < 3) return;
    final v = [for (final x in event.take(3)) (x as num).toDouble()];
    final n = math.sqrt(v[0] * v[0] + v[1] * v[1] + v[2] * v[2]);
    if (n < 1) return;
    final up = [v[0] / n, v[1] / n, v[2] / n];
    final was = _up;
    _up = was == null ? up : [for (var i = 0; i < 3; i++) was[i] + (up[i] - was[i]) * _ease];
    final next = lightFor(_up!);
    if (Iterable.generate(3).any((i) => (next[i] - value[i]).abs() > _step)) value = next;
  }

  /// The light for a phone whose "up" is [up] in screen axes. Flat on a
  /// table it is overhead (an even rim); upright it lies above the top of
  /// the screen; rolled, it moves round toward the side that rose.
  static List<double> lightFor(List<double> up) {
    final tilt = math.sqrt(up[0] * up[0] + up[1] * up[1]).clamp(0.0, 1.0);
    var dx = up[0] * rollGain, dy = -up[1];
    final dl = math.sqrt(dx * dx + dy * dy);
    if (dl < 1e-3) {
      dx = 0;
      dy = -1;
    } else {
      dx /= dl;
      dy /= dl;
    }
    return [dx * tilt, dy * tilt, math.sqrt(math.max(0.0, 1 - tilt * tilt))];
  }

  @override
  void dispose() {
    stop();
    super.dispose();
  }
}
