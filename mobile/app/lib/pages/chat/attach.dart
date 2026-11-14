import 'dart:io';
import 'dart:math' as math;
import 'dart:typed_data';
import 'dart:ui' show lerpDouble;

import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/attachments.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'format.dart';
import 'viewer.dart';

/// The menu's and the cards' measures (DESIGN-mobile §5.4).
abstract final class AttachSize {
  /// The menu: its share of the input's width, rows, inner padding, corner,
  /// the icons' circles; the caption when full.
  static const menuShare = .7;
  static const row = 60.0;
  static const pad = 8.0;
  static const radius = 26.0;
  static const circle = 44.0;
  static const caption = 30.0;

  /// The cards in the input: height, a file's width, corner, the gap
  /// between them; the remove button and the area that takes its tap.
  static const card = 60.0;
  static const fileWidth = 184.0;
  static const cardRadius = 14.0;
  static const gap = 8.0;
  static const remove = 22.0;
  static const removeTarget = 36.0;

  /// The pictures in a user's bubble (§5.2).
  static const sent = 76.0;
  static const sentGap = 6.0;

  static double menuHeight({required bool full}) => pad * 2 + row * 3 + (full ? caption : 0);
}

/// The "+" menu (DESIGN-mobile §5.4, ADR-0055 §1): one pane that grows out
/// of the "+" over the input and shrinks back into it. Its parent places it
/// with the input's left and bottom edges and [AttachSize.menuShare] of its
/// width; [origin] is the "+" inside that box, from its bottom left.
///
/// The pane itself never fades (a pane under an opacity has nothing behind
/// it to show, as the activity strip says): it changes size and corners,
/// and what is on it fades. While it is small it sits over the "+", so it
/// carries a "+" of its own there: the "+" never blurs away under it, and
/// nothing jumps when it is gone.
class AttachMenu extends StatefulWidget {
  const AttachMenu({super.key, required this.open, required this.full, required this.origin, required this.onPick});

  /// Shown, or shrinking away.
  final bool open;

  /// The message has all the attachments it can carry: the rows are dim.
  final bool full;

  /// The "+" button: its left and bottom inside the menu's box, and size.
  final ({double left, double bottom, double size}) origin;
  final ValueChanged<AttachSource> onPick;

  @override
  State<AttachMenu> createState() => _AttachMenuState();
}

class _AttachMenuState extends State<AttachMenu> with SingleTickerProviderStateMixin {
  static const _grow = Duration(milliseconds: 240);
  static const _shrink = Duration(milliseconds: 200);

  late final _shown = AnimationController(
    vsync: this,
    duration: _grow,
    reverseDuration: _shrink,
    value: widget.open ? 1 : 0,
  );

