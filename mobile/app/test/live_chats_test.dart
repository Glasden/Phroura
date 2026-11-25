import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/service/live_attachments.dart';
import 'package:phroura/state/chat.dart';
import 'package:phroura/state/fake/fake_chat.dart';
import 'package:phroura/state/fake/scenario.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

TmuxSnapshot _codexBeforeRecord({int pid = 10}) => TmuxSnapshot(
  sessions: [testSession(kind: 'codex', pid: pid, state: null, sessionId: null, transcript: null)],
);

const _queue = ChatQueue(
  items: [ChatQueueItem(text: 'pending', when: 'step', withdrawable: true)],
  sendNow: true,
);
const _suggestion = ChatSuggestion(text: '把筛选条件同步到 URL');
const _recap = ChatRecap(text: '标签筛选已修好。', next: '确认刷新后的行为。');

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

  test('steer follows the foreground agent without reopening its transcript', () {
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    expect(h.steer, isNull);
    var notices = 0;
    h.addListener(() => notices++);
    for (final s in Steer.values) {
      backend.snapshot.value = TmuxSnapshot(sessions: [testSession(steer: s.name)]);
      expect(h.steer, s);
    }
    expect(notices, Steer.values.length);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(steer: 'unknown')]);
    expect(h.steer, isNull);
    expect(backend.feeds.single, same(feed));

    final inactive = testSession(steer: 'ready').windows.single.panes.single;
    backend.snapshot.value = TmuxSnapshot(
      sessions: [
        testSession(
          windows: [
            TmuxWindow(panes: [inactive]),
          ],
        ),
      ],
    );
    expect(h.steer, isNull);
    expect(backend.feeds.single, same(feed));

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'codex', steer: 'restart')],
    );
    expect(h.steer, Steer.restart);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', steer: 'ready')],
    );
    expect(h.steer, Steer.ready);
  });

  test('queue is replaced by feed updates and cleared on end, error, path switch and close', () async {
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    expect(feed.session, 'ph-test-1');
    feed.add(const ChatUpdate(queue: _queue));
    feed.add(const ChatUpdate());
    expect(h.queue.items.single.text, 'pending');
    expect(h.queue.sendNow, isTrue);
    feed.add(const ChatUpdate(queue: ChatQueue()));
    expect(h.queue.items, isEmpty);
    expect(h.queue.sendNow, isFalse);
    feed.add(const ChatUpdate(queue: _queue));
    feed.add(const ChatUpdate(ended: true));
    expect(h.queue.items, isEmpty);
    feed.add(const ChatUpdate(reset: true, queue: _queue));
    feed.controller.addError(const LinkFailure('subscription failed'));
    expect(h.queue.items, isEmpty);
    feed.add(const ChatUpdate(reset: true, queue: _queue));
    await feed.close();
    expect(h.queue.items, isEmpty);

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(transcript: '/records/new.jsonl')]);
    final next = backend.feeds.last;
    next.add(const ChatUpdate(queue: _queue));
    expect(h.queue.items.single.text, 'pending');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(transcript: '/records/another.jsonl')]);
    expect(h.queue.items, isEmpty);
    backend.feeds.last.add(const ChatUpdate(queue: _queue));
    h.close();
    expect(h.queue.items, isEmpty);
  });

  test('link loss clears the queue and reconnect can supply it before going online', () {
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    final visible = <List<String>>[];
    h.addListener(() => visible.add(h.queue.items.map((item) => item.text).toList()));
    feed.add(const ChatUpdate(queue: _queue));
    expect(visible.last, ['pending']);
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    expect(visible.last, isEmpty);
    feed.add(const ChatUpdate(queue: _queue));
    backend.status.value = const LinkStatus(phase: LinkPhase.connecting);
    backend.status.value = const LinkStatus(phase: LinkPhase.online);
    expect(h.queue.items, isEmpty);

    backend.status.value = const LinkStatus(phase: LinkPhase.connecting);
    feed.add(const ChatUpdate(queue: _queue));
    expect(visible.last, isEmpty);
    backend.status.value = const LinkStatus(phase: LinkPhase.online);
    expect(visible.last, ['pending']);
    expect(backend.feeds.single, same(feed));
  });

  test('Claude subscribes by tmux name and clears its suggestion on rename, end and conversation switch', () {
    final h = chats.open(r'$1');
    final key = h.conversationKey;
    final old = backend.feeds.single;
    expect(old.session, 'ph-test-1');
    final visible = <String>[];
    h.addListener(() => visible.add(h.suggestion));
    old.add(const ChatUpdate(suggestion: _suggestion));
    old.add(const ChatUpdate());
    expect(visible.last, _suggestion.text);
    old.add(const ChatUpdate(suggestion: ChatSuggestion()));
    expect(visible.last, isEmpty);
    old.add(const ChatUpdate(suggestion: _suggestion));

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(name: 'ph-renamed')]);
    expect(old.closed, isTrue);
    expect(h.conversationKey, same(key));
    expect(visible.last, isEmpty);
    final next = backend.feeds.last;
    expect(next.session, 'ph-renamed');
    expect(next.path, old.path);
    next.add(const ChatUpdate(suggestion: _suggestion));
    expect(visible.last, _suggestion.text);
    next.add(const ChatUpdate(ended: true));
    expect(visible.last, isEmpty);
    next.add(const ChatUpdate(reset: true, suggestion: _suggestion));

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(name: 'ph-renamed', transcript: '/records/new.jsonl')],
    );
    expect(h.conversationKey, isNot(same(key)));
    expect(visible.last, isEmpty);
  });

  test('Codex recap keeps its local receipt time until the text changes', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    DateTime? seenAt;
    h.addListener(() => seenAt = h.screenRecapAt);
    feed.add(const ChatUpdate(recap: _recap));
    final firstAt = seenAt;
    expect(firstAt?.isUtc, isFalse);
    expect(h.screenRecap, same(_recap));
    feed.add(
      const ChatUpdate(
        recap: ChatRecap(text: '标签筛选已修好。', next: '补一张截图。', truncated: true),
      ),
    );
    feed.add(const ChatUpdate());
    expect(h.screenRecap?.next, '补一张截图。');
    expect(h.screenRecap?.truncated, isTrue);
    expect(seenAt, same(firstAt));

    feed.add(const ChatUpdate(recap: ChatRecap(text: '截图已经补好。')));
    expect(seenAt, isNotNull);
    expect(seenAt, isNot(same(firstAt)));
    feed.add(const ChatUpdate(recap: ChatRecap()));
    expect((h.screenRecap, seenAt), (null, null));
    feed.add(const ChatUpdate(recap: _recap));
    await feed.close();
    expect((h.screenRecap, seenAt), (null, null));
  });

  test('link loss clears suggestions and recaps and reconnect can supply fresh values', () {
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    final visible = <(String, ChatRecap?, DateTime?)>[];
    h.addListener(() => visible.add((h.suggestion, h.screenRecap, h.screenRecapAt)));
    const update = ChatUpdate(suggestion: _suggestion, recap: _recap);
    feed.add(update);
    expect(visible.last.$1, _suggestion.text);
    expect(visible.last.$2, same(_recap));
    expect(visible.last.$3, isNotNull);

    const empty = ('', null, null);
    backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
    expect(visible.last, empty);
    feed.add(update);
    backend.status.value = const LinkStatus(phase: LinkPhase.connecting);
    backend.status.value = const LinkStatus(phase: LinkPhase.online);
    expect((h.suggestion, h.screenRecap, h.screenRecapAt), empty);

    backend.status.value = const LinkStatus(phase: LinkPhase.connecting);
    feed.add(update);
    expect(visible.last, empty);
    backend.status.value = const LinkStatus(phase: LinkPhase.online);
    expect(visible.last.$1, _suggestion.text);
    expect(visible.last.$2, same(_recap));
    expect(visible.last.$3, isNotNull);
  });

  test('read-only chat subscribes without a session and ignores suggestion and recap updates', () {
    for (final agent in [AgentKind.claude, AgentKind.codex]) {
      final h = chats.openRecord(agent: agent, path: '/records/main.jsonl');
      final feed = backend.feeds.last;
      expect(feed.session, isNull);
      feed.add(const ChatUpdate(suggestion: _suggestion, recap: _recap));
      expect((h.suggestion, h.screenRecap, h.screenRecapAt), ('', null, null));
    }
  });

  test('Codex subscribes by tmux name and follows a rename without losing its conversation identity', () {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
    final h = chats.open(r'$1');
    final key = h.conversationKey;
    final old = backend.feeds.single;
    expect(old.session, 'ph-test-1');
    old.add(const ChatUpdate(queue: _queue));
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'codex', name: 'ph-renamed')],
    );
    expect(old.closed, isTrue);
    expect(h.queue.items, isEmpty);
    expect(h.conversationKey, same(key));
    final next = backend.feeds.last;
    expect(next.session, 'ph-renamed');
    expect(next.path, old.path);
    next.add(const ChatUpdate(queue: _queue));
    expect(h.queue.items.single.text, 'pending');
  });

  test('a running send forwards timing, queued and refusal fields and rejects attachments locally', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'codex', state: 'running', steer: 'ready')],
    );
    final h = chats.open(r'$1');
    backend.onSend = (_) async => const ChatSendResult(sent: true, queued: true);
    expect((await h.send('steer', when: SendWhen.step)).queued, isTrue);
    expect(backend.sendRequests.last.running, 'step');
    expect((await h.send('follow up', when: SendWhen.turn)).sent, isTrue);
    expect(backend.sendRequests.last.running, 'turn');
    expect((await h.send('next', attachments: ['/file'], when: SendWhen.step)).reason, NotSent.other);
    expect(backend.sendRequests, hasLength(2));
    backend.onSend = (_) async => const ChatSendResult(reason: 'keys', pasted: true);
    final keys = await h.send('target', when: SendWhen.step);
    expect((keys.reason, keys.pasted, keys.queued), (NotSent.keys, true, false));
    backend.onSend = (_) async => const ChatSendResult(reason: 'restart');
    expect((await h.send('target', when: SendWhen.step)).reason, NotSent.restart);
    await h.send('idle send');
    expect(backend.sendRequests.last.toJson(), isNot(contains('running')));
  });

  test('queue actions forward the current target and preserve partial withdrawals and refusals', () async {
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    feed.add(const ChatUpdate(queue: _queue));
    expect((await h.sendNow()).sent, isTrue);
    expect(backend.sendNowRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'claude',
      'transcriptPath': '/records/main.jsonl',
    });
    expect(h.queue.items.single.text, 'pending', reason: 'the feed owns the queue');
    backend.onSendNow = (_) async => const ChatActionResult(reason: 'empty');
    expect((await h.sendNow()).reason, NotSent.empty);
    backend.onSendNow = (_) async => throw const LinkFailure('link lost');
    expect((await h.sendNow()).reason, NotSent.offline);

    backend.onWithdraw = (_) async =>
        const ChatWithdrawResult(withdrawn: ['first', 'second\nline'], left: true, reason: 'waiting');
    final pulled = await h.withdraw();
    expect(pulled.texts, ['first', 'second\nline']);
    expect((pulled.left, pulled.reason), (true, NotSent.waiting));
    expect(backend.withdrawRequests.single.toJson(), backend.sendNowRequests.first.toJson());
    expect(h.queue.items.single.text, 'pending');
    backend.onWithdraw = (_) async => const ChatWithdrawResult(reason: 'empty');
    expect((await h.withdraw()).reason, NotSent.empty);
    backend.onWithdraw = (_) async => const ChatWithdrawResult(reason: 'future');
    expect((await h.withdraw()).reason, NotSent.other);
    backend.onWithdraw = (_) async => throw const LinkFailure('link lost');
    final failed = await h.withdraw();
    expect(failed.texts, isEmpty);
    expect((failed.left, failed.reason), (false, NotSent.other));
  });

  test('unavailable, read-only and unsupported chats do not expose or operate on the queue', () async {
    final readOnly = chats.openRecord(agent: AgentKind.claude, path: '/records/main.jsonl');
    backend.feeds.single.add(const ChatUpdate(queue: _queue));
    expect(readOnly.steer, isNull);
    final live = chats.open(r'$1');
    for (final session in [testSession(kind: 'pi'), testSession(agent: false)]) {
      backend.snapshot.value = TmuxSnapshot(sessions: [session]);
      if (session.windows.single.panes.single.agent != null) {
        backend.feeds.last.add(const ChatUpdate(queue: _queue));
      }
      for (final h in [live, readOnly, UnavailableChat()]) {
        expect(h.queue.items, isEmpty);
        expect((await h.sendNow()).reason, NotSent.noAgent);
        final pulled = await h.withdraw();
        expect(pulled.texts, isEmpty);
        expect((pulled.left, pulled.reason), (false, null));
      }
    }
    expect(backend.sendNowRequests, isEmpty);
    expect(backend.withdrawRequests, isEmpty);
  });

  test('agy steers immediately when ready and uses the subscribed screen queue', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', state: 'running', steer: 'setup')],
    );
    final h = chats.open(r'$1');
    expect((await h.send('steer', when: SendWhen.step)).reason, NotSent.keys);
    expect(backend.sendRequests, isEmpty);
    final feed = backend.feeds.single;
    expect(feed.session, 'ph-test-1');

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', state: 'running', steer: 'ready')],
    );
    expect(backend.feeds.single, same(feed));
    expect((await h.send('follow up', when: SendWhen.turn)).reason, NotSent.other);
    expect((await h.send('steer', attachments: ['/file'], when: SendWhen.step)).sent, isFalse);
    final steered = await h.send('steer', when: SendWhen.step);
    expect((steered.sent, steered.queued), (true, false));
    expect(backend.sendRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'agy',
      'transcriptPath': '/records/main.jsonl',
      'text': 'steer',
      'running': 'step',
    });
    expect(h.queue.items, isEmpty);
    feed.add(
      const ChatUpdate(
        queue: ChatQueue(
          sendNow: true,
          items: [
            ChatQueueItem(text: 'sending', when: 'step'),
            ChatQueueItem(text: 'queued from terminal', when: 'turn', withdrawable: true),
          ],
        ),
      ),
    );
    expect(h.queue.items.map((item) => item.withdrawable), [false, true]);
    expect(h.queue.sendNow, isTrue);
    expect((await h.sendNow()).sent, isTrue);
    backend.onWithdraw = (_) async => const ChatWithdrawResult(withdrawn: ['queued from terminal']);
    expect((await h.withdraw()).texts, ['queued from terminal']);
    const queueTarget = {'session': 'ph-test-1', 'agent': 'agy', 'transcriptPath': '/records/main.jsonl'};
    expect(backend.sendNowRequests.single.toJson(), queueTarget);
    expect(backend.withdrawRequests.single.toJson(), queueTarget);
    expect(h.queue.items, hasLength(2));
    feed.add(const ChatUpdate(queue: ChatQueue()));
    expect(h.queue.items, isEmpty);
  });

  test('steer demo has a running Codex chat and exercises both queue actions', () async {
    final store = fakeStore(Scenario.steer);
    final session = store.sessions.sessions.singleWhere((session) => session.id == r'$4');
    expect((session.agent, session.state), (AgentKind.codex, SessionState.running));
    final h = store.chats.open(session.id) as FakeChat;
    addTearDown(h.close);
    expect(h.steer, Steer.ready);
    expect(h.queue.items.map((item) => item.when), ['step', 'turn', 'turn']);
    expect(h.queue.sendNow, isFalse);
    expect((await h.send('another steer', when: SendWhen.step)).queued, isTrue);
    expect(h.sentWhen, [SendWhen.step]);
    final pulled = await h.withdraw();
    expect(pulled.texts, ['做完以后跑一遍 lint', '再更新 CHANGELOG']);
    expect(h.queue.items.map((item) => item.when), ['step', 'step']);
    expect(h.queue.sendNow, isTrue);
    expect((await h.sendNow()).sent, isTrue);
    expect((h.sendNows, h.withdrawals), (1, 1));
    expect(h.queue.items, isEmpty);
  });

  test('recap demos pair their idle sessions with the matching chat fixtures', () {
    final claude = fakeStore(Scenario.claudeRecap);
    final claudeSession = claude.sessions.sessions.single;
    expect((claudeSession.agent, claudeSession.state), (AgentKind.claude, SessionState.idle));
    final claudeChat = claude.chats.open(claudeSession.id);
    addTearDown(claudeChat.close);
    expect(claudeChat.state.rows.last.notice, 'recap');
    expect(claudeChat.suggestion, _suggestion.text);

    final codex = fakeStore(Scenario.codexRecap);
    final codexSession = codex.sessions.sessions.single;
    expect((codexSession.agent, codexSession.state), (AgentKind.codex, SessionState.idle));
    final codexChat = codex.chats.open(codexSession.id);
    addTearDown(codexChat.close);
    expect(codexChat.screenRecap?.next, isNotEmpty);
    expect(codexChat.screenRecapAt, fixedNow.subtract(const Duration(minutes: 2)));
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

  group('a Claude record that moves into a worktree and back', () {
    const main = '/home/u/.claude/projects/-home-u-app/conversation.jsonl';
    const worktree = '/home/u/.claude/projects/-home-u-app--claude-worktrees-fix/conversation.jsonl';
    const other = '/home/u/.claude/projects/-home-u-app/other.jsonl';
    TmuxSnapshot at(String path) => TmuxSnapshot(sessions: [testSession(transcript: path)]);
    const first = ChatUpdate(
      reset: true,
      file: '1:2',
      start: 100,
      end: 300,
      rows: [
        ChatRow(offset: 100, text: 'hello'),
        ChatRow(offset: 200, text: 'hi'),
      ],
    );
    const ended = ChatUpdate(start: 300, end: 300, ended: true);
    List<String?> texts(ChatHandle h) => h.state.rows.map((r) => r.text).toList();

    test('sameChatRecord knows a Claude record by its conversation, wherever it went', () {
      expect(sameChatRecord('claude', main, worktree), isTrue);
      expect(sameChatRecord('claude', main, other), isFalse);
      expect(sameChatRecord('claude', '/records/main.jsonl', '/elsewhere/main.jsonl'), isFalse);
      expect(
        sameChatRecord('codex', '/c/sessions/2026/11/09/rollout-x.jsonl', '/c/sessions/2026/11/10/rollout-x.jsonl'),
        isFalse,
      );
    });

    test('what shows stays, and the subscription where it went replaces it in place', () {
      backend.snapshot.value = at(main);
      final h = chats.open(r'$1');
      final old = backend.feeds.single;
      old.add(first);
      old.add(const ChatUpdate(suggestion: _suggestion));
      expect(h.suggestion, _suggestion.text);
      final key = h.conversationKey, live = h.liveState;
      backend.snapshot.value = at(worktree);
      expect(old.closed, isTrue);
      final next = backend.feeds.last;
      expect(next.path, worktree);
      expect(h.suggestion, isEmpty);
      expect(h.conversationKey, same(key));
      expect(h.liveState, same(live));
      expect(texts(h), ['hello', 'hi']);
      expect((h.opening, h.error), (false, null));
      next.add(
        const ChatUpdate(
          reset: true,
          file: '1:2',
          start: 100,
          end: 400,
          rows: [
            ChatRow(offset: 100, text: 'hello'),
            ChatRow(offset: 200, text: 'hi'),
            ChatRow(offset: 300, text: 'more'),
          ],
        ),
      );
      expect(texts(h), ['hello', 'hi', 'more']);
      expect(h.liveState, same(live));

      // And back as it leaves the worktree.
      backend.snapshot.value = at(main);
      expect(next.closed, isTrue);
      expect(backend.feeds.last.path, main);
      expect(h.conversationKey, same(key));
      expect(texts(h), ['hello', 'hi', 'more']);

      // Another conversation's record is another conversation.
      backend.snapshot.value = at(other);
      expect(h.conversationKey, isNot(same(key)));
      expect(h.state.rows, isEmpty);
    });

    test('an end as the file leaves its path waits for the snapshot that tells where it went', () async {
      final quick = LiveChats(backend: backend, endedGrace: const Duration(milliseconds: 20));
      addTearDown(quick.dispose);
      backend.snapshot.value = at(main);
      final h = quick.open(r'$1');
      final old = backend.feeds.single;
      old.add(first);
      old.add(ended);
      expect(h.error, isNull);
      expect(texts(h), ['hello', 'hi']);
      backend.snapshot.value = at(worktree);
      await Future<void>.delayed(const Duration(milliseconds: 60));
      expect(h.error, isNull);
      expect(texts(h), ['hello', 'hi']);
      expect(backend.feeds.last.path, worktree);
    });

    test('an end no move follows says the record is gone, in a while', () async {
      final quick = LiveChats(backend: backend, endedGrace: const Duration(milliseconds: 20));
      addTearDown(quick.dispose);
      backend.snapshot.value = at(main);
      final h = quick.open(r'$1');
      backend.feeds.single
        ..add(first)
        ..add(ended);
      expect(h.error, isNull);
      await Future<void>.delayed(const Duration(milliseconds: 60));
      expect(h.error, isNotNull);
      expect(texts(h), ['hello', 'hi']);
    });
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

  test('a history page that fails keeps the chat readable and is tried again', () async {
    final h = chats.open(r'$1');
    final f = backend.feeds.single;
    f.add(const ChatUpdate(reset: true, start: 100, end: 200, rows: [ChatRow(offset: 100, text: 'a')]));
    f.onHistory = (_) async => throw const LinkFailure('timeout');
    h.loadOlder();
    await flush();
    expect(h.error, isNull);
    expect(h.olderError, isA<LinkFailure>());
    expect(h.loadingOlder, isFalse);
    expect(h.hasOlder, isTrue);
    expect(h.state.rows.single.text, 'a');

    f.onHistory = (_) async => const ChatHistoryPage(rows: [ChatRow(offset: 0, text: 'old')]);
    h.loadOlder();
    expect(h.olderError, isNull);
    expect(h.loadingOlder, isTrue);
    await flush();
    expect(h.state.rows.map((r) => r.text), ['old', 'a']);

    // A new start forgets it too.
    f.onHistory = (_) async => throw const LinkFailure('timeout');
    f.add(const ChatUpdate(reset: true, start: 300, end: 400, rows: [ChatRow(offset: 300, text: 'b')]));
    h.loadOlder();
    await flush();
    expect(h.olderError, isNotNull);
    f.add(const ChatUpdate(reset: true, start: 300, end: 400, rows: [ChatRow(offset: 300, text: 'b')]));
    expect(h.olderError, isNull);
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

  test('Pi targets the current tmux session and keeps an uncertain send separate from a paste', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'pi')]);
    final h = chats.open(r'$1');
    final before = backend.feeds.single;
    expect(before.session, 'ph-test-1');
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'pi', name: 'ph-renamed')],
    );
    expect(before.closed, isTrue);
    expect(backend.feeds.last.session, 'ph-renamed');
    backend.onSend = (_) async => const ChatSendResult(reason: 'unknown');
    final result = await h.send('hello\nworld');
    expect(result.reason, NotSent.unknown);
    expect(result.pasted, isFalse);
    expect(backend.sendRequests.single.toJson(), {
      'agent': 'pi',
      'session': 'ph-renamed',
      'text': 'hello\nworld',
      'transcriptPath': '/records/main.jsonl',
    });
    expect((await h.interrupt()).sent, isFalse);
    expect(backend.calls, isNot(contains('interrupt')));
  });

  test('OpenCode follows its home, its session, and its home again (ADR-0076, ADR-0080)', () async {
    TmuxSnapshot opencode({String? sessionId, String? state = 'idle', int pid = 4712}) => TmuxSnapshot(
      sessions: [testSession(kind: 'opencode', sessionId: sessionId, transcript: null, state: state, pid: pid)],
    );
    backend.snapshot.value = opencode();
    final h = chats.open(r'$1');
    expect(h.error, isNull);
    expect(backend.feeds, isEmpty);
    expect((await h.send('First message')).sent, isTrue);
    expect(backend.sendRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'opencode',
      'text': 'First message',
      'agentPid': 4712,
    });
    expect((await h.interrupt()).reason, NotSent.idle);
    expect(backend.interruptRequests, isEmpty);

    backend.snapshot.value = opencode(sessionId: 'ses_abc');
    final feed = backend.feeds.single;
    expect((feed.agent, feed.path, feed.agentSessionId, feed.session), ('opencode', '', 'ses_abc', 'ph-test-1'));
    feed.add(
      const ChatUpdate(
        reset: true,
        state: 'running',
        rows: [ChatRow(offset: 0, kind: 'user', text: 'First message')],
      ),
    );
    expect(h.state.state, 'running');
    backend.onSend = (_) async => const ChatSendResult(reason: 'unknown');
    final unknown = await h.send('Next');
    expect(unknown.reason, NotSent.unknown);
    expect(unknown.pasted, isFalse);
    expect(backend.sendRequests.last.toJson(), {
      'session': 'ph-test-1',
      'agent': 'opencode',
      'text': 'Next',
      'agentSessionId': 'ses_abc',
    });
    backend.onSend = (_) async => throw StateError('failed');
    expect((await h.send('Next')).pasted, isFalse);
    expect((await h.interrupt()).sent, isTrue);
    expect(backend.interruptRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'opencode',
      'agentSessionId': 'ses_abc',
    });

    // The plugin did not answer: the Chat stays on its session.
    backend.snapshot.value = opencode(state: null);
    expect(feed.closed, isFalse);
    expect(h.error, isNull);
    // A state without a session is the home screen, told outright.
    backend.snapshot.value = opencode();
    expect(feed.closed, isTrue);
    expect(h.error, isNull);
    expect(h.state.rows, isEmpty);
    backend.onSend = null;
    expect((await h.send('Another start')).sent, isTrue);
    expect(backend.sendRequests.last.agentPid, 4712);
    expect(backend.sendRequests.last.agentSessionId, isNull);
    h.close();
  });

  test('OpenCode reads its live models, offers its default variant, and adopts the terminal\'s choice', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'opencode', sessionId: 'ses_abc', transcript: null)],
    );
    final b = 'b' * 64, c = 'c' * 64;
    var conflict = false;
    final reads = <ChatModelsParams>[];
    backend.onLiveModels = (p) async {
      reads.add(p);
      if (conflict) {
        return ChatModelsResult(
          reason: 'modelConflict',
          binding: c,
          current: const ChatModelSelection('local/smart', name: 'Smart\u202e', effort: 'fast'),
          models: const [],
        );
      }
      return ChatModelsResult(
        binding: b,
        current: const ChatModelSelection('local/smart', name: 'Smart'),
        models: p.currentOnly
            ? const []
            : const [
                ChatModelOption(id: 'local/smart', name: 'Smart', efforts: ['fast']),
                ChatModelOption(id: 'local/deep', name: 'Deep', efforts: []),
              ],
      );
    };
    final h = chats.open(r'$1');
    final catalog = await h.models();
    expect(reads.last.toJson(), {'session': 'ph-test-1', 'agent': 'opencode', 'agentSessionId': 'ses_abc'});
    expect(catalog.binding, b);
    expect(catalog.models.map((m) => m.efforts), [
      ['default', 'fast'],
      ['default'],
    ]);
    expect(h.modelConflict, isNull);
    backend.onModel = (_) async => const ChatModelResult(sent: true, current: ChatModelSelection('local/deep'));
    expect((await h.switchModel(ModelChange.live('local/deep', openCodeDefault, b))).sent.sent, isTrue);
    expect(backend.modelRequests.last.toJson(), {
      'session': 'ph-test-1',
      'agent': 'opencode',
      'agentSessionId': 'ses_abc',
      'model': 'local/deep',
      'binding': b,
    });
    expect(h.state.model?['id'], 'local/deep');
    // A variant the TUI did not take is not a switch.
    backend.onModel = (_) async => const ChatModelResult(sent: true, current: ChatModelSelection('local/smart'));
    expect((await h.switchModel(ModelChange.live('local/smart', 'fast', b))).sent.reason, NotSent.unknown);

    conflict = true;
    expect(await h.models(), same(ModelCatalog.empty));
    final told = h.modelConflict!;
    expect((told.model, told.name, told.effort, told.binding), ('local/smart', 'Smart', 'fast', c));
    backend.onModel = (_) async => const ChatModelResult(reason: 'modelConflict');
    expect((await h.switchModel(ModelChange.live('local/deep', null, c))).sent.reason, NotSent.modelConflict);
    backend.onModel = (_) async {
      conflict = false;
      return const ChatModelResult(sent: true, current: ChatModelSelection('local/smart', effort: 'fast'));
    };
    expect((await h.switchModel(told.adopt)).sent.sent, isTrue);
    expect(backend.modelRequests.last.toJson(), {
      'session': 'ph-test-1',
      'agent': 'opencode',
      'agentSessionId': 'ses_abc',
      'model': 'local/smart',
      'effort': 'fast',
      'binding': c,
    });
    expect(h.modelConflict, isNull);
    h.close();

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'opencode', sessionId: null, transcript: null, pid: 4712)],
    );
    final home = chats.open(r'$1');
    await home.models();
    expect(reads.last.toJson(), {'session': 'ph-test-1', 'agent': 'opencode', 'agentPid': 4712});
    home.close();

    // An older helper tells the disagreement alone: still a disagreement.
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'opencode', sessionId: 'ses_abc', transcript: null)],
    );
    backend.onLiveModels = (_) async => ChatModelsResult(reason: 'modelConflict', models: const []);
    final old = chats.open(r'$1');
    final none = await old.models();
    expect(none.isEmpty && none.conflict, isTrue);
    expect(old.modelConflict, isNull);
    old.close();
  });

  test('A live model read without a name keeps the one told before, in another conversation too', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'opencode', sessionId: 'ses_abc', transcript: null)],
    );
    var named = true;
    backend.onLiveModels = (p) async => ChatModelsResult(
      binding: 'b' * 64,
      current: ChatModelSelection('openai/gpt-6.2-sol', name: named ? 'GPT-6.2 Sol' : null, effort: 'high'),
      models: const [
        ChatModelOption(id: 'openai/gpt-6.2-sol', efforts: ['high']),
      ],
    );
    final first = chats.open(r'$1');
    await first.models();
    expect(first.state.model?['name'], 'GPT-6.2 Sol');
    first.close();
    named = false;
    final again = chats.open(r'$1');
    await again.models();
    expect(again.state.model, {'id': 'openai/gpt-6.2-sol', 'name': 'GPT-6.2 Sol', 'effort': 'high'});
    again.close();
  });

  test('Claude uses the fixed catalog without requesting it', () async {
    final h = chats.open(r'$1');
    expect(await h.models(), same(claudeCatalog));
    expect(backend.feeds.single.modelSessions, isEmpty);
    h.close();
    expect(await h.models(), same(ModelCatalog.empty));
  });

  test('Pi switches the bound live model and accepts its effective level before a transcript row', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'pi')]);
    final binding = 'a' * 64;
    backend.onLiveModels = (request) async {
      expect(request.transcriptPath, '/records/main.jsonl');
      return ChatModelsResult(
        current: const ChatModelSelection('local/plain', effort: 'off'),
        binding: binding,
        models: request.currentOnly
            ? []
            : const [
                ChatModelOption(id: 'local/smart', efforts: ['off', 'high']),
              ],
      );
    };
    final h = chats.open(r'$1');
    final catalog = await h.models();
    expect(catalog.binding, binding);
    expect(h.state.model?['id'], 'local/plain');
    backend.onModel = (change) async {
      expect(change.binding, binding);
      expect(change.effort, isNull);
      return const ChatModelResult(sent: true, current: ChatModelSelection('local/smart', effort: 'high'));
    };
    expect((await h.switchModel(ModelChange.live('local/smart', null, catalog.binding!))).sent.sent, isTrue);
    expect(h.state.model?['effort'], 'high');
    backend.feeds.single.add(const ChatUpdate(reset: true));
    expect(h.state.model?['id'], 'local/smart');
    backend.onModel = (_) async =>
        const ChatModelResult(sent: true, current: ChatModelSelection('local/smart', effort: 'off'));
    expect((await h.switchModel(ModelChange.live('local/smart', 'high', binding))).sent.sent, isFalse);
    h.close();
  });

  testWidgets('agy model polling uses the PID before its first record and the transcript afterward', (tester) async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 4321, transcript: null, sessionId: null)],
    );
    final binding = 'a' * 64;
    backend.onLiveModels = (_) async => ChatModelsResult(
      binding: binding,
      current: const ChatModelSelection('neon', effort: 'high'),
    );
    final h = chats.open(r'$1');
    addTearDown(h.close);
    await tester.pump();
    expect(backend.liveModelRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'agy',
      'agentPid': 4321,
      'currentOnly': true,
    });
    await tester.pump(const Duration(seconds: 2));
    expect(backend.liveModelRequests, hasLength(1));
    await tester.pump(const Duration(seconds: 1));
    expect(backend.liveModelRequests, hasLength(2));
    expect(backend.liveModelRequests.last.currentOnly, isTrue);

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy', pid: 4321)]);
    await tester.pump();
    expect(backend.liveModelRequests.last.toJson(), {
      'session': 'ph-test-1',
      'agent': 'agy',
      'transcriptPath': '/records/main.jsonl',
      'currentOnly': true,
    });
    expect(backend.feeds.single.session, 'ph-test-1');
    expect(h.state.model?['id'], 'neon');
    backend.feeds.single.add(const ChatUpdate(reset: true, model: {'id': 'historical'}));
    expect(h.state.model?['id'], 'neon');

    final conversation = h.conversationKey;
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 4321, name: 'ph-renamed-1')],
    );
    await tester.pump();
    expect(h.conversationKey, same(conversation));
    expect(backend.liveModelRequests.last.session, 'ph-renamed-1');
    expect(backend.feeds.last.session, 'ph-renamed-1');
    h.close();
  });

  testWidgets('agy mode comes from the latest successful read and changes notify listeners', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy')]);
    final binding = 'a' * 64;
    const current = ChatModelSelection('neon', effort: 'high');
    ChatModelsResult ok(String? mode) => ChatModelsResult(binding: binding, current: current, mode: mode);
    final initial = Completer<ChatModelsResult>();
    var next = ok('accept-edits');
    backend.onLiveModels = (p) => backend.liveModelRequests.length == 1 ? initial.future : Future.value(next);
    final h = chats.open(r'$1');
    addTearDown(h.close);
    final modes = <String?>[];
    h.addListener(() => modes.add(h.mode));
    await h.models();
    expect(h.mode, 'accept-edits');
    initial.complete(ok('plan'));
    await tester.pump();
    expect(h.mode, 'accept-edits', reason: 'the older poll was overtaken by the catalog read');

    next = ok('future-mode');
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, 'future-mode');
    next = ok(null);
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, isNull);
    next = ok('plan');
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, 'plan');
    next = ChatModelsResult(binding: binding, current: current, mode: 'accept-edits', reason: 'unknown');
    expect(await h.models(), same(ModelCatalog.empty));
    expect(h.mode, isNull);

    next = ok('plan');
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, 'plan');
    next = ok('invalid mode');
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, isNull);
    next = ok('plan');
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, 'plan');
    backend.onLiveModels = (_) async => throw const LinkFailure('unavailable');
    await tester.pump(const Duration(seconds: 3));
    expect(h.mode, isNull);
    expect(modes, ['accept-edits', 'future-mode', null, 'plan', null, 'plan', null, 'plan', null]);
    h.close();
  });

  test('agy checks bound Orchestrator roles and accepts the default effort for an ordinary switch', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 4321, sessionId: null, transcript: null)],
    );
    final binding = 'a' * 64;
    const neon = ChatModelOption(id: 'neon', name: 'Neon', efforts: ['high', 'medium']);
    const single = ChatModelOption(id: 'single', name: 'Single', efforts: []);
    const orchestrator = ChatModelOption(id: 'orchestrator', name: 'Orchestrator', efforts: []);
    const plain = ChatModelSelection('neon', effort: 'high');
    backend.onLiveModels = (p) async => ChatModelsResult(
      binding: binding,
      current: plain,
      mode: 'plan',
      models: p.currentOnly ? [] : const [neon, single, orchestrator],
      orchestrator: p.currentOnly ? null : const ChatModelRoleOptions(planners: [neon], executors: [single]),
    );
    final h = chats.open(r'$1');
    final catalog = await h.models();
    expect(backend.liveModelRequests.last.toJson(), {'session': 'ph-test-1', 'agent': 'agy', 'agentPid': 4321});
    expect(catalog.models.map((m) => m.efforts), [
      ['high', 'medium'],
      [],
      [],
    ]);
    expect(catalog.roles?.planners.single.id, 'neon');
    expect(catalog.roles?.executors.single.name, 'Single');
    expect(catalog.binding, binding);

    final choice = ModelChange.orchestrator(const ModelRole('neon', 'medium'), const ModelRole('single'), binding);
    final missingEffort = ModelChange.orchestrator(const ModelRole('neon'), const ModelRole('single'), binding);
    expect((await h.switchModel(missingEffort)).sent.reason, NotSent.other);
    expect((await h.switchModel(ModelChange.live('orchestrator', 'high', binding))).sent.reason, NotSent.other);
    expect(backend.modelRequests, isEmpty);

    ChatModelSelection selection({String plannerEffort = 'medium', String executor = 'single'}) => ChatModelSelection(
      'orchestrator',
      name: 'Orchestrator',
      planner: ChatModelRole(id: 'neon', effort: plannerEffort),
      executor: ChatModelRole(id: executor, effort: 'low'),
    );
    var reported = selection(executor: 'other');
    backend.onModel = (_) async => ChatModelResult(sent: true, current: reported);
    expect((await h.switchModel(choice)).sent.reason, NotSent.unknown);
    expect(h.state.model?['id'], 'neon');
    expect(backend.modelRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'agy',
      'agentPid': 4321,
      'binding': binding,
      'model': 'orchestrator',
      'planner': {'id': 'neon', 'effort': 'medium'},
      'executor': {'id': 'single'},
    });
    await h.models();
    reported = selection(plannerEffort: 'high');
    expect((await h.switchModel(choice)).sent.reason, NotSent.unknown);
    await h.models();
    reported = selection();
    expect((await h.switchModel(choice)).sent.sent, isTrue);
    expect(h.state.model, reported.toJson());
    expect(h.mode, 'plan');

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy', pid: 4321)]);
    await h.models();
    reported = const ChatModelSelection('neon', effort: 'medium');
    expect((await h.switchModel(ModelChange.live('neon', null, binding))).sent.sent, isTrue);
    expect(backend.modelRequests.last.toJson(), {
      'session': 'ph-test-1',
      'agent': 'agy',
      'transcriptPath': '/records/main.jsonl',
      'binding': binding,
      'model': 'neon',
    });
    expect(h.state.model?['effort'], 'medium');
    await h.models();
    reported = const ChatModelSelection('single');
    expect((await h.switchModel(ModelChange.live('single', null, binding))).sent.sent, isTrue);
    expect(h.state.model, {'id': 'single'});
  });

  test('Codex reads this session catalog, cleans names and keeps levels/defaults', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    feed.onModels = (_) async => const ChatModelsResult(
      models: [
        ChatModelOption(
          id: 'gpt-6.1-sol',
          name: '  Sol\n\u202e Safe  ',
          efforts: ['high', 'ultra'],
          defaultEffort: 'high',
        ),
        ChatModelOption(id: 'gpt-6-luna', name: '\u0000  ', efforts: ['low']),
        ChatModelOption(id: 'unnamed', efforts: ['medium']),
      ],
    );
    final result = await h.models();
    expect(feed.modelSessions, ['ph-test-1']);
    expect(result.models.map((m) => m.id), ['gpt-6.1-sol', 'gpt-6-luna', 'unnamed']);
    expect(result.models.map((m) => m.name), ['Sol Safe', 'gpt-6-luna', 'unnamed']);
    expect(result.models.first.efforts, ['high', 'ultra']);
    expect(result.models.first.defaultEffort, 'high');
    expect(result.models.last.defaultEffort, null);
    for (final error in [const LinkFailure('offline'), const RpcError(4001, 'unsupported'), StateError('failed')]) {
      feed.onModels = (_) async => throw error;
      expect(await h.models(), same(ModelCatalog.empty));
    }
    feed.onModels = (_) async => const ChatModelsResult();
    expect(await h.models(), same(ModelCatalog.empty));
  });

  test(
    'Codex before a record reads once on entry, refreshes the model with the catalog, then follows the feed',
    () async {
      backend.snapshot.value = _codexBeforeRecord();
      backend.onLiveModels = (p) async => p.currentOnly
          ? const ChatModelsResult(
              current: ChatModelSelection('gpt-6.1-sol', name: 'Sol', effort: 'high'),
            )
          : const ChatModelsResult(
              current: ChatModelSelection('gpt-6.2-sol', name: 'Sol 6.2', effort: 'medium'),
              models: [
                ChatModelOption(
                  id: 'gpt-6.2-sol',
                  name: ' Sol 6.2 ',
                  efforts: ['medium', 'xhigh'],
                  defaultEffort: 'xhigh',
                ),
              ],
            );
      final h = chats.open(r'$1');
      await flush();
      expect(backend.liveModelRequests.single.toJson(), {
        'session': 'ph-test-1',
        'agent': 'codex',
        'currentOnly': true,
      });
      expect(h.state.model, {'id': 'gpt-6.1-sol', 'name': 'Sol', 'effort': 'high'});
      backend.snapshot.value = _codexBeforeRecord();
      expect(backend.liveModelRequests, hasLength(1));
      expect(backend.feeds, isEmpty);

      final catalog = await h.models();
      expect(backend.liveModelRequests.last.toJson(), {'session': 'ph-test-1', 'agent': 'codex'});
      expect(catalog.binding, isNull);
      final option = catalog.models.single;
      expect((option.id, option.name, option.defaultEffort), ('gpt-6.2-sol', 'Sol 6.2', 'xhigh'));
      expect(option.efforts, ['medium', 'xhigh']);
      expect(h.state.model, {'id': 'gpt-6.2-sol', 'name': 'Sol 6.2', 'effort': 'medium'});

      backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
      expect(h.state.model, isNull);
      const recorded = {'id': 'gpt-6.1-sol', 'effort': 'low'};
      backend.feeds.single.add(const ChatUpdate(reset: true, model: recorded));
      expect(h.state.model, recorded);
      expect(backend.liveModelRequests, hasLength(2));
    },
  );

  test('Codex starts a new model read on process change and silently drops obsolete or failed reads', () async {
    backend.snapshot.value = _codexBeforeRecord();
    final pending = Completer<ChatModelsResult>();
    backend.onLiveModels = (_) => pending.future;
    final h = chats.open(r'$1');
    backend.onLiveModels = (_) async => throw const LinkFailure('offline');
    backend.snapshot.value = _codexBeforeRecord(pid: 11);
    expect(backend.liveModelRequests.map((p) => p.toJson()), [
      {'session': 'ph-test-1', 'agent': 'codex', 'currentOnly': true},
      {'session': 'ph-test-1', 'agent': 'codex', 'currentOnly': true},
    ]);
    pending.complete(const ChatModelsResult(current: ChatModelSelection('old', effort: 'high')));
    await flush();
    expect(h.state.model, isNull);
    expect(h.error, isNull);
  });

  test('Codex before a record applies switch replies immediately and checks both id and effort', () async {
    backend.snapshot.value = _codexBeforeRecord();
    backend.onLiveModels = (_) async => const ChatModelsResult(
      models: [
        ChatModelOption(id: 'gpt-6.2-sol', efforts: ['high', 'xhigh']),
      ],
    );
    final h = chats.open(r'$1');
    // The picker reads its catalog before a choice goes.
    await h.models();
    const target = ChatModelSelection('gpt-6.2-sol', name: 'GPT-6.2-Sol', effort: 'xhigh');
    for (final (current, accepted) in <(ChatModelSelection?, bool)>[
      (target, true),
      (const ChatModelSelection('gpt-6.2-sol', effort: 'high'), false),
      (const ChatModelSelection('gpt-6.1-sol', effort: 'xhigh'), false),
      (null, true),
      // Not a Codex selection: as none.
      (const ChatModelSelection('local/smart', effort: 'fast'), true),
    ]) {
      backend.onModel = (_) async =>
          ChatModelResult(sent: true, command: '/model gpt-6.2-sol --reasoning=xhigh', current: current);
      final result = await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'xhigh'));
      expect(backend.modelRequests.last.toJson(), {
        'session': 'ph-test-1',
        'agent': 'codex',
        'model': 'gpt-6.2-sol',
        'effort': 'xhigh',
      });
      expect(result.sent.reason, accepted ? isNull : NotSent.other);
      expect(result.command, isNull);
      final shown = current == null || current.id == 'local/smart' ? target : current;
      expect((h.state.model?['id'], h.state.model?['effort']), (shown.id, shown.effort));
      expect(h.state.rows, isEmpty);
    }
  });

  test('Codex before a record does not switch another process by the catalog of the one before', () async {
    backend.snapshot.value = _codexBeforeRecord();
    backend.onLiveModels = (_) async => const ChatModelsResult(
      models: [
        ChatModelOption(id: 'gpt-6.2-sol', efforts: ['xhigh']),
      ],
    );
    final h = chats.open(r'$1');
    await h.models();
    // Not of the catalog.
    expect((await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'high'))).sent.reason, NotSent.changed);
    // Another Codex in the pane while the picker is open.
    backend.snapshot.value = _codexBeforeRecord(pid: 11);
    await flush();
    final result = await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'xhigh'));
    expect(result.sent.reason, NotSent.changed);
    expect(backend.modelRequests, isEmpty);
    // Its own catalog read, it goes.
    await h.models();
    backend.onModel = (_) async => const ChatModelResult(sent: true, command: '/model gpt-6.2-sol --reasoning=xhigh');
    expect((await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'xhigh'))).sent.sent, true);
    expect(backend.modelRequests, hasLength(1));
    // Another Codex with a record of its own already: the choice was not for it.
    await h.models();
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex', pid: 12)]);
    await flush();
    expect((await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'xhigh'))).sent.reason, NotSent.changed);
    expect(backend.modelRequests, hasLength(1));
  });

  test('Codex before a record takes no model from a reply with a binding', () async {
    backend.snapshot.value = _codexBeforeRecord();
    backend.onLiveModels = (_) async => ChatModelsResult(
      binding: 'a' * 64,
      current: const ChatModelSelection('local/smart', effort: 'fast'),
    );
    final h = chats.open(r'$1');
    await flush();
    await h.models();
    expect(h.state.model, isNull);
  });

  test(
    'Codex keeps its current-only read if the picker cannot read the screen and ignores reads overtaken by a switch',
    () async {
      backend.snapshot.value = _codexBeforeRecord();
      final initial = Completer<ChatModelsResult>(), lateCatalog = Completer<ChatModelsResult>();
      backend.onLiveModels = (p) async => p.currentOnly
          ? initial.future
          : const ChatModelsResult(
              models: [
                ChatModelOption(id: 'gpt-6.2-sol', efforts: ['xhigh']),
              ],
            );
      final h = chats.open(r'$1');
      expect((await h.models()).models.single.id, 'gpt-6.2-sol');
      const old = ChatModelSelection('gpt-6.1-sol', effort: 'high');
      initial.complete(const ChatModelsResult(current: old));
      await flush();
      expect(h.state.model, old.toJson());

      backend.onLiveModels = (_) => lateCatalog.future;
      final reading = h.models();
      expect((await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'xhigh'))).sent.sent, true);
      lateCatalog.complete(const ChatModelsResult(current: old));
      await reading;
      expect(h.state.model, {'id': 'gpt-6.2-sol', 'effort': 'xhigh'});
    },
  );

  test('Codex with a resumed record reads its feed model and switches with the existing command behavior', () async {
    backend.snapshot.value = _codexBeforeRecord();
    chats = LiveChats(backend: backend, resumedCodexPath: (_) => '/saved/rollout.jsonl');
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    expect(feed.path, '/saved/rollout.jsonl');
    const recorded = {'id': 'gpt-6.1-sol', 'effort': 'high'};
    feed.add(const ChatUpdate(reset: true, model: recorded));
    feed.onModels = (_) async => const ChatModelsResult(
      models: [
        ChatModelOption(id: 'gpt-6.2-sol', efforts: ['xhigh']),
      ],
    );
    expect((await h.models()).models.single.id, 'gpt-6.2-sol');
    expect(feed.modelSessions, ['ph-test-1']);
    expect(backend.liveModelRequests, isEmpty);
    backend.onModel = (_) async => const ChatModelResult(
      sent: true,
      command: '/model gpt-6.2-sol --reasoning=xhigh',
      current: ChatModelSelection('gpt-6.2-sol', effort: 'xhigh'),
    );
    final result = await h.switchModel(const ModelChange.codex('gpt-6.2-sol', 'xhigh'));
    expect(result.sent.sent, true);
    expect(result.command, '/model gpt-6.2-sol --reasoning=xhigh');
    expect(backend.modelRequests.single.transcriptPath, isNull);
    expect(h.state.model, recorded);
  });

  test('catalog result from an obsolete transcript is discarded', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
    final h = chats.open(r'$1');
    final pending = Completer<ChatModelsResult>();
    backend.feeds.single.onModels = (_) => pending.future;
    final result = h.models();
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    pending.complete(
      const ChatModelsResult(
        models: [
          ChatModelOption(id: 'old', efforts: ['high']),
        ],
      ),
    );
    expect(await result, same(ModelCatalog.empty));
  });

  test('no agent and unsupported agents have no model catalog', () async {
    for (final session in [testSession(agent: false), testSession(kind: 'pi')]) {
      backend.snapshot.value = TmuxSnapshot(sessions: [session]);
      final h = chats.open(r'$1');
      expect(await h.models(), same(ModelCatalog.empty));
      h.close();
    }
    expect(backend.feeds.every((f) => f.modelSessions.isEmpty), true);
  });

  test('model switches forward structured changes with session name and transcript', () async {
    final h = chats.open(r'$1');
    backend.onModel = (_) async => const ChatModelResult(sent: true, command: '/model opus');
    final result = await h.switchModel(const ModelChange.model('opus'));
    expect(result.sent.sent, true);
    expect(result.command, '/model opus');
    expect(backend.modelRequests.single.toJson(), {
      'session': 'ph-test-1',
      'agent': 'claude',
      'transcriptPath': '/records/main.jsonl',
      'model': 'opus',
    });
    await h.switchModel(const ModelChange.effort('auto'));
    expect(backend.modelRequests.last.effort, 'auto');
    await h.switchModel(const ModelChange.ultracode(false));
    expect(backend.modelRequests.last.toJson()['ultracode'], false);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
    await h.switchModel(const ModelChange.codex('gpt-6.1-sol', 'ultra'));
    expect(backend.modelRequests.last.toJson(), {
      'session': 'ph-test-1',
      'agent': 'codex',
      'transcriptPath': '/records/main.jsonl',
      'model': 'gpt-6.1-sol',
      'effort': 'ultra',
    });
  });

  test('model switches map reasons, pasted uncertainty and disconnection', () async {
    final h = chats.open(r'$1');
    for (final reason in ['running', 'waiting', 'conversation', 'futureReason']) {
      backend.onModel = (_) async => ChatModelResult(reason: reason, pasted: true);
      final result = await h.switchModel(const ModelChange.effort('max'));
      expect(result.sent.reason, NotSent.of(reason));
      expect(result.sent.pasted, true);
      expect(result.command, null);
    }
    backend.onModel = (_) async => const ChatModelResult(sent: true, reason: 'waiting', command: 'bad');
    final contradictory = await h.switchModel(const ModelChange.effort('max'));
    expect(contradictory.sent.reason, NotSent.waiting);
    expect(contradictory.command, null);
    backend.onModel = (_) async => throw const LinkFailure('offline');
    final offline = await h.switchModel(const ModelChange.effort('max'));
    expect(offline.sent.reason, NotSent.offline);
    expect(offline.sent.pasted, false);
    backend.onModel = (_) async => throw const RpcError(-32603, 'internal_error');
    final unknown = await h.switchModel(const ModelChange.effort('max'));
    expect(unknown.sent.reason, NotSent.other);
    expect(unknown.sent.pasted, true);
    h.close();
    final requests = backend.modelRequests.length;
    expect((await h.switchModel(const ModelChange.effort('max'))).sent.reason, NotSent.noAgent);
    expect(backend.modelRequests.length, requests);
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
    expect(await one.models(), same(ModelCatalog.empty));
    expect((await one.switchModel(const ModelChange.model('opus'))).sent.sent, false);
    expect(backend.modelRequests, isEmpty);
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
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'claude', transcript: null)]);
    expect(h.error, isNotNull);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    backend.feeds.single.controller.addError(const RpcError(-1, 'failed'));
    expect(h.error, isA<RpcError>());
  });

  test('agy starts without a record, sends without a path, then follows its first record', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy', sessionId: null, transcript: null)]);
    final h = chats.open(r'$1');
    expect(h.error, isNull);
    expect(h.state.rows, isEmpty);
    expect(h.hasOlder, isFalse);
    expect(backend.calls.where((c) => c.startsWith('open:')), isEmpty);
    expect((await h.send('First message')).sent, isTrue);
    expect(backend.sendRequests.single.agent, 'agy');
    expect(backend.sendRequests.single.transcriptPath, isNull);
    expect(backend.sendRequests.single.toJson(), isNot(contains('transcriptPath')));

    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy')]);
    expect(backend.calls.where((c) => c.startsWith('open:')), ['open:/records/main.jsonl']);
    final feed = backend.feeds.single;
    feed.add(
      const ChatUpdate(
        reset: true,
        rows: [ChatRow(offset: 0, kind: 'user', text: 'First message')],
      ),
    );
    expect(h.state.rows.single.text, 'First message');
    final state = h.state;
    var notifications = 0;
    h.addListener(() => notifications++);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', sessionId: null, transcript: null, state: null)],
    );
    expect(h.state, same(state));
    expect(feed.closed, isFalse);
    expect(backend.feeds, hasLength(1));
    expect(h.error, isNull);
    expect(notifications, 0);
    expect((await h.send('Next message')).sent, isTrue);
    expect(backend.sendRequests.last.transcriptPath, '/records/main.jsonl');

    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 11, sessionId: null, transcript: null)],
    );
    expect(feed.closed, isTrue);
    expect(h.state.rows, isEmpty);
    expect(h.error, isNull);
    expect(notifications, 1);
    expect((await h.send('New process')).sent, isTrue);
    expect(backend.sendRequests.last.transcriptPath, isNull);
    expect(backend.feeds, hasLength(1));
  });

  test('agy before-record snapshots do not reset or notify, but eligibility changes do', () {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', sessionId: '', transcript: '')],
    );
    final h = chats.open(r'$1');
    final state = h.state;
    var notifications = 0;
    h.addListener(() => notifications++);
    for (final status in ['idle', 'running', 'waiting']) {
      backend.snapshot.value = TmuxSnapshot(
        sessions: [testSession(kind: 'agy', sessionId: null, transcript: null, state: status)],
      );
    }
    expect(h.state, same(state));
    expect(h.error, isNull);
    expect(backend.feeds, isEmpty);
    expect(notifications, 0);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 11, sessionId: null, transcript: null, state: null)],
    );
    expect(h.error, isA<StateError>());
    expect(notifications, 1);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 11, sessionId: null, transcript: null)],
    );
    expect(h.error, isNull);
    expect(notifications, 2);
  });

  test('agy before-record chat survives an unknown screen in the same process without notifying', () {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'agy', pid: 10, sessionId: null, transcript: null, state: 'idle')],
    );
    final h = chats.open(r'$1');
    final state = h.state;
    var notifications = 0;
    h.addListener(() => notifications++);
    for (final status in <String?>[null, 'idle']) {
      backend.snapshot.value = TmuxSnapshot(
        sessions: [testSession(kind: 'agy', pid: 10, sessionId: null, transcript: null, state: status)],
      );
      expect(h.error, isNull);
      expect(h.state, same(state));
      expect(notifications, 0);
      expect(backend.feeds, isEmpty);
    }
  });

  test('Codex before its first hook sends without a path then follows its record', () async {
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'codex', state: null, sessionId: null, transcript: null)],
    );
    final h = chats.open(r'$1');
    expect(h.error, isNull);
    expect(h.state.rows, isEmpty);
    expect(backend.feeds, isEmpty);
    expect((await h.send('First')).sent, true);
    expect(backend.sendRequests.single.toJson(), isNot(contains('transcriptPath')));
    final state = h.state;
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'codex', state: null, sessionId: '', transcript: '')],
    );
    expect(h.state, same(state));
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'codex')]);
    expect(backend.feeds.single.path, '/records/main.jsonl');
    backend.feeds.single.add(const ChatUpdate(reset: true, rows: [ChatRow(offset: 0, text: 'First')]));
    expect(h.state.rows.single.text, 'First');
    await h.send('Next');
    expect(backend.sendRequests.last.transcriptPath, '/records/main.jsonl');
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(kind: 'codex', pid: 11, state: null, sessionId: null, transcript: null)],
    );
    expect(h.error, isNull);
    expect(h.state.rows, isEmpty);
    expect(backend.feeds.single.closed, true);
    await h.send('New process');
    expect(backend.sendRequests.last.transcriptPath, isNull);
  });

  test('missing paths still fail for other agents and agy with a conversation or unknown state', () {
    for (final session in [
      for (final kind in ['claude', 'pi']) testSession(kind: kind, sessionId: null, transcript: null),
      testSession(kind: 'codex', transcript: null),
      testSession(kind: 'agy', transcript: null),
      testSession(kind: 'agy', sessionId: null, transcript: null, state: null),
    ]) {
      backend.snapshot.value = TmuxSnapshot(sessions: [session]);
      final h = chats.open(r'$1');
      expect(h.error, isA<StateError>());
      expect(h.error.toString(), contains('No transcript path'));
      h.close();
    }
    expect(backend.feeds, isEmpty);
  });

  test('agy keeps its path before the first feed update but never across agent kinds', () {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy')]);
    final h = chats.open(r'$1');
    final feed = backend.feeds.single;
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'agy', sessionId: null, transcript: null)]);
    expect(backend.feeds, hasLength(1));
    expect(feed.closed, isFalse);
    expect(h.error, isNull);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(kind: 'claude', sessionId: null, transcript: null)]);
    expect(feed.closed, isTrue);
    expect(h.error, isA<StateError>());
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
  testWidgets('fake Claude switches return commands, then update transcript and model after 800ms', (tester) async {
    final h = FakeChats(epoch).open(r'$2') as FakeChat;
    addTearDown(h.close);
    final before = h.state.rows.length;
    var changes = 0;
    h.addListener(() => changes++);
    expect(await h.models(), same(claudeCatalog));
    for (final entry in {
      'opus': ('claude-opus-5-5', 'Opus 5.5'),
      'fable': ('claude-fable-5-2', 'Fable 5.2'),
      'sonnet': ('claude-sonnet-5-5', 'Sonnet 5.5'),
      'haiku': ('claude-haiku-5-5', 'Haiku 5.5'),
      'default': ('claude-opus-5-5', 'Opus 5.5'),
    }.entries) {
      final result = await h.switchModel(ModelChange.model(entry.key));
      expect(result.sent.sent, true);
      expect(result.command, '/model ${entry.key}');
      final prior = h.state.model;
      await tester.pump(const Duration(milliseconds: 799));
      expect(h.state.model, same(prior));
      await tester.pump(const Duration(milliseconds: 1));
      expect(h.state.model?['id'], entry.value.$1);
      expect(h.state.model?['name'], entry.value.$2);
      expect(h.state.model?['effort'], 'high');
      expect(h.state.rows.last.kind, 'user');
      expect(h.state.rows.last.text, result.command);
    }
    for (final effort in ['auto', ...claudeCatalog.efforts]) {
      final result = await h.switchModel(ModelChange.effort(effort));
      expect(result.command, '/effort $effort');
      await tester.pump(const Duration(milliseconds: 800));
      expect(h.state.model?['effort'], effort);
      expect(h.state.rows.last.text, result.command);
    }
    for (final on in [true, false]) {
      final result = await h.switchModel(ModelChange.ultracode(on));
      expect(result.command, '/effort ultracode ${on ? 'on' : 'off'}');
      await tester.pump(const Duration(milliseconds: 800));
      expect(h.state.model?['ultracode'], on);
      expect(h.state.rows.last.text, result.command);
    }
    expect(h.state.rows.length, before + 13);
    expect(changes, 13);
    expect(h.state.rows.map((r) => r.offset).toSet().length, h.state.rows.length);
    await h.switchModel(const ModelChange.effort('low'));
    final previous = h.state.model;
    h.close();
    await tester.pump(const Duration(seconds: 1));
    expect(h.state.model, same(previous));
    expect(changes, 13);
    expect(await h.models(), same(ModelCatalog.empty));
    expect((await h.switchModel(const ModelChange.effort('low'))).sent.sent, false);
  });

  testWidgets('fake Codex catalog and switches update model without adding a user row', (tester) async {
    final source = FakeChats(epoch);
    for (final id in [r'$4', r'$7']) {
      final h = source.open(id) as FakeChat;
      addTearDown(h.close);
      final catalog = await h.models();
      expect(catalog.models.map((m) => m.id), ['gpt-6.1-sol', 'gpt-6.1-terra', 'gpt-6-astra', 'gpt-6-luna']);
      expect(catalog.models.map((m) => m.name), ['GPT-6.1-Sol', 'GPT-6.1-Terra', 'GPT-6-Astra', 'GPT-6-Luna']);
      expect(catalog.models.map((m) => m.defaultEffort), ['high', 'medium', 'high', 'low']);
      expect(catalog.models.map((m) => m.efforts), [
        ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'],
        ['low', 'medium', 'high', 'xhigh'],
        ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'],
        ['minimal', 'low', 'medium', 'high'],
      ]);
      final rows = h.state.rows.toList();
      final result = await h.switchModel(const ModelChange.codex('gpt-6.1-sol', 'ultra'));
      expect(result.sent.sent, true);
      expect(result.command, '/model gpt-6.1-sol --reasoning=ultra');
      expect(h.state.model?['id'], 'gpt-6-astra');
      await tester.pump(const Duration(milliseconds: 800));
      expect(h.state.model?['id'], 'gpt-6.1-sol');
      expect(h.state.model?['effort'], 'ultra');
      expect(h.state.rows, rows);
    }
    final parent = source.open(r'$2');
    addTearDown(parent.close);
    final subagent = parent.openAgent('a1f0c2')!;
    addTearDown(subagent.close);
    expect(await subagent.models(), same(ModelCatalog.empty));
    expect((await subagent.switchModel(const ModelChange.effort('high'))).sent.reason, NotSent.other);
  });
}
