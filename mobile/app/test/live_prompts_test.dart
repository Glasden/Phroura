import 'dart:async';
import 'dart:ui';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/live_chats.dart';
import 'package:phroura/service/live_prompts.dart';
import 'package:phroura/service/live_sessions.dart';
import 'package:phroura/state/prompt.dart';
import 'package:phroura/state/sessions.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

ChatPromptResult prompt(String token, {String waiting = 'question', bool plan = false}) => ChatPromptResult(
  open: true,
  agent: PaneAgent(kind: 'claude', state: 'waiting', waiting: waiting),
  screen: ChatScreen(
    token: token,
    form: const ChatForm(
      question: 'Continue?',
      options: [
        ChatFormOption(label: 'Yes', keys: ['1']),
      ],
    ),
    lines: [
      if (plan) ...[
        const [ChatSpan(text: '▔▔▔▔▔▔▔▔')],
        const [ChatSpan(text: 'Ready to code?')],
        const [ChatSpan(text: '╌╌╌')],
        const [ChatSpan(text: 'Build the feature')],
      ],
      const [ChatSpan(text: 'Continue?')],
      const [ChatSpan(text: '1. Yes')],
    ],
  ),
);

void main() {
  late FakeBackend backend;
  late LivePrompts prompts;
  setUp(() {
    backend = FakeBackend()..snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    backend.onPrompt = (_) async => prompt('one');
    prompts = LivePrompts(backend: backend);
  });
  tearDown(() {
    prompts.dispose();
    backend.dispose();
  });

  test('only waiting reads, once on entry; retains prior screen on failure, clears on leaving', () async {
    await flush();
    expect(backend.promptRequests, isEmpty);
    expect(prompts.current(r'$1'), isNull);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await flush();
    expect(backend.promptRequests.single.content, isTrue);
    expect(backend.promptRequests.single.session, 'ph-test-1');
    expect(prompts.current(r'$1')!.token, 'one');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await flush();
    expect(backend.promptRequests.length, 1);
    backend.onPrompt = (_) async => throw const RpcError(-1, 'failed');
    final watch = prompts.watch(r'$1');
    await flush();
    expect(watch.value!.token, 'one');
    backend.onPrompt = (_) async => throw const LinkFailure('offline');
    await watch.reread();
    expect(watch.value!.token, 'one');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'running')]);
    expect(prompts.current(r'$1'), isNull);
    expect(watch.value, isNull);
    final requests = backend.promptRequests.length;
    await watch.reread();
    expect(backend.promptRequests.length, requests);
    watch.close();
  });

  testWidgets('watch polls each second; reread waits for token change; close stops', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await tester.pump();
    final watch = prompts.watch(r'$1');
    await tester.pump();
    final count = backend.promptRequests.length;
    await tester.pump(const Duration(seconds: 1));
    expect(backend.promptRequests.length, count + 1);
    var reads = 0;
    backend.onPrompt = (_) async => prompt(++reads < 3 ? 'one' : 'two');
    var done = false;
    final future = watch.reread(after: 'one').then((v) {
      done = true;
      return v;
    });
    await tester.pump();
    expect(done, isFalse);
    await tester.pump(const Duration(milliseconds: 100));
    expect(done, isFalse);
    await tester.pump(const Duration(milliseconds: 100));
    expect((await future)!.token, 'two');
    watch.close();
    final stopped = backend.promptRequests.length;
    await tester.pump(const Duration(seconds: 3));
    expect(backend.promptRequests.length, stopped);
    prompts.dispose();
  });

  testWidgets('reread times out around 1.5 seconds if screen never changes', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await tester.pump();
    final watch = prompts.watch(r'$1');
    await tester.pump();
    var done = false;
    final future = watch.reread(after: 'one').then((v) {
      done = true;
      return v;
    });
    await tester.pump();
    for (var i = 0; i < 14; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
    expect(done, isFalse);
    await tester.pump(const Duration(milliseconds: 100));
    expect((await future)!.token, 'one');
    watch.close();
    prompts.dispose();
  });

  test('last unresolved ExitPlanMode plan uses short-lived reset and closes subscription', () async {
    backend.onPrompt = (_) async => prompt('plan', waiting: 'permission', plan: true);
    backend.onOpen = (feed) => feed.add(
      const ChatUpdate(
        reset: true,
        rows: [
          ChatRow(offset: 1, kind: 'toolUse', tool: 'ExitPlanMode', toolId: 'resolved', text: 'Obsolete'),
          ChatRow(offset: 2, kind: 'toolResult', toolId: 'resolved'),
          ChatRow(
            offset: 3,
            kind: 'toolUse',
            tool: 'ExitPlanMode',
            toolId: 'current',
            text: '# Build the feature\n\nAll steps.',
          ),
        ],
      ),
    );
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(state: 'waiting', waiting: 'permission')],
    );
    await flush();
    expect(prompts.current(r'$1')!.plan, '# Build the feature\n\nAll steps.');
    expect(backend.feeds.single.closed, isTrue);
    expect(backend.feeds.single.maxRows, lessThan(200));
    final watch = prompts.watch(r'$1');
    await flush();
    expect(backend.feeds.length, 1);
    watch.close();
  });

  test('uses open LiveChats state for plan without a second subscription', () async {
    prompts.dispose();
    final chats = LiveChats(backend: backend);
    final handle = chats.open(r'$1');
    backend.feeds.single.add(
      const ChatUpdate(
        reset: true,
        rows: [ChatRow(kind: 'toolUse', tool: 'ExitPlanMode', toolId: 'current', text: '# Build the feature')],
      ),
    );
    prompts = LivePrompts(backend: backend, chats: chats);
    backend.onPrompt = (_) async => prompt('plan', waiting: 'permission', plan: true);
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(state: 'waiting', waiting: 'permission')],
    );
    await flush();
    expect(prompts.current(r'$1')!.plan, '# Build the feature');
    expect(backend.feeds.length, 1);
    handle.close();
    chats.dispose();
  });

  test('continuous waiting with a new screen reads the new unresolved plan', () async {
    var plan = '# Build the feature\nFirst version';
    var token = 'first';
    backend.onPrompt = (_) async => prompt(token, waiting: 'permission', plan: true);
    backend.onOpen = (feed) => feed.add(
      ChatUpdate(
        reset: true,
        rows: [ChatRow(kind: 'toolUse', tool: 'ExitPlanMode', toolId: token, text: plan)],
      ),
    );
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(state: 'waiting', waiting: 'permission')],
    );
    final watch = prompts.watch(r'$1');
    await watch.reread();
    expect(watch.value!.plan, plan);
    plan = '# Build the feature\nSecond version';
    token = 'second';
    await watch.reread();
    expect(watch.value!.plan, plan);
    expect(backend.feeds.length, 2);
    expect(backend.feeds.every((f) => f.closed), isTrue);
    watch.close();
  });

  test('leaving and reentering the same wait rejects the previous entry read', () async {
    final pending = Completer<ChatPromptResult>();
    backend.onPrompt = (_) => pending.future;
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    backend.onPrompt = (_) async => prompt('new-entry');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await flush();
    pending.complete(prompt('previous-entry'));
    await flush();
    expect(prompts.current(r'$1')!.token, 'new-entry');
  });

  testWidgets('reread after a key bounds slow reads to 1.5 seconds', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await tester.pump();
    final watch = prompts.watch(r'$1');
    await tester.pump();
    final pending = Completer<ChatPromptResult>();
    backend.onPrompt = (_) => pending.future;
    final result = watch.reread(after: 'one');
    await tester.pump(const Duration(milliseconds: 1500));
    expect((await result)!.token, 'one');
    pending.complete(prompt('two'));
    await tester.pump();
    watch.close();
    prompts.dispose();
  });

  test('old read cannot replace new record or reappear after waiting ended', () async {
    final pending = Completer<ChatPromptResult>();
    backend.onPrompt = (_) => pending.future;
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    backend.onPrompt = (_) async => prompt('new');
    backend.snapshot.value = TmuxSnapshot(
      sessions: [testSession(state: 'waiting', transcript: '/records/new.jsonl')],
    );
    await flush();
    expect(prompts.current(r'$1')!.token, 'new');
    pending.complete(prompt('old'));
    await flush();
    expect(prompts.current(r'$1')!.token, 'new');
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession()]);
    expect(prompts.current(r'$1'), isNull);
  });

  group('fill', () {
    const text = '用 Redis 吧，\n先只存会话';
    Future<Sent> fill() => prompts.fill(r'$1', token: 'one', text: text);

    setUp(() {
      backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    });

    test('sends the session name, agent, screen token and text', () async {
      final result = await fill();
      expect(result.sent, isTrue);
      expect(result.pasted, isFalse);
      expect(backend.calls.where((c) => c == 'fill' || c == 'keys' || c == 'send'), ['fill']);
      expect(backend.fillRequests.single.toJson(), {
        'session': 'ph-test-1',
        'agent': 'claude',
        'token': 'one',
        'text': text,
      });
    });

    for (final reason in [NotSent.changed, NotSent.draft, NotSent.focus, NotSent.unconfirmed]) {
      test('preserves ${reason.name} and pasted', () async {
        final pasted = reason == NotSent.unconfirmed;
        backend.onFill = (_) async => ChatSendResult(reason: reason.name, pasted: pasted);
        final result = await fill();
        expect(result.sent, isFalse);
        expect(result.reason, reason);
        expect(result.pasted, pasted);
      });
    }

    test('maps method_not_found (an older helper) to noInput for the panel fallback', () async {
      backend.onFill = (_) async => throw const RpcError(-32601, 'method_not_found');
      final result = await fill();
      expect(result.reason, NotSent.noInput);
      expect(result.pasted, isFalse);
      expect(backend.calls.where((c) => c == 'fill' || c == 'keys' || c == 'send'), ['fill']);
    });

    test('a request with no reply in time may have pasted', () async {
      backend.onFill = (_) async => throw const LinkFailure('request timed out');
      final result = await fill();
      expect(result.reason, NotSent.unconfirmed);
      expect(result.pasted, isTrue);
    });

    test('reports offline before dispatch and when a request loses its link', () async {
      backend.onFill = (_) async => throw const LinkFailure('connection lost');
      expect((await fill()).reason, NotSent.offline);
      expect(backend.fillRequests, hasLength(1));
      backend.status.value = const LinkStatus(phase: LinkPhase.retrying);
      expect((await fill()).reason, NotSent.offline);
      expect(backend.fillRequests, hasLength(1));
    });

    test('maps other errors to other', () async {
      // unsupported here is a failed tmux read, not a box without input:
      // the panel does not fall back to closing it.
      for (final error in [
        const RpcError(-32603, 'internal_error'),
        const RpcError(4001, 'unsupported'),
        StateError('unexpected'),
      ]) {
        backend.onFill = (_) async => throw error;
        final result = await fill();
        expect(result.reason, NotSent.other);
        expect(result.pasted, isFalse);
      }
    });
  });

  testWidgets('answer closes, waits for snapshot idle, then sends with transcript', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await tester.pump();
    final result = prompts.answerInWords(r'$1', token: 'one', cancel: ['Escape'], text: 'Instead do this');
    await tester.pump();
    expect(backend.calls.where((c) => c == 'keys' || c == 'send'), ['keys']);
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'idle')]);
    await tester.pump();
    expect((await result).sent, isTrue);
    expect(backend.calls.where((c) => c == 'keys' || c == 'send'), ['keys', 'send']);
    expect(backend.sendRequests.single.text, 'Instead do this');
    expect(backend.sendRequests.single.transcriptPath, '/records/main.jsonl');
    prompts.dispose();
  });

  testWidgets('answer does not send after close rejection, idle timeout or conversation switch', (tester) async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    backend.onKeys = (_) async => const ChatActionResult(reason: 'changed');
    final rejected = await prompts.answerInWords(r'$1', token: 'one', cancel: ['Escape'], text: 'text');
    expect(rejected.closing, NotSent.changed);
    backend.onKeys = null;
    var completed = false;
    final timeout = prompts.answerInWords(r'$1', token: 'one', cancel: ['Escape'], text: 'text').then((result) {
      completed = true;
      return result;
    });
    await tester.pump();
    await tester.pump(const Duration(seconds: 29));
    expect(completed, isFalse);
    await tester.pump(const Duration(seconds: 1));
    expect(completed, isTrue);
    expect((await timeout).sending, NotSent.waiting);
    final switched = prompts.answerInWords(r'$1', token: 'one', cancel: ['Escape'], text: 'text');
    await tester.pump();
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(transcript: '/new.jsonl')]);
    await tester.pump();
    expect((await switched).sending, NotSent.conversation);
    expect(backend.sendRequests, isEmpty);
    prompts.dispose();
  });

  test('keys and words failures map to the panel models', () async {
    backend.onKeys = (_) async => throw const LinkFailure('offline');
    expect((await prompts.sendKeys(r'$1', token: 'one', keys: ['1'])).reason, NotSent.offline);
    backend.onKeys = (_) async => throw const RpcError(-1, 'fixed');
    expect((await prompts.sendKeys(r'$1', token: 'one', keys: ['1'])).reason, NotSent.other);
    backend.onKeys = null;
    backend.onSend = (_) async => const ChatSendResult(reason: 'draft', pasted: true);
    final result = await prompts.answerInWords(r'$1', token: 'one', cancel: ['Escape'], text: 'text');
    expect(result.closing, isNull);
    expect(result.sending, NotSent.draft);
    expect(result.pasted, isTrue);
  });

  test('a box no key closes presses nothing and sends nothing', () async {
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    final result = await prompts.answerInWords(r'$1', token: 'one', cancel: const [], text: 'text');
    expect(result.closing, NotSent.other);
    expect(backend.calls.where((c) => c == 'keys' || c == 'send'), isEmpty);
    prompts.dispose();
  });

  test('Messages cards and waiting event update after asynchronous prompt read', () async {
    final sessions = LiveSessions(
      backend: backend,
      storage: MemoryStorage(),
      l: lookupL10n(const Locale('zh')),
      now: () => epoch,
      prompts: prompts,
    );
    await sessions.ready;
    backend.snapshot.value = TmuxSnapshot(sessions: [testSession(state: 'waiting')]);
    await flush();
    expect(sessions.sessions.single.prompt!.question, 'Continue?');
    expect(sessions.activity.where((e) => e.kind == ActivityKind.waiting).single.text, 'Continue?');
    sessions.dispose();
  });
}
