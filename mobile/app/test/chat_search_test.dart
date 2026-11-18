import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'chat_support.dart';
import 'support/shots.dart';

// Searching a conversation (DESIGN-mobile §5.7): the field, the capsule, the
// hit marked where it is, and the list of hits; written to
// build/shots/chat-search-*.png.

void main() {
  for (final (look, theme, material) in looks) {
    testWidgets('search a conversation $look', (tester) async {
      final store = chatStore(theme: theme, material: material);
      await pumpChat(tester, store, r'$2');
      await tester.tap(find.bySemanticsLabel('会话菜单'));
      await settle(tester);
      await tester.tap(find.text('搜索对话'));
      await settle(tester);
      expect(find.text('输入要找的文字'), findsOneWidget);
      await shot(tester, 'chat-search-empty-$look');

      await tester.enterText(find.byType(TextField), '标签');
      await tester.pump(const Duration(milliseconds: 350));
      await settle(tester);
      expect(find.text('共 2 个'), findsOneWidget);
      expect(chatOf(store, r'$2').searches.single.$1, '标签');
      await shot(tester, 'chat-search-typed-$look');

      await tester.tap(find.bySemanticsLabel('更早的一个'));
      await settle(tester);
      expect(find.text('第 1 个，共 2 个'), findsOneWidget);
      await shot(tester, 'chat-search-hit-$look');

      await tester.tap(find.bySemanticsLabel('更早的一个'));
      await settle(tester);
      expect(find.text('第 2 个，共 2 个'), findsOneWidget);
      await shot(tester, 'chat-search-hit2-$look');

      await tester.tap(find.bySemanticsLabel('全部结果'));
      await settle(tester);
      expect(find.text('2 个结果'), findsOneWidget);
      await shot(tester, 'chat-search-list-$look');
      await tester.tap(find.textContaining('不生效').last);
      await settle(tester);

      await tester.tap(find.text('动态').first);
      await tester.pump(const Duration(milliseconds: 350));
      await settle(tester);
      expect(chatOf(store, r'$2').searches.last.$2.name, 'all');
      await tester.tap(find.bySemanticsLabel('更早的一个'));
      await settle(tester);
      await shot(tester, 'chat-search-steps-$look');

      await tester.tap(find.text('取消'));
      await settle(tester);
      expect(find.text('输入要找的文字'), findsNothing);
    });
  }

  testWidgets('a hit in the reply shows all of it on the steps side', (tester) async {
    final (_, theme, material) = looks.first;
    final store = chatStore(theme: theme, material: material);
    await pumpChat(tester, store, r'$2');
    await tester.tap(find.bySemanticsLabel('会话菜单'));
    await settle(tester);
    await tester.tap(find.text('搜索对话'));
    await settle(tester);
    await tester.tap(find.text('动态').first);
    await settle(tester);
    await tester.enterText(find.byType(TextField), '用例');
    await tester.pump(const Duration(milliseconds: 350));
    await settle(tester);
    expect(find.text('共 1 个'), findsOneWidget);

    // The reply's start on the time line; the hit is past its two lines.
    Finder reply({required bool whole}) => find.byWidgetPredicate(
      (w) => w is RichText && w.text.toPlainText().startsWith('修好了') && (w.maxLines == null) == whole,
    );
    await tester.tap(find.bySemanticsLabel('更早的一个'));
    await settle(tester);
    expect(find.text('第 1 个，共 1 个'), findsOneWidget);
    expect(reply(whole: true), findsOneWidget);
    final marked = <TextSpan>[];
    tester.widget<RichText>(reply(whole: true)).text.visitChildren((s) {
      if (s is TextSpan && s.text == '用例') marked.add(s);
      return true;
    });
    expect(marked.single.style?.background, isNotNull);
    await shot(tester, 'chat-search-steps-reply-${looks.first.$1}');

    await tester.tap(find.text('取消'));
    await settle(tester);
    expect(reply(whole: false), findsOneWidget);
  });
}
