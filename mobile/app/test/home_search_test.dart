import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/pages/chat/chat_view.dart';
import 'package:phroura/pages/messages/session_bits.dart' show when;
import 'package:phroura/pages/search/search_page.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/store.dart';
import 'package:phroura_core/phroura_core.dart' show RpcError;

import 'support/shots.dart';

// The home search (DESIGN-mobile §2.3): the three groups, the 30 days and
// before, what it says when it cannot search, and a hit opening a
// conversation read only (§5.8) at its place; written to
// build/shots/search-*.png.

void main() {
  Future<PhoneStore> openSearch(
    WidgetTester tester, {
    ThemeChoice theme = ThemeChoice.dark,
    GlassMaterial material = GlassMaterial.solid,
  }) async {
    final store = storeFor(Scenario.typical, theme, material);
    await pumpApp(tester, store);
    await tester.tap(find.bySemanticsLabel('搜索'));
    await settle(tester);
    expect(find.byType(SearchPage), findsOneWidget);
    return store;
  }

  Future<void> type(WidgetTester tester, String text) async {
    await tester.enterText(find.byType(TextField), text);
    await tester.pump(const Duration(milliseconds: 350));
    await settle(tester);
  }

  FakeSessions sessionsOf(PhoneStore store) => store.sessions as FakeSessions;

  /// A group's label: its name, then how many it holds.
  Finder group(String name) => find.textContaining(RegExp('^$name( |\$)'));

  /// Scrolls the search's own list, not the tabs under it.
  Future<void> scrollTo(WidgetTester tester, Finder finder) => tester.scrollUntilVisible(
    finder,
    200,
    scrollable: find.descendant(of: find.byType(SearchPage), matching: find.byType(Scrollable)).first,
  );

  for (final (look, theme, material) in looks) {
    testWidgets('the three groups $look', (tester) async {
      final store = await openSearch(tester, theme: theme, material: material);
      expect(find.text('搜会话、历史对话和对话内容'), findsOneWidget);
      await shot(tester, 'search-empty-$look');

      await type(tester, '搜索');
      expect(group('会话'), findsOneWidget);
      expect(group('历史对话'), findsOneWidget);
      expect(group('对话内容'), findsOneWidget);
      expect(find.text('已搜最近 30 天'), findsOneWidget);
      expect(find.text('搜更早的'), findsOneWidget);
      final first = sessionsOf(store).contentSearches.single;
      expect(first.$1, '搜索');
      expect(first.$2, isNotNull);
      expect(first.$3, isNull);
      await shot(tester, 'search-results-$look');

      await scrollTo(tester, find.text('搜更早的'));
      await tester.tap(find.text('搜更早的'));
      await settle(tester);
      final earlier = sessionsOf(store).contentSearches.last;
      expect(earlier.$2, isNull);
      expect(earlier.$3, first.$2);
      expect(find.text('搜索结果页的标签筛选'), findsWidgets);
      await scrollTo(tester, find.text('已搜全部对话'));
      await shot(tester, 'search-earlier-$look');
    });
  }

  testWidgets('a hit opens the conversation read only, at the hit', (tester) async {
    final store = await openSearch(tester);
    await type(tester, '搜索');
    await scrollTo(tester, find.text('你').first);
    await tester.tap(find.text('你').first);
    await settle(tester);
    final view = tester.widget<ChatView>(find.byType(ChatView));
    expect(view.record, isTrue);
    expect(view.search?.text, '搜索');
    expect((store.chats as FakeChats).records, hasLength(1));
    // The search opened with the words, on the hit.
    expect(find.textContaining('，共 '), findsOneWidget);
    await shot(tester, 'search-record-dark-solid');

    await tester.tap(find.text('取消'));
    await settle(tester);
    await tester.tap(find.bySemanticsLabel('会话菜单'));
    await settle(tester);
    expect(find.text('搜索对话'), findsOneWidget);
    expect(find.text('恢复'), findsOneWidget);
    await shot(tester, 'search-record-menu-dark-solid');
  });

  testWidgets('nothing found, then earlier', (tester) async {
    final store = await openSearch(tester);
    await type(tester, '不存在的词');
    expect(find.text('没有找到“不存在的词”'), findsOneWidget);
    expect(find.text('只搜了你说的话和 agent 的回复。'), findsOneWidget);
    await shot(tester, 'search-nothing-dark-solid');
    await tester.tap(find.text('搜更早的'));
    await settle(tester);
    expect(sessionsOf(store).contentSearches.last.$3, isNotNull);
    expect(find.text('搜更早的'), findsNothing);
  });

  testWidgets('the server is asked a page at a time, and says how far it got', (tester) async {
    final store = await openSearch(tester);
    final sessions = sessionsOf(store);
    final now = store.now();
    // Conversations to find, as the fake's own search finds them.
    final found = [
      ...(await sessions.searchContent('搜索')).conversations,
      ...(await sessions.searchContent('搜索', before: now.subtract(HomeSearchSize.recent))).conversations,
    ];
    expect(found.length, greaterThanOrEqualTo(2));
    sessions.contentSearches.clear();
    DateTime day(int n) => now.subtract(Duration(days: n));
    // Nothing on the first page, one on the second, then nothing.
    sessions.contentPages.addAll([
      ContentPage(next: 'p1', reached: day(1)),
      ContentPage(conversations: [found[0]], next: 'p2', reached: day(2)),
      for (var i = 3; i <= 12; i++) ContentPage(next: 'p$i', reached: day(i)),
    ]);
    await type(tester, '搜索');
    // On until something was found, then eight pages with it shown (ADR-0078).
    expect(sessions.contentSearches.map((s) => s.$4), [null, 'p1', 'p2', 'p3', 'p4', 'p5', 'p6', 'p7', 'p8']);
    final l = L10n.of(tester.element(find.byType(SearchPage)));
    final reached = '已搜到 ${when(l, day(9), now)}';
    await scrollTo(tester, find.text('继续搜'));
    expect(find.text(reached), findsOneWidget);
    expect(find.text('已搜最近 30 天'), findsNothing);
    await shot(tester, 'search-reached-dark-solid');

    // The next round: while a page is out, how far it got, under the cards.
    sessions.contentPages
      ..clear()
      ..addAll([
        ContentPage(next: 'q1', reached: day(10)),
        ContentPage(conversations: [found[1]]),
      ]);
    final hold = sessions.holdContent = Completer<void>();
    await tester.tap(find.text('继续搜'));
    await tester.pump();
    expect(find.text('正在搜索对话内容 · $reached'), findsOneWidget);
    expect(find.text('继续搜'), findsNothing);
    await shot(tester, 'search-reaching-dark-solid');
    sessions.holdContent = null;
    hold.complete();
    await settle(tester);
    expect(sessions.contentSearches.skip(9).map((s) => s.$4), ['p9', 'q1']);
    await scrollTo(tester, find.text('搜更早的'));
    expect(find.text('已搜最近 30 天'), findsOneWidget);
    expect(find.textContaining('已搜到'), findsNothing);
  });

  testWidgets('a helper that cannot search', (tester) async {
    final store = storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid);
    (store.sessions as FakeSessions).contentError = const RpcError(-32601, 'method_not_found');
    await pumpApp(tester, store);
    await tester.tap(find.bySemanticsLabel('搜索'));
    await settle(tester);
    await type(tester, '搜索');
    expect(find.text('手机还不能搜对话内容。用桌面端连一次这台服务器，helper 会自动更新。'), findsOneWidget);
    expect(group('会话'), findsOneWidget);
    await shot(tester, 'search-old-helper-dark-solid');
  });

  testWidgets('a failed search retries on a tap', (tester) async {
    final store = await openSearch(tester);
    final sessions = sessionsOf(store)..contentError = const RpcError(-32000, 'internal');
    await type(tester, '搜索');
    expect(find.text('没能搜索对话内容 · 点按重试'), findsOneWidget);
    sessions.contentError = null;
    await tester.tap(find.text('没能搜索对话内容 · 点按重试'));
    await settle(tester);
    expect(find.text('没能搜索对话内容 · 点按重试'), findsNothing);
    expect(sessions.contentSearches, hasLength(2));
  });

  testWidgets('typing asks the server once it pauses', (tester) async {
    final store = await openSearch(tester);
    await tester.enterText(find.byType(TextField), '搜');
    await tester.pump(const Duration(milliseconds: 100));
    await tester.enterText(find.byType(TextField), '搜索');
    await tester.pump(const Duration(milliseconds: 100));
    expect(sessionsOf(store).contentSearches, isEmpty);
    // The lists do not wait.
    expect(group('会话'), findsOneWidget);
    await tester.pump(const Duration(milliseconds: 300));
    await settle(tester);
    expect(sessionsOf(store).contentSearches.map((s) => s.$1), ['搜索']);

    await tester.tap(find.text('取消'));
    await settle(tester);
    expect(find.byType(SearchPage), findsNothing);
  });
}
