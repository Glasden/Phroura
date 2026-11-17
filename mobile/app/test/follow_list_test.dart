import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/follow_list.dart';
import 'package:phroura/pages/chat/reveal.dart';

// The list under both sides of a conversation (DESIGN-mobile §5.2): where
// it opens, what it builds, and what stays in place when things arrive or
// change size.

const _screen = 600.0, _top = 50.0, _bottom = 80.0;

/// Items 100 high, numbered as their rows: [heights] says otherwise.
List<FollowItem> _items(int from, int to, {Map<int, double> heights = const {}}) => [
  for (var n = from; n < to; n++)
    FollowItem(
      id: 'item $n',
      token: heights[n] ?? 100.0,
      from: (n, 0),
      to: (n, 0),
      build: () => SizedBox(height: heights[n] ?? 100.0, child: Text('item $n')),
    ),
];

class _Host extends StatefulWidget {
  const _Host({super.key, required this.controller, required this.items});
  final FollowController controller;
  final List<FollowItem> items;

  @override
  State<_Host> createState() => _HostState();
}

class _HostState extends State<_Host> {
  late var items = widget.items;
  var arrive = true;
  void show(List<FollowItem> next, {bool arrive = true}) => setState(() {
    items = next;
    this.arrive = arrive;
  });

  @override
  Widget build(BuildContext context) => MaterialApp(
    home: Align(
      alignment: Alignment.topLeft,
      child: SizedBox(
        width: 300,
        height: _screen,
        child: FollowList(
          controller: widget.controller,
          items: items,
          top: _top,
          bottom: _bottom,
          side: 0,
          arrive: arrive,
        ),
      ),
    ),
  );
}

Future<({FollowController list, void Function(List<FollowItem>, {bool arrive}) show})> _pump(
  WidgetTester tester,
  List<FollowItem> items,
) async {
  final controller = FollowController();
  addTearDown(controller.dispose);
  final key = GlobalKey<_HostState>();
  await tester.pumpWidget(_Host(key: key, controller: controller, items: items));
  await _settle(tester);
  return (
    list: controller,
    show: (List<FollowItem> next, {bool arrive = true}) => key.currentState!.show(next, arrive: arrive),
  );
}

