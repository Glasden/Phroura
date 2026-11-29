import 'dart:async';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'support.dart';

void main() {
  test('completion highlights an emoji and characters after it using UTF-16 ranges', () {
    final file = ChatFileCandidate.fromJson({
      'path': 'src/🦋app/',
      'dir': true,
      'match': [4, 5, 7],
      'futureField': 1,
    });
    expect(file.match, [4, 5, 7]);
    expect(file.matchUtf16, [(start: 4, end: 6), (start: 6, end: 7), (start: 8, end: 9)]);
    expect(file.matchUtf16.map((r) => file.path.substring(r.start, r.end)), ['🦋', 'a', 'p']);
    expect(file.toJson(), {
      'path': 'src/🦋app/',
      'dir': true,
      'match': [4, 5, 7],
    });

    final history = ShellHistoryItem.fromJson({
      'command': 'echo 🦋abc',
      'match': [5, 7],
    });
    expect(history.matchUtf16, [(start: 5, end: 7), (start: 8, end: 9)]);
    expect(history.matchUtf16.map((r) => history.command.substring(r.start, r.end)), ['🦋', 'b']);
    expect(const ShellHistoryItem(command: 'echo 🦋').matchUtf16, isEmpty);
    expect(const ChatFileCandidate(path: '🦋').toJson(), {'path': '🦋'});
  });

  test('job state appends head, replaces tail snapshots, and keeps final metadata', () {
    final state = ShellJobState('sj_7');
    expect(state.state, 'running');
    expect(state.isFinished, isFalse);
    expect(state.omittedBytes, 0);
    expect(state.exit, isNull);

    state.apply(const ShellJobEvent(job: 'sj_7', state: 'running', output: 'first 🦋\n'));
    state.apply(const ShellJobEvent(job: 'sj_8', state: 'done', exit: 0, output: 'another job'));
    state.apply(const ShellJobEvent(job: 'sj_7', state: 'running', output: 'second\n'));
    state.apply(const ShellJobEvent(job: 'sj_7', state: 'running', tail: 'old tail', omittedBytes: 12));
    expect(state.head, 'first 🦋\nsecond\n');
    expect(state.tail, 'old tail');
    expect(state.omittedBytes, 12);

    state.apply(const ShellJobEvent(job: 'sj_7', state: 'running', tail: 'new tail', omittedBytes: 40));
    expect(state.head, 'first 🦋\nsecond\n');
    expect(state.tail, 'new tail');
    expect(state.omittedBytes, 40);
    final finalEvent = {
      'job': 'sj_7',
      'state': 'done',
      'exit': 1,
      'tail': 'final tail',
      'omittedBytes': 52,
      'env': 'login',
      'bytes': 340000,
      'elapsedMs': 812,
    };
    final terminal = ShellJobEvent.fromJson({...finalEvent, 'futureField': true});
    expect(terminal.toJson(), finalEvent);
    state.apply(terminal);
    state.apply(terminal);
    expect(state.head, 'first 🦋\nsecond\n');
    expect(state.tail, 'final tail');
    expect(state.omittedBytes, 52);
    expect(state.state, 'done');
    expect(state.isFinished, isTrue);
    expect(state.exit, 1);
    expect(state.env, 'login');
    expect(state.bytes, 340000);
    expect(state.elapsedMs, 812);
  });

  test('completion can flush a final head delta together with a tail snapshot', () {
    final state = ShellJobState('sj_1')
      ..apply(const ShellJobEvent(job: 'sj_1', state: 'running', output: 'a'))
      ..apply(const ShellJobEvent(job: 'sj_1', state: 'done', output: 'b', tail: 'c', omittedBytes: 0, exit: 0));
    expect(state.head, 'ab');
    expect(state.tail, 'c');
    expect(state.omittedBytes, 0);
    expect(state.exit, 0);
  });

  test('job state distinguishes signal exit, timeout, start failure, and cancellation', () {
    for (final (phase, signal, reason) in [
      ('done', 'TERM', null),
      ('failed', null, 'timeout'),
      ('failed', null, 'start'),
      ('canceled', null, null),
    ]) {
      final event = ShellJobEvent(job: 'sj_1', state: phase, signal: signal, reason: reason, env: 'serve', bytes: 0);
      final state = ShellJobState(event.job)..apply(ShellJobEvent.fromJson(event.toJson()));
      expect(state.isFinished, isTrue);
      expect(state.state, phase);
      expect(state.signal, signal);
      expect(state.reason, reason);
      expect(state.exit, isNull);
      expect(state.bytes, 0);
    }
  });

  test('shell and file completion preserve RPC errors and never replay requests after reconnecting', () async {
    final connector = FakeConnector();
    final log = MemoryLog();
    final link = Link(target: target, log: log, options: fast, connector: connector);
    addTearDown(link.dispose);
    const run = ShellRunParams(session: 'ph-web-1', agent: 'claude', command: 'private command');
    await expectLater(link.shellRun(run), throwsA(isA<LinkFailure>()));
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);

    final transport = connector.transports.single;
    final failures = {
      'shell.run': (2006, 'busy'),
      'shell.cancel': (3001, 'not_found'),
      'shell.complete': (-32602, 'invalid_params'),
      'shell.forward': (2006, 'busy'),
      'chat.files': (4001, 'unsupported'),
    };
    transport.handler = (request) {
      final failure = failures[request['method']];
      if (failure == null) {
        transport.respond(request);
      } else {
        transport.error(request, failure.$1, failure.$2);
      }
    };
    const job = ShellJobParams(job: 'sj_1');
    final calls = <String, Future<Object?> Function()>{
      'shell.run': () => link.shellRun(run),
      'shell.cancel': () => link.shellCancel(job),
      'shell.complete': () =>
          link.shellComplete(const ShellCompleteParams(session: 'ph-web-1', agent: 'claude', text: '', limit: 51)),
      'shell.forward': () => link.shellForward(job),
      'chat.files': () =>
          link.chatFiles(const ChatFilesParams(session: 'ph-web-1', agent: 'claude', query: '', limit: 4)),
    };
    for (final entry in calls.entries) {
      final (code, reason) = failures[entry.key]!;
      await expectLater(
        entry.value(),
        throwsA(isA<RpcError>().having((e) => e.code, 'code', code).having((e) => e.reason, 'reason', reason)),
      );
    }
    expect(transport.calls.singleWhere((r) => r['method'] == 'shell.complete')['params'], {
      'session': 'ph-web-1',
      'agent': 'claude',
      'text': '',
      'limit': 51,
    });
    expect(transport.calls.singleWhere((r) => r['method'] == 'chat.files')['params'], {
      'session': 'ph-web-1',
      'agent': 'claude',
      'query': '',
      'limit': 4,
    });
    transport.handler = (request) {
      if (request['method'] == 'shell.run') {
        unawaited(transport.disconnect());
      } else {
        transport.respond(request);
      }
    };
    await expectLater(link.shellRun(run), throwsA(isA<LinkFailure>()));
    await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
    expect(connector.transports.last.calls.map((r) => r['method']), isNot(contains('shell.run')));
    expect(log.entries.toString(), isNot(contains(run.command)));
    expect(log.entries.toString(), isNot(contains('sensitive server message')));
  });
}
