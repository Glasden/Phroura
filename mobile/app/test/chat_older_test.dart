import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/pages/chat/follow_list.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// Earlier rows (DESIGN-mobile §5.2): asked for once the user looks up the
// list, or while what there is does not fill the screen, page after page
// while its top is still near, under a row whose height does not change. A
// turn of a real session is hundreds of rows, so a page often only adds
// steps to the oldest turn and nothing new shows.

class _OneChat implements ChatSource {
  _OneChat(this.chat);
  final FakeChat chat;
  @override
  ChatHandle openRecord({required agent, required path, server = ''}) => chat;
  @override
  ChatHandle open(String sessionId) => chat;
}

var _offset = 0;
ChatRow _row(String kind, Map<String, Object?> f) {
  _offset += 700;
  return ChatRow.fromJson({'offset': _offset, 'kind': kind, 'at': fixedNow.toUtc().toIso8601String(), ...f});
}

List<ChatRow> _steps(String tag, int n) => [
  for (var i = 0; i < n; i++) ...[
    _row('toolUse', {'toolId': '$tag$i', 'tool': 'Bash', 'summary': 'run $tag$i'}),
    _row('toolResult', {'toolId': '$tag$i', 'text': 'ok'}),
  ],
];

List<ChatRow> _turn(int n) => [
  _row('user', {'text': '第 $n 轮的问题'}),
  ..._steps('t$n-', 3),
  _row('text', {'text': '第 $n 轮改完了。\n\n- 原因写在提交里\n- 测试都过了'}),
  _row('notice', {'notice': 'turnEnd', 'durationMs': 94000}),
];

const _question = '长回合的问题';
const _reply = '长回合做完了。';
const _loading = '正在加载更早的消息';
const _failed = '没能加载更早的消息 · 点按重试';

/// A session whose loaded rows begin in the middle of its last turn: the
/// first page before them is more of its steps, the next has its question,
/// and twenty turns at a time come before that. Its conversation side does
/// not fill the screen. With [full], six whole turns end it, which do.
Future<FakeChat> _open(WidgetTester tester, {bool full = false}) async {
  _offset = 0;
  final turns = [for (var n = 0; n < 40; n++) _turn(n)];
  final whole = [for (var n = 40; n < 46; n++) ..._turn(n)];
  final question = [
    _row('user', {'text': _question}),
    ..._steps('a', 10),
  ];
  final middle = _steps('b', 10);
  final last = [
    ..._steps('c', 10),
    _row('text', {'text': _reply}),
    _row('notice', {'notice': 'turnEnd', 'durationMs': 940000}),
  ];
  final chat = FakeChat(
    full ? whole : last,
    older: middle,
    earlier: [
      question,
      [for (final t in turns.skip(20)) ...t],
      [for (final t in turns.take(20)) ...t],
    ],
  );
  final store = chatStore(
    chats: _OneChat(chat),
    sessions: [
      SessionView(
        id: 'long',
        name: 'ph-web-1',
        title: '长会话',
        project: 'web',
        path: '/home/u/web',
        created: DateTime(2026, 11, 14, 9),
        agent: AgentKind.claude,
        state: SessionState.idle,
      ),
    ],
  );
  await pushChat(tester, store, 'long');
  return chat;
}

Finder get _list => find.byType(CustomScrollView).first;

ScrollPosition _position(WidgetTester tester) => tester
    .state<ScrollableState>(find.descendant(of: find.byType(FollowList), matching: find.byType(Scrollable)).first)
    .position;

/// How much the row says it loads: null when there is no row.
double? _loadingShown(WidgetTester tester) {
  final words = find.text(_loading);
  if (words.evaluate().isEmpty) return null;
  return tester.widget<AnimatedOpacity>(find.ancestor(of: words, matching: find.byType(AnimatedOpacity)).first).opacity;
}