  @override
  void didUpdateWidget(AttachMenu old) {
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
    final height = AttachSize.menuHeight(full: widget.full);
    return AnimatedBuilder(
      animation: _shown,
      builder: (context, _) {
        final t = _shown.value;
        if (t == 0) return const SizedBox.shrink();
        final shrinking = _shown.status == AnimationStatus.reverse;
        // Reduced motion: it is there at once; only what is on it fades (§12).
        final grow = still ? 1.0 : (shrinking ? Curves.easeInCubic : Curves.easeOutCubic).transform(t);
        // Shrinking, what is on it goes first: the pane folds away empty
        // rather than cropping its rows over what comes back under it.
        final fade = still
            ? t
            : (shrinking ? const Interval(.8, 1) : const Interval(.45, 1, curve: Curves.easeOut)).transform(t);
        final plus = still ? 0.0 : (1 - grow / .3).clamp(0.0, 1.0);
        return SizedBox(
          height: height,
          child: LayoutBuilder(
            builder: (context, box) {
              final o = widget.origin;
              final from = Rect.fromLTWH(o.left, height - o.bottom - o.size, o.size, o.size);
              final to = Offset.zero & Size(box.maxWidth, height);
              final rect = Rect.lerp(from, to, grow)!;
              final radius = lerpDouble(o.size / 2, AttachSize.radius, grow)!;
              return Stack(
                clipBehavior: Clip.none,
                children: [
                  Positioned.fromRect(
                    rect: rect,
                    child: Glass(radius: radius, child: const SizedBox.expand()),
                  ),
                  if (plus > 0)
                    Positioned.fromRect(
                      rect: from,
                      child: IgnorePointer(
                        child: Opacity(
                          opacity: plus,
                          child: const Center(child: AttachPlus()),
                        ),
                      ),
                    ),
                  Positioned.fill(
                    child: ClipRRect(
                      clipper: _RectClip(rect, radius),
                      child: IgnorePointer(
                        ignoring: !widget.open,
                        child: Opacity(
                          opacity: fade,
                          child: _Rows(full: widget.full, onPick: widget.onPick),
                        ),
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

/// The input's "+", also drawn on the menu while it is small.
class AttachPlus extends StatelessWidget {
  const AttachPlus({super.key});

  @override
  Widget build(BuildContext context) =>
      PhIconView(PhIcon.plus, size: 21, color: Tokens.of(context).color.textSecondary);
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

class _Rows extends StatelessWidget {
  const _Rows({required this.full, required this.onPick});
  final bool full;
  final ValueChanged<AttachSource> onPick;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: AttachSize.pad),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _Row(
            icon: PhIcon.camera,
            label: l.chatAttachCamera,
            enabled: !full,
            onTap: () => onPick(AttachSource.camera),
          ),
          _Row(icon: PhIcon.image, label: l.chatAttachPhotos, enabled: !full, onTap: () => onPick(AttachSource.photos)),
          _Row(
            icon: PhIcon.paperclip,
            label: l.chatAttachFiles,
            enabled: !full,
            onTap: () => onPick(AttachSource.files),
          ),
          if (full)
            SizedBox(
              height: AttachSize.caption,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 18),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: Text(
                    l.chatAttachFull(Attachments.max),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: t.caption.copyWith(color: t.color.textMuted),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// One way in: an icon in a chip-filled circle and its word. Pressed, the
/// row brightens like a tab at rest (a fill that fades, never an opacity on
/// the glass).
class _Row extends StatefulWidget {
  const _Row({required this.icon, required this.label, required this.enabled, required this.onTap});
  final PhIcon icon;
  final String label;
  final bool enabled;
  final VoidCallback onTap;

  @override
  State<_Row> createState() => _RowState();
}

class _RowState extends State<_Row> {
  bool _down = false;

  void _press(bool down) {
    if (_down != down) setState(() => _down = down);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final ink = widget.enabled ? t.color.text : t.color.textMuted;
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
          height: AttachSize.row,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: AttachSize.pad),
            child: Lens(
              radius: AttachSize.row / 2,
              fade: _down ? 1 : 0,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                child: Row(
                  children: [
                    Container(
                      width: AttachSize.circle,
                      height: AttachSize.circle,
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

/// The cards in the input, above the words (§5.4): pictures as thumbnails,
/// other files by name and size; one row that scrolls sideways.
class AttachmentStrip extends StatelessWidget {
  const AttachmentStrip({
    super.key,
    required this.attachments,
    required this.locked,
    required this.onRemove,
    required this.onRetry,
  });
  final List<Attachment> attachments;

  /// Sending: nothing can be taken out.
  final bool locked;
  final ValueChanged<String> onRemove;
  final ValueChanged<String> onRetry;

  @override
  Widget build(BuildContext context) {
    final pictures = [
      for (final a in attachments)
        if (a.file.image && a.phase == AttachPhase.done) a,
    ];
    return SizedBox(
      height: AttachSize.card,
      child: ListView.separated(
        scrollDirection: Axis.horizontal,
        padding: EdgeInsets.zero,
        itemCount: attachments.length,
        separatorBuilder: (_, _) => const SizedBox(width: AttachSize.gap),
        itemBuilder: (context, i) {
          final a = attachments[i];
          VoidCallback? onTap;
          if (a.phase == AttachPhase.failed) {
            onTap = () => onRetry(a.id);
          } else if (a.file.image && a.phase == AttachPhase.done) {
            onTap = () => _view(context, pictures, pictures.indexOf(a));
          }
          return AttachmentCard(
            key: ValueKey(a.id),
            attachment: a,
            onTap: onTap,
            onRemove: locked ? null : () => onRemove(a.id),
          );
        },
      ),
    );
  }

  static void _view(BuildContext context, List<Attachment> pictures, int initial) => openPictures(
    context,
    initial: initial,
    pictures: [
      for (final p in pictures)
        Picture(
          title: p.file.name,
          description: L10n.of(context).chatAttachImage(p.file.name),
          load: () => _read(p.file.path),
        ),
    ],
  );

  static Future<Uint8List?> _read(String path) async {
    try {
      return await File(path).readAsBytes();
    } catch (_) {
      return null;
    }
  }
}

/// One attachment (§5.4). A picture is its thumbnail; a file is an icon,
/// its name and its size. Uploading, a ring or a percentage; failed, a
/// retry mark or a line in Danger. The remove button sits at the top right.
class AttachmentCard extends StatelessWidget {
  const AttachmentCard({super.key, required this.attachment, this.onTap, this.onRemove});
  final Attachment attachment;
  final VoidCallback? onTap;
  final VoidCallback? onRemove;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final a = attachment;
    final percent = (a.progress * 100).floor();
    final state = switch (a.phase) {
      AttachPhase.uploading => l.chatAttachUploading(percent),
      AttachPhase.failed => l.chatAttachUploadFailed,
      AttachPhase.done => fileSize(a.file.size),
    };
    final card = a.file.image ? _picture(context, t) : _file(context, t, l, percent);
    return Semantics(
      container: true,
      child: SizedBox(
        width: a.file.image ? AttachSize.card : AttachSize.fileWidth,
        height: AttachSize.card,
        child: Stack(
          children: [
            Positioned.fill(
              child: Semantics(
                container: true,
                button: onTap != null,
                image: a.file.image,
                label: [a.file.image ? l.chatAttachImage(a.file.name) : a.file.name, state].join(', '),
                excludeSemantics: true,
                child: GestureDetector(behavior: HitTestBehavior.opaque, onTap: onTap, child: card),
              ),
            ),
            if (onRemove != null)
              Positioned(
                top: 0,
                right: 0,
                child: Semantics(
                  container: true,
                  button: true,
                  label: l.chatAttachRemove(a.file.name),
                  excludeSemantics: true,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: onRemove,
                    child: SizedBox.square(
                      dimension: AttachSize.removeTarget,
                      child: Align(
                        alignment: const Alignment(.55, -.55),
                        child: Container(
                          width: AttachSize.remove,
                          height: AttachSize.remove,
                          decoration: BoxDecoration(color: t.color.inverse, shape: BoxShape.circle),
                          alignment: Alignment.center,
                          child: PhIconView(PhIcon.x, size: 13, color: t.color.onInverse),
                        ),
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

  Widget _picture(BuildContext context, Tokens t) {
    final a = attachment;
    final dpr = MediaQuery.devicePixelRatioOf(context);
    return Container(
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(AttachSize.cardRadius)),
      foregroundDecoration: BoxDecoration(
        borderRadius: BorderRadius.circular(AttachSize.cardRadius),
        border: Border.all(color: t.color.hairline),
      ),
      clipBehavior: Clip.antiAlias,
      child: Stack(
        fit: StackFit.expand,
        children: [
          Image(
            image: ResizeImage(FileImage(File(a.file.path)), width: (AttachSize.card * dpr).round()),
            fit: BoxFit.cover,
            gaplessPlayback: true,
            errorBuilder: (_, _, _) => Center(child: PhIconView(PhIcon.image, size: 20, color: t.color.textMuted)),
          ),
          if (a.phase != AttachPhase.done)
            ColoredBox(
              color: t.veil,
              child: Center(
                child: a.phase == AttachPhase.failed
                    ? PhIconView(PhIcon.rotateCcw, size: 20, color: t.onVeil)
                    : ProgressRing(value: a.progress, size: 20, color: t.onVeil),
              ),
            ),
        ],
      ),
    );
  }

  Widget _file(BuildContext context, Tokens t, L10n l, int percent) {
    final a = attachment;
    final failed = a.phase == AttachPhase.failed;
    final second = switch (a.phase) {
      AttachPhase.uploading => '$percent%',
      AttachPhase.failed => l.chatAttachUploadFailed,
      AttachPhase.done => fileSize(a.file.size),
    };
    return Container(
      decoration: BoxDecoration(color: t.chip, borderRadius: BorderRadius.circular(AttachSize.cardRadius)),
      padding: const EdgeInsets.only(left: 12, right: AttachSize.removeTarget - 6),
      child: Row(
        children: [
          PhIconView(
            failed ? PhIcon.rotateCcw : PhIcon.file,
            size: 20,
            color: failed ? t.color.danger : t.color.textSecondary,
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              mainAxisAlignment: MainAxisAlignment.center,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                MiddleEllipsis(a.file.name, style: t.small.copyWith(color: t.color.text)),
                const SizedBox(height: 2),
                Text(
                  second,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: t.tiny.copyWith(color: failed ? t.color.danger : t.color.textMuted),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// How far an upload has come: a faint ring and the part done over it.
class ProgressRing extends StatelessWidget {
  const ProgressRing({super.key, required this.value, this.size = 20, this.stroke = 2, required this.color});
  final double value, size, stroke;
  final Color color;

  @override
  Widget build(BuildContext context) =>
      CustomPaint(size: Size.square(size), painter: _Ring(value.clamp(0.0, 1.0), stroke, color));
}

class _Ring extends CustomPainter {
  const _Ring(this.value, this.stroke, this.color);
  final double value, stroke;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final rect = Offset.zero & size;
    final inner = rect.deflate(stroke / 2);
    final paint = Paint()
      ..style = PaintingStyle.stroke
      ..strokeWidth = stroke
      ..strokeCap = StrokeCap.round;
    canvas.drawArc(inner, 0, math.pi * 2, false, paint..color = color.withValues(alpha: .3));
    // A sliver at the start, so a ring at 0% still says it has begun.
    final sweep = math.max(value, .04) * math.pi * 2;
    canvas.drawArc(inner, -math.pi / 2, sweep, false, paint..color = color);
  }

  @override
  bool shouldRepaint(_Ring old) => old.value != value || old.color != color || old.stroke != stroke;
}

/// A file's size: 512 B, 34 KB, 1.2 MB, 1.1 GB.
String fileSize(int bytes) {
  if (bytes < 1024) return '$bytes B';
  const units = ['KB', 'MB', 'GB', 'TB'];
  var v = bytes / 1024;
  var i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  final shown = v >= 10 || i == 0 ? v.round().toString() : v.toStringAsFixed(1);
  return '$shown ${units[i]}';
}
