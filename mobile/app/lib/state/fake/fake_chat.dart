import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../chat.dart';

// Track B owns this file: the conversations' fixtures.

class FakeChats implements ChatSource {
  FakeChats(this.now);
  final DateTime now;

  @override
  ChatHandle open(String sessionId) => FakeChat(_rows(sessionId));

  List<ChatRow> _rows(String sessionId) {
    final at = now.subtract(const Duration(minutes: 3));
    return [
      ChatRow(offset: 0, at: at, kind: 'user', text: '搜索结果页的标签筛选有时候不生效：选中两个标签后，列表还是显示全部结果，刷新一下才对。帮我看看。'),
      ChatRow(offset: 1, at: at.add(const Duration(minutes: 1, seconds: 34)), kind: 'text', text: '修好了，搜索相关的 14 个测试都通过。'),
    ];
  }
}

class FakeChat extends ChangeNotifier implements ChatHandle {
  FakeChat(List<ChatRow> rows) {
    state.apply(ChatUpdate(reset: true, rows: rows));
  }

  @override
  final state = ChatState();

  @override
  Object? error;

  bool closed = false;

  @override
  void close() => closed = true;
}
