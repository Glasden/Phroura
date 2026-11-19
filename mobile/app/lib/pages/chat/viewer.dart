import 'dart:math' as math;
import 'dart:typed_data';

import 'package:flutter/gestures.dart';
import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'format.dart';
import 'picture_flight.dart';
import 'turns.dart';

/// One picture for the viewer: the header's words, what a screen reader
/// says, its bytes, and its thumbnail on the page.
class Picture {
  const Picture({required this.title, required this.description, required this.load, this.spot});
  final String title;
  final String description;

  /// Called once per viewer.
  final Future<Uint8List?> Function() load;

  /// The thumbnail it grows out of and goes back into; none when it has no
  /// thumbnail of its own (folded into "+n").
  final PictureSpot? spot;
}

/// The pictures of a turn, whole, one at a time: swipe between them, pinch
/// to look closer (§5.2). [spots]: their thumbnails, by place.
Future<void> openViewer(
  BuildContext context, {
  required List<ImageRef> images,
  required int initial,
  required Future<Uint8List?> Function(ImageRef ref) load,
  List<PictureSpot?> spots = const [],
}) {
  final l = L10n.of(context);
  return openPictures(
    context,
    initial: initial,
    pictures: [
      for (var i = 0; i < images.length; i++)
        Picture(
          title: images[i].label ?? l.chatImageLabel,
          description: images[i].toolId == null ? l.chatUserImage : l.chatImage(images[i].label ?? l.chatImageLabel),
          load: () => load(images[i]),
          spot: i < spots.length ? spots[i] : null,
        ),
    ],
  );
}

