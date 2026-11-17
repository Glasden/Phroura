import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:material_ui/material_ui.dart';

import 'format.dart';

/// Where a row is in the transcript: its offset, and its index there.
typedef RowAt = (int, int);

int _order(RowAt a, RowAt b) => a.$1 != b.$1 ? a.$1.compareTo(b.$1) : a.$2.compareTo(b.$2);

/// One thing in a [FollowList]: a turn of the conversation, a step of the
/// steps side.
class FollowItem {
  const FollowItem({required this.id, required this.token, required this.from, required this.to, required this.build});

  /// Its name while it is the same thing: its key, and what
  /// [FollowController.show] asks for.
  final String id;

  /// What it is built from. The list keeps what [build] gave until this is
  /// another value (by ==): anything else reaches the item through inherited
  /// widgets, which rebuild it on their own.
  final Object? token;

  /// Its first and its last row. Items come in the order of their rows.
  final RowAt from, to;

  final Widget Function() build;
}

/// Where a list is: following its newest end, or left by the user further
/// up (DESIGN-mobile §5.2 "回到最新"). The page shows the button while
/// [following] is false.
class FollowController extends ChangeNotifier {
  final scroll = ScrollController();
  bool _following = true;
  bool get following => _following;
  set following(bool v) {
    if (v == _following) return;
    _following = v;
    notifyListeners();
  }

  _FollowListState? _list;

  /// Back to the newest line, and following it again.
  void toLatest() {
    following = true;
    _list?._toLatest();
  }

  /// Scrolls so that the item [id] starts under the top bar.
  void show(String id) => _list?._show(id);

  @override
  void dispose() {
    scroll.dispose();
    super.dispose();
  }
}

/// Items, newest at the bottom, built as they scroll into view.
///
/// The list is centered on one item: what comes before it grows upward from
/// it and what comes after grows downward, and only what is near the screen
/// is laid out, however long the conversation. It opens centered on the
/// newest item, so nothing above the screen is laid out to get there. Where
/// the user stops reading further up, the first item on the screen becomes
/// the center: earlier lines that arrive (chat.history) or change size above
/// it do not move what is being read, and what unfolds on the screen pushes
/// down what is under it. While following, the newest line stays where it
/// is whatever grows. Content shorter than the screen starts at the top
/// (DESIGN §9.20).
class FollowList extends StatefulWidget {
  const FollowList({
    super.key,
    required this.controller,
    required this.items,
    required this.top,
    required this.bottom,
    this.epoch,
    this.side = ChatSize.side,
    this.header,
    this.onNearTop,
  });

  final FollowController controller;

  /// In the order of their rows. The same list while nothing in it changed:
  /// the list looks through it only when it is another one.
  final List<FollowItem> items;

  /// What the rows belong to: when it is another object, the list centers
  /// itself anew.
  final Object? epoch;

  /// Clear space above the first line and below the last.
  final double top, bottom;
  final double side;

  /// Above the oldest item: "loading earlier messages". Its height should
  /// not change while it is there: what is laid out above the screen moves
  /// the content under a finger that pulls past the top.
  final Widget? header;

  /// The oldest item is near once the user has looked up the list: asks for
  /// earlier ones. Asked again after every change while it is still near, so
  /// a page that only adds to the oldest turn is followed by the next.
  final VoidCallback? onNearTop;

  @override
  State<FollowList> createState() => _FollowListState();
}

class _FollowListState extends State<FollowList> {
  final _center = GlobalKey();
  final _end = GlobalKey();
  final _keys = <String, GlobalKey>{};

  /// Each item as last built. A list rebuilt for its padding alone (every
  /// frame while the keyboard moves), or for one item that changed, hands
  /// back the same widgets for the others, so they are not built again.
  final _built = <String, ({Object? token, Widget widget})>{};

  /// The item the list is centered on: its id, a row of it (its id changes
  /// when earlier rows join it), and how many items come before it in [_of].
  String? _anchorId;
  RowAt? _anchor;
  int _before = 0;
  List<FollowItem>? _of;

  /// How many times the center moved to another item. The lists on both
  /// sides of it are new ones then: what they had built is at other places
  /// in them, and they build from the center out again, taking what is on
  /// the screen as it is.
  int _centered = 0;

  /// An item is being scrolled to (_show): the center stays until it is.
  bool _showing = false;

  /// How close to the newest line still counts as there.
  static const _near = 24.0;

