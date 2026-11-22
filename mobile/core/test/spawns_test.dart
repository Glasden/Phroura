import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:phroura_core/phroura_core.dart';
import 'package:test/test.dart';

import 'support.dart';

// The card's fp is sent for phones from before ADR-0097 only; newer ones
// ignore it, so it does not come back out.
JsonMap withoutFp(JsonMap card) => {
  ...card,
  'children': [for (final child in card['children'] as List) Map<String, Object?>.from(child as Map)..remove('fp')],
};

void main() {
  final copies = jsonMap(jsonDecode(File('test/fixtures/protocol_vectors.json').readAsStringSync()));
  final block = copies['6.32.0'] as String;
  final lines = block.split(RegExp(r'^// .*\n', multiLine: true)).skip(1);
  final examples = lines.map((line) => jsonMap(jsonDecode(line.trim()))).toList();
  final accept = SpawnsAcceptParams.fromJson(examples[0]);
  final pending = SpawnsPendingParams.fromJson(examples[4]);
  final answer = SpawnsAnswerParams.fromJson(examples[5]);
  final ended = SpawnsEndedParams.fromJson(examples[7]);
  final state = SpawnsStateParams.fromJson(examples[8]);

  test('§6.32 phone models round-trip the protocol examples and ignore extra fields', () {
    expect(File('../../docs/protocol.md').readAsStringSync(), contains(block));
    final models = <int, JsonMap Function(JsonMap)>{
      0: (j) => SpawnsAcceptParams.fromJson(j).toJson(),
      1: (j) => SpawnsAcceptResult.fromJson(j).toJson(),
      4: (j) => SpawnsPendingParams.fromJson(j).toJson(),
      5: (j) => SpawnsAnswerParams.fromJson(j).toJson(),
      6: (j) => SpawnsAnswerResult.fromJson(j).toJson(),
      7: (j) => SpawnsEndedParams.fromJson(j).toJson(),
      8: (j) => SpawnsStateParams.fromJson(j).toJson(),
    };
    for (final e in models.entries) {
      expect(e.value({...examples[e.key], 'future': 'ignored'}), e.key == 4 ? withoutFp(examples[4]) : examples[e.key]);
    }
    final child = pending.children.single;
    expect(child.systemPayload, '"只改列出的文件。"');
    expect(child.writes, ['internal/auth/**']);
    // An older serve's trust fields mean nothing now (ADR-0097).
    expect(
      SpawnsAnswerResult.fromJson({
        'trusted': [
          {'kind': 'codex', 'name': 'impl', 'fp': '9c1d0b4e6f703f2a'},
        ],
      }).places,
      isEmpty,
    );
    expect(SpawnsAnswerParams(requestId: answer.requestId, allow: true).toJson().containsKey('trust'), isFalse);
  });

  late FakeConnector connector;
  late MemoryLog log;
  late Link link;

  FakeTransport transport({int? oldHelper}) {
    final fake = FakeTransport();
    fake.handler = (request) {
      switch (request['method']) {
        case 'spawns.accept':
          if (oldHelper == null) {
            fake.result(request, examples[1]);
          } else {
            fake.error(request, oldHelper);
          }
        case 'spawns.answer':
          fake.result(request, examples[6]);
        case 'spawns.stop':
          fake.result(request, examples[3]);
        default:
          fake.respond(request);
      }
    };
    return fake;
  }

  Iterable<JsonMap> calls(FakeTransport t, String method) => t.calls.where((j) => j['method'] == method);

  setUp(() {
    connector = FakeConnector()..create = (_) => transport();
    log = MemoryLog();
    link = Link(target: target, log: log, options: fast, connector: connector);
  });
  tearDown(() => link.dispose());

  test('accept uses the latest setting, ends cards on disconnect, and never replays answers', () async {
    final cards = <SpawnsPendingParams>[], ends = <SpawnsEndedParams>[];
    link.spawnsPending.listen(cards.add);
    link.spawnsEnded.listen(ends.add);
    link.spawnsAccept(accept);
    unawaited(link.start());
    await until(() => link.spawnsListening == SpawnsListening.listening);
    final first = connector.transports.single;
    expect(calls(first, 'spawns.accept').single['params'], examples[0]);
    first.notify('spawns.pending', examples[4]);
    await until(() => cards.length == 1);
    expect(cards.single.toJson(), withoutFp(examples[4]));
    expect((await link.spawnsAnswer(answer)).toJson(), examples[6]);
    expect(calls(first, 'spawns.answer').single['params'], examples[5]);

    first.notify('spawns.ended', ended.toJson());
    await until(() => ends.length == 1);
    expect(ends.single.reason, 'desktop');
    first.notify('spawns.pending', examples[4]);
    await until(() => cards.length == 2);
    await first.disconnect();
    await until(() => link.status.phase == LinkPhase.retrying);
    expect(ends.last.toJson(), {'requestId': answer.requestId, 'reason': 'lost'});
    const latest = SpawnsAcceptParams(places: [SpawnsPlace(dir: '/latest')]);
    link.spawnsAccept(latest);
    link.poke();
    await until(() => link.spawnsListening == SpawnsListening.listening && connector.attempts == 2);
    final second = connector.transports.last;
    expect(calls(second, 'spawns.accept').single['params'], latest.toJson());
    await expectLater(
      link.spawnsAnswer(answer),
      throwsA(isA<RpcError>().having((e) => e.reason, 'reason', 'not_found')),
    );
    expect(calls(second, 'spawns.answer'), isEmpty);
    second.notify('spawns.pending', examples[4]);
    await until(() => cards.length == 3);
    await expectLater(link.spawnsAnswer(answer, card: cards[1]), throwsA(isA<RpcError>()));
    expect(calls(second, 'spawns.answer'), isEmpty);
    expect(jsonEncode(log.entries), isNot(contains(pending.children.single.prompt)));

    link.spawnsStop();
    await until(() => calls(second, 'spawns.stop').isNotEmpty);
    await second.disconnect();
    await until(() => connector.attempts == 3 && link.status.phase == LinkPhase.online);
    expect(calls(connector.transports.last, 'spawns.accept'), isEmpty);
  });

  for (final code in [-32601, 4001]) {
    test('old helper ($code) is probed only once per connection', () async {
      connector.create = (n) => transport(oldHelper: n == 1 ? code : null);
      link.spawnsAccept(accept);
      unawaited(link.start());
      await until(() => link.spawnsListening == SpawnsListening.unsupported);
      final first = connector.transports.single;
      link.spawnsStop();
      link.spawnsAccept(const SpawnsAcceptParams());
      expect(link.spawnsListening, SpawnsListening.unsupported);
      expect(calls(first, 'spawns.accept'), hasLength(1));
      expect(calls(first, 'spawns.stop'), isEmpty);
      await first.disconnect();
      await until(() => link.spawnsListening == SpawnsListening.listening);
      expect(calls(connector.transports.last, 'spawns.accept').single['params'], const SpawnsAcceptParams().toJson());
    });
  }

  test('a timed-out answer leaves the card available for retry', () async {
    final cards = <SpawnsPendingParams>[];
    link.spawnsPending.listen(cards.add);
    link.spawnsAccept(accept);
    unawaited(link.start());
    await until(() => link.spawnsListening == SpawnsListening.listening);
    final fake = connector.transports.single;
    final respond = fake.handler!;
    fake.handler = (j) {
      if (j['method'] != 'spawns.answer') respond(j);
    };
    fake.notify('spawns.pending', examples[4]);
    await until(() => cards.isNotEmpty);
    await expectLater(link.spawnsAnswer(answer, card: cards.single), throwsA(isA<TimeoutException>()));
    expect(link.status.phase, LinkPhase.online);
    fake.handler = respond;
    expect((await link.spawnsAnswer(answer, card: cards.single)).toJson(), examples[6]);
  });

  test('a rejected places update stops the listener with the old places', () async {
    link.spawnsAccept(accept);
    unawaited(link.start());
    await until(() => link.spawnsListening == SpawnsListening.listening);
    final fake = connector.transports.single;
    final respond = fake.handler!;
    fake.handler = (j) {
      if (j['method'] == 'spawns.accept') {
        fake.error(j, -32603, 'internal_error');
      } else {
        respond(j);
      }
    };
    link.spawnsAccept(const SpawnsAcceptParams());
    await until(() => calls(fake, 'spawns.stop').isNotEmpty);
    expect(link.spawnsListening, SpawnsListening.failed);
    expect(link.status.phase, LinkPhase.online);
  });

  test('an in-flight accept cannot override replacement in the same SSH chunk', () async {
    connector.create = (_) {
      final fake = FakeTransport();
      fake.handler = (j) {
        if (j['method'] != 'spawns.accept') return fake.respond(j);
        fake.output.add(
          utf8.encode(
            [
              jsonEncode({'jsonrpc': '2.0', 'id': j['id'], 'result': examples[1]}),
              jsonEncode({'jsonrpc': '2.0', 'method': 'spawns.state', 'params': state.toJson()}),
              '',
            ].join('\n'),
          ),
        );
      };
      return fake;
    };
    final notifications = <SpawnsStateParams>[];
    link.spawnsState.listen(notifications.add);
    link.spawnsAccept(accept);
    unawaited(link.start());
    await until(() => link.spawnsListening == SpawnsListening.replaced);
    link.spawnsAccept(const SpawnsAcceptParams());
    expect(notifications.single.toJson(), examples[8]);
    expect(calls(connector.transports.single, 'spawns.accept'), hasLength(1));
  });
}
