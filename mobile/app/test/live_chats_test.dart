import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/service/live_attachments.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

void main() {
  late FakeBackend backend;
  late LiveChats chats;
  setUp(() {
    backend = FakeBackend()..snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    chats = LiveChats(backend: backend);
  });
  tearDown(() {
    chats.dispose();
    backend.dispose();
  });

  test('editable drafts own live attachments and send attachment-only text as null', () async {
    final h = chats.open(r'$1');
    expect(h.attachments, isA<LiveAttachments>());
    const path = '/home/u/.phroura/uploads/20261114/a.jpg';
    expect((await h.send('', attachments: [path])).sent, true);
    expect(backend.sendRequests.single.text, null);
    expect(backend.sendRequests.single.attachments, [path]);
    h.attachments.add([const LocalFile(path: '/nonexistent-cache-copy', name: 'a.jpg', size: 3)]);
    h.close();
    expect(backend.uploads.single.cancelled, true);
    await flush();
  });
  test('reset, append, history prepend, image and close', () async {
    final h = chats.open(r'$1');
    final f = backend.feeds.single;
    f.add(const ChatUpdate(reset: true, start: 100, end: 200, rows: [ChatRow(offset: 100, text: 'a')]));
    f.add(const ChatUpdate(start: 200, end: 300, rows: [ChatRow(offset: 200, text: 'b')]));
    expect(h.state.rows.map((r) => r.text), ['a', 'b']);
    expect(h.hasOlder, isTrue);
    f.onHistory = (before) async => const ChatHistoryPage(
      rows: [
        ChatRow(offset: 0, text: 'old'),
        ChatRow(offset: 100, text: 'duplicate'),
      ],
    );
    h.loadOlder();
    expect(h.loadingOlder, isTrue);
    await flush();
    expect(f.before, [100]);
    expect(h.state.rows.map((r) => r.text), ['old', 'a', 'b']);
    expect(h.hasOlder, isFalse);
    expect(h.loadingOlder, isFalse);
    f.picture = ChatImage(mediaType: 'image/png', bytes: Uint8List.fromList([1, 2]));
    expect(await h.image(offset: 100, toolId: 't', index: 2), [1, 2]);
    expect(f.imageRequests.single, (100, 't', 2));
    f.add(const ChatUpdate(reset: true));
    expect(h.state.rows, isEmpty);
    h.close();
    expect(f.closed, isTrue);
  });

  test('path switch cancels old feed and ignores an old history result', () async {
    final h = chats.open(r'$1');
    final old = backend.feeds.single;
    old.add(const ChatUpdate(reset: true, start: 100, rows: [ChatRow(text: 'old')]));
    final pending = Completer<ChatHistoryPage>();
    old.onHistory = (_) => pending.future;
    h.loadOlder();
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(transcript: '/records/new.jsonl')]);
    expect(old.closed, isTrue);
    expect(h.state.rows, isEmpty);
    final next = backend.feeds.last;
    expect(next.path, '/records/new.jsonl');
    next.add(const ChatUpdate(reset: true, rows: [ChatRow(text: 'new')]));
    pending.complete(const ChatHistoryPage(rows: [ChatRow(text: 'obsolete')]));
    await flush();
    expect(h.state.rows.single.text, 'new');
  });

  test('reset also invalidates history on the same feed', () async {
    final h = chats.open(r'$1');
    final f = backend.feeds.single;
    f.add(const ChatUpdate(reset: true, start: 100));
    final older = Completer<ChatHistoryPage>();
    f.onHistory = (_) => older.future;
    h.loadOlder();
    f.add(const ChatUpdate(reset: true, rows: [ChatRow(text: 'reset')]));
    older.complete(const ChatHistoryPage(rows: [ChatRow(text: 'old inode')]));
    await flush();
    expect(h.state.rows.single.text, 'reset');
    expect(h.loadingOlder, isFalse);
  });

  test('send and interrupt map wire reasons and failures, use session name/path', () async {
    final h = chats.open(r'$1');
    expect((await h.send('hello')).sent, isTrue);
    expect(backend.sendRequests.single.session, 'ph-test-1');
    expect(backend.sendRequests.single.transcriptPath, '/records/main.jsonl');
    backend.onSend = (_) async => const ChatSendResult(reason: 'draft', pasted: true);
    final rejected = await h.send('hello');
    expect(rejected.reason, NotSent.draft);
    expect(rejected.pasted, isTrue);
    backend.onSend = (_) async => throw const LinkFailure('offline');
    expect((await h.send('hello')).reason, NotSent.offline);
    backend.onSend = (_) async => throw const RpcError(-1, 'fixed');
    final rpcFailure = await h.send('hello');
    expect(rpcFailure.reason, NotSent.other);
    expect(rpcFailure.pasted, isTrue);
    backend.onSend = (_) async => throw StateError('failed');
    expect((await h.send('hello')).reason, NotSent.other);
    expect((await h.interrupt()).sent, isTrue);
    backend.onInterrupt = (_) async => const ChatActionResult(reason: 'waiting');
    expect((await h.interrupt()).reason, NotSent.waiting);
    backend.onInterrupt = (_) async => throw const LinkFailure('offline');
    expect((await h.interrupt()).reason, NotSent.offline);
  });

  test('subagent and workflow paths come only from agents and are read-only', () async {
    final h = chats.open(r'$1');
    backend.feeds.single.add(
      const ChatUpdate(
        reset: true,
        agents: {
          'subagents': [
            {'id': 'a_one'},
          ],
          'workflows': [
            {
              'run': 'wf_1',
              'agents': [
                {'id': 'a_two'},
              ],
            },
          ],
        },
      ),
    );
    final one = h.openAgent('a_one')!;
    expect(one.attachments, isA<NoAttachments>());
    expect(backend.feeds.last.path, '/records/main/subagents/agent-a_one.jsonl');
    expect((await one.send('forbidden')).sent, isFalse);
    expect((await one.interrupt()).sent, isFalse);
    expect(backend.sendRequests, isEmpty);
    final two = h.openAgent('a_two')!;
    expect(two.attachments, isA<NoAttachments>());
    expect(backend.feeds.last.path, '/records/main/subagents/workflows/wf_1/agent-a_two.jsonl');
    expect(h.openAgent('unknown'), isNull);
    expect(h.openAgent('../escape'), isNull);
    one.close();
    two.close();
  });

  test('no agent stays empty for page detection; missing record and read failure have error', () {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(agent: false)]);
    final h = chats.open(r'$1');
    expect(h.error, isNull);
    expect(h.state.rows, isEmpty);
    expect(backend.feeds, isEmpty);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(transcript: null)]);
    expect(h.error, isNotNull);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    backend.feeds.single.controller.addError(const RpcError(-1, 'failed'));
    expect(h.error, isA<RpcError>());
  });

  test('ended stream marks transcript unreadable; session removal has error', () {
    final h = chats.open(r'$1');
    backend.feeds.single.add(const ChatUpdate(reset: true, ended: true));
    expect(h.error, isNotNull);
    backend.snapshot.value = const TmuxSnapshot();
    expect(h.error, isNotNull);
  });

  test('active agent wins, otherwise first agent in tmux order', () {
    final first = const TmuxPane(
      id: '%first',
      agent: PaneAgent(kind: 'codex'),
    );
    final active = const TmuxPane(
      id: '%active',
      active: true,
      agent: PaneAgent(kind: 'claude'),
    );
    final s = testSession(
      windows: [
        TmuxWindow(panes: [first]),
        TmuxWindow(active: true, panes: [active]),
      ],
    );
    expect(sessionAgentPane(s), same(active));
    expect(
      sessionAgentPane(
        testSession(
          windows: [
            TmuxWindow(panes: [first]),
            const TmuxWindow(active: true, panes: [TmuxPane(active: true)]),
          ],
        ),
      ),
      same(first),
    );
  });
}