  /// How many screens above the screen's top still count as near the oldest
  /// line: earlier ones are asked for that far ahead.
  static const _ahead = 2.0;

  /// The user went up the list: dragged toward the oldest line, or past it.
  /// Until then nothing earlier is asked for: a conversation opened to send
  /// a line does not fetch pages it never shows (DESIGN-mobile §5.2).
  bool _lookedUp = false;

  /// A look at the top is due after this frame.
  bool _checking = false;

  ScrollController get _scroll => widget.controller.scroll;

  @override
  void initState() {
    super.initState();
    widget.controller._list = this;
    _settle();
  }

  @override
  void didUpdateWidget(FollowList old) {
    super.didUpdateWidget(old);
    if (old.controller != widget.controller) {
      if (old.controller._list == this) old.controller._list = null;
      widget.controller._list = this;
    }
    if (!identical(old.epoch, widget.epoch)) {
      _anchor = _anchorId = null;
      _of = null;
      _centered++;
      _lookedUp = false;
    }
    if (widget.controller.following) _settle();
    _checkTop();
  }

  @override
  void dispose() {
    if (widget.controller._list == this) widget.controller._list = null;
    super.dispose();
  }

  /// The offset that shows the newest line just above the floating things,
  /// or the first line under the top bar when everything fits.
  double _latest() {
    final pos = _scroll.position;
    final end = _end.currentContext?.findRenderObject();
    if (end is! RenderSliver || end.geometry == null) return pos.maxScrollExtent;
    final after = end.constraints.precedingScrollExtent + (end.geometry?.scrollExtent ?? 0);
    return (after - pos.viewportDimension).clamp(pos.minScrollExtent, pos.maxScrollExtent);
  }

