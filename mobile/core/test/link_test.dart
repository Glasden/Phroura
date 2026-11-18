import 'dart:async';
import 'dart:convert';

import 'package:phroura_core/phroura_core.dart';
import 'package:phroura_core/src/rpc.dart';
import 'package:test/test.dart';

import 'support.dart';
import 'state_test.dart' show snap;

void main() {
  late FakeConnector connector;
  late MemoryLog log;
  late Link link;
  setUp(() {
    connector = FakeConnector();
    log = MemoryLog();
    link = Link(target: target, log: log, options: fast, connector: connector);
  });
  tearDown(() async {
    await link.dispose();
  });
  void start() {
    unawaited(link.start());
  }

  Future<void> online() => until(() => link.status.phase == LinkPhase.online);

  test('hello is first, no token, tmux subscription, own heartbeat', () async {
    start();
    await online();
    final t = connector.transports.single;
    expect(t.calls[0]['method'], 'hello');
    expect(t.calls[0]['params'], {'protocol': 1, 'terminal': 'mobile'});
    expect(t.calls[1]['method'], 'tmux.subscribe');
    await until(() => log.entries.any((e) => e['kind'] == 'heartbeat'));
    expect(link.status.hostKey, 'SHA256:fixture');
    expect(link.status.attempt, 0);
    expect(LinkStatus.fromJson(link.status.toJson()).onlineSince, link.status.onlineSince);
  });
  for (final responseMismatch in [true, false]) {
    test('hello mismatch is permanent (result=$responseMismatch)', () async {
      connector.create = (_) {
        final t = FakeTransport();
        t.handler = (r) {
          if (r['method'] == 'hello') {
            if (responseMismatch) {
              t.result(r, {'protocol': 2});
            } else {
              t.emit({
                'jsonrpc': '2.0',
                'id': r['id'],
                'error': {
                  'code': 1002,
                  'message': 'hidden',
                  'data': {'reason': 'protocol_mismatch', 'expected': 2},
                },
              });
            }
          }
        };
        return t;
      };
      await link.start();
      expect(link.status.phase, LinkPhase.failed);
      expect(link.status.permanent, true);
      expect(link.status.reason, 'protocol mismatch');
      expect(link.status.helperProtocol, 2);
      expect(LinkStatus.fromJson(link.status.toJson()).helperProtocol, 2);
      expect(connector.attempts, 1);
    });
  }
  test('RpcError retains structured data without including it in error text', () async {
    final transport = FakeTransport();
    transport.handler = (r) => transport.emit({
      'jsonrpc': '2.0',
      'id': r['id'],
      'error': {
        'code': 1002,
        'message': 'SENTINEL',
        'data': {'expected': 7, 'reason': 'protocol_mismatch', 'extra': 'SENTINEL'},
      },
    });
    final peer = RpcPeer(transport, (_, _) {}, const Duration(seconds: 1));
    try {
      await peer.call('hello');
      fail('expected RPC error');
    } on RpcError catch (e) {
      expect(e.data?['expected'], 7);
      expect(e.data?['extra'], 'SENTINEL');
      expect(e.toString(), isNot(contains('SENTINEL')));
    }
    await peer.close();
  });
  test('auth and hostkey permanent failures do not retry; retryNow restarts', () async {
    connector.failure = const LinkFailure('auth rejected', permanent: true);
    await link.start();
    await Future<void>.delayed(const Duration(milliseconds: 60));
    expect(connector.attempts, 1);
    expect(link.status.permanent, true);
    connector.failure = null;
    link.retryNow();
    await online();
    expect(connector.attempts, 2);
  });
  test('exit 127 is permanent helper missing', () async {
    connector.create = (_) {
      final t = FakeTransport();
      t.handler = (_) {
        unawaited(t.disconnect(127));
      };
      return t;
    };
    await link.start();
    expect(link.status.reason, 'helper missing');
    expect(link.status.permanent, true);
    expect(connector.attempts, 1);
  });
  test('a stream that ends without an exit status is a closed connection, '
      'with one it is the helper', () async {
    start();
    await online();
    await connector.transports[0].disconnect();
    await until(() => connector.transports.length == 2);
    await online();
    await connector.transports[1].disconnect(1);
    await until(() => connector.transports.length == 3);
    final downs = log.entries.where((e) => e['kind'] == 'link.down').toList();
    expect(downs[0]['reason'], 'connection closed');
    expect(downs[0].containsKey('exitCode'), false);
    expect(downs[0]['quietMs'], isA<int>());
    expect(downs[1]['reason'], 'helper exited');
    expect(downs[1]['exitCode'], 1);
  });
  test('half-open serve times out heartbeat and reconnects', () async {
    connector.create = (attempt) => FakeTransport()..answerHeartbeat = attempt != 1;
    start();
    await online();
    await until(() => connector.attempts >= 2 && link.status.phase == LinkPhase.online);
    expect(connector.transports.first.closed, true);
    expect(log.entries.where((e) => e['kind'] == 'heartbeat.timeout'), hasLength(1));
    expect(log.entries.where((e) => e['kind'] == 'link.down').single['reason'], 'heartbeat timed out');
  });
  test('poke probes online immediately and wakes a backoff', () async {
    await link.dispose();
    link = Link(
      target: target,
      log: log,
      connector: connector,
      options: const LinkOptions(
        heartbeatInterval: Duration(hours: 1),
        backoffMin: Duration(hours: 1),
        backoffMax: Duration(hours: 1),
      ),
    );
    start();
    await online();
    link.poke();
    await until(() => log.entries.any((e) => e['kind'] == 'heartbeat'));
    await connector.transports.single.disconnect();
    await until(() => link.status.phase == LinkPhase.retrying);
    link.poke();
    await online();
    expect(connector.attempts, 2);
  });
  test('network errors back off exponentially to cap; stop interrupts wait', () async {
    connector.failure = const LinkFailure('network unreachable');
    start();
    await until(() => log.entries.where((e) => e['kind'] == 'retry.wait').length >= 4);
    final delays = log.entries.where((e) => e['kind'] == 'retry.wait').map((e) => e['seconds']).toList();
    expect(delays.take(4), [0.01, 0.02, 0.04, 0.04]);
    await link.stop();
    expect(link.status.phase, LinkPhase.stopped);
  });
  test('pending history fails promptly on disconnection', () async {
    start();
    await online();
    final feed = link.openChat(agent: 'claude', path: '/fixture/projects/p/a.jsonl');
    final t = connector.transports.single;
    await until(() => t.calls.any((r) => r['method'] == 'chat.subscribe'));
    t.handler = (r) {
      if (r['method'] != 'chat.history') t.respond(r);
    };
    final expectation = expectLater(feed.history(before: 100), throwsA(isA<LinkFailure>()));
    await t.disconnect();
    await expectation;
  });

  test('history requires exactly one cursor and checks forward support', () async {
    start();
    await online();
    final feed = link.openChat(agent: 'claude', path: '/fixture/projects/p/a.jsonl');
    final t = connector.transports.single;
    await expectLater(feed.history(), throwsArgumentError);
    await expectLater(feed.history(before: 0, after: 100), throwsArgumentError);
    expect(t.calls.where((r) => r['method'] == 'chat.history'), isEmpty);
    await expectLater(
      feed.history(after: 0),
      throwsA(isA<RpcError>().having((e) => e.code, 'code', 4001).having((e) => e.reason, 'reason', 'unsupported')),
    );
    expect(t.calls.singleWhere((r) => r['method'] == 'chat.history')['params'], {
      'subscriptionId': feed.subscriptionId,
      'after': 0,
      'maxRows': 200,
    });
    t.handler = (r) {
      if (r['method'] == 'chat.history') {
        t.result(r, {'start': 100, 'end': 120, 'rows': []});
      } else {
        t.respond(r);
      }
    };
    final page = await feed.history(after: 100, maxRows: 30);
    expect(page.start, 100);
    expect(page.end, 120);
    expect(t.calls.lastWhere((r) => r['method'] == 'chat.history')['params'], {
      'subscriptionId': feed.subscriptionId,
      'after': 100,
      'maxRows': 30,
    });
  });

  test('chat.search and sessions.search allow deferred replies beyond the default timeout', () async {
    start();
    await online();
    final feed = link.openChat(agent: 'claude', path: '/fixture/projects/p/a.jsonl');
    final t = connector.transports.single;
    final requests = <JsonMap>[];
    t.handler = (r) {
      switch (r['method']) {
        case 'chat.search':
        case 'sessions.search':
          requests.add(r);
          if (requests.length == 2) {
            Timer(fast.requestTimeout + const Duration(milliseconds: 50), () {
              t.result(requests.last, {'conversations': [], 'next': 'more'});
              t.result(requests.first, {'hits': [], 'start': 12, 'end': 212});
            });
          }
        default:
          t.respond(r);
      }
    };
    final params = SessionsSearchParams(
      text: ' find me ',
      scope: SearchScope.all,
      agents: const ['codex'],
      roots: const {
        'codex': ['~/.codex'],
      },
      since: DateTime.utc(2026, 11, 1),
      before: DateTime.utc(2026, 11, 15),
      limit: 3,
      cursor: 'previous',
    );
    final chat = feed.search(text: ' find me ', scope: SearchScope.all, before: 212, maxHits: 5);
    final sessions = link.sessionsSearch(params);
    await Future.wait<Object>([chat, sessions]);
    expect((await chat).start, 12);
    expect((await sessions).next, 'more');
    expect(requests.map((r) => r['method']), ['chat.search', 'sessions.search']);
    expect(requests[0]['params'], {
      'subscriptionId': feed.subscriptionId,
      'text': 'find me',
      'scope': 'all',
      'before': 212,
      'maxHits': 5,
    });
    expect(requests[1]['params'], {
      'text': 'find me',
      'scope': 'all',
      'agents': ['codex'],
      'roots': {
        'codex': ['~/.codex'],
      },
      'since': '2026-11-01T00:00:00.000Z',
      'before': '2026-11-15T00:00:00.000Z',
      'limit': 3,
      'cursor': 'previous',
    });
    await feed.close();
    await expectLater(feed.search(text: 'find me'), throwsA(isA<LinkFailure>()));
    expect(requests, hasLength(2));
  });

  test('Pi live subscriptions keep their session target on reconnect', () async {
    final live = link.openChat(agent: 'pi', path: '/fixture/sessions/p/a.jsonl', session: 'ph-pi-1');
    final saved = link.openChat(agent: 'pi', path: '/fixture/sessions/p/a.jsonl');
    start();
    await online();
    await connector.transports.single.disconnect();
    await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
    for (final transport in connector.transports) {
      final subscriptions = {
        for (final request in transport.calls.where((request) => request['method'] == 'chat.subscribe'))
          jsonMap(request['params'])['subscriptionId']: jsonMap(request['params']),
      };
      expect(subscriptions[live.subscriptionId]?['session'], 'ph-pi-1');
      expect(subscriptions[saved.subscriptionId]?.containsKey('session'), false);
    }
  });

  test('restore tmux and Chat after/file; reset without file clears cursor', () async {
    final feed = link.openChat(agent: 'claude', path: '/fixture/projects/p/a.jsonl');
    final updates = <ChatUpdate>[];
    final sub = feed.updates.listen(updates.add);
    start();
    await online();
    final t = connector.transports.single;
    t.notify('chat.rows', {
      'subscriptionId': feed.subscriptionId,
      'reset': true,
      'file': 'device:inode',
      'start': 10,
      'end': 20,
      'rows': [],
    });
    await until(() => updates.length == 1);
    await t.disconnect();
    await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
    final resumed = connector.transports.last;
    final req = resumed.calls.singleWhere((r) => r['method'] == 'chat.subscribe');
    expect(jsonMap(req['params'])['after'], 20);
    expect(jsonMap(req['params'])['file'], 'device:inode');
    expect(resumed.calls[1]['method'], 'tmux.subscribe');
    resumed.notify('chat.rows', {
      'subscriptionId': feed.subscriptionId,
      'reset': true,
      'start': 0,
      'end': 0,
      'rows': [],
    });
    await until(() => updates.length == 2);
    await resumed.disconnect();
    await until(() => connector.attempts == 3 && link.status.phase == LinkPhase.online);
    final req3 = jsonMap(connector.transports.last.calls.singleWhere((r) => r['method'] == 'chat.subscribe')['params']);
    expect(req3.containsKey('after'), false);
    expect(req3.containsKey('file'), false);
    await feed.close();
    await sub.cancel();
    expect(connector.transports.last.calls.last['method'], 'chat.unsubscribe');
  });
  test('reconnect snapshot emits offline event; baseline is silent', () async {
    connector.create = (attempt) => FakeTransport()..initial = snap(attempt == 1 ? 'running' : 'waiting').toJson();
    final events = <AgentEvent>[];
    final sub = link.agentEvents.listen(events.add);
    start();
    await online();
    expect(events, isEmpty);
    await connector.transports.single.disconnect();
    await until(() => events.isNotEmpty);
    expect(events.single.kind, AgentEventKind.needsYou);
    expect(events.single.whileOffline, true);
    final entry = log.entries.singleWhere((e) => e['kind'] == 'agent.event');
    expect(entry['eventKind'], 'needsYou');
    expect(entry.containsKey('path'), false);
    expect(entry.containsKey('sessionName'), false);
    await sub.cancel();
  });
  test('UTF-8 split across blocks is buffered before decoding', () async {
    start();
    await online();
    final t = connector.transports.single;
    final j = snap('idle').toJson();
    j['sessions'] = [TmuxSession(name: '中文🙂').toJson()];
    final bytes = utf8.encode('${jsonEncode({'jsonrpc': '2.0', 'method': 'tmux.changed', 'params': j})}\n');
    final i = bytes.indexOf(0xe4) + 1;
    t.output.add(bytes.sublist(0, i));
    t.output.add(bytes.sublist(i));
    await until(() => link.snapshot!.sessions.isNotEmpty);
    expect(link.snapshot!.sessions.single.name, '中文🙂');
  });
  test('overlong line disconnects/retries without logging contents', () async {
    start();
    await online();
    final t = connector.transports.single;
    t.output.add(List.filled(1 << 20, 65));
    t.output.add([65]);
    await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
    expect(log.entries.singleWhere((e) => e['kind'] == 'link.down')['reason'], 'protocol error');
    expect(jsonEncode(log.entries), isNot(contains('/private')));
  });
  test('invalid chat path reports feed error without reconnecting', () async {
    start();
    await online();
    final t = connector.transports.single;
    t.handler = (r) {
      if (r['method'] == 'chat.subscribe') {
        t.error(r, 3001, 'not_found');
      } else {
        t.respond(r);
      }
    };
    final feed = link.openChat(agent: 'claude', path: '/bad');
    final error = Completer<Object>();
    final sub = feed.updates.listen(
      (_) {},
      onError: (Object e) {
        if (!error.isCompleted) error.complete(e);
      },
    );
    expect(await error.future, isA<RpcError>());
    expect(connector.attempts, 1);
    expect(link.status.phase, LinkPhase.online);
    await sub.cancel();
  });
  for (final failure in ['an unexpected error', 'no answer']) {
    test('closing a feed is local even when chat.unsubscribe gets $failure', () async {
      start();
      await online();
      final t = connector.transports.single;
      t.handler = (r) {
        if (r['method'] != 'chat.unsubscribe') {
          t.respond(r);
        } else if (failure == 'an unexpected error') {
          t.error(r, -32603, 'internal');
        }
      };
      final feed = link.openChat(agent: 'claude', path: '/fixture/projects/p/a.jsonl');
      await until(() => t.calls.any((r) => r['method'] == 'chat.subscribe'));
      final updates = feed.updates.toList();
      // A close that threw stopped the bridge reopening the Chats after it.
      await feed.close();
      expect(await updates, isEmpty);
      // Heartbeats go on while the request waits out its timeout.
      expect(t.calls.where((r) => r['method'] != 'mobile.heartbeat').last['method'], 'chat.unsubscribe');
      expect(link.status.phase, LinkPhase.online);
    });
  }
  test('feed opened while restoring another feed is also subscribed', () async {
    final a = link.openChat(agent: 'claude', path: '/fixture/projects/p/a.jsonl');
    ChatFeed? b;
    connector.create = (_) {
      final t = FakeTransport();
      t.handler = (r) {
        if (r['method'] == 'chat.subscribe' && b == null) {
          b = link.openChat(agent: 'claude', path: '/fixture/projects/p/b.jsonl');
        }
        t.respond(r);
      };
      return t;
    };
    start();
    await online();
    final calls = connector.transports.single.calls.where((r) => r['method'] == 'chat.subscribe');
    expect(calls, hasLength(2));
    expect(
      calls.map((r) => jsonMap(r['params'])['subscriptionId']),
      containsAll([a.subscriptionId, b!.subscriptionId]),
    );
  });
  test('default connector rejects invalid key without network/retries', () async {
    await link.dispose();
    link = Link(target: target, log: log, options: fast);
    await link.start();
    expect(link.status.phase, LinkPhase.failed);
    expect(link.status.reason, 'invalid private key');
    expect(log.entries.where((e) => e['kind'] == 'connect.start'), hasLength(1));
  });
  test('stop cancels a connector that completes late', () async {
    await link.dispose();
    final late = LateConnector();
    link = Link(target: target, log: log, options: fast, connector: late);
    start();
    await link.stop();
    final t = FakeTransport();
    late.completion.complete(t);
    await until(() => t.closed);
    expect(link.status.phase, LinkPhase.stopped);
  });
  test('baseline precedes a newer snapshot in the same byte chunk', () async {
    connector.create = (_) {
      final t = FakeTransport();
      t.handler = (r) {
        if (r['method'] == 'tmux.subscribe') {
          final baseline = {'jsonrpc': '2.0', 'id': r['id'], 'result': snap('running').toJson()};
          final newer = {'jsonrpc': '2.0', 'method': 'tmux.changed', 'params': snap('waiting').toJson()};
          t.output.add(utf8.encode('${jsonEncode(baseline)}\n${jsonEncode(newer)}\n'));
        } else {
          t.respond(r);
        }
      };
      return t;
    };
    final events = <AgentEvent>[];
    final sub = link.agentEvents.listen(events.add);
    start();
    await online();
    expect(link.snapshot!.sessions.single.windows.single.panes.single.agent!.state, 'waiting');
    expect(events.map((e) => e.kind), [AgentEventKind.needsYou]);
    await sub.cancel();
  });
  test('request ids increase; requests time out', () async {
    final t = FakeTransport();
    final rpc = RpcPeer(t, (_, _) {}, const Duration(milliseconds: 15));
    await rpc.call('hello');
    await expectLater(rpc.call('never.replies'), throwsA(isA<TimeoutException>()));
    expect(t.calls.map((r) => r['id']).toList(), [0, 1]);
    await rpc.close();
  });
  test('malformed response fails pending requests without hanging', () async {
    final t = FakeTransport();
    final rpc = RpcPeer(t, (_, _) {}, const Duration(seconds: 1));
    t.handler = (r) {
      t.emit({'jsonrpc': '2.0', 'id': r['id'], 'result': []});
    };
    await expectLater(rpc.call('hello'), throwsA(isA<LinkFailure>()));
    await rpc.close();
  });
  test('a line that is not UTF-8 or not JSON fails as a malformed one does', () async {
    for (final line in [
      [0x7b, 0x22, 0xff, 0x22, 0x7d, 0x0a],
      utf8.encode('{"jsonrpc":"2.0",\n'),
    ]) {
      final t = FakeTransport();
      final rpc = RpcPeer(t, (_, _) {}, const Duration(seconds: 1));
      t.handler = (_) => t.output.add(line);
      await expectLater(
        rpc.call('hello'),
        throwsA(isA<LinkFailure>().having((e) => e.reason, 'reason', 'protocol error')),
      );
      await rpc.close();
    }
  });
  test('a line split across reads, with text outside ASCII, is read whole', () async {
    final t = FakeTransport();
    final rpc = RpcPeer(t, (_, _) {}, const Duration(seconds: 1));
    t.handler = (r) {
      final line = utf8.encode(
        '${jsonEncode({
          'jsonrpc': '2.0',
          'id': r['id'],
          'result': {'text': '长会话 ✓'},
        })}\n',
      );
      // The cut falls inside a character.
      final cut = line.indexOf(0xe9) + 1;
      t.output
        ..add(line.sublist(0, cut))
        ..add(line.sublist(cut));
    };
    expect(await rpc.call('hello'), {'text': '长会话 ✓'});
    await rpc.close();
  });
  test('stop cancels setup, preserves snapshot, start establishes new baseline', () async {
    start();
    await online();
    final last = link.snapshot;
    await link.stop();
    expect(identical(last, link.snapshot), true);
    start();
    await online();
    expect(connector.attempts, 2);
  });
}

class LateConnector extends ServeConnector {
  final completion = Completer<ServeTransport>();
  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) => completion.future;
}
