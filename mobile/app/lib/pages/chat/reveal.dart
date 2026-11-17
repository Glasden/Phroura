import 'package:flutter/rendering.dart';
import 'package:material_ui/material_ui.dart';

import 'format.dart';

// Motion of what comes and unfolds in the chat page's lists (DESIGN-mobile
// §12): it grows from its top while its content fades in, so what is under
// it slides instead of jumping.

/// [child] from its top down, [size] of its height, at [opacity]. Whole and
/// opaque it costs nothing over the child itself, and what it builds keeps
/// its shape at every value, so the child keeps its state when it stops
/// moving: lists keep it around every item.
class Reveal extends StatelessWidget {
  const Reveal({super.key, required this.size, required this.opacity, required this.child});
  final double size, opacity;
  final Widget child;

  @override
  Widget build(BuildContext context) => _RevealBox(
    size: size.clamp(0.0, 1.0),
    child: Opacity(opacity: opacity.clamp(0.0, 1.0), child: child),
  );
}

class _RevealBox extends SingleChildRenderObjectWidget {
  const _RevealBox({required this.size, super.child});
  final double size;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderRevealBox(size);

  @override
  void updateRenderObject(BuildContext context, _RenderRevealBox renderObject) => renderObject.share = size;
}

/// Lays its child out as it would be, and takes a share of its height,
/// clipping the rest away while it is not all of it.
class _RenderRevealBox extends RenderProxyBox {
  _RenderRevealBox(this._share);
  double _share;
  set share(double v) {
    if (v == _share) return;
    _share = v;
    markNeedsLayout();
  }

  final _clip = LayerHandle<ClipRectLayer>();

  Size _of(Size child) => constraints.constrain(Size(child.width, child.height * _share));

  @override
  Size computeDryLayout(BoxConstraints constraints) {
    final c = child;
    if (c == null) return constraints.smallest;
    final s = c.getDryLayout(constraints);
    return constraints.constrain(Size(s.width, s.height * _share));
  }

  @override
  double computeMinIntrinsicHeight(double width) => super.computeMinIntrinsicHeight(width) * _share;

  @override
  double computeMaxIntrinsicHeight(double width) => super.computeMaxIntrinsicHeight(width) * _share;

  @override
  void performLayout() {
    final c = child;
    if (c == null) {
      size = constraints.smallest;
      return;
    }
    c.layout(constraints, parentUsesSize: true);
    size = _of(c.size);
  }

  @override
  void paint(PaintingContext context, Offset offset) {
    if (child == null) return;
    if (_share >= 1) {
      _clip.layer = null;
      super.paint(context, offset);
      return;
    }
    if (_share <= 0) {
      _clip.layer = null;
      return;
    }
    _clip.layer = context.pushClipRect(
      needsCompositing,
      offset,
      Offset.zero & size,
      super.paint,
      oldLayer: _clip.layer,
    );
  }

  @override
  bool hitTest(BoxHitTestResult result, {required Offset position}) =>
      _share > 0 && super.hitTest(result, position: position);

  @override
  void dispose() {
    _clip.layer = null;
    super.dispose();
  }
}

/// What a tap unfolds under a line (a step's output): it grows from nothing,
/// its content fading in over the second half; folding, the content fades
/// out first, and both ways move fast first and slow last: played backward,
/// the same curve would barely move for most of its way (§12). With motion
/// reduced, the height is there at once and only the fade remains. Nothing
/// is built while it is folded.
class Unfold extends StatefulWidget {
  const Unfold({super.key, required this.open, required this.builder});
  final bool open;
  final WidgetBuilder builder;

  @override
  State<Unfold> createState() => _UnfoldState();
}

class _UnfoldState extends State<Unfold> with SingleTickerProviderStateMixin {
  late final _c = AnimationController(
    vsync: this,
    duration: ChatSize.unfold,
    reverseDuration: ChatSize.fold,
    value: widget.open ? 1 : 0,
  )..addStatusListener(_settled);

  void _settled(AnimationStatus s) {
    if (s == AnimationStatus.dismissed && mounted) setState(() {});
  }

  @override
  void didUpdateWidget(Unfold old) {
    super.didUpdateWidget(old);
    if (widget.open == old.open) return;
    widget.open ? _c.forward() : _c.reverse();
  }

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!widget.open && _c.isDismissed) return const SizedBox.shrink();
    final reduce = MediaQuery.disableAnimationsOf(context);
    return AnimatedBuilder(
      animation: _c,
      child: widget.builder(context),
      builder: (context, child) {
        final t = _c.value;
        final folding = _c.status == AnimationStatus.reverse;
        return Reveal(
          size: reduce ? 1 : (folding ? Curves.easeInCubic : Curves.easeOutCubic).transform(t),
          opacity: (folding ? const Interval(.6, 1) : const Interval(.35, 1, curve: Curves.easeOut)).transform(t),
          child: child!,
        );
      },
    );
  }
}
