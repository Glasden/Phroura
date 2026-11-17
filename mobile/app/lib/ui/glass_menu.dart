import 'dart:ui' show lerpDouble;

import 'package:material_ui/material_ui.dart';

import '../glass/glass.dart';
import '../theme/tokens.dart';
import 'icons.dart';

/// The glass menus' measures (DESIGN-mobile §5.1, §5.4): their share of the
/// width they open over, rows, inner padding, corner, the icons' circles.
abstract final class MenuSize {
  static const share = .7;
  static const row = 60.0;
  static const pad = 8.0;
  static const radius = 26.0;
  static const circle = 44.0;

  /// A pane of [rows] rows, with [below] more under them.
  static double height(int rows, {double below = 0}) => pad * 2 + row * rows + below;
}

/// A menu that grows out of the button it opens from and shrinks back into
/// it (DESIGN-mobile §5.1, §5.4): one pane in a box of [height] and the
/// width its parent gives, setting out from [origin], the button in that
/// box.
///
/// The pane itself never fades (a pane under an opacity has nothing behind
/// it to show, as the activity strip says): it changes size and corners,
/// and what is on it fades. While it is small it sits over the button, so it
/// carries the button's [glyph] there: the glyph never blurs away under it,
/// and nothing jumps when it is gone. A button that is a pane of its own
/// hides its glass until [onGone]: the menu is that glass, grown.
class GrowingMenu extends StatefulWidget {
  const GrowingMenu({
    super.key,
    required this.open,
    required this.height,
    required this.origin,
    required this.glyph,
    required this.child,
    this.onGone,
  });

  /// Shown, or shrinking away.
  final bool open;
  final double height;

  /// The button, in a box of the given size.
  final Rect Function(Size box) origin;
  final Widget glyph;

  /// What is on the pane, laid out at its full size.
  final Widget child;

  /// Shrunk all the way back into the button.
  final VoidCallback? onGone;

  @override
  State<GrowingMenu> createState() => _GrowingMenuState();
}

class _GrowingMenuState extends State<GrowingMenu> with SingleTickerProviderStateMixin {
  static const _grow = Duration(milliseconds: 240);
  static const _shrink = Duration(milliseconds: 200);

  late final _shown = AnimationController(
    vsync: this,
    duration: _grow,
    reverseDuration: _shrink,
    value: widget.open ? 1 : 0,
  )..addStatusListener(_moved);

  void _moved(AnimationStatus s) {
    if (s == AnimationStatus.dismissed) widget.onGone?.call();
  }

  @override
  void didUpdateWidget(GrowingMenu old) {
    super.didUpdateWidget(old);
    if (old.open == widget.open) return;
    if (widget.open) {
      _shown.forward();
    } else {
      _shown.reverse();
    }
  }

  @override
  void dispose() {
    _shown.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final still = MediaQuery.disableAnimationsOf(context);
    final height = widget.height;
    return AnimatedBuilder(
      animation: _shown,
      builder: (context, _) {
        final t = _shown.value;
        // Just opened, it is there over the button already: a button whose
        // glass it is has none this frame.
        if (t == 0 && !widget.open) return const SizedBox.shrink();
        final shrinking = _shown.status == AnimationStatus.reverse;
        // Reduced motion: it is there at once; only what is on it fades (§12).
        final grow = still ? 1.0 : (shrinking ? Curves.easeInCubic : Curves.easeOutCubic).transform(t);
        // Shrinking, what is on it goes first: the pane folds away empty
        // rather than cropping its rows over what comes back under it.
        final fade = still
            ? t
            : (shrinking ? const Interval(.8, 1) : const Interval(.45, 1, curve: Curves.easeOut)).transform(t);
        final glyph = still ? 0.0 : (1 - grow / .3).clamp(0.0, 1.0);
        return SizedBox(
          height: height,
          child: LayoutBuilder(
            builder: (context, box) {
              final from = widget.origin(Size(box.maxWidth, height));
              final to = Offset.zero & Size(box.maxWidth, height);
              final rect = Rect.lerp(from, to, grow)!;
              final radius = lerpDouble(from.shortestSide / 2, MenuSize.radius, grow)!;
              return Stack(
                clipBehavior: Clip.none,
                children: [
                  Positioned.fromRect(
                    rect: rect,
                    child: Glass(radius: radius, child: const SizedBox.expand()),
                  ),
                  if (glyph > 0)
                    Positioned.fromRect(
                      rect: from,
                      child: IgnorePointer(
                        child: Opacity(
                          opacity: glyph,
                          child: Center(child: widget.glyph),
                        ),
                      ),
                    ),
                  Positioned.fill(
                    child: ClipRRect(
                      clipper: _RectClip(rect, radius),
                      child: IgnorePointer(
                        ignoring: !widget.open,
                        child: Opacity(opacity: fade, child: widget.child),
                      ),
                    ),
                  ),
                ],
              );
            },
          ),
        );
      },
    );
  }
}

class _RectClip extends CustomClipper<RRect> {
  const _RectClip(this.rect, this.radius);
  final Rect rect;
  final double radius;

  @override
  RRect getClip(Size size) => RRect.fromRectAndRadius(rect, Radius.circular(radius));

  @override
  bool shouldReclip(_RectClip old) => old.rect != rect || old.radius != radius;
}

/// A menu's rows, with its inner padding above and below.
class MenuRows extends StatelessWidget {
  const MenuRows({super.key, required this.children});
  final List<Widget> children;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.symmetric(vertical: MenuSize.pad),
    child: Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: children),
  );
}

/// One of a menu's rows: an icon in a chip-filled circle and its word.
/// Pressed, the row brightens like a tab at rest (a fill that fades, never
/// an opacity on the glass). [danger]: it ends something, in `Danger`
/// (§5.1).
class MenuRow extends StatefulWidget {
  const MenuRow({
    super.key,
    required this.icon,
    required this.label,
    required this.onTap,
    this.enabled = true,
    this.danger = false,
  });
  final PhIcon icon;
  final String label;
  final VoidCallback onTap;
  final bool enabled;
  final bool danger;

  @override
  State<MenuRow> createState() => _MenuRowState();
}

class _MenuRowState extends State<MenuRow> {
  bool _down = false;

  void _press(bool down) {
    if (_down != down) setState(() => _down = down);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final ink = !widget.enabled
        ? t.color.textMuted
        : widget.danger
        ? t.color.danger
        : t.color.text;
    return Semantics(
      button: true,
      enabled: widget.enabled,
      label: widget.label,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTapDown: widget.enabled ? (_) => _press(true) : null,
        onTapUp: widget.enabled ? (_) => _press(false) : null,
        onTapCancel: () => _press(false),
        onTap: widget.enabled ? widget.onTap : null,
        child: SizedBox(
          height: MenuSize.row,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: MenuSize.pad),
            child: Lens(
              radius: MenuSize.row / 2,
              fade: _down ? 1 : 0,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                child: Row(
                  children: [
                    Container(
                      width: MenuSize.circle,
                      height: MenuSize.circle,
                      decoration: BoxDecoration(color: t.chip, shape: BoxShape.circle),
                      alignment: Alignment.center,
                      child: PhIconView(widget.icon, size: 21, color: ink),
                    ),
                    const SizedBox(width: 14),
                    Expanded(
                      child: Text(
                        widget.label,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: t.body.copyWith(fontSize: 17, color: ink),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
