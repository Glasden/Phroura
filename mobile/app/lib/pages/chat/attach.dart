import 'dart:io';
import 'dart:math' as math;
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../state/attachments.dart';
import '../../theme/tokens.dart';
import '../../ui/glass_menu.dart';
import '../../ui/icons.dart';
import 'format.dart';
import 'picture_flight.dart';
import 'viewer.dart';

/// The menu's and the cards' measures (DESIGN-mobile §5.4); the menu's
/// rows are any glass menu's (MenuSize).
abstract final class AttachSize {
  /// The menu: its share of the input's width; the caption when full.
  static const menuShare = MenuSize.share;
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

  static double menuHeight({required bool full}) => MenuSize.height(3, below: full ? caption : 0);
}

/// The "+" menu (DESIGN-mobile §5.4, ADR-0055 §1): one pane that grows out
/// of the "+" over the input and shrinks back into it (GrowingMenu). Its
/// parent places it with the input's left and bottom edges and
/// [AttachSize.menuShare] of its width; [origin] is the "+" inside that box,
/// from its bottom left. While it is small it carries a "+" of its own.
class AttachMenu extends StatelessWidget {
  const AttachMenu({super.key, required this.open, required this.full, required this.origin, required this.onPick});

  /// Shown, or shrinking away.
  final bool open;

  /// The message has all the attachments it can carry: the rows are dim.
  final bool full;

  /// The "+" button: its left and bottom inside the menu's box, and size.
  final ({double left, double bottom, double size}) origin;
  final ValueChanged<AttachSource> onPick;

  @override
  Widget build(BuildContext context) {
    final o = origin;
    return GrowingMenu(
      open: open,
      height: AttachSize.menuHeight(full: full),
      origin: (box) => Rect.fromLTWH(o.left, box.height - o.bottom - o.size, o.size, o.size),
      glyph: const AttachPlus(),
      child: _Rows(full: full, onPick: onPick),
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

class _Rows extends StatelessWidget {
  const _Rows({required this.full, required this.onPick});
  final bool full;
  final ValueChanged<AttachSource> onPick;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return MenuRows(
      children: [
        MenuRow(
          icon: PhIcon.camera,
          label: l.chatAttachCamera,
          enabled: !full,
          onTap: () => onPick(AttachSource.camera),
        ),
        MenuRow(
          icon: PhIcon.image,
          label: l.chatAttachPhotos,
          enabled: !full,
          onTap: () => onPick(AttachSource.photos),
        ),
        MenuRow(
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
    );
  }
}

/// The cards in the input, above the words (§5.4): pictures as thumbnails,
/// other files by name and size; one row that scrolls sideways.
class AttachmentStrip extends StatefulWidget {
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
  State<AttachmentStrip> createState() => _AttachmentStripState();
}

class _AttachmentStripState extends State<AttachmentStrip> {
  /// The pictures' cards, which the viewer grows out of (§12), by id.
  final _spots = <String, PictureSpot>{};

  PictureSpot _spot(String id) => _spots.putIfAbsent(id, PictureSpot.new);

  @override
  void didUpdateWidget(AttachmentStrip old) {
    super.didUpdateWidget(old);
    final ids = {for (final a in widget.attachments) a.id};
    final gone = [
      for (final id in _spots.keys)
        if (!ids.contains(id)) id,
    ];
    if (gone.isEmpty) return;
    final spots = [for (final id in gone) _spots.remove(id)!];
    // Once their cards have gone with this frame.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      for (final s in spots) {
        s.dispose();
      }
    });
  }

  @override
  void dispose() {
    for (final s in _spots.values) {
      s.dispose();
    }
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final attachments = widget.attachments;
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
            onTap = () => widget.onRetry(a.id);
          } else if (a.file.image && a.phase == AttachPhase.done) {
            onTap = () => _view(context, pictures, pictures.indexOf(a));
          }
          return AttachmentCard(
            key: ValueKey(a.id),
            attachment: a,
            onTap: onTap,
            onRemove: widget.locked ? null : () => widget.onRemove(a.id),
            spot: a.file.image ? _spot(a.id) : null,
          );
        },
      ),
    );
  }

  void _view(BuildContext context, List<Attachment> pictures, int initial) => openPictures(
    context,
    initial: initial,
    pictures: [
      for (final p in pictures)
        Picture(
          title: p.file.name,
          description: L10n.of(context).chatAttachImage(p.file.name),
          load: () => _read(p.file.path),
          spot: _spot(p.id),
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
  const AttachmentCard({super.key, required this.attachment, this.onTap, this.onRemove, this.spot});
  final Attachment attachment;
  final VoidCallback? onTap;
  final VoidCallback? onRemove;

  /// A picture's card: the viewer grows the picture out of it (§12).
  final PictureSpot? spot;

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
    spot?.radius = AttachSize.cardRadius;
    return Semantics(
      container: true,
      child: PictureSpotBox(
        spot: spot,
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
      ),
    );
  }

  Widget _picture(BuildContext context, Tokens t) {
    final a = attachment;
    final dpr = MediaQuery.devicePixelRatioOf(context);
    final shown = ResizeImage(FileImage(File(a.file.path)), width: (AttachSize.card * dpr).round());
    spot?.shown = shown;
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
            image: shown,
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
