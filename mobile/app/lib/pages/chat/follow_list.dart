import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:flutter/scheduler.dart' show SchedulerPhase;
import 'package:material_ui/material_ui.dart';

import 'format.dart';
import 'reveal.dart';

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

  /// The list is where it should be: false from when it is made, or told it
  /// is about to be moved ([hold]), until it got there. A page that paints it
  /// only then never shows a frame of it at another place: its first frame
  /// is laid out with the oldest line it holds at the top, nothing yet under
  /// the floating bar but blank.
  bool get placed => _placed;
  bool _placed = false;

  void _place() {
    if (_placed) return;
    _placed = true;
    notifyListeners();
  }

  /// Not placed until it is next put where it should be: by the [show] that
  /// comes next, or by the first frame of a list made just now.
  void hold() => _placed = false;

  /// Back to the newest line, and following it again.
  void toLatest() {
    following = true;
    _list?._toLatest();
  }

  /// Scrolls so that the item [id] starts under the top bar; [then] once it
  /// is there.
  void show(String id, {VoidCallback? then}) {
    final list = _list;
    if (list == null) {
      _place();
      then?.call();
      return;
    }
    list._show(id, then);
  }

  /// Scrolls the least that brings [rect] of [target], a render object in
  /// the list, into the upper two thirds of the screen under the top bar:
  /// to a third of the way down when it was not (DESIGN-mobile §5.7).
  void bringUp(RenderObject target, Rect rect) => _list?._bringUp(target, rect);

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
/// (DESIGN §9.20), and nothing scrolls past the newest line but a bounce.
///
/// Lines that come at the end grow in while what is above them slides up
/// (DESIGN-mobile §12); an item the user unfolds keeps its place ([keep]).
class FollowList extends StatefulWidget {
  const FollowList({
    super.key,
    required this.controller,
    required this.items,
    required this.top,
    required this.bottom,
    this.epoch,
    this.start,
    this.side = ChatSize.side,
    this.header,
    this.footer,
    this.onNearTop,
    this.onNearBottom,
    this.arrive = true,
  });

  final FollowController controller;

  /// In the order of their rows. The same list while nothing in it changed:
  /// the list looks through it only when it is another one.
  final List<FollowItem> items;

  /// What the rows belong to: when it is another object, the list centers
  /// itself anew.
  final Object? epoch;

  /// Where it centers itself anew: the item this row is in, instead of the
  /// newest (the stretch around a search hit, DESIGN-mobile §5.7).
  final RowAt? start;

  /// Clear space above the first line and below the last.
  final double top, bottom;
  final double side;

  /// Above the oldest item: "loading earlier messages". Its height should
  /// not change while it is there: what is laid out above the screen moves
  /// the content under a finger that pulls past the top.
  final Widget? header;

  /// Under the newest item, while there are newer rows still on the server
  /// (the stretch around a search hit): "loading newer messages", of a height
  /// that does not change.
  final Widget? footer;

  /// The newest item is within two screens: asks for newer rows. Only while
  /// there is a [footer].
  final VoidCallback? onNearBottom;

  /// The oldest item is near once the user has looked up the list: asks for
  /// earlier ones. Asked again after every change while it is still near, so
  /// a page that only adds to the oldest turn is followed by the next. Asked
  /// without looking up too while the items do not fill the screen: what
  /// comes shows in the room above them.
  final VoidCallback? onNearTop;

  /// Lines that come at the end grow in. False when the list shows again
  /// after it was hidden: what came meanwhile is just there.
  final bool arrive;

  /// Keeps the item [context] is in where it is on the screen while it
  /// changes size because the user tapped it (a step's output unfolding): it
  /// grows and shrinks downward, not under the finger. Should that push the
  /// newest line off the screen while following, following stops
  /// (DESIGN-mobile §5.3).
  static void keep(BuildContext context) {
    final scope = context.getInheritedWidgetOfExactType<_ItemScope>();
    scope?.list._keep(scope.id);
  }

  @override
  State<FollowList> createState() => _FollowListState();
}

/// Which item of which list a widget is in, for [FollowList.keep].
class _ItemScope extends InheritedWidget {
  const _ItemScope({required this.id, required this.list, required super.child});
  final String id;
  final _FollowListState list;

