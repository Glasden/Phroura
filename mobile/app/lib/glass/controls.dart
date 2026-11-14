import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/physics.dart';
import 'package:material_ui/material_ui.dart';

import 'glass.dart';

/// A pane that answers a press the way iOS 26's glass does: it swells a
/// little and its light grows, and it springs back, a touch past, when let
/// go (DESIGN-mobile §12). [pulse] presses it from code.
class Pressable extends StatefulWidget {
  const Pressable({super.key, required this.builder, this.pulse, this.onTap});

  /// Builds the pane; hand `lift` to its [Glass].
  final Widget Function(BuildContext context, ValueListenable<double> lift) builder;
  final Listenable? pulse;
  final VoidCallback? onTap;

  @override
  State<Pressable> createState() => _PressableState();
}

class _PressableState extends State<Pressable> with SingleTickerProviderStateMixin {
  late final _lift = AnimationController.unbounded(vsync: this);
  static final _spring = SpringDescription.withDampingRatio(mass: 1, stiffness: 420, ratio: .62);
  Timer? _release;

  void _to(double v) {
    // Reduced motion: no swelling (§12).
    if (MediaQuery.disableAnimationsOf(context)) return;
    _lift.animateWith(SpringSimulation(_spring, _lift.value, v, _lift.velocity));
  }

  void _down() {
    _release?.cancel();
    _to(1);
  }

  void _up() => _to(0);

  void _pulse() {
    _down();
    _release = Timer(const Duration(milliseconds: 140), _up);
  }

  @override
  void initState() {
    super.initState();
    widget.pulse?.addListener(_pulse);
  }

  @override
  void didUpdateWidget(Pressable old) {
    super.didUpdateWidget(old);
    if (old.pulse != widget.pulse) {
      old.pulse?.removeListener(_pulse);
      widget.pulse?.addListener(_pulse);
    }
  }

  @override
  void dispose() {
    widget.pulse?.removeListener(_pulse);
    _release?.cancel();
    _lift.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => GestureDetector(
    behavior: HitTestBehavior.opaque,
    onTapDown: (_) => _down(),
    onTapUp: (_) {
      _up();
      widget.onTap?.call();
    },
    onTapCancel: _up,
    child: AnimatedBuilder(
      animation: _lift,
      builder: (context, child) => Transform.scale(scale: 1 + .1 * _lift.value, child: child),
      child: widget.builder(context, _lift),
    ),
  );
}

/// Tabs in one glass pane whose selection moves like iOS 26's tab bar: at
/// rest a patch under the selected tab; when it moves it lifts into a clear
/// lens over the bar ([GlassLens]) that slides on a spring, stretches with
/// its speed, and settles back into the patch. Tap a tab or drag along the
/// bar. [drive] selects a tab from code. With reduced motion the patch moves
/// straight to the tab and no lens rises (§12).
class GlassTabs extends StatefulWidget {
  const GlassTabs({
    super.key,
    required this.count,
    required this.itemBuilder,
    required this.height,
    this.padding = 4,
    this.drive,
    this.initial = 0,
    this.onChanged,
    this.semanticLabels,
  });

  final int count;

  /// Told the index the user chose.
  final ValueChanged<int>? onChanged;

  /// What a screen reader says for each tab.
  final List<String>? semanticLabels;
  final Widget Function(BuildContext context, int index, bool selected) itemBuilder;
  final double height, padding;
  final ValueListenable<int>? drive;
  final int initial;