  /// Keeps to the newest line while following: lists below the screen are
  /// estimated until built, so it checks again for a few frames.
  void _settle([int tries = 0]) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !widget.controller.following || !_scroll.hasClients) return;
      final target = _latest();
      if ((_scroll.position.pixels - target).abs() > .5) {
        _scroll.jumpTo(target);
        if (tries < 8) _settle(tries + 1);
      }
    });
  }

  void _toLatest() {
    if (!_scroll.hasClients) return;
    if (MediaQuery.disableAnimationsOf(context)) {
      _scroll.jumpTo(_latest());
      _settle();
      return;
    }
    _scroll.animateTo(_latest(), duration: const Duration(milliseconds: 320), curve: Curves.easeOutCubic).then((_) {
      if (mounted) _settle();
    });
  }

  void _show(String id) {
    widget.controller.following = false;
    _showing = true;
    void done() {
      _showing = false;
      WidgetsBinding.instance.addPostFrameCallback((_) => _recenter());
    }

    void attempt(int n) {
      if (!mounted || !_scroll.hasClients) return done();
      final pos = _scroll.position;
      final ro = _keys[id]?.currentContext?.findRenderObject();
      if (ro != null && ro.attached) {
        final reveal = RenderAbstractViewport.of(ro).getOffsetToReveal(ro, 0).offset - widget.top;
        final target = reveal.clamp(pos.minScrollExtent, pos.maxScrollExtent);
        if ((pos.pixels - target).abs() > .5) {
          _scroll.jumpTo(target);
          if (n < 6) return WidgetsBinding.instance.addPostFrameCallback((_) => attempt(n + 1));
        }
        return done();
      }
      if (n >= 6) return done();
      // Not built yet: jump near where it should be, then look again.
      final i = widget.items.indexWhere((t) => t.id == id);
      if (i < 0) return done();
      final before = _before, count = widget.items.length;
      final guess = i < before
          ? pos.minScrollExtent * (1 - i / math.max(1, before))
          : pos.maxScrollExtent * ((i - before) / math.max(1, count - before));
      _scroll.jumpTo(guess.clamp(pos.minScrollExtent, pos.maxScrollExtent));
      WidgetsBinding.instance.addPostFrameCallback((_) => attempt(n + 1));
    }

    attempt(0);
  }

  bool _onScroll(ScrollNotification n) {
    if (n.depth != 0 || !_scroll.hasClients) return false;
    final user = n is ScrollUpdateNotification && n.dragDetails != null;
    if (user || n is ScrollEndNotification) {
      widget.controller.following = _scroll.position.pixels >= _latest() - _near;
    }
    if ((n is ScrollUpdateNotification && n.dragDetails != null && (n.scrollDelta ?? 0) < 0) ||
        (n is OverscrollNotification && n.dragDetails != null && n.overscroll < 0)) {
      _lookedUp = true;
    }
    _nearTop();
    // Once this frame is laid out where the scroll ended.
    if (n is ScrollEndNotification) WidgetsBinding.instance.addPostFrameCallback((_) => _recenter());
    return false;
  }

  /// Asks for earlier items when the oldest is near and the user has gone
  /// up the list, or was taken there (show).
  void _nearTop() {
    final ask = widget.onNearTop;
    if (ask == null || !mounted || !_scroll.hasClients) return;
    if (!_lookedUp && widget.controller.following) return;
    final pos = _scroll.position;
    if (!pos.hasContentDimensions || !pos.hasViewportDimension) return;
    if (pos.pixels - pos.minScrollExtent <= pos.viewportDimension * _ahead) ask();
  }

  /// Looks at the top once this frame is laid out: what came may not have
  /// moved it far enough, and nothing scrolls to say so.
  void _checkTop() {
    if (_checking || widget.onNearTop == null) return;
    _checking = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _checking = false;
      _nearTop();
    });
  }

  /// Centers the list on the first item on the screen, where the user
  /// stopped reading. Nothing moves: the scroll offset, counted from the
  /// center, changes by as much as the center did.
  void _recenter() {
    final items = _of;
    if (!mounted || items == null || !_scroll.hasClients || _showing || widget.controller.following) return;
    final pos = _scroll.position;
    if (pos.isScrollingNotifier.value) return;
    for (var i = 0; i < items.length; i++) {
      final ro = _keys[items[i].id]?.currentContext?.findRenderObject();
      if (ro is! RenderBox || !ro.attached || !ro.hasSize) continue;
      final at = RenderAbstractViewport.of(ro).getOffsetToReveal(ro, 0).offset;
      // Above the screen, or under the top bar.
      if (at + ro.size.height - pos.pixels <= widget.top) continue;
      if (i == _before) return;
      setState(() {
        _anchorId = items[i].id;
        _anchor = items[i].from;
        _before = i;
        _centered++;
      });
      pos.correctBy(-at);
      // As it is laid out now: should earlier rows join it before the next
      // frame, the center tells by this how much it grew.
      final center = _center.currentContext?.findRenderObject();
      if (center is _RenderAnchorItem) center.holds(items[i].from, items[i].to, ro.size.height);
      return;
    }
  }

  /// The first of [items] that ends at [row] or after it: the one it is in.
  static int _holding(List<FollowItem> items, RowAt row) {
    var lo = 0, hi = items.length;
    while (lo < hi) {
      final mid = (lo + hi) >> 1;
      if (_order(items[mid].to, row) < 0) {
        lo = mid + 1;
      } else {
        hi = mid;
      }
    }
    return lo;
  }

  /// Looks through another list of items: where the center is in it, and
  /// what is no longer there.
  void _read(List<FollowItem> items) {
    final was = _of;
    _of = items;
    if (_anchor == null && items.isNotEmpty) {
      _anchor = items.last.from;
      _anchorId = items.last.id;
    }
    final at = {for (var i = 0; i < items.length; i++) items[i].id: i};
    // The oldest item under another id: earlier rows joined it. It stays
    // the element it was, with what did not change in it laid out.
    final first = was?.firstOrNull;
    if (first != null && !at.containsKey(first.id)) {
      final i = _holding(items, first.to);
      if (i < items.length && items[i].to == first.to && !_keys.containsKey(items[i].id)) {
        if (_keys.remove(first.id) case final key?) _keys[items[i].id] = key;
      }
    }
    var before = at[_anchorId];
    if (before == null) {
      // The center under another id: it is the item its row is in now.
      final anchor = _anchor;
      before = anchor == null ? 0 : _holding(items, anchor);
      if (before < items.length) _anchorId = items[before].id;
    }
    _before = before;
    _keys.removeWhere((id, _) => !at.containsKey(id));
    _built.removeWhere((id, _) => !at.containsKey(id));
  }

  Widget _item(FollowItem item) {
    final had = _built[item.id];
    if (had != null && had.token == item.token) return had.widget;
    final widget = KeyedSubtree(key: _keys.putIfAbsent(item.id, GlobalKey.new), child: item.build());
    _built[item.id] = (token: item.token, widget: widget);
    return widget;
  }

  SliverChildDelegate _delegate(int count, FollowItem Function(int i) at) => SliverChildBuilderDelegate(
    (context, i) => _item(at(i)),
    childCount: count,
    addAutomaticKeepAlives: false,
    addSemanticIndexes: false,
  );

  @override
  Widget build(BuildContext context) {
    final items = widget.items;
    if (!identical(items, _of)) _read(items);
    final before = _before;
    // The item the list is centered on sits there on its own: earlier rows
    // that join it grow it upward (_AnchorItem).
    final center = before < items.length ? items[before] : null;
    final after = math.max(0, items.length - before - 1);
    final side = EdgeInsets.symmetric(horizontal: widget.side);
    return NotificationListener<ScrollNotification>(
      onNotification: _onScroll,
      child: CustomScrollView(
        controller: _scroll,
        center: _center,
        slivers: [
          // Before the center, from the farthest up: they grow upward.
          SliverToBoxAdapter(child: SizedBox(height: widget.top)),
          if (widget.header != null) SliverToBoxAdapter(child: widget.header),
          SliverPadding(
            padding: side,
            sliver: SliverList(
              key: ValueKey(('before', _centered)),
              delegate: _delegate(before, (i) => items[before - 1 - i]),
            ),
          ),
          _AnchorItem(
            key: _center,
            from: center?.from,
            to: center?.to,
            child: center == null ? null : Padding(padding: side, child: _item(center)),
          ),
          SliverPadding(
            padding: side,
            sliver: SliverList(
              key: ValueKey(('after', _centered)),
              delegate: _delegate(after, (i) => items[before + 1 + i]),
            ),
          ),
          _EndSpace(
            key: _end,
            onMoved: _settle,
            child: SizedBox(height: widget.bottom),
          ),
        ],
      ),
    );
  }
}