  @override
  bool updateShouldNotify(_ItemScope old) => old.id != id || old.list != list;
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

  /// Items that came at the end in the last change: each grows in when it is
  /// first built, if that is in the frame it came in.
  final _arriving = <String>{};

  /// The items as given, and those that went from the end and fold away
  /// before they leave the list (_leave): what [_of] is made of.
  List<FollowItem>? _given;
  final _leaving = <String, FollowItem>{};

  /// For a while after [FollowList.keep], a change in size is the one the
  /// user asked for.
  bool _keeping = false;
  Timer? _kept;

  ScrollController get _scroll => widget.controller.scroll;

  @override
  void initState() {
    super.initState();
    widget.controller._list = this;
    _settle();
    _checkTop();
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
      _of = _given = null;
      _leaving.clear();
      _centered++;
      _lookedUp = false;
    }
    if (widget.controller.following) _settle();
    _checkTop();
    _checkBottom();
  }

  @override
  void dispose() {
    _kept?.cancel();
    if (widget.controller._list == this) widget.controller._list = null;
    super.dispose();
  }

  /// The offset that shows the newest line just above the floating things,
  /// or the first line under the top bar when everything fits.
  double _latest() {
    final pos = _scroll.position;
    final end = _endAt();
    if (end == null) return pos.maxScrollExtent;
    return end.clamp(pos.minScrollExtent, pos.maxScrollExtent);
  }

  /// The offset that puts the end of the clear space under the newest line
  /// at the bottom of the screen, before it is laid out null. The viewport
  /// scrolls on until the center is at the top, a screen of nothing past a
  /// short newest item; the physics end here instead (_EndPhysics).
  double? _endAt() {
    final end = _end.currentContext?.findRenderObject();
    if (end is! RenderSliver || end.geometry == null || !_scroll.hasClients) return null;
    final pos = _scroll.position;
    if (!pos.hasViewportDimension) return null;
    return end.constraints.precedingScrollExtent + end.geometry!.scrollExtent - pos.viewportDimension;
  }

  /// After the end moved: while following, keeps to the newest line (lists
  /// below the screen are estimated until built, so it checks again for a
  /// few frames), unless what the user unfolded pushed it down; otherwise
  /// leaves nothing empty under it.
  void _settle([int tries = 0]) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      // Where it goes now, in the frame this sets up.
      if (!_showing) widget.controller._place();
      if (!_scroll.hasClients) return;
      final pos = _scroll.position;
      final target = _latest();
      if (widget.controller.following) {
        if (_keeping && target > pos.pixels + .5) {
          widget.controller.following = false;
          return;
        }
        // Not a coarse tolerance: the last frames of a line growing in move
        // the end by less than a pixel.
        if ((pos.pixels - target).abs() > .01) {
          _scroll.jumpTo(target);
          if (tries < 8) _settle(tries + 1);
        }
      } else if (!_showing && !pos.isScrollingNotifier.value) {
        // What was under the screen folded or went: nothing is left empty
        // under the newest line, and resting there is following it.
        if (pos.pixels > target + .01) {
          _scroll.jumpTo(target);
          widget.controller.following = true;
        } else if (pos.pixels >= target - .5) {
          widget.controller.following = true;
        }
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

  void _show(String id, [VoidCallback? then]) {
    widget.controller.following = false;
    _showing = true;
    void done() {
      _showing = false;
      if (mounted) widget.controller._place();
      WidgetsBinding.instance.addPostFrameCallback((_) => _recenter());
      then?.call();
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
      final items = _of ?? widget.items;
      final i = items.indexWhere((t) => t.id == id);
      if (i < 0) return done();
      final before = _before, count = items.length;
      final guess = i < before
          ? pos.minScrollExtent * (1 - i / math.max(1, before))
          : pos.maxScrollExtent * ((i - before) / math.max(1, count - before));
      _scroll.jumpTo(guess.clamp(pos.minScrollExtent, pos.maxScrollExtent));
      WidgetsBinding.instance.addPostFrameCallback((_) => attempt(n + 1));
    }

    attempt(0);
  }

  void _bringUp(RenderObject target, Rect rect) {
    if (!mounted || !_scroll.hasClients || !target.attached) return;
    final pos = _scroll.position;
    if (!pos.hasViewportDimension) return;
    // The offset that puts the rect's top at the top of the screen: it is
    // as far below the screen's top as this is from where the list is.
    final top = RenderAbstractViewport.of(target).getOffsetToReveal(target, 0, rect: rect).offset;
    final y = top - pos.pixels;
    final screen = pos.viewportDimension;
    if (y >= widget.top && y + rect.height <= screen * 2 / 3) return;
    final to = (top - screen / 3).clamp(pos.minScrollExtent, pos.maxScrollExtent);
    widget.controller.following = false;
    _scroll.jumpTo(to);
    WidgetsBinding.instance.addPostFrameCallback((_) => _recenter());
  }

  bool _onScroll(ScrollNotification n) {
    if (n.depth != 0 || !_scroll.hasClients) return false;
    final user = n is ScrollUpdateNotification && n.dragDetails != null;
    if (user) _keeping = false;
    if (user || n is ScrollEndNotification) {
      widget.controller.following = _scroll.position.pixels >= _latest() - _near;
    }
    if ((n is ScrollUpdateNotification && n.dragDetails != null && (n.scrollDelta ?? 0) < 0) ||
        (n is OverscrollNotification && n.dragDetails != null && n.overscroll < 0)) {
      _lookedUp = true;
    }
    // Not from inside a frame: a list that changed size starts a bounce back
    // while it is laid out, and what is asked for comes with a build.
    if (WidgetsBinding.instance.schedulerPhase == SchedulerPhase.idle) {
      _nearTop();
      _nearBottom();
    } else {
      _checkTop();
      _checkBottom();
    }
    // Once this frame is laid out where the scroll ended.
    if (n is ScrollEndNotification) WidgetsBinding.instance.addPostFrameCallback((_) => _recenter());
    return false;
  }

  /// Asks for earlier items when the oldest is near and the user has gone
  /// up the list, or was taken there (show), or when they do not fill the
  /// screen.
  void _nearTop() {
    final ask = widget.onNearTop;
    if (ask == null || !mounted || !_scroll.hasClients) return;
    final pos = _scroll.position;
    if (!pos.hasContentDimensions || !pos.hasViewportDimension) return;
    if (_fits()) return ask();
    if (!_lookedUp && widget.controller.following) return;
    if (pos.pixels - pos.minScrollExtent <= pos.viewportDimension * _ahead) ask();
  }

  /// Asks for newer rows while the newest item is within two screens.
  void _nearBottom() {
    final ask = widget.onNearBottom;
    if (ask == null || widget.footer == null || !mounted || !_scroll.hasClients) return;
    final pos = _scroll.position;
    if (!pos.hasContentDimensions || !pos.hasViewportDimension) return;
    final end = _endAt() ?? pos.maxScrollExtent;
    if (end - pos.pixels <= pos.viewportDimension * _ahead) ask();
  }

  bool _checkingBottom = false;

  void _checkBottom() {
    if (_checkingBottom || widget.onNearBottom == null || widget.footer == null) return;
    _checkingBottom = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _checkingBottom = false;
      _nearBottom();
    });
  }

  /// Everything fits on the screen, room to spare above: the oldest rows
  /// loaded may be the end of a long turn, nothing on the conversation side
  /// but a note and the line under it.
  bool _fits() {
    final end = _endAt();
    return end != null && end <= _scroll.position.minScrollExtent + .5;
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
      if (i != _before) _centerOn(items, i, ro, at);
      return;
    }
  }

  /// Centers the list on [items][i], laid out as [ro] at offset [at]: what
  /// comes after it grows downward from it. Nothing moves on the screen.
  void _centerOn(List<FollowItem> items, int i, RenderBox ro, double at) {
    setState(() {
      _anchorId = items[i].id;
      _anchor = items[i].from;
      _before = i;
      _centered++;
    });
    _scroll.position.correctBy(-at);
    // As it is laid out now: should earlier rows join it before the next
    // frame, the center tells by this how much it grew.
    final center = _center.currentContext?.findRenderObject();
    if (center is _RenderAnchorItem) center.holds(items[i].from, items[i].to, ro.size.height);
  }

  /// The item [id] is about to change size because the user tapped it: it
  /// becomes the center, so it grows downward, and for as long as it
  /// unfolds, a newest line pushed down stops following instead of being
  /// kept to (_settle).
  void _keep(String id) {
    final items = _of;
    if (!mounted || items == null || !_scroll.hasClients || _showing) return;
    _keeping = true;
    _kept?.cancel();
    _kept = Timer(ChatSize.unfold + ChatSize.fold, () => _keeping = false);
    final i = items.indexWhere((it) => it.id == id);
    if (i < 0 || i == _before) return;
    final ro = _keys[id]?.currentContext?.findRenderObject();
    if (ro is! RenderBox || !ro.attached || !ro.hasSize) return;
    _centerOn(items, i, ro, RenderAbstractViewport.of(ro).getOffsetToReveal(ro, 0).offset);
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
    _arrived(was, items);
    if (_anchor == null && items.isNotEmpty) {
      final start = widget.start;
      final at = start == null ? items.length - 1 : math.min(_holding(items, start), items.length - 1);
      _anchor = items[at].from;
      _anchorId = items[at].id;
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

  /// Takes another list of items, with what went from its end folding away.
  void _take(List<FollowItem> given) {
    _given = given;
    _leave(_of, given);
    _read(_leaving.isEmpty ? given : _merge(given));
  }

  /// [given] with the items that fold away, each where its rows are.
  List<FollowItem> _merge(List<FollowItem> given) {
    final all = [...given, ..._leaving.values];
    all.sort((a, b) => _order(a.from, b.from));
    return all;
  }

  /// Items that went from the end of the list, after the last one still in
  /// it, fold away instead of leaving a hole at once: the code that ran,
  /// say, giving way to the steps it took, which grow in under it. Not when
  /// the list starts or shows again, nor for a long batch.
  void _leave(List<FollowItem>? was, List<FollowItem> given) {
    if (was == null || !widget.arrive) {
      _leaving.clear();
      return;
    }
    final now = {for (final it in given) it.id};
    _leaving.removeWhere((id, _) => now.contains(id));
    var last = was.length - 1;
    while (last >= 0 && !now.contains(was[last].id)) {
      last--;
    }
    // A list of other things altogether: no end of the old one to fold.
    if (last < 0) return;
    final gone = [
      for (var i = last + 1; i < was.length; i++)
        if (!_leaving.containsKey(was[i].id)) was[i],
    ];
    if (gone.isEmpty || gone.length > ChatSize.arriveMost) return;
    for (final it in gone) {
      final id = it.id;
      _leaving[id] = FollowItem(
        id: id,
        token: _leavingToken,
        from: it.from,
        to: it.to,
        build: () => _Leave(onGone: () => _gone(id), child: it.build()),
      );
    }
  }

  void _gone(String id) {
    if (!mounted || _leaving.remove(id) == null) return;
    setState(() => _read(_merge(_given ?? const [])));
  }

  /// Notes the items that came after the newest one there was. Not when the
  /// list starts, shows again after it was hidden, or takes earlier rows;
  /// nor a batch so long that growing it would be a scroll (the phone
  /// catching up).
  void _arrived(List<FollowItem>? was, List<FollowItem> items) {
    _arriving.clear();
    final last = was?.lastOrNull;
    if (last == null || !widget.arrive) return;
    final had = {for (final it in was!) it.id};
    final came = <String>[];
    for (var i = items.length - 1; i >= 0 && _order(items[i].from, last.to) > 0; i--) {
      if (!had.contains(items[i].id)) came.add(items[i].id);
    }
    if (came.isEmpty || came.length > ChatSize.arriveMost) return;
    _arriving.addAll(came);
    // Those not built in the frame they came in are just there later.
    WidgetsBinding.instance.addPostFrameCallback((_) => _arriving.clear());
  }

  Widget _item(FollowItem item) {
    final had = _built[item.id];
    if (had != null && had.token == item.token) return had.widget;
    final id = item.id;
    final widget = KeyedSubtree(
      key: _keys.putIfAbsent(id, GlobalKey.new),
      child: _Arrive(
        claim: () => _arriving.remove(id),
        child: _ItemScope(id: id, list: this, child: item.build()),
      ),
    );
    _built[id] = (token: item.token, widget: widget);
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
    if (!identical(widget.items, _given)) _take(widget.items);
    final items = _of!;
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
        physics: _EndPhysics(_endAt),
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
          if (widget.footer != null) SliverToBoxAdapter(child: widget.footer),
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

/// An item, growing in if it came at the end just now ([claim] says so, once:
/// built again when it scrolls back into view, it does not grow again).
/// While it grows, following keeps the newest line where it is, so what is
/// above slides up instead of jumping. With motion reduced it is there at
/// once and only fades in (§12).
class _Arrive extends StatefulWidget {
  const _Arrive({required this.claim, required this.child});
  final bool Function() claim;
  final Widget child;

  @override
  State<_Arrive> createState() => _ArriveState();
}

class _ArriveState extends State<_Arrive> with SingleTickerProviderStateMixin {
  AnimationController? _c;

  @override
  void initState() {
    super.initState();
    if (widget.claim()) _c = AnimationController(vsync: this, duration: ChatSize.arrive)..forward();
  }

  @override
  void dispose() {
    _c?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final reduce = MediaQuery.disableAnimationsOf(context);
    // The same widgets once it has come: the item keeps its state.
    return AnimatedBuilder(
      animation: _c ?? kAlwaysCompleteAnimation,
      child: widget.child,
      builder: (context, child) {
        final t = _c?.value ?? 1;
        return Reveal(
          size: reduce ? 1 : Curves.easeOutCubic.transform(t),
          opacity: const Interval(.25, 1, curve: Curves.easeOut).transform(t),
          child: child!,
        );
      },
    );
  }
}

/// What an item that folds away is built with: another token than any.
const _leavingToken = Object();

/// An item that went from the end of the list: it folds away, fast first
/// and its content fading out over the first half, then leaves the list
/// ([onGone]). With motion reduced it only fades.
class _Leave extends StatefulWidget {
  const _Leave({required this.onGone, required this.child});
  final VoidCallback onGone;
  final Widget child;

  @override
  State<_Leave> createState() => _LeaveState();
}

class _LeaveState extends State<_Leave> with SingleTickerProviderStateMixin {
  late final _c = AnimationController(vsync: this, duration: ChatSize.fold)
    ..addStatusListener((s) {
      if (s == AnimationStatus.completed) widget.onGone();
    })
    ..forward();

  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final reduce = MediaQuery.disableAnimationsOf(context);
    return AnimatedBuilder(
      animation: _c,
      child: widget.child,
      builder: (context, child) {
        final t = _c.value;
        return Reveal(
          size: reduce ? 1 : 1 - Curves.easeOutCubic.transform(t),
          opacity: 1 - const Interval(0, .5).transform(t),
          child: child!,
        );
      },
    );
  }
}

/// The app's scroll physics, ending where the newest line rests above the
/// floating things ([end]) when the viewport would go further. It would:
/// the list is centered on one item and a viewport scrolls until its center
/// is at the top, which past a short newest item (a step on the steps side)
/// is most of a screen of nothing. Past [end] is overscroll: it bounces back
/// (DESIGN-mobile §12).
class _EndPhysics extends ScrollPhysics {
  const _EndPhysics(this.end, {super.parent});
  final double? Function() end;

  @override
  _EndPhysics applyTo(ScrollPhysics? ancestor) => _EndPhysics(end, parent: buildParent(ancestor));

  ScrollMetrics _fit(ScrollMetrics m) {
    if (!m.hasContentDimensions) return m;
    final e = end();
    if (e == null || e >= m.maxScrollExtent) return m;
    return m.copyWith(maxScrollExtent: math.max(e, m.minScrollExtent));
  }

  @override
  double applyPhysicsToUserOffset(ScrollMetrics position, double offset) =>
      super.applyPhysicsToUserOffset(_fit(position), offset);

  @override
  double applyBoundaryConditions(ScrollMetrics position, double value) =>
      super.applyBoundaryConditions(_fit(position), value);

  @override
  Simulation? createBallisticSimulation(ScrollMetrics position, double velocity) =>
      super.createBallisticSimulation(_fit(position), velocity);

  @override
  double adjustPositionForNewDimensions({
    required ScrollMetrics oldPosition,
    required ScrollMetrics newPosition,
    required bool isScrolling,
    required double velocity,
  }) => super.adjustPositionForNewDimensions(
    oldPosition: oldPosition,
    newPosition: _fit(newPosition),
    isScrolling: isScrolling,
    velocity: velocity,
  );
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
