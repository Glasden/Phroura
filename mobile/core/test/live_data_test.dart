import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'chat_control_test.dart' show objects;
import 'support.dart';

JsonMap pane(String id, [String prompt = 'sentinel-summary-text']) => {
  'pane': id,
  'agent': 'claude',
  'path': '/sentinel/private/transcript',
  'turns': [
    {'origin': 'user', 'prompt': prompt},
  ],
};

void main() {
  final copies = jsonMap(jsonDecode(File('test/fixtures/protocol_vectors.json').readAsStringSync()));
  test('sessions.list and chat.image frozen examples parse', () {
    final sessions = objects(copies['6.7.0'] as String);
    final record = SessionRecord.fromJson(jsonMap((sessions[1]['sessions'] as List).single));
    expect(record.agent, 'claude');
    expect(record.cwd, '/home/u/proj');
    expect(record.updatedAt, DateTime.utc(2026, 10, 31, 11, 40));
    expect(record.root, '/home/u/.claude-profiles/alt2');
    expect(record.transcriptPath, endsWith('/8f3c2a….jsonl'));
    expect(SessionRecord.fromJson(record.toJson()).toJson(), record.toJson());
    final image = objects(copies['6.17.0'] as String).last;
    expect(image['mediaType'], 'image/png');
    expect(image['size'], 612330);
    expect(image['from'], 0);
    expect(base64.decode(image['data'] as String), [137, 80, 78, 71, 13, 10, 26, 10]);
  });
  test('PaneTurns and all documented TurnSummary variants roundtrip', () {
    final p = PaneTurns.fromJson(objects(copies['6.22.1'] as String).single);
    expect(p.pane, '%3');
    expect(p.lastAt, DateTime.utc(2026, 11, 14, 6, 12, 40));
    expect(p.turns.first.end, TurnEnding.done);
    expect(p.turns.first.durationMs, 338000);
    expect(p.turns.first.files, 2);
    expect(p.last!.ended, false);
    expect(p.last!.images, 1);
    expect(p.last!.step!.tool, 'Edit');
    expect(PaneTurns.fromJson(p.toJson()).toJson(), p.toJson());
    final variants = objects(copies['6.22.2'] as String).map(TurnSummary.fromJson).toList();
    expect(variants[0].end, TurnEnding.error);
    expect(variants[0].error, 'API Error: 529 Overloaded');
    expect(variants[1].origin, 'task');
    expect(variants[1].end, TurnEnding.interrupted);
    expect(variants[2].partial, true);
    expect(variants[2].startedAt, isNull);
    expect(variants[3].origin, 'wake');
    expect(variants[3].end, TurnEnding.parked);
    for (final t in variants) {
      expect(TurnSummary.fromJson(t.toJson()).toJson(), t.toJson());
    }
    final subscription = objects((copies['6.22.0'] as String).replaceAll('[PaneTurns]', jsonEncode([p.toJson()])));
    final update = TurnsUpdate.fromJson(jsonMap(subscription[2]['params']));
    expect(update.gone, ['%5']);
    expect(update.panes.single.pane, '%3');
    expect(TurnsUpdate.fromJson(update.toJson()).toJson(), update.toJson());
  });
  test('constructed summaries serialize fields and retain unknown ending', () {
    final now = DateTime.utc(2026);
    final t = TurnSummary(
      startedAt: now,
      origin: 'wake',
      prompt: 'p',
      images: 1,
      partial: true,
      endedAt: now,
      end: TurnEnding.done,
      durationMs: 1,
      error: 'e',
      reply: 'r',
      steps: 2,
      files: 3,
      added: 4,
      removed: 5,
      step: TurnStep(tool: 'Bash', title: 't', summary: 's', at: now),
    );
    final decoded = TurnSummary.fromJson(t.toJson());
    expect(decoded.startedAt, now);
    expect(decoded.origin, 'wake');
    expect(decoded.end, TurnEnding.done);
    expect(decoded.step!.title, 't');
    expect(decoded.toJson(), t.toJson());
    final unknown = TurnSummary.fromJson({'end': 'future', 'future': 4});
    expect(unknown.end, TurnEnding.other);
    expect(unknown.ended, true);
    expect(unknown.toJson(), {'end': 'future', 'future': 4});
  });
  test('ChatRow typed fields decode from examples and constructed rows roundtrip', () {
    final rows = objects(copies['6.13.1'] as String).map(ChatRow.fromJson).toList();
    expect(rows.firstWhere((r) => r.kind == 'thinking').durationMs, 21797);
    expect(rows.firstWhere((r) => r.bytes != null).bytes, 12);
    expect(rows.firstWhere((r) => r.patch != null).patch, contains('+package app'));
    expect(rows.firstWhere((r) => r.command).tool, 'exec_command');
    expect(rows.firstWhere((r) => r.nested).tool, 'apply_patch');
    expect(rows.firstWhere((r) => r.ref == 'wf_912a8f4d-604').toolId, 'toolu_06');
    final task = rows.firstWhere((r) => r.task?.tokens != null).task!;
    expect(task.status, 'completed');
    expect(task.tokens, 18210);
    expect(task.toolUses, 23);
    expect(task.durationMs, 48211);
    final row = ChatRow(
      durationMs: 12,
      ref: 'task',
      patch: 'diff',
      command: true,
      nested: true,
      script: true,
      bytes: 0,
      task: const ChatTask(status: 'future', result: 'r', resultTruncated: true, tokens: 1, toolUses: 2, durationMs: 3),
    );
    final decoded = ChatRow.fromJson(row.toJson());
    expect(decoded.script, true);
    expect(decoded.bytes, 0);
    expect(decoded.task!.resultTruncated, true);
    expect(decoded.toJson(), row.toJson());
    final unknown = ChatRow.fromJson({
      'kind': 'future',
      'task': {
        'future': [1],
        'resultTruncated': false,
      },
      'future': {'a': 2},
    });
    expect(ChatRow.fromJson(unknown.toJson()).toJson(), unknown.toJson());
  });

  late FakeConnector connector;
  late Link link;
  late MemoryLog log;
  setUp(() {
    connector = FakeConnector();
    log = MemoryLog();
    link = Link(
      target: target,
      log: log,
      connector: connector,
      options: const LinkOptions(
        heartbeatInterval: Duration(hours: 1),
        backoffMin: Duration(hours: 1),
        backoffMax: Duration(hours: 1),
        requestTimeout: Duration(milliseconds: 150),
      ),
    );
  });
  tearDown(() => link.dispose());
  Future<FakeTransport> online() async {
    unawaited(link.start());
    await until(() => link.status.phase == LinkPhase.online);
    return connector.transports.last;
  }

  test('tmux then turns then chat; notifications replace panes and remove gone', () async {
    connector.create = (_) {
      final t = FakeTransport();
      t.handler = (r) {
        if (r['method'] == 'turns.subscribe') {
          t.result(r, {
            'panes': [pane('%1'), pane('%2')],
          });
          t.notify('turns.changed', {
            'panes': [pane('%1', 'new')],
            'gone': ['%2'],
          });
        } else {
          t.respond(r);
        }
      };
      return t;
    };
    final feed = link.openChat(agent: 'claude', path: '/fixture');
    final changes = <Map<String, PaneTurns>>[];
    final sub = link.turnsChanges.listen(changes.add);
    addTearDown(sub.cancel);
    final t = await online();
    expect(t.calls.take(4).map((c) => c['method']), ['hello', 'tmux.subscribe', 'turns.subscribe', 'chat.subscribe']);
    expect(t.calls[2]['params'], {'steps': false});
    expect(link.turns.keys, ['%1']);
    expect(link.turns['%1']!.last!.prompt, 'new');
    await until(() => changes.length == 2);
    expect(changes.first.keys, ['%1', '%2']);
    expect(() => changes.first.clear(), throwsUnsupportedError);
    t.notify('turns.changed', {
      'gone': ['%1'],
      'panes': [pane('%1', 'replacement')],
    });
    await until(() => link.turns['%1']!.last!.prompt == 'replacement');
    t.notify('turns.changed', {
      'panes': [pane('%3')],
      'gone': ['%1'],
    });
    await until(() => link.turns.containsKey('%3'));
    expect(link.turns.keys, ['%3']);
    expect(jsonEncode(log.entries), isNot(contains('sentinel')));
    await feed.close();
  });
  test('resubscription baseline supersedes old notifications in the same SSH chunk', () async {
    final t = await online();
    t.handler = (r) {
      if (r['method'] != 'turns.subscribe') {
        t.respond(r);
        return;
      }
      final messages = [
        {
          'jsonrpc': '2.0',
          'method': 'turns.changed',
          'params': {
            'panes': [pane('%old')],
          },
        },
        {
          'jsonrpc': '2.0',
          'id': r['id'],
          'result': {
            'panes': [pane('%baseline')],
          },
        },
        {
          'jsonrpc': '2.0',
          'method': 'turns.changed',
          'params': {
            'panes': [pane('%after')],
          },
        },
      ];
      t.output.add(utf8.encode(messages.map(jsonEncode).join('\n') + '\n'));
    };
    link.setTurnSteps(true);
    await until(() => link.turns.containsKey('%after'));
    expect(link.turns.keys, ['%baseline', '%after']);
  });
  test('disconnect during detail resubscription preserves the previous summaries', () async {
    final t = await online();
    t.notify('turns.changed', {
      'panes': [pane('%1')],
    });
    await until(() => link.turns.containsKey('%1'));
    t.handler = (r) {
      if (r['method'] == 'turns.subscribe') {
        unawaited(t.disconnect());
      } else {
        t.respond(r);
      }
    };
    link.setTurnSteps(true);
    await until(() => link.status.phase == LinkPhase.retrying);
    expect(link.turns.keys, ['%1']);
  });
  test('disconnect retains summaries; offline detail setting applies on reconnect and replaces all', () async {
    connector.create = (attempt) {
      final t = FakeTransport();
      t.handler = (r) {
        if (r['method'] == 'turns.subscribe') {
          t.result(r, {
            'panes': [pane('%$attempt')],
          });
        } else {
          t.respond(r);
        }
      };
      return t;
    };
    final t = await online();
    await t.disconnect();
    await until(() => link.status.phase == LinkPhase.retrying);
    expect(link.turns.keys, ['%1']);
    link.setTurnSteps(true);
    link.poke();
    await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
    expect(connector.transports.last.calls[2]['params'], {'steps': true});
    expect(link.turns.keys, ['%2']);
  });
  test('detail changes during Chat restoration apply on this connection', () async {
    JsonMap? chatRequest;
    connector.create = (_) {
      final t = FakeTransport();
      t.handler = (r) {
        if (r['method'] == 'chat.subscribe') {
          chatRequest = r;
        } else {
          t.respond(r);
        }
      };
      return t;
    };
    link.setTurnSteps(true);
    link.openChat(agent: 'claude', path: '/fixture');
    unawaited(link.start());
    await until(() => chatRequest != null);
    final t = connector.transports.single;
    expect(t.calls[2]['params'], {'steps': true});
    link.setTurnSteps(false);
    await until(() => t.calls.where((r) => r['method'] == 'turns.subscribe').length == 2);
    expect(t.calls.last['params'], {'steps': false});
    t.result(chatRequest!, {});
    await until(() => link.status.phase == LinkPhase.online);
  });
  test('turns timeout is logged while the connection remains online', () async {
    connector.create = (_) {
      final t = FakeTransport();
      t.handler = (r) {
        if (r['method'] != 'turns.subscribe') t.respond(r);
      };
      return t;
    };
    await online();
    expect(connector.attempts, 1);
    expect(link.turns, isEmpty);
    expect(log.entries.where((e) => e['kind'] == 'turns.subscribe.fail'), hasLength(1));
  });
  test('online setTurnSteps resubscribes, replacing all and serializing rapid changes', () async {
    final t = await online();
    JsonMap? pending;
    t.handler = (r) {
      if (r['method'] == 'turns.subscribe') {
        pending = r;
      } else {
        t.respond(r);
      }
    };
    link.setTurnSteps(true);
    await until(() => pending != null);
    expect(pending!['params'], {'steps': true});
    link.setTurnSteps(false);
    t.result(pending!, {
      'panes': [pane('%1')],
    });
    await until(() => jsonMap(pending!['params'])['steps'] == false);
    t.result(pending!, {
      'panes': [pane('%2')],
    });
    await until(() => link.turns.containsKey('%2'));
    expect(link.turns.keys, ['%2']);
    expect(link.status.phase, LinkPhase.online);
  });
  for (final error in [
    const RpcError(-32601, 'method_not_found'),
    const RpcError(3005, 'unsupported'),
    const RpcError(3000, 'internal_error'),
  ]) {
    test('turns error ${error.reason} does not fail connection or leak server text', () async {
      connector.create = (_) {
        final t = FakeTransport();
        t.handler = (r) {
          if (r['method'] == 'turns.subscribe') {
            t.error(r, error.code, error.reason);
          } else {
            t.respond(r);
          }
        };
        return t;
      };
      final t = await online();
      expect(link.turns, isEmpty);
      expect(log.entries.where((e) => e['kind'] == 'turns.subscribe.fail'), hasLength(1));
      expect(jsonEncode(log.entries), isNot(contains('sensitive')));
      if (error.reason != 'internal_error') {
        link.setTurnSteps(true);
        await Future<void>.delayed(Duration.zero);
        expect(t.calls.where((r) => r['method'] == 'turns.subscribe'), hasLength(1));
        await t.disconnect();
        await until(() => link.status.phase == LinkPhase.retrying);
        link.poke();
        await until(() => connector.attempts == 2 && link.status.phase == LinkPhase.online);
        expect(connector.transports.last.calls[2]['params'], {'steps': true});
      }
    });
  }
  test('sessionsList forwards params and parses result', () async {
    final t = await online();
    final params = SessionsListParams(
      agents: ['claude'],
      since: DateTime.utc(2026),
      limit: 10,
      roots: {
        'claude': ['~/fixture'],
      },
    );
    t.handler = (r) {
      expect(r['method'], 'sessions.list');
      expect(r['params'], params.toJson());
      t.result(r, objects(copies['6.7.0'] as String)[1]);
    };
    final records = await link.sessionsList(params);
    expect(records.single.title, '修复登录页跳转…');
    await link.stop();
    await expectLater(link.sessionsList(params), throwsA(isA<LinkFailure>()));
  });
  const imageParams = ChatImageParams(subscriptionId: 'cs_1', offset: 45100, toolId: 'toolu_03', image: 1);
  test('chatImage joins padded base64 chunks and sends next byte offset', () async {
    final t = await online();
    final payload = List<int>.generate(524291, (i) => i % 256);
    t.handler = (r) {
      expect(r['method'], 'chat.image');
      final p = jsonMap(r['params']);
      final from = p['from'] as int? ?? 0;
      expect(p, imageParams.toJson(from: from));
      final end = from == 0 ? 524288 : payload.length;
      t.result(r, {
        'mediaType': 'image/png',
        'size': payload.length,
        'from': from,
        'data': base64.encode(payload.sublist(from, end)),
      });
    };
    final image = await link.chatImage(imageParams);
    expect(image!.mediaType, 'image/png');
    expect(image.bytes, payload);
    expect(t.calls.where((r) => r['method'] == 'chat.image').map((r) => jsonMap(r['params'])['from']), [null, 524288]);
  });
  for (final field in ['size', 'mediaType']) {
    test('chatImage abandons changed $field', () async {
      final t = await online();
      t.handler = (r) {
        final from = jsonMap(r['params'])['from'] as int? ?? 0;
        t.result(r, {
          'mediaType': field == 'mediaType' && from > 0 ? 'image/jpeg' : 'image/png',
          'size': field == 'size' && from > 0 ? 5 : 4,
          'from': from,
          'data': 'AQI=',
        });
      };
      expect(await link.chatImage(imageParams), isNull);
      expect(t.calls.where((r) => r['method'] == 'chat.image'), hasLength(2));
    });
  }
  for (final reason in ['not_found', 'unsupported', 'too_large']) {
    test('chatImage $reason is null; other errors propagate', () async {
      final t = await online();
      t.handler = (r) => t.error(r, 3001, reason);
      expect(await link.chatImage(imageParams), isNull);
      t.handler = (r) => t.error(r, -32602, 'invalid_params');
      await expectLater(link.chatImage(imageParams), throwsA(isA<RpcError>()));
    });
  }
  test('chatImage rejects oversized and malformed chunks without fetching more', () async {
    final t = await online();
    for (final chunk in [
      {'size': 20 * 1024 * 1024 + 1, 'data': 'AQI='},
      {'size': 2, 'data': ''},
      {'size': 2, 'data': 'AQI'},
      {'size': 2, 'data': '__8='},
      {'size': 1, 'data': 'AQI='},
      {'size': 2, 'data': 'AQI=', 'from': 1},
    ]) {
      var calls = 0;
      t.handler = (r) {
        calls++;
        t.result(r, {'mediaType': 'image/png', 'from': 0, ...chunk});
      };
      expect(await link.chatImage(imageParams), isNull);
      expect(calls, 1);
    }
    expect(jsonEncode(log.entries), isNot(contains('AQI')));
  });
  test('chatImage offline and interrupted requests throw LinkFailure', () async {
    await expectLater(link.chatImage(imageParams), throwsA(isA<LinkFailure>()));
    final t = await online();
    t.handler = (r) => unawaited(t.disconnect());
    await expectLater(link.chatImage(imageParams), throwsA(isA<LinkFailure>()));
  });
}