/// Any pictures, whole, one at a time (§5.2, §5.4): each grows out of its
/// thumbnail, and a swipe down puts it back (§12).
Future<void> openPictures(BuildContext context, {required List<Picture> pictures, required int initial}) =>
    Navigator.of(context).push(
      PictureRoute<void>(
        spots: [for (final p in pictures) p.spot],
        initial: initial,
        still: MediaQuery.disableAnimationsOf(context),
        builder: (_) => ImageViewer(pictures: pictures, initial: initial),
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
  final _boxes = <int, GlobalKey>{};
  final _zoom = <int, TransformationController>{};

  /// The picture showing is pinched larger: one finger moves it about, and
  /// does not take it away.
  bool _zoomed = false;

  /// Pinched larger and moved all the way to a side: the next drag past that
  /// side turns to the picture there.
  ({bool left, bool right}) _edge = (left: false, right: false);

  /// Such a drag, moving the pages: from which page, at what zoom (its
  /// recognizer sees the zoomed picture's coordinates), where it last was.
  Drag? _pageDrag;
  int? _pageDragFrom;
  double _pageDragScale = 1;
  Offset _pageDragAt = Offset.zero;

  GlobalKey _box(int i) => _boxes.putIfAbsent(i, () => GlobalKey(debugLabel: 'picture $i'));

  TransformationController _zoomOf(int i) =>
      _zoom.putIfAbsent(i, () => TransformationController()..addListener(() => _zoomChanged(i)));

  void _zoomChanged(int i) {
    if (i != _index) return;
    final (zoomed, edge) = _zoomOfShowing();
    if (zoomed != _zoomed || edge != _edge) {
      setState(() {
        _zoomed = zoomed;
        _edge = edge;
      });
    }
  }

  /// Whether the picture showing is pinched larger, and which of its sides
  /// it has been moved all the way to (the zoom stops it there).
  (bool, ({bool left, bool right})) _zoomOfShowing() {
    final m = _zoom[_index]?.value;
    final box = context.findRenderObject();
    final scale = m?.getMaxScaleOnAxis() ?? 1;
    if (m == null || scale <= 1.01 || box is! RenderBox || !box.hasSize) return (false, (left: false, right: false));
    final x = m.getTranslation().x, width = box.size.width;
    return (true, (left: x >= -1, right: x <= width * (1 - scale) + 1));
  }

  void _turned(int i) {
    _index = i;
    final (zoomed, edge) = _zoomOfShowing();
    setState(() {
      _zoomed = zoomed;
      _edge = edge;
    });
  }

  /// The pages have stopped: the ones turned away from are whole again the
  /// next time they show. Not before: one dragged away zoomed stays as it
  /// was while it goes.
  bool _stopped(ScrollEndNotification _) {
    for (final MapEntry(:key, :value) in _zoom.entries) {
      if (key != _index) value.value = Matrix4.identity();
    }
    return false;
  }

  /// Picture [i]'s gestures: a swipe down (§12), and a drag past the side
  /// the zoomed picture has been moved to. In the page, under the zoom:
  /// their recognizers see each move first, and a move far enough for both
  /// them and the zoom at once is theirs.
  Map<Type, GestureRecognizerFactory> _pictureGestures(PictureFlight? flight, int i) {
    // The phone's own slop, as the zoom and the pages have: with the default
    // one their pans (twice the phone's) would win every drag on Android.
    final settings = MediaQuery.maybeGestureSettingsOf(context);
    final back = i == _index && _zoomed && _edge.left && i > 0;
    final on = i == _index && _zoomed && _edge.right && i < widget.pictures.length - 1;
    return {
      if (flight != null && !_zoomed)
        _SwipeDown: GestureRecognizerFactoryWithHandlers<_SwipeDown>(
          _SwipeDown.new,
          (r) => r
            ..gestureSettings = settings
            ..onStart = ((d) => flight.swipeStart(d.globalPosition))
            ..onUpdate = ((d) => flight.swipeUpdate(d.globalPosition))
            ..onEnd = ((d) => flight.swipeEnd(d.velocity.pixelsPerSecond.dy))
            ..onCancel = flight.swipeCancel,
        ),
      // Kept while its drag goes on, the page turned or not.
      if (back || on || _pageDragFrom == i)
        _EdgePage: GestureRecognizerFactoryWithHandlers<_EdgePage>(
          _EdgePage.new,
          (r) => r
            ..gestureSettings = settings
            ..back = back
            ..on = on
            ..onStart = ((d) => _pageDragStart(i, d))
            ..onUpdate = _pageDragUpdate
            ..onEnd = ((d) => _pageDragEnd(d.velocity.pixelsPerSecond.dx * _pageDragScale))
            ..onCancel = _pageDragCancel
            // Dragged farther than a page, the page it began on goes, and
            // its recognizer with it: the pages settle where they are.
            ..onGone = (() => Future.microtask(() {
              if (mounted) _pageDragEnd(0);
            })),
        ),
    };
  }

  void _pageDragStart(int i, DragStartDetails d) {
    _pageDragFrom = i;
    _pageDragScale = _zoom[i]?.value.getMaxScaleOnAxis() ?? 1;
    _pageDragAt = d.globalPosition;
    _pageDrag = _pages.position.drag(d, () => _pageDrag = null);
  }

  void _pageDragUpdate(DragUpdateDetails d) {
    final dx = d.globalPosition.dx - _pageDragAt.dx;
    _pageDragAt = d.globalPosition;
    _pageDrag?.update(
      DragUpdateDetails(
        sourceTimeStamp: d.sourceTimeStamp,
        globalPosition: d.globalPosition,
        delta: Offset(dx, 0),
        primaryDelta: dx,
      ),
    );
  }

  void _pageDragEnd(double velocity) {
    _pageDrag?.end(
      DragEndDetails(
        velocity: Velocity(pixelsPerSecond: Offset(velocity, 0)),
        primaryVelocity: velocity,
      ),
    );
    _pageDrag = null;
    _pageDragFrom = null;
  }

  void _pageDragCancel() {
    _pageDrag?.cancel();
    _pageDrag = null;
    _pageDragFrom = null;
  }

  @override
  void dispose() {
    _pages.dispose();
    for (final z in _zoom.values) {
      z.dispose();
    }
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    final picture = widget.pictures[_index];
    final flight = PictureFlight.maybeOf(context);
    flight
      ?..index = _index
      ..box = _box(_index);
    final pages = _QuickPages(parent: ScrollConfiguration.of(context).getScrollPhysics(context));
    final body = Material(
      type: MaterialType.transparency,
      child: Stack(
        children: [
          Positioned.fill(
            child: PictureFlightLayer(
              child: Padding(
                padding: EdgeInsets.only(top: pad.top + Floating.top + Floating.control, bottom: pad.bottom),
                child: NotificationListener<ScrollEndNotification>(
                  onNotification: _stopped,
                  child: PageView.builder(
                    controller: _pages,
                    // Pinched larger, one finger moves the picture about
                    // and two pinch it; neither turns the page (but a drag
                    // past the side it was moved to, see _EdgePage).
                    physics: _zoomed ? NeverScrollableScrollPhysics(parent: pages) : pages,
                    itemCount: widget.pictures.length,
                    onPageChanged: _turned,
                    itemBuilder: (context, i) => InteractiveViewer(
                      transformationController: _zoomOf(i),
                      maxScale: 4,
                      child: RawGestureDetector(
                        behavior: HitTestBehavior.opaque,
                        gestures: _pictureGestures(flight, i),
                        child: _PictureView(
                          box: _box(i),
                          bytes: _bytes[i] ??= widget.pictures[i].load(),
                          preview: widget.pictures[i].spot?.shown,
                          description: widget.pictures[i].description,
                        ),
                      ),
                    ),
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
            child: PictureFlightChrome(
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
          ),
        ],
      ),
    );
    // In its flight the page under the picture is the flight's.
    return flight == null ? ColoredBox(color: t.page, child: body) : body;
  }
}

/// Pages that are done settling when they look it. While a page settles the
/// pictures take no touch (a scroll view keeps pointers from its children as
/// it moves), and the stock spring crept on for most of a second, the last
/// of it unseen: a pinch on the picture just turned to did nothing.
class _QuickPages extends ScrollPhysics {
  const _QuickPages({super.parent});

  @override
  _QuickPages applyTo(ScrollPhysics? ancestor) => _QuickPages(parent: buildParent(ancestor));

  // Critically damped: there in about 0.3 s from half a page, no bounce.
  static final _spring = SpringDescription.withDampingRatio(mass: .5, stiffness: 450, ratio: 1);

  @override
  SpringDescription get spring => _spring;

  // Done within half a pixel; the spring lands exactly on the page then.
  @override
  Tolerance toleranceFor(ScrollMetrics metrics) => const Tolerance(distance: .5, velocity: 20);
}

/// One finger: a second before it has taken over makes it a pinch, left to
/// the zoom.
mixin _OneFinger on OneSequenceGestureRecognizer {
  int _fingers = 0;
  bool _won = false;

  @override
  void addAllowedPointer(PointerDownEvent event) {
    super.addAllowedPointer(event);
    _fingers++;
    if (_fingers > 1 && !_won) resolve(GestureDisposition.rejected);
  }

  @override
  void acceptGesture(int pointer) {
    _won = true;
    super.acceptGesture(pointer);
  }

  @override
  void didStopTrackingLastPointer(int pointer) {
    _fingers = 0;
    _won = false;
    super.didStopTrackingLastPointer(pointer);
  }
}

/// A swipe down that takes the picture along.
class _SwipeDown extends VerticalDragGestureRecognizer with _OneFinger {
  _SwipeDown();
}

/// A drag past the side of the zoomed picture it was moved all the way to:
/// it turns to the picture there. Any other way, back into the picture or up
/// and down, it is the zoom's, which moves the picture about.
class _EdgePage extends HorizontalDragGestureRecognizer with _OneFinger {
  _EdgePage();

  /// It may go to the picture before (a finger going right) and the one
  /// after (going left).
  bool back = false, on = false;

  /// Disposed while it has the drag.
  VoidCallback? onGone;

  Offset _moved = Offset.zero;

  @override
  void handleEvent(PointerEvent event) {
    if (event is PointerMoveEvent && !_won) {
      _moved += event.delta;
      if (_moved.distance > computeHitSlop(event.kind, gestureSettings)) {
        final mine = _moved.dx.abs() > _moved.dy.abs() && (_moved.dx < 0 ? on : back);
        if (!mine) return resolve(GestureDisposition.rejected);
      }
    }
    super.handleEvent(event);
  }

  @override
  void didStopTrackingLastPointer(int pointer) {
    _moved = Offset.zero;
    super.didStopTrackingLastPointer(pointer);
  }

  @override
  void dispose() {
    if (_won) onGone?.call();
    super.dispose();
  }
}

/// One picture, as large as fits in the space under the header (§5.2).
/// Its thumbnail's decode, already at hand, shows at once, and gives it its
/// shape, until the whole picture is decoded over it.
class _PictureView extends StatefulWidget {
  const _PictureView({required this.box, required this.bytes, required this.preview, required this.description});

  /// The picture's box, which the flight takes from and to.
  final GlobalKey box;
  final Future<Uint8List?> bytes;
  final ImageProvider? preview;
  final String description;

  @override
  State<_PictureView> createState() => _PictureViewState();
}

class _PictureViewState extends State<_PictureView> {
  Uint8List? _bytes;
  bool _failed = false;

  /// Width over height: from the thumbnail first, then exact from the
  /// picture itself.
  double? _shape;
  bool _exact = false;

  ImageStream? _previewStream, _wholeStream;
  late final _onPreview = ImageStreamListener((info, _) => _learn(info, exact: false), onError: (_, _) {});
  late final _onWhole = ImageStreamListener((info, _) => _learn(info, exact: true), onError: (_, _) => _fail());

  /// Inside didChangeDependencies: a decode at hand answers there and then.
  bool _resolving = false;

  @override
  void initState() {
    super.initState();
    widget.bytes.then((bytes) {
      if (!mounted) return;
      if (bytes == null) return _fail();
      setState(() => _bytes = bytes);
      _wholeStream = MemoryImage(bytes).resolve(createLocalImageConfiguration(context))..addListener(_onWhole);
    }, onError: (Object _) => _fail());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final preview = widget.preview;
    if (preview == null || _previewStream != null) return;
    _resolving = true;
    _previewStream = preview.resolve(createLocalImageConfiguration(context))..addListener(_onPreview);
    _resolving = false;
  }

  void _learn(ImageInfo info, {required bool exact}) {
    final w = info.image.width, h = info.image.height;
    info.dispose();
    if (!mounted || h == 0 || (_exact && !exact)) return;
    void apply() {
      _shape = w / h;
      _exact = exact;
    }

    _resolving ? apply() : setState(apply);
  }

  void _fail() {
    if (mounted && !_failed) setState(() => _failed = true);
  }

  @override
  void dispose() {
    _previewStream?.removeListener(_onPreview);
    _wholeStream?.removeListener(_onWhole);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    if (_failed) {
      return Center(
        child: Text(L10n.of(context).chatImageFailed, style: t.caption.copyWith(color: t.color.textMuted)),
      );
    }
    final preview = widget.preview;
    final bytes = _bytes;
    final shape = _shape;
    return Semantics(
      image: true,
      label: widget.description,
      child: LayoutBuilder(
        builder: (context, space) {
          final area = space.biggest;
          var size = area;
          if (shape != null) {
            final w = math.min(area.width, area.height * shape);
            size = Size(w, w / shape);
          }
          final fit = shape == null ? BoxFit.contain : BoxFit.cover;
          return Center(
            child: SizedBox.fromSize(
              key: widget.box,
              size: size,
              child: Stack(
                fit: StackFit.expand,
                children: [
                  if (preview != null)
                    Image(
                      image: preview,
                      fit: fit,
                      gaplessPlayback: true,
                      excludeFromSemantics: true,
                      errorBuilder: (_, _, _) => const SizedBox.shrink(),
                    ),
                  if (bytes != null)
                    Image(
                      image: MemoryImage(bytes),
                      fit: fit,
                      gaplessPlayback: true,
                      excludeFromSemantics: true,
                      errorBuilder: (_, _, _) => const SizedBox.shrink(),
                    ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }
}