Future<void> _settle(WidgetTester tester) async {
  for (var i = 0; i < 8; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

double _topOf(WidgetTester tester, int n) => tester.getTopLeft(find.text('item $n')).dy;

/// Holds a finger on the list and moves it up by [by], toward the newest line.
Future<TestGesture> _pullUp(WidgetTester tester, double by) async {
  final g = await tester.startGesture(const Offset(150, 300));
  for (var moved = 0.0; moved < by; moved += 20) {
    await g.moveBy(const Offset(0, -20));
    await tester.pump(const Duration(milliseconds: 16));
  }
  return g;
}

/// Drags the list down by [by], to read what is further up.
Future<void> _readUp(WidgetTester tester, double by) async {
  await tester.drag(find.byType(CustomScrollView), Offset(0, by));
  await _settle(tester);
}

void main() {
  testWidgets('it opens on the newest item, with nothing far above it built', (tester) async {
    final page = await _pump(tester, _items(0, 200));
    expect(page.list.following, isTrue);
    expect(_topOf(tester, 199), _screen - _bottom - 100);
    expect(find.text('item 195'), findsOneWidget);
    expect(find.text('item 150', skipOffstage: false), findsNothing);
    expect(find.byType(Text, skipOffstage: false).evaluate().length, lessThan(15));
  });

  testWidgets('what is shorter than the screen starts under the top bar', (tester) async {
    await _pump(tester, _items(0, 3));
    expect(_topOf(tester, 0), _top);
    expect(_topOf(tester, 2), _top + 200);
  });

  testWidgets('following, the newest line stays where it is whatever grows', (tester) async {
    final page = await _pump(tester, _items(0, 50));
    // Another item.
    page.show(_items(0, 51));
    await _settle(tester);
    expect(_topOf(tester, 50), _screen - _bottom - 100);
    // The newest grows; one above it on the screen grows.
    page.show(_items(0, 51, heights: {50: 160}));
    await _settle(tester);
    expect(_topOf(tester, 50), _screen - _bottom - 160);
    page.show(_items(0, 51, heights: {50: 160, 48: 180}));
    await _settle(tester);
    expect(_topOf(tester, 50), _screen - _bottom - 160);
    expect(page.list.following, isTrue);
  });

  testWidgets('following, an item that grows by itself is followed', (tester) async {
    final height = ValueNotifier(100.0);
    addTearDown(height.dispose);
    final items = [
      ..._items(0, 30),
      FollowItem(
        id: 'card',
        token: null,
        from: (30, 0),
        to: (30, 0),
        build: () => ValueListenableBuilder(
          valueListenable: height,
          builder: (context, h, _) => SizedBox(height: h, child: const Text('card')),
        ),
      ),
    ];
    await _pump(tester, items);
    expect(tester.getBottomLeft(find.text('card')).dy, _screen - _bottom);
    height.value = 260;
    await _settle(tester);
    expect(tester.getBottomLeft(find.text('card')).dy, _screen - _bottom);
  });

  testWidgets('read further up, what grows pushes down what is under it', (tester) async {
    final page = await _pump(tester, _items(0, 50));
    await _readUp(tester, 1030);
    expect(page.list.following, isFalse);
    // The first on the screen, right under the top bar.
    expect(_topOf(tester, 35), _top);
    page.show(_items(0, 50, heights: {35: 180}));
    await _settle(tester);
    expect(_topOf(tester, 35), _top);
    expect(_topOf(tester, 36), _top + 180);
    // Further down the screen as well.
    page.show(_items(0, 50, heights: {35: 180, 37: 130}));
    await _settle(tester);
    expect(_topOf(tester, 37), _top + 280);
    expect(_topOf(tester, 38), _top + 410);
  });

  testWidgets('read further up, what arrives or changes off the screen moves nothing', (tester) async {
    final page = await _pump(tester, _items(0, 50));
    await _readUp(tester, 1030);
    final at = _topOf(tester, 37);
    // Earlier items, newer items, and one above the screen that grows.
    page.show(_items(-30, 50));
    await _settle(tester);
    expect(_topOf(tester, 37), at);
    page.show(_items(-30, 60));
    await _settle(tester);
    expect(_topOf(tester, 37), at);
    page.show(_items(-30, 60, heights: {30: 400}));
    await _settle(tester);
    expect(_topOf(tester, 37), at);
    expect(page.list.following, isFalse);
  });

  testWidgets('the oldest item under another id, joined by earlier rows, stays what it was', (tester) async {
    var made = 0;
    FollowItem oldest(int from, double height) => FollowItem(
      id: 'oldest from $from',
      token: (from, height),
      from: (from, 0),
      to: (10, 5),
      build: () => _Counted(onInit: () => made++, height: height),
    );
    final page = await _pump(tester, [oldest(10, 100), ..._items(11, 40)]);
    await _readUp(tester, 5000);
    await tester.pump();
    expect(made, 1);
    final at = _topOf(tester, 11);
    // Rows 4 to 9 joined it at its top, and an item came before it.
    page.show([..._items(0, 4), oldest(4, 250), ..._items(11, 40)]);
    await _settle(tester);
    expect(made, 1);
    expect(_topOf(tester, 11), at);
    expect(tester.getSize(find.byType(_Counted)).height, 250);
  });

  testWidgets('past the newest line there is only a bounce, however short it is', (tester) async {
    // A step is shorter than the screen by far: the list is centered on it.
    final page = await _pump(tester, _items(0, 200, heights: {for (var n = 0; n < 200; n++) n: 32}));
    final rest = _screen - _bottom - 32;
    expect(_topOf(tester, 199), rest);
    final g = await _pullUp(tester, 400);
    expect(_topOf(tester, 199), greaterThan(rest - 160));
    await g.up();
    await _settle(tester);
    expect(_topOf(tester, 199), rest);
    expect(page.list.following, isTrue);
  });

  testWidgets('what is shorter than the screen only bounces', (tester) async {
    await _pump(tester, _items(0, 3, heights: {0: 32, 1: 32, 2: 32}));
    final g = await _pullUp(tester, 300);
    expect(_topOf(tester, 0), greaterThan(_top - 120));
    await g.up();
    await _settle(tester);
    expect(_topOf(tester, 0), _top);
  });

  testWidgets('a line that comes at the end grows in, the newest line resting where it was', (tester) async {
    final page = await _pump(tester, _items(0, 50));
    final rest = _screen - _bottom;
    page.show(_items(0, 51));
    await tester.pump();
    final coming = find.ancestor(
      of: find.text('item 50', skipOffstage: false),
      matching: find.byType(Reveal, skipOffstage: false),
    );
    // It comes in at nothing: nothing moves yet.
    expect(tester.getSize(coming).height, 0);
    expect(tester.getBottomLeft(find.text('item 49')).dy, rest);
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pump();
    expect(tester.getSize(coming).height, inExclusiveRange(10, 100));
    expect(tester.getBottomLeft(coming).dy, moreOrLessEquals(rest, epsilon: .5));
    await _settle(tester);
    expect(tester.getSize(coming).height, 100);
    expect(_topOf(tester, 50), rest - 100);
    expect(page.list.following, isTrue);
  });

  testWidgets('what goes from the end folds away while what takes its place grows in', (tester) async {
    final page = await _pump(tester, _items(0, 50));
    final rest = _screen - _bottom;
    // The newest went, and two came after it.
    page.show([..._items(0, 49), ..._items(50, 52)]);
    await tester.pump();
    final going = find
        .ancestor(of: find.text('item 49', skipOffstage: false), matching: find.byType(Reveal, skipOffstage: false))
        .first;
    expect(tester.getSize(going).height, 100);
    await tester.pump(const Duration(milliseconds: 100));
    await tester.pump();
    expect(tester.getSize(going).height, inExclusiveRange(0, 100));
    // The newest line rests where it did all along.
    final newest = find.ancestor(
      of: find.text('item 51', skipOffstage: false),
      matching: find.byType(Reveal, skipOffstage: false),
    );
    expect(tester.getBottomLeft(newest).dy, moreOrLessEquals(rest, epsilon: .5));
    await _settle(tester);
    expect(find.text('item 49', skipOffstage: false), findsNothing);
    expect(_topOf(tester, 51), rest - 100);
    expect(_topOf(tester, 48), rest - 300);
    expect(page.list.following, isTrue);
  });

  testWidgets('what came while the list was hidden is just there', (tester) async {
    final page = await _pump(tester, _items(0, 50));
    page.show(_items(0, 52), arrive: false);
    await tester.pump();
    final came = find.ancestor(
      of: find.text('item 51', skipOffstage: false),
      matching: find.byType(Reveal, skipOffstage: false),
    );
    expect(tester.getSize(came).height, 100);
    // Earlier items and a long batch are not new lines either.
    page.show(_items(-5, 52));
    await tester.pump();
    page.show(_items(-5, 80));
    // Built once the list has gone down to it.
    await tester.pump();
    await tester.pump();
    expect(
      tester
          .getSize(
            find.ancestor(
              of: find.text('item 79', skipOffstage: false),
              matching: find.byType(Reveal, skipOffstage: false),
            ),
          )
          .height,
      100,
    );
  });

  testWidgets('what the user unfolds keeps its place, and stops following once it pushes the newest line off', (
    tester,
  ) async {
    final height = ValueNotifier(100.0);
    addTearDown(height.dispose);
    late BuildContext fold;
    final items = [
      ..._items(0, 28),
      FollowItem(
        id: 'fold',
        token: null,
        from: (28, 0),
        to: (28, 0),
        build: () => Builder(
          builder: (context) {
            fold = context;
            return ValueListenableBuilder(
              valueListenable: height,
              builder: (context, h, _) => SizedBox(height: h, child: const Text('fold')),
            );
          },
        ),
      ),
      ..._items(29, 31),
    ];
    final page = await _pump(tester, items);
    final top = tester.getTopLeft(find.text('fold')).dy;
    expect(top, _screen - _bottom - 300);
    FollowList.keep(fold);
    height.value = 300;
    await _settle(tester);
    expect(tester.getTopLeft(find.text('fold')).dy, top);
    expect(page.list.following, isFalse);
    // Folded again: it is the newest line that rests at the bottom again.
    FollowList.keep(fold);
    height.value = 100;
    await _settle(tester);
    expect(tester.getTopLeft(find.text('fold')).dy, top);
    expect(_topOf(tester, 30), _screen - _bottom - 100);
    expect(page.list.following, isTrue);
    // Unfolded, folded far up the list, and nothing under the screen: the
    // newest line comes back down to rest.
    page.list.show('item 25');
    await _settle(tester);
    page.list.toLatest();
    await _settle(tester);
    FollowList.keep(fold);
    height.value = 300;
    await _settle(tester);
    height.value = 40;
    await _settle(tester);
    expect(_topOf(tester, 30), _screen - _bottom - 100);
    expect(page.list.following, isTrue);
  });

  testWidgets('show() brings an item far from the screen under the top bar', (tester) async {
    final page = await _pump(tester, _items(0, 200));
    page.list.show('item 20');
    await _settle(tester);
    expect(_topOf(tester, 20), _top);
    expect(page.list.following, isFalse);
    page.list.toLatest();
    await _settle(tester);
    expect(_topOf(tester, 199), _screen - _bottom - 100);
    expect(page.list.following, isTrue);
  });
}

class _Counted extends StatefulWidget {
  const _Counted({required this.onInit, required this.height});
  final VoidCallback onInit;
  final double height;

  @override
  State<_Counted> createState() => _CountedState();
}

class _CountedState extends State<_Counted> {
  @override
  void initState() {
    super.initState();
    widget.onInit();
  }

  @override
  Widget build(BuildContext context) => SizedBox(height: widget.height);
}
