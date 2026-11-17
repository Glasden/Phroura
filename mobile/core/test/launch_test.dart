import 'dart:async';
import 'dart:convert';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'support.dart';

void main() {
  test('lifecycle models ignore unknown fields and retain unknown source values', () {
    final agent = LaunchAgent.fromJson({
      'kind': 'future-agent',
      'command': 'future-command',
      'source': 'future-source',
      'futureField': true,
    });
    expect(agent.resume, isNull);
    expect(agent.roots, isEmpty);
    expect(agent.source, 'future-source');
    expect(agent.toJson(), {
      'kind': 'future-agent',
      'command': 'future-command',
      'roots': <String>[],
      'source': 'future-source',
    });
    final settings = LaunchGetResult.fromJson({
      'agents': [agent.toJson()],
      'order': ['future-agent'],
      'futureField': true,
    });
    expect(settings.at, isNull);
    expect(settings.toJson().containsKey('futureField'), isFalse);
    expect(LaunchGetResult.fromJson(settings.toJson()).toJson(), settings.toJson());
    expect(LaunchStartParams.fromJson({'agent': 'pi', 'cwd': '/fixture', 'futureField': true}).toJson(), {
      'agent': 'pi',
      'cwd': '/fixture',
    });
    expect(LaunchStartResult.fromJson({'name': 'ph-fixture-1', 'futureField': true}).toJson(), {
      'name': 'ph-fixture-1',
    });
    final kill = TmuxKillSessionParams.fromJson({
      'name': 'ph-fixture-1',
      'id': r'$1',
      'created': '2026-11-17T09:00:00+01:00',
      'futureField': true,
    });
    expect(kill.toJson(), {'name': 'ph-fixture-1', 'id': r'$1', 'created': '2026-11-17T08:00:00Z'});
    expect(TmuxKillSessionParams.fromJson(kill.toJson()).toJson(), kill.toJson());
  });

  final start = LaunchStartParams(
    agent: 'pi',
    cwd: '/sentinel-private/path',
    resume: 'sentinel-conversation-id',
    cols: 120,
    rows: 36,
  );
  final kill = TmuxKillSessionParams(name: 'sentinel-session', id: r'$42', created: DateTime.utc(2026, 11, 17));
  final calls = <String, Future<Object?> Function(Link)>{
    'launch.get': (link) => link.launchGet(),
    'launch.start': (link) => link.launchStart(start),
    'tmux.killSession': (link) async => link.tmuxKillSession(kill),
  };
  final params = {'launch.get': <String, Object?>{}, 'launch.start': start.toJson(), 'tmux.killSession': kill.toJson()};
  final results = <String, JsonMap>{
    'launch.get': {
      'agents': [
        {
          'kind': 'pi',
          'command': 'sentinel-command',
          'resume': 'sentinel-resume {id}',
          'roots': ['/sentinel-private/root'],
          'source': 'terminal',
        },
      ],
      'order': ['pi'],
    },
    'launch.start': {'name': 'sentinel-session'},
    'tmux.killSession': {},
  };

  late FakeConnector connector;
  late MemoryLog log;
  late Link link;
  var disposed = false;
  setUp(() {
    disposed = false;
    connector = FakeConnector();
    log = MemoryLog();
    link = Link(target: target, log: log, options: fast, connector: connector);
  });
  tearDown(() async {
    if (!disposed) await link.dispose();
  });
  Future<FakeTransport> online() async {
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    return connector.transports.last;
  }

  test('closing with an empty ID cannot fall back to a name-only request', () async {
    final transport = await online();
    await expectLater(
      link.tmuxKillSession(TmuxKillSessionParams(name: 'sentinel-session', id: '', created: kill.created)),
      throwsArgumentError,
    );
    expect(transport.calls.where((req) => req['method'] == 'tmux.killSession'), isEmpty);
  });

  for (final entry in calls.entries) {
    final method = entry.key;
    test('$method request, result and no payload logging', () async {
      final transport = await online();
      transport.handler = (req) {
        if (req['method'] == method) {
          transport.result(req, results[method]!);
        } else {
          transport.respond(req);
        }
      };
      final result = await entry.value(link);
      final output = switch (result) {
        LaunchGetResult value => value.toJson(),
        LaunchStartResult value => value.toJson(),
        _ => null,
      };
      expect(output, method == 'tmux.killSession' ? isNull : results[method]);
      expect(transport.calls.singleWhere((req) => req['method'] == method), {
        'jsonrpc': '2.0',
        'id': isA<int>(),
        'method': method,
        'params': params[method],
      });
      expect(jsonEncode(log.entries), isNot(contains('sentinel')));
    });

    for (final error in const {
      -32601: 'method_not_found',
      -32602: 'invalid_params',
      3001: 'not_found',
      4001: 'unsupported',
      -32603: 'internal_error',
    }.entries) {
      test('$method preserves ${error.value} without logging server text', () async {
        final transport = await online();
        transport.handler = (req) {
          if (req['method'] == method) {
            transport.error(req, error.key, error.value);
          } else {
            transport.respond(req);
          }
        };
        await expectLater(
          entry.value(link),
          throwsA(
            isA<RpcError>()
                .having((e) => e.code, 'code', error.key)
                .having((e) => e.reason, 'reason', error.value)
                .having((e) => e.toString(), 'safe string', isNot(contains('sensitive'))),
          ),
        );
        expect(jsonEncode(log.entries), isNot(contains('sensitive')));
        expect(jsonEncode(log.entries), isNot(contains('sentinel')));
      });
    }

    test('$method uses request timeout', () async {
      final transport = await online();
      transport.handler = (req) {
        if (req['method'] != method) transport.respond(req);
      };
      await expectLater(entry.value(link), throwsA(isA<TimeoutException>()));
      expect(link.status.phase, LinkPhase.online);
    });
    test('$method fails on disconnect without replaying after reconnect', () async {
      final transport = await online();
      transport.handler = (req) {
        if (req['method'] != method) transport.respond(req);
      };
      final failure = expectLater(entry.value(link), throwsA(isA<LinkFailure>()));
      await until(() => transport.calls.any((req) => req['method'] == method));
      await transport.disconnect();
      await failure;
      await until(() => connector.transports.length == 2 && link.status.phase == LinkPhase.online);
      expect(connector.transports.last.calls.where((req) => req['method'] == method), isEmpty);
    });
    test('$method fails while offline or disposed', () async {
      await expectLater(entry.value(link), throwsA(isA<LinkFailure>()));
      expect(connector.transports, isEmpty);
      await link.dispose();
      disposed = true;
      await expectLater(entry.value(link), throwsA(isA<LinkFailure>()));
    });
  }
}
