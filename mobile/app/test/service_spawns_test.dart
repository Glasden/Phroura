import 'dart:async';
import 'dart:convert';
import 'dart:isolate';
import 'dart:ui' show IsolateNameServer;

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/android_platform.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/bridge.dart';
import 'package:phroura/service/link_host.dart';
import 'package:phroura/service/link_isolate.dart';
import 'package:phroura/service/live_spawns.dart';
import 'package:phroura/service/notices.dart';
import 'package:phroura/service/spawn_preferences.dart';
import 'package:phroura/service/storage.dart';
import 'package:phroura/service/task.dart';
import 'package:phroura/state/spawns.dart';
import 'package:phroura_core/phroura_core.dart';

const _request = 'rq_9f2c4e1a7b3d5f60819a2b3c4d5e6f70';
const _fp = '9c1d0b4e6f703f2a';
const _server = 'dev';
const _address = 'fixture@dev.invalid:22';
const _child = SpawnsPendingChild(
  name: 'auth',
  kind: 'codex',
  preset: 'impl',
  mode: 'tui',
  level: 'auto',
  fp: _fp,
  command: 'codex --new',
  system: 'new instructions',
  run: 'codex --new',
  cwd: '/home/u/proj',
  repo: '/home/u/proj/.git',
  outside: true,
  trustable: true,
);

JsonMap _pending({bool quiet = false, String session = 'ph-proj-2'}) => SpawnsPendingParams(
  requestId: _request,
  session: session,
  quiet: quiet,
  expiresAt: DateTime.utc(2026, 11, 22, 8, 11),
  children: [_child],
).toJson();

class _Transport extends ServeTransport {
  _Transport({this.announce = false});
  final bool announce;
  final output = StreamController<List<int>>();
  final exited = Completer<int?>();
  final calls = <JsonMap>[];
  int? answerError;
  bool holdAnswer = false;

  @override
  Stream<List<int>> get stdout => output.stream;
  @override
  Future<int?> get done => exited.future;
  @override
  String get hostKey => 'SHA256:fixture';

  void _emit(JsonMap j) => output.add(utf8.encode('${jsonEncode(j)}\n'));
  void notify(String method, JsonMap params) => _emit({'jsonrpc': '2.0', 'method': method, 'params': params});
  void end(String reason) => notify('spawns.ended', {'requestId': _request, 'reason': reason});
  Iterable<JsonMap> requests(String method) => calls.where((j) => j['method'] == method);

  @override
  void write(List<int> bytes) {
    final j = jsonMap(jsonDecode(utf8.decode(bytes)));
    calls.add(j);
    void reply(JsonMap result) => _emit({'jsonrpc': '2.0', 'id': j['id'], 'result': result});
    void error(int code) => _emit({
      'jsonrpc': '2.0',
      'id': j['id'],
      'error': {'code': code, 'message': 'fixture error'},
    });
    switch (j['method']) {
      case 'hello':
        reply({'protocol': 1});
      case 'tmux.subscribe':
        reply({
          'sessions': [
            {
              'id': r'$2',
              'name': 'ph-proj-2',
              'spawn': {'name': 'Fix login'},
            },
          ],
        });
      case 'spawns.accept':
        reply({'listening': true});
        if (announce && requests('spawns.accept').length == 1) notify('spawns.pending', _pending());
      case 'spawns.answer':
        if (holdAnswer) return;
        if (answerError case final code?) {
          error(code);
        } else {
          reply(
            const SpawnsAnswerResult(
              trusted: [SpawnsTrust(kind: 'codex', name: 'impl', fp: _fp)],
              places: [SpawnsPlace(repo: '/home/u/proj/.git')],
            ).toJson(),
          );
          end('allowed');
        }
      case 'mobile.heartbeat':
        error(-32601);
      default:
        reply({});
    }
  }

  @override
  Future<void> close() async {
    if (exited.isCompleted) return;
    exited.complete(null);
    unawaited(output.close());
  }
}

class _Connector extends ServeConnector {
  _Connector({this.announce = false});
  final bool announce;
  final transports = <_Transport>[];

  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    final transport = _Transport(announce: announce);
    transports.add(transport);
    return transport;
  }
}

JsonMap _configuration({String? encoded}) {
  final server = PhoneConfig(id: _server)
    ..host = 'dev.invalid'
    ..user = 'fixture'
    ..trustedKey = 'SHA256:fixture'
    ..activated = true;
  return configureServers(
    PhoneServers(servers: [server]),
    'fixture',
    lang: 'en',
    terminal: 'mobile',
    spawnData: {_server: encoded},
  );
}

Future<void> _until(bool Function() done) async {
  final watch = Stopwatch()..start();
  while (!done()) {
    if (watch.elapsed > const Duration(seconds: 5)) throw TimeoutException('condition timed out');
    await Future<void>.delayed(const Duration(milliseconds: 2));
  }
}

