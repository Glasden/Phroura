import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'conversation.dart';
import 'format.dart';
import 'turns.dart';

/// The pictures of a turn, whole, one at a time: swipe between them, pinch
/// to look closer (§5.2).
Future<void> openViewer(
  BuildContext context, {
  required List<ImageRef> images,
  required int initial,
  required Future<Uint8List?> Function(ImageRef ref) load,
}) => Navigator.of(context).push(
  PageRouteBuilder<void>(
    opaque: true,
    transitionDuration: MediaQuery.disableAnimationsOf(context) ? Duration.zero : const Duration(milliseconds: 200),
    reverseTransitionDuration: MediaQuery.disableAnimationsOf(context)
        ? Duration.zero
        : const Duration(milliseconds: 160),
    pageBuilder: (_, _, _) => ImageViewer(images: images, initial: initial, load: load),
    transitionsBuilder: (_, animation, _, child) => FadeTransition(opacity: animation, child: child),
  ),
);

class ImageViewer extends StatefulWidget {
  const ImageViewer({super.key, required this.images, required this.initial, required this.load});
  final List<ImageRef> images;
  final int initial;
  final Future<Uint8List?> Function(ImageRef ref) load;

  @override
  State<ImageViewer> createState() => _ImageViewerState();
}

class _ImageViewerState extends State<ImageViewer> {
  late final _pages = PageController(initialPage: widget.initial);
  late int _index = widget.initial;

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
    final image = widget.images[_index];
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
                itemCount: widget.images.length,
                onPageChanged: (i) => setState(() => _index = i),
                itemBuilder: (context, i) => InteractiveViewer(
                  maxScale: 4,
                  child: Center(
                    child: Semantics(
                      image: true,
                      label: l.chatImage(widget.images[i].label ?? l.chatImageLabel),
                      child: ShotImage(future: widget.load(widget.images[i])),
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
                      image.label ?? l.chatImageLabel,
                      style: t.monoText(12.5).copyWith(color: t.color.textSecondary),
                    ),
                  ),
                  if (widget.images.length > 1) ...[
                    const SizedBox(width: 12),
                    Text(
                      l.chatImageCount(_index + 1, widget.images.length),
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