void main() {
  testWidgets('nothing earlier is asked for until the user looks up', (tester) async {
    final chat = await _open(tester, full: true);
    expect(find.text('第 45 轮改完了。', findRichText: true), findsOneWidget);
    await settle(tester);
    expect(chat.olderLoads, 0);

    await tester.drag(_list, const Offset(0, 80));
    await settle(tester);
    expect(chat.olderLoads, 1);
  });

  testWidgets('what does not fill the screen asks for earlier pages until it does', (tester) async {
    final chat = await _open(tester);
    expect(find.text(_reply), findsOneWidget);
    await settle(tester);
    expect(chat.olderLoads, 1);
    expect(_loadingShown(tester), 1);
    // More steps of the same turn, then its question: still room above.
    chat.finishOlder();
    await settle(tester);
    expect(chat.olderLoads, 2);
    chat.finishOlder();
    await settle(tester);
    expect(find.text(_question), findsOneWidget);
    expect(chat.olderLoads, 3);
    // Twenty turns fill it: the rest waits until the user looks up.
    chat.finishOlder();
    await settle(tester);
    expect(chat.olderLoads, 3);
    expect(chat.hasOlder, isTrue);
    // Following the newest line all along.
    expect(find.text(_reply).hitTestable(), findsOneWidget);
  });

  testWidgets('a page that only adds steps is followed by the next, until the top is far', (tester) async {
    final chat = await _open(tester);
    await tester.drag(_list, const Offset(0, 80));
    await settle(tester);
    expect(chat.olderLoads, 1);

    // More steps of the same turn: nothing new shows, so the next is asked
    // for without the user pulling again.
    chat.finishOlder();
    await settle(tester);
    expect(chat.olderLoads, 2);
    expect(chat.loadingOlder, isTrue);
    expect(_loadingShown(tester), 1);

    // The question: still short, so twenty turns more.
    chat.finishOlder();
    await settle(tester);
    expect(find.text(_question), findsOneWidget);
    expect(chat.olderLoads, 3);

    // Those are screens of turns above: the rest waits until the user nears them.
    chat.finishOlder();
    await settle(tester);
    expect(chat.olderLoads, 3);
    expect(chat.loadingOlder, isFalse);
    expect(chat.hasOlder, isTrue);
    expect(find.text(_question), findsOneWidget);
    await tester.drag(_list, const Offset(0, 8000));
    await settle(tester);
    expect(chat.olderLoads, 4);
  });

  testWidgets('a load that ends while pulling past the top moves nothing', (tester) async {
    final chat = await _open(tester);
    await settle(tester);
    // Asked for at once: there is room above.
    expect(chat.loadingOlder, isTrue);
    expect(_loadingShown(tester), 1);
    final room = _position(tester).minScrollExtent;
    final top = tester.getTopLeft(find.text(_reply)).dy;

    final pull = await tester.startGesture(tester.getCenter(_list));
    for (var i = 0; i < 6; i++) {
      await pull.moveBy(const Offset(0, 20));
      await tester.pump();
    }
    final held = tester.getTopLeft(find.text(_reply)).dy;
    expect(held, greaterThan(top));
    chat.failOlder();
    await tester.pump();
    expect(_position(tester).minScrollExtent, room);
    expect(tester.getTopLeft(find.text(_reply)).dy, moreOrLessEquals(held, epsilon: .5));
    await pull.up();
    await settle(tester);
    // Back where it was, the row saying it did not come.
    expect(_position(tester).minScrollExtent, room);
    expect(tester.getTopLeft(find.text(_reply)).dy, moreOrLessEquals(top, epsilon: .5));
    expect(find.text(_failed), findsOneWidget);
  });

  testWidgets('a page that does not come keeps the conversation, and a tap tries again', (tester) async {
    final chat = await _open(tester);
    await tester.drag(_list, const Offset(0, 80));
    await settle(tester);
    chat.failOlder();
    await settle(tester);
    expect(find.text(_failed), findsOneWidget);
    expect(find.text(_reply), findsOneWidget);
    expect(find.text(_loading), findsNothing);

    // Looking up again does not ask by itself.
    await tester.drag(_list, const Offset(0, 80));
    await settle(tester);
    expect(chat.olderLoads, 1);

    await tester.tap(find.text(_failed));
    await settle(tester);
    expect(chat.olderLoads, 2);
    expect(chat.loadingOlder, isTrue);
    expect(find.text(_failed), findsNothing);
  });

  testWidgets('the steps side asks for earlier rows while it shows', (tester) async {
    final chat = await _open(tester, full: true);
    await tester.tap(find.text('动态').first);
    await settle(tester);
    expect(chat.olderLoads, 0);
    await tester.drag(find.byType(CustomScrollView).last, const Offset(0, 80));
    await settle(tester);
    expect(chat.olderLoads, 1);
  });

  testWidgets('at the beginning the row goes', (tester) async {
    final chat = await _open(tester);
    chat.earlier.clear();
    await tester.drag(_list, const Offset(0, 80));
    await settle(tester);
    chat.finishOlder();
    await settle(tester);
    expect(chat.hasOlder, isFalse);
    expect(find.text(_loading), findsNothing);
    expect(chat.olderLoads, 1);
  });
}