const _portName = 'phroura-test/spawns';
void _sendToUi(JsonMap j) => IsolateNameServer.lookupPortByName(_portName)?.send(j);
ServeConnector _announcingConnector() => _Connector(announce: true);
void _entry(LinkIsolateStart start) => runLinkHost(start, toUi: _sendToUi, connector: _announcingConnector);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('Android notification cancellation uses the exact id and tag', () async {
    const channel = MethodChannel('dexterous.com/flutter/local_notifications');
    final messenger = TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    final calls = <MethodCall>[];
    messenger.setMockMethodCallHandler(channel, (call) async {
      calls.add(call);
      return null;
    });
    addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
    await AndroidPlatform().cancelNotice(id: 0x20000000, tag: '$waitingChannel:dev:ph-proj-2');
    expect(calls.single.method, 'cancel');
    expect(calls.single.arguments, {'id': 0x20000000, 'tag': '$waitingChannel:dev:ph-proj-2'});
  });

  test('LinkHost spawns: settings, cards, answer results, notices, and reconnect', () async {
    final key = spawnStorageKey(_address);
    final saved = SpawnPreferences(
      enabled: false,
      trust: [
        SpawnTrust(
          kind: 'codex',
          name: 'impl',
          fp: '1111111111111111',
          fields: const {SpawnField.command: 'codex --old', SpawnField.system: 'old instructions'},
          at: DateTime.utc(2026, 11, 20),
        ),
      ],
    );
    final storage = MemoryStorage({key: saved.encode()});
    final service = <JsonMap>[];
    final connector = _Connector();
    late LinkHost host;
    final backend = BridgeBackend(send: (j) => host.receive({...j, 'server': _server}));
    host = LinkHost(
      toUi: backend.receive,
      toService: (j) {
        service.add(j);
        if (j['type'] == 'spawnSave') unawaited(storage.write(j['key'] as String, j['data'] as String));
      },
      connector: () => connector,
    );
    final source = LiveSpawns(storage);
    source.sync({_server: (address: _address, backend: backend)});
    addTearDown(() async {
      source.dispose();
      await backend.dispose();
      host.receive({'op': 'shutdown'});
      await host.closed;
    });

    host.receive(_configuration(encoded: await storage.read(key)));
    await _until(() => backend.status.value.phase == LinkPhase.online && source.state(_server) == StandinState.off);
    expect(source.enabled(_server), isFalse);
    final first = connector.transports.single;
    expect(first.requests('spawns.accept'), isEmpty);

    source.setEnabled(_server, true);
    await _until(() => source.state(_server) == StandinState.listening);
    expect(first.requests('spawns.accept').single['params'], saved.params.toJson());
    expect(SpawnPreferences.decode(await storage.read(key)).enabled, isTrue);

    first.notify('spawns.pending', _pending());
    await _until(() => source.cards.isNotEmpty);
    final card = source.cards.single;
    expect(card.sessionId, r'dev/$2');
    expect(card.children.single.changed, [SpawnField.command, SpawnField.system]);
    expect(source.cardOf(r'dev/$2'), same(card));
    final notice = jsonMap(service.singleWhere((j) => j['type'] == 'notice')['notice']);
    expect(notice['channel'], waitingChannel);
    expect(notice['title'], 'Fix login');
    expect(notice['body'], noticeL10n('en').spawnNoticeBody('codex/impl'));
    expect(notice['session'], card.session);

    first.answerError = -32603;
    expect(await source.answer(card, allow: true), SpawnAnswer.failed);
    expect(source.cards.single, same(card));

    first.answerError = null;
    expect(await source.answer(card, allow: true, trust: true, allowPlaces: true), SpawnAnswer.sent);
    expect(source.cards, isEmpty);
    expect(source.endOf(_request), SpawnEnd.allowed);
    expect(service.singleWhere((j) => j['type'] == 'spawnCancel'), {
      'type': 'spawnCancel',
      'id': notice['id'],
      'tag': '$waitingChannel:$_server:${card.session}',
    });
    final approved = SpawnPreferences.decode(await storage.read(key));
    expect(approved.trust.single.fp, _fp);
    expect(approved.trust.single.fields[SpawnField.command], _child.command);
    expect(approved.trust.single.at.isAfter(saved.trust.single.at), isTrue);
    expect(approved.places.single.repo, _child.repo);
    await _until(() => first.requests('spawns.accept').length == 2);
    expect(first.requests('spawns.accept').last['params'], approved.params.toJson());

    first.notify('spawns.pending', _pending(quiet: true, session: 'gone'));
    await _until(() => source.cards.isNotEmpty);
    expect(source.cards.single.sessionId, isNull);
    expect(source.cards.single.children.single.changed, isEmpty);
    expect(source.endOf(_request), isNull);
    expect(service.where((j) => j['type'] == 'notice'), hasLength(1));
    first.answerError = 3001;
    expect(await source.answer(source.cards.single, allow: false, trust: true), SpawnAnswer.gone);
    expect(jsonMap(first.requests('spawns.answer').last['params'])['trust'], isFalse);
    expect(source.cards, isEmpty);
    expect(source.endOf(_request), SpawnEnd.missing);
    expect(service.where((j) => j['type'] == 'spawnCancel'), hasLength(1));

    source.revokeTrust(_server, approved.trust.single);
    await _until(() => source.trusted(_server).isEmpty && first.requests('spawns.accept').length == 3);
    first.notify('spawns.pending', _pending(quiet: true));
    await _until(() => source.cards.isNotEmpty);
    final stale = source.cards.single;
    first.holdAnswer = true;
    final answering = source.answer(stale, allow: false);
    await _until(() => first.requests('spawns.answer').length == 4);
    await first.close();
    expect(await answering, SpawnAnswer.failed);
    await _until(() => backend.status.value.phase == LinkPhase.retrying);
    expect(source.state(_server), StandinState.idle);
    expect(source.cards, isEmpty);
    expect(source.endOf(_request), SpawnEnd.lost);

    source.revokePlace(_server, approved.places.single);
    host.receive({'op': 'poke'});
    await _until(() => connector.transports.length == 2 && source.state(_server) == StandinState.listening);
    final second = connector.transports.last;
    expect(second.requests('spawns.accept').single['params'], const SpawnsAcceptParams().toJson());
    second.notify('spawns.pending', _pending(quiet: true));
    await _until(() => source.cards.isNotEmpty);
    expect(await source.answer(stale, allow: false), SpawnAnswer.gone);
    expect(second.requests('spawns.answer'), isEmpty);
    second.end('future_reason');
    await _until(() => source.endOf(_request) == SpawnEnd.other);

    second.notify('spawns.state', {'listening': false, 'reason': 'replaced'});
    await _until(() => source.state(_server) == StandinState.replaced);
    source.setEnabled(_server, false);
    await _until(() => source.state(_server) == StandinState.off && second.requests('spawns.stop').isNotEmpty);
    final after = SpawnPreferences.decode(await storage.read(key));
    expect(after.enabled, isFalse);
    expect(after.trust, isEmpty);
    expect(after.places, isEmpty);
  });

  test('a real link isolate sends the card projection straight to the UI port', () async {
    final port = ReceivePort();
    expect(IsolateNameServer.registerPortWithName(port.sendPort, _portName), isTrue);
    addTearDown(() {
      IsolateNameServer.removePortNameMapping(_portName);
      port.close();
    });
    final service = <JsonMap>[];
    final worker = await LinkWorker.spawn(service.add, entry: _entry);
    addTearDown(worker.close);
    final backend = BridgeBackend(send: (j) => worker.send({...j, 'server': _server}));
    final source = LiveSpawns(MemoryStorage());
    source.sync({_server: (address: _address, backend: backend)});
    port.listen((message) {
      if (message is Map) backend.receive(message);
    });
    addTearDown(() async {
      source.dispose();
      await backend.dispose();
    });
    expect(await worker.request(_configuration()), isTrue);
    await _until(() => source.cards.isNotEmpty && source.state(_server) == StandinState.listening);
    expect(source.cards.single.sessionId, r'dev/$2');
    expect(await source.answer(source.cards.single, allow: true, trust: true, allowPlaces: true), SpawnAnswer.sent);
    await _until(() => service.any((j) => j['type'] == 'spawnSave'));
    final persisted = service.singleWhere((j) => j['type'] == 'spawnSave');
    expect(persisted['key'], spawnStorageKey(_address));
    expect(SpawnPreferences.decode(persisted['data'] as String).trust.single.fp, _fp);
    expect(service.where((j) => j['type'] == 'spawnCard'), isEmpty);
  });

  test('a different fingerprint always reads as changed', () {
    SpawnTrust trusted(String fp, Map<SpawnField, String> fields) =>
        SpawnTrust(kind: 'codex', name: 'impl', fp: fp, fields: fields, at: DateTime.utc(2026, 11, 20));
    final same = spawnFields(_child);
    expect(spawnChanged(null, _child), isEmpty);
    expect(spawnChanged(trusted(_fp, const {}), _child), isEmpty);
    // Only the payload passed to the agent changed.
    expect(spawnChanged(trusted('1111111111111111', {...same, SpawnField.systemPayload: '"old"'}), _child), [
      SpawnField.systemPayload,
    ]);
    // A record without the fields still says something changed.
    expect(spawnChanged(trusted('1111111111111111', const {}), _child), [SpawnField.other]);
  });

  test('an answer keeps only trust the card showed', () {
    final prefs = SpawnPreferences(enabled: true, trust: const []);
    final next = prefs.withAnswer(
      SpawnsAnswerResult(
        trusted: const [
          SpawnsTrust(kind: 'codex', name: 'impl', fp: _fp),
          SpawnsTrust(kind: 'codex', name: 'other', fp: '2222222222222222'),
        ],
        places: const [],
      ),
      const [_child],
      DateTime.utc(2026, 11, 22),
    );
    expect(next.trust.map((t) => t.name), ['impl']);
  });
}
