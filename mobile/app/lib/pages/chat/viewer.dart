import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'conversation.dart';
import 'format.dart';
import 'turns.dart';

/// One picture for the viewer: the header's words, what a screen reader
/// says, and its bytes.
class Picture {
  const Picture({required this.title, required this.description, required this.load});
  final String title;
  final String description;

  /// Called once per viewer.
  final Future<Uint8List?> Function() load;
}

/// The pictures of a turn, whole, one at a time: swipe between them, pinch
/// to look closer (§5.2).
Future<void> openViewer(
  BuildContext context, {
  required List<ImageRef> images,
  required int initial,
  required Future<Uint8List?> Function(ImageRef ref) load,
}) {
  final l = L10n.of(context);
  return openPictures(
    context,
    initial: initial,
    pictures: [
      for (final r in images)
        Picture(
          title: r.label ?? l.chatImageLabel,
          description: r.toolId == null ? l.chatUserImage : l.chatImage(r.label ?? l.chatImageLabel),
          load: () => load(r),
        ),
    ],
  );
}

/// Any pictures, whole, one at a time (§5.2, §5.4).
Future<void> openPictures(BuildContext context, {required List<Picture> pictures, required int initial}) =>
    Navigator.of(context).push(
      PageRouteBuilder<void>(
        opaque: true,
        transitionDuration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : const Duration(milliseconds: 200),
        reverseTransitionDuration: MediaQuery.disableAnimationsOf(context)
            ? Duration.zero
            : const Duration(milliseconds: 160),
        pageBuilder: (_, _, _) => ImageViewer(pictures: pictures, initial: initial),
        transitionsBuilder: (_, animation, _, child) => FadeTransition(opacity: animation, child: child),
      ),
    );

class ImageViewer extends StatefulWidget {
  const ImageViewer({super.key, required this.pictures, required this.initial});
  final List<Picture> pictures;
  final int initial;

  @override
  State<ImageViewer> createState() => _ImageViewerState();
}

class _ImageViewerState extends State<ImageViewer> {
  late final _pages = PageController(initialPage: widget.initial);
  late int _index = widget.initial;
  final _bytes = <int, Future<Uint8List?>>{};

  @override
  void dispose() {
    _pages.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    final picture = widget.pictures[_index];
    return ColoredBox(
      color: t.page,
      child: Material(
        type: MaterialType.transparency,
        child: Stack(
          children: [
            Positioned.fill(
              top: pad.top + Floating.top + Floating.control,
              bottom: pad.bottom,
              child: PageView.builder(
                controller: _pages,
                itemCount: widget.pictures.length,
                onPageChanged: (i) => setState(() => _index = i),
                itemBuilder: (context, i) => InteractiveViewer(
                  maxScale: 4,
                  child: Center(
                    child: Semantics(
                      image: true,
                      label: widget.pictures[i].description,
                      child: ShotImage(future: _bytes[i] ??= widget.pictures[i].load()),
                    ),
                  ),
                ),
              ),
            ),
            Positioned(
              top: pad.top + Floating.top,
              left: Floating.gap,
              right: Floating.edge,
              height: Floating.control,
              child: Row(
                children: [
                  Target(
                    label: l.chatImageClose,
                    onTap: () => Navigator.of(context).maybePop(),
                    child: PhIconView(PhIcon.x, size: 22, color: t.color.text),
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: MiddleEllipsis(
                      picture.title,
                      style: t.monoText(12.5).copyWith(color: t.color.textSecondary),
                    ),
                  ),
                  if (widget.pictures.length > 1) ...[
                    const SizedBox(width: 12),
                    Text(
                      l.chatImageCount(_index + 1, widget.pictures.length),
                      style: t.figures.copyWith(color: t.color.textMuted),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
