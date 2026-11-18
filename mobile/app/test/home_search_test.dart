import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura/glass/glass.dart';
import 'package:phroura/pages/chat/chat_view.dart';
import 'package:phroura/pages/search/search_page.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/fake_sessions.dart';
import 'package:phroura/state/fake/scenario.dart';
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