/// The clear space under the newest line. It tells when it moved, counted
/// from the center: something above it grew or shrank, by itself (a card
/// unfolding, a picture arriving) or with new rows.
class _EndSpace extends SingleChildRenderObjectWidget {
  const _EndSpace({super.key, required this.onMoved, super.child});
  final VoidCallback onMoved;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderEndSpace(onMoved);

  @override
  void updateRenderObject(BuildContext context, _RenderEndSpace renderObject) => renderObject.onMoved = onMoved;
}

class _RenderEndSpace extends RenderSliverToBoxAdapter {
  _RenderEndSpace(this.onMoved);
  VoidCallback onMoved;
  double? _at;

  @override
  void performLayout() {
    super.performLayout();
    final at = constraints.precedingScrollExtent + geometry!.scrollExtent;
    if (_at != null && (at - _at!).abs() > .01) onMoved();
    _at = at;
  }
}

/// The center of the list. When earlier rows join it at its top, it asks the
/// viewport to move by what it grew, so the lines the user reads stay where
/// they are.
class _AnchorItem extends SingleChildRenderObjectWidget {
  const _AnchorItem({super.key, required this.from, required this.to, super.child});

  /// Its first and last row: with the same last row and another first one,
  /// a change in height came from above.
  final RowAt? from, to;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderAnchorItem(from, to);

  @override
  void updateRenderObject(BuildContext context, _RenderAnchorItem renderObject) => renderObject.rows(from, to);
}

class _RenderAnchorItem extends RenderSliverToBoxAdapter {
  _RenderAnchorItem(this._from, this._to);
  RowAt? _from, _to;
  bool _grewAbove = false;
  double? _extent;

  /// The item it is about to hold, and how high that one is where it is now.
  void holds(RowAt from, RowAt to, double extent) {
    _from = from;
    _to = to;
    _extent = extent;
    _grewAbove = false;
  }

  void rows(RowAt? from, RowAt? to) {
    if (from == _from && to == _to) return;
    if (_from != null && from != null && from != _from && to == _to) _grewAbove = true;
    _from = from;
    _to = to;
    markNeedsLayout();
  }

  @override
  void performLayout() {
    if (child == null) {
      geometry = SliverGeometry.zero;
      _extent = null;
      return;
    }
    super.performLayout();
    final extent = geometry!.scrollExtent;
    final last = _extent;
    _extent = extent;
    if (_grewAbove) {
      _grewAbove = false;
      if (last != null && (extent - last).abs() > .01) {
        geometry = SliverGeometry(scrollOffsetCorrection: extent - last);
      }
    }
  }
}
