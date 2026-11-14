import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:material_ui/material_ui.dart';

import 'format.dart';
import 'turns.dart';

/// Where a list of turns is: following its newest end, or left by the user
/// further up (DESIGN-mobile §5.2 "回到最新"). The page shows the button
/// while [following] is false.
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

  /// Scrolls so that the turn [id] starts under the top bar.
  void showTurn(String id) => _list?._showTurn(id);

  @override
  void dispose() {
    scroll.dispose();
    super.dispose();
  }
}

/// Turns, newest at the bottom, built as they scroll into view.
///
/// The list is centered on the turns there were when the page opened:
/// earlier ones that arrive later (chat.history) grow upward and newer ones
/// grow downward, so neither moves what the user is reading. Content
/// shorter than the screen starts at the top (DESIGN §9.20).
class FollowList extends StatefulWidget {
  const FollowList({
    super.key,
    required this.controller,
    required this.turns,
    required this.split,
    required this.itemBuilder,
    required this.top,
    required this.bottom,
    this.side = ChatSize.side,
    this.gap = ChatSize.turnGap,
    this.header,
    this.onNearTop,
  });

  final FollowController controller;
  final List<Turn> turns;

  /// turns[0, split) came after the page opened, from before its first row.
  final int split;

  /// Builds a turn from the turn and whether it is the last alone: the list
  /// keeps what it built until either changes.
  final Widget Function(BuildContext context, Turn turn, bool last) itemBuilder;

  /// Clear space above the first line and below the last.
  final double top, bottom;
  final double side;

  /// Between turns.
  final double gap;

  /// Above the oldest turn: "loading earlier messages".
  final Widget? header;

  /// The user came near the oldest turn.
  final VoidCallback? onNearTop;

  @override
  State<FollowList> createState() => _FollowListState();
}

class _FollowListState extends State<FollowList> {
  static const _center = ValueKey('center');
  final _end = GlobalKey();
  final _keys = <String, GlobalKey>{};

  /// Each turn's item as last built. A list rebuilt for its padding alone
  /// (every frame while the keyboard moves) hands back the same widgets, so
  /// the turns are not built again. An item depends on its turn and whether
  /// it is the last; anything else reaches it through inherited widgets,
  /// which rebuild it on their own.
  final _items = <String, ({Turn turn, bool last, Widget item})>{};

  /// How close to the newest line still counts as there.
  static const _near = 24.0;

  /// How close to the oldest line asks for earlier ones.
  static const _nearTop = 600.0;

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
    if (old.gap != widget.gap) _items.clear();
    if (widget.controller.following) _settle();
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

  void _showTurn(String id) {
    widget.controller.following = false;
    void attempt(int n) {
      if (!mounted || !_scroll.hasClients) return;
      final pos = _scroll.position;
      final ro = _keys[id]?.currentContext?.findRenderObject();
      if (ro != null && ro.attached) {
        final reveal = RenderAbstractViewport.of(ro).getOffsetToReveal(ro, 0).offset - widget.top;
        final target = reveal.clamp(pos.minScrollExtent, pos.maxScrollExtent);
        if ((pos.pixels - target).abs() > .5) {
          _scroll.jumpTo(target);
          if (n < 6) WidgetsBinding.instance.addPostFrameCallback((_) => attempt(n + 1));
        }
        return;
      }
      if (n >= 6) return;
      // Not built yet: jump near where it should be, then look again.
      final i = widget.turns.indexWhere((t) => t.id == id);
      if (i < 0) return;
      final split = widget.split, count = widget.turns.length;
      final guess = i < split
          ? pos.minScrollExtent * (1 - i / math.max(1, split))
          : pos.maxScrollExtent * ((i - split) / math.max(1, count - split));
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
    if (n.metrics.pixels <= n.metrics.minScrollExtent + _nearTop) widget.onNearTop?.call();
    return false;
  }

  Widget _item(BuildContext context, Turn turn) {
    final last = identical(turn, widget.turns.last);
    final had = _items[turn.id];
    if (had != null && identical(had.turn, turn) && had.last == last) return had.item;
    final item = KeyedSubtree(
      key: _keys.putIfAbsent(turn.id, GlobalKey.new),
      child: Padding(
        padding: EdgeInsets.only(bottom: widget.gap),
        child: widget.itemBuilder(context, turn, last),
      ),
    );
    _items[turn.id] = (turn: turn, last: last, item: item);
    return item;
  }

  @override
  Widget build(BuildContext context) {
    final ids = {for (final t in widget.turns) t.id};
    _keys.removeWhere((id, _) => !ids.contains(id));
    _items.removeWhere((id, _) => !ids.contains(id));
    final split = widget.split.clamp(0, widget.turns.length);
    final older = widget.turns.sublist(0, split).reversed.toList();
    // The turn the page opened on sits at the center on its own: earlier
    // rows that join it grow it upward (_AnchorItem).
    final anchor = split < widget.turns.length ? widget.turns[split] : null;
    final newer = widget.turns.sublist(math.min(split + 1, widget.turns.length));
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
            sliver: SliverList.builder(itemCount: older.length, itemBuilder: (c, i) => _item(c, older[i])),
          ),
          _AnchorItem(
            key: _center,
            top: anchor == null ? null : (anchor.rows.first.offset, anchor.rows.first.index),
            child: anchor == null ? null : Padding(padding: side, child: _item(context, anchor)),
          ),
          SliverPadding(
            padding: side,
            sliver: SliverList.builder(itemCount: newer.length, itemBuilder: (c, i) => _item(c, newer[i])),
          ),
          SliverToBoxAdapter(
            key: _end,
            child: SizedBox(height: widget.bottom),
          ),
        ],
      ),
    );
  }
}

/// The center of the list: the turn the page opened on. When earlier rows
/// join it at its top, it asks the viewport to move by what it grew, so the
/// lines the user reads stay where they are.
class _AnchorItem extends SingleChildRenderObjectWidget {
  const _AnchorItem({super.key, required this.top, super.child});

  /// Its first row: when this changes, a change in height came from above.
  final Object? top;

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderAnchorItem(top);

  @override
  void updateRenderObject(BuildContext context, _RenderAnchorItem renderObject) => renderObject.top = top;
}

class _RenderAnchorItem extends RenderSliverToBoxAdapter {
  _RenderAnchorItem(this._top);
  Object? _top;
  bool _grewAbove = false;
  double? _extent;

  set top(Object? v) {
    if (v == _top) return;
    if (_top != null && v != null) _grewAbove = true;
    _top = v;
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