  @override
  State<GlassTabs> createState() => _GlassTabsState();
}

class _GlassTabsState extends State<GlassTabs> with TickerProviderStateMixin {
  /// The selection's place, in tabs: 1.5 is halfway between the second and third.
  late final _pos = AnimationController.unbounded(vsync: this, value: widget.initial.toDouble());
  late final _lift = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 150),
    reverseDuration: const Duration(milliseconds: 260),
  );
  late final _both = Listenable.merge([_pos, _lift]);
  late int _selected = widget.initial;
  static final _spring = SpringDescription.withDampingRatio(mass: 1, stiffness: 240, ratio: .74);
  double _slot = 1;
  bool _dragging = false;

  void _go(int i, {double? velocity, bool user = true}) {
    final changed = i != _selected;
    setState(() => _selected = i);
    if (changed && user) widget.onChanged?.call(i);
    if (MediaQuery.disableAnimationsOf(context)) {
      _pos.value = i.toDouble();
      _lift.value = 0;
      return;
    }
    _lift.forward();
    _pos
        .animateWith(SpringSimulation(_spring, _pos.value, i.toDouble(), velocity ?? _pos.velocity))
        .whenCompleteOrCancel(() {
          if (mounted && !_dragging && !_pos.isAnimating) _lift.reverse();
        });
  }

  void _driven() => _go(widget.drive!.value.clamp(0, widget.count - 1), user: false);

  @override
  void initState() {
    super.initState();
    widget.drive?.addListener(_driven);
  }

  @override
  void didUpdateWidget(GlassTabs old) {
    super.didUpdateWidget(old);
    if (old.drive != widget.drive) {
      old.drive?.removeListener(_driven);
      widget.drive?.addListener(_driven);
    }
  }

  @override
  void dispose() {
    widget.drive?.removeListener(_driven);
    _pos.dispose();
    _lift.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final h = widget.height, pad = widget.padding, r = h / 2;
    return LayoutBuilder(
      builder: (context, box) {
        final w = box.maxWidth;
        _slot = (w - 2 * pad) / widget.count;
        return GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTapUp: (d) => _go(((d.localPosition.dx - pad) / _slot).floor().clamp(0, widget.count - 1)),
          onHorizontalDragStart: (_) {
            if (MediaQuery.disableAnimationsOf(context)) return;
            _dragging = true;
            _pos.stop();
            _lift.forward();
          },
          onHorizontalDragUpdate: (d) {
            if (_dragging) _pos.value = (_pos.value + d.delta.dx / _slot).clamp(-.3, widget.count - .7);
          },
          onHorizontalDragEnd: (d) {
            if (!_dragging) return;
            _dragging = false;
            final v = d.velocity.pixelsPerSecond.dx / _slot;
            _go((_pos.value + v * .12).round().clamp(0, widget.count - 1), velocity: v);
          },
          child: SizedBox(
            width: w,
            height: h,
            child: Stack(
              clipBehavior: Clip.none,
              children: [
                Positioned.fill(
                  child: Glass(
                    radius: r,
                    padding: EdgeInsets.all(pad),
                    child: Stack(
                      children: [
                        // The patch at rest, under the labels; it fades as the lens rises.
                        AnimatedBuilder(
                          animation: _both,
                          builder: (context, _) => Positioned(
                            left: _pos.value * _slot,
                            top: 0,
                            bottom: 0,
                            width: _slot,
                            child: Lens(radius: r - pad, fade: 1 - _lift.value, child: const SizedBox.expand()),
                          ),
                        ),
                        Row(
                          children: [
                            for (var i = 0; i < widget.count; i++)
                              Expanded(
                                child: Semantics(
                                  button: true,
                                  selected: i == _selected,
                                  label: widget.semanticLabels?[i],
                                  onTap: () => _go(i),
                                  excludeSemantics: widget.semanticLabels != null,
                                  child: widget.itemBuilder(context, i, i == _selected),
                                ),
                              ),
                          ],
                        ),
                      ],
                    ),
                  ),
                ),
                // The lens, over the labels, so it shows them larger.
                AnimatedBuilder(
                  animation: _both,
                  builder: (context, _) {
                    final k = Curves.easeOut.transform(_lift.value);
                    if (k < .01) return const SizedBox.shrink();
                    final speed = (_pos.velocity.abs() * _slot / 1800).clamp(0.0, .35);
                    final lw = _slot * (1 + .16 * k) * (1 + speed);
                    final lh = (h - 2 * pad) * (1 + .26 * k) * (1 - .3 * speed);
                    final cx = pad + (_pos.value + .5) * _slot;
                    return Positioned(
                      left: cx - lw / 2,
                      top: h / 2 - lh / 2,
                      width: lw,
                      height: lh,
                      child: IgnorePointer(
                        child: GlassLens(radius: lh / 2, lift: _lift),
                      ),
                    );
                  },
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}
