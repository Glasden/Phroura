import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/glass/glass.dart';

import 'support/shots.dart';

void main() {
  testWidgets('the tabs switch, and the capsule opens settings', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    expect(find.text('消息'), findsWidgets);
    expect(find.text('dev-hk'), findsOneWidget);

    await tester.tap(find.text('动态').last);
    await settle(tester);
    expect(find.text('这一页还没做'), findsOneWidget);

    await tester.tap(find.text('dev-hk'));
    await settle(tester);
    expect(find.text('设置'), findsOneWidget);
    await tester.tap(find.bySemanticsLabel('返回'));
    await settle(tester);
    expect(find.text('设置'), findsNothing);
  });

  testWidgets('a row opens its conversation', (tester) async {
    await pumpApp(tester, storeFor(Scenario.typical, ThemeChoice.dark, GlassMaterial.solid));
    await tester.tap(find.text('整理 API 的错误码'));
    await settle(tester);
    expect(find.bySemanticsLabel('返回'), findsOneWidget);
  });

  testWidgets('the capsule says how the connection is', (tester) async {
    await pumpApp(tester, storeFor(Scenario.reconnecting, ThemeChoice.dark, GlassMaterial.solid));
    expect(find.text('dev-hk · 重连中'), findsOneWidget);
  });

  for (final (name, theme, material) in looks) {
    testWidgets('shell shot $name', (tester) async {
      await pumpApp(tester, storeFor(Scenario.typical, theme, material));
      await shot(tester, 'shell-$name');
    });
  }
}
