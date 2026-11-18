// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/service_link_host_test.dart
import 'dart:async';
import 'dart:convert';
import 'dart:isolate';
import 'dart:ui' show IsolateNameServer;

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/bridge.dart';
import 'package:phroura/service/link_host.dart';
import 'package:phroura/service/link_isolate.dart';
import 'package:phroura/service/notices.dart';
import 'package:phroura_core/phroura_core.dart';

const _key = 'PRIVATE-SENTINEL';
const _searchPath = '/search.jsonl';
const _searchHit = {'offset': 100, 'index': 1, 'kind': 'toolUse', 'tool': 'Read', 'match': 'login'};

JsonMap _snapshot(String state, [String? waiting, String? conversation]) => {
  'sessions': [
    {
      'name': 'ph-a-1',
      'windows': [
        {
          'panes': [
            {
              'id': '%1',
              'agent': {'kind': 'claude', 'state': state, 'waiting': ?waiting, 'sessionId': ?conversation},
            },
          ],
        },
      ],
    },
  ],
};

class _Transport extends ServeTransport {
  final output = StreamController<List<int>>();
  final exit = Completer<int?>();
  final calls = <JsonMap>[];
  JsonMap? _pendingSearch;
  bool closed = false;
  @override
  Stream<List<int>> get stdout => output.stream;
  @override
  Future<int?> get done => exit.future;
  @override
  String get hostKey => 'SHA256:fixture';
  void emit(JsonMap j) => output.add(utf8.encode('${jsonEncode(j)}\n'));
  void notify(String method, JsonMap params) => emit({'jsonrpc': '2.0', 'method': method, 'params': params});
  @override
  void write(List<int> bytes) {
    final j = jsonMap(jsonDecode(utf8.decode(bytes)));
    calls.add(j);
    final p = jsonMap(j['params']);
    void result(Object data) => emit({'jsonrpc': '2.0', 'id': j['id'], 'result': data});
    switch (j['method']) {
      case 'hello':
        result({'protocol': 1, 'home': '/home/test'});
      case 'tmux.subscribe':
        result(_snapshot('running'));
      case 'turns.subscribe':
        result({'panes': []});
      case 'chat.subscribe':
        result(<String, Object?>{});
        if (p['path'] == _searchPath) {
          notify('chat.rows', {'subscriptionId': p['subscriptionId'], 'reset': true, 'start': 0, 'end': 0, 'rows': []});
        }
      case 'chat.unsubscribe':
        result(<String, Object?>{});
      case 'chat.history':
        result({'start': p['after'], 'end': 130, 'rows': []});
      case 'chat.search':
        if (p['text'] == 'superseded') {
          _pendingSearch = j;
        } else {
          result({
            'hits': [_searchHit],
            'start': 10,
            'end': p['before'],
          });
          if (_pendingSearch case final pending?) {
            emit({
              'jsonrpc': '2.0',
              'id': pending['id'],
              'error': {
                'code': 2002,
                'message': 'cancelled',
                'data': {'reason': 'cancelled'},
              },
            });
            _pendingSearch = null;
          }
        }
      case 'chat.ready':
        result({'ready': true});
      case 'sessions.list':
        result({
          'sessions': [
            {'agent': 'claude', 'id': 'conv-1', 'cwd': '/home/test', 'title': 'Fix the login page'},
          ],
        });
      case 'sessions.search':
        if (p['text'] == 'old helper') {
          emit({
            'jsonrpc': '2.0',
            'id': j['id'],
            'error': {'code': -32601, 'message': 'unknown'},
          });
        } else {
          result({
            'conversations': [
              {
                'agent': 'claude',
                'id': 'conv-1',
                'cwd': '/home/test',
                'title': 'Fix the login page',
                'hits': [_searchHit],
                'more': true,
              },
            ],
            'next': p['cursor'],
          });
        }
      case 'mobile.heartbeat':
        emit({
          'jsonrpc': '2.0',
          'id': j['id'],
          'error': {'code': -32601, 'message': 'unknown'},
        });
    }
  }

  @override
  Future<void> close() async {
    if (closed) return;
    closed = true;
    if (!exit.isCompleted) exit.complete(null);
    unawaited(output.close());
  }
}

class _Connector extends ServeConnector {
  final transports = <_Transport>[];
  final targets = <SshTarget>[];
  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    targets.add(target);
    final t = _Transport();
    transports.add(t);
    return t;
  }
}

JsonMap _configure({bool link = true, String lang = 'en'}) => {
  'op': 'configure',
  'lang': lang,
  'server': 'dev',
  'configured': link,
  if (link)
    'link': {
      'host': 'fixture.invalid',
      'port': 22,
      'user': 'fixture',
      'key': _key,
      'hostKey': 'SHA256:fixture',
      'terminal': 'mobile test',
    },
};

Future<void> _until(bool Function() test) async {
  final watch = Stopwatch()..start();
  while (!test()) {
    if (watch.elapsed > const Duration(seconds: 5)) throw TimeoutException('condition timed out');
    await Future<void>.delayed(const Duration(milliseconds: 2));
  }
}

String? _phase(JsonMap j) =>
    j['type'] == 'state' || j['type'] == 'status' ? jsonMap(j['status'])['phase'] as String? : null;

List<String?> _subscribed(_Transport t) =>
    t.calls.where((c) => c['method'] == 'chat.subscribe').map((c) => jsonMap(c['params'])['path'] as String?).toList();

// The spawned entries below find the test's "interface" the way the phone's
// link isolate finds the real one: a port under a name.
const _uiName = 'phroura-test/link-isolate-ui';
void _toNamedUi(JsonMap j) => IsolateNameServer.lookupPortByName(_uiName)?.send(j);
void _linkEntry(LinkIsolateStart start) => runLinkHost(start, toUi: _toNamedUi, connector: _Connector.new);
void _shortProbeEntry(LinkIsolateStart start) =>
    runLinkHost(start, toUi: _toNamedUi, connector: _Connector.new, ownerProbe: const Duration(milliseconds: 300));
void _idle(Object? _) => ReceivePort();

void main() {
  test('LinkHost: configure, what each side is told, notices, language and shutdown', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: ui.add, toService: service.add, connector: () => connector);
    host.receive({..._configure(), 'id': 1});
    await _until(() => ui.any((j) => _phase(j) == 'online'));
    expect(connector.targets.single.privateKeyPem, _key);
    expect(service.where((j) => j['type'] == 'done').single, {'type': 'done', 'id': 1, 'ok': true});
    expect(
      service.where((j) => j['type'] == 'phase').map((j) => j['phase']),
      containsAllInOrder(['connecting', 'online']),
    );
    expect(service.lastWhere((j) => j['type'] == 'ongoing')['title'], noticeL10n('en').noticeConnected);

    // The interface asks through the same bridge as before.
    host.receive({
      'op': 'chat.ready',
      'id': 'c:1',
      'params': const ChatReadyParams(agent: 'claude', session: 's').toJson(),
    });
    await _until(() => ui.any((j) => j['type'] == 'result' && j['id'] == 'c:1'));
    expect(jsonMap(ui.firstWhere((j) => j['id'] == 'c:1')['result'])['ready'], true);

    // A notice is worded here and only handed over to be posted.
    connector.transports.single.notify('tmux.changed', _snapshot('waiting', 'question'));
    await _until(() => service.any((j) => j['type'] == 'notice'));
    final notice = jsonMap(service.firstWhere((j) => j['type'] == 'notice')['notice']);
    expect(notice['session'], 'ph-a-1');
    expect(notice['body'], noticeL10n('en').noticeQuestion);
    expect(service.lastWhere((j) => j['type'] == 'ongoing')['body'], noticeL10n('en').noticeWaitingCount('dev', 1));

    // The same text is not sent twice; a new language is.
    final before = service.where((j) => j['type'] == 'ongoing').length;
    host.receive({'op': 'tick', 'lang': 'en'});
    expect(service.where((j) => j['type'] == 'ongoing').length, before);
    host.receive({'op': 'tick', 'lang': 'zh'});
    expect(service.lastWhere((j) => j['type'] == 'ongoing')['title'], noticeL10n('zh').noticeConnected);
    expect(_phase(ui.last), 'online');

    // Without a link: the old one is closed and the notification says why.
    host.receive({..._configure(link: false), 'id': 2});
    await _until(() => service.any((j) => j['type'] == 'done' && j['id'] == 2));
    expect(connector.transports.single.closed, true);
    expect(_phase(ui.last), 'stopped');
    expect(service.lastWhere((j) => j['type'] == 'ongoing')['title'], noticeL10n('en').noticeUnconfigured);

    host.receive({..._configure(), 'id': 3});
    await _until(() => connector.transports.length == 2 && _phase(ui.last) == 'online');
    host.receive({'op': 'shutdown', 'id': 4});
    await host.closed;
    expect(service.last, {'type': 'done', 'id': 4, 'ok': true});
    expect(connector.transports.last.closed, true);
    expect(_phase(ui.last), 'stopped');
    final sent = ui.length;
    host.receive({'op': 'tick', 'lang': 'en'});
    expect(ui.length, sent);

    // Invariant 3: the key reaches the Link and nothing that leaves the host.
    expect(jsonEncode([ui, service]), isNot(contains(_key)));
  });

  test('LinkHost: renamed on the phone, the ongoing notification calls the server so', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: ui.add, toService: service.add, connector: () => connector);
    final l = noticeL10n('en');
    String? body() => service.where((j) => j['type'] == 'ongoing').lastOrNull?['body'] as String?;
    host.receive({..._configure(), 'id': 1});
    await _until(() => body() == l.noticeWorkingCount('dev', 1));
    host.receive({'op': 'server', 'server': 'hk box'});
    expect(body(), l.noticeWorkingCount('hk box', 1));
    host.receive({'op': 'shutdown', 'id': 2});
    await host.closed;
  });

  test('LinkHost: a notice calls the session what the interface\'s listing named it', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: ui.add, toService: service.add, connector: () => connector);
    host.receive({..._configure(), 'id': 1});
    await _until(() => ui.any((j) => _phase(j) == 'online'));
    // A filtered listing says nothing of the conversations it leaves out.
    host.receive({
      'op': 'sessions.list',
      'id': 'l:1',
      'params': SessionsListParams(agents: const ['codex']).toJson(),
    });
    await _until(() => ui.any((j) => j['type'] == 'result' && j['id'] == 'l:1'));
    final t = connector.transports.single;
    t.notify('tmux.changed', _snapshot('waiting', 'question', 'conv-1'));
    await _until(() => service.where((j) => j['type'] == 'notice').length == 1);
    t.notify('tmux.changed', _snapshot('running', null, 'conv-1'));
    // The interface lists the conversations through the host, as it does every few minutes.
    host.receive({
      'op': 'sessions.list',
      'id': 'l:2',
      'params': SessionsListParams(since: DateTime.utc(2026)).toJson(),
    });
    await _until(() => ui.any((j) => j['type'] == 'result' && j['id'] == 'l:2'));
    t.notify('tmux.changed', _snapshot('waiting', 'question', 'conv-1'));
    await _until(() => service.where((j) => j['type'] == 'notice').length == 2);
    final notices = service.where((j) => j['type'] == 'notice').map((j) => jsonMap(j['notice'])).toList();
    expect(notices.map((n) => n['title']), ['ph-a-1', 'Fix the login page']);
    expect(notices.map((n) => n['session']), ['ph-a-1', 'ph-a-1']);
    host.receive({'op': 'shutdown', 'id': 2});
    await host.closed;
  });

  test('LinkHost: a reload halts first, keeps the Chats and does not put settings back', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: ui.add, toService: service.add, connector: () => connector);
    host.receive(_configure());
    await _until(() => ui.any((j) => _phase(j) == 'online'));
    host.receive({'op': 'openChat', 'chat': 'chat_a', 'agent': 'claude', 'path': '/a', 'maxRows': 200});
    await _until(() => _subscribed(connector.transports.single).length == 1);

    // While the service reads what comes next, the old connection is closed:
    // a request is refused, a retry starts nothing, no phase is reported.
    host.receive({'op': 'halt', 'id': 1});
    await _until(() => service.any((j) => j['type'] == 'done' && j['id'] == 1));
    expect(connector.transports.single.closed, true);
    expect(_phase(ui.last), 'stopped');
    final phases = service.where((j) => j['type'] == 'phase').length;
    host.receive({'op': 'retry'});
    host.receive({
      'op': 'chat.ready',
      'id': 'c:1',
      'params': const ChatReadyParams(agent: 'claude', session: 's').toJson(),
    });
    await _until(() => ui.any((j) => j['type'] == 'result' && j['id'] == 'c:1'));
    expect(jsonMap(ui.firstWhere((j) => j['id'] == 'c:1')['error'])['kind'], 'link');
    await Future<void>.delayed(const Duration(milliseconds: 30));
    expect(connector.transports.length, 1);
    expect(service.where((j) => j['type'] == 'phase').length, phases);

    // The settings as the service read them, then one the user changed during
    // the rest of the reload: configure does not carry settings back in.
    host.receive({
      'op': 'settings',
      'settings': {'notifyWaiting': true},
    });
    host.receive({
      'op': 'settings',
      'settings': {'notifyWaiting': false},
    });
    host.receive({..._configure(), 'id': 2});
    await _until(() => connector.transports.length == 2 && _phase(ui.last) == 'online');
    // The Chat the interface had open is opened again on the new connection.
    await _until(() => _subscribed(connector.transports.last).length == 1);
    expect(_subscribed(connector.transports.last), ['/a']);
    connector.transports.last.notify('tmux.changed', _snapshot('waiting', 'question'));
    await _until(
      () => service.last['type'] == 'ongoing' && service.last['body'] == noticeL10n('en').noticeWaitingCount('dev', 1),
    );
    await Future<void>.delayed(const Duration(milliseconds: 30));
    expect(service.where((j) => j['type'] == 'notice'), isEmpty);
    host.receive({'op': 'shutdown'});
    await host.closed;
  });

  test('LinkHost: drop closes the link and leaves the notification alone', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: ui.add, toService: service.add, connector: () => connector);
    host.receive(_configure());
    await _until(() => ui.any((j) => _phase(j) == 'online'));
    final ongoing = service.where((j) => j['type'] == 'ongoing').length;
    host.receive({'op': 'halt'});
    host.receive({'op': 'drop', 'id': 1});
    await _until(() => service.any((j) => j['type'] == 'done'));
    expect(connector.transports.single.closed, true);
    expect(_phase(ui.last), 'stopped');
    expect(service.where((j) => j['type'] == 'ongoing').length, ongoing);
    host.receive({'op': 'shutdown'});
    await host.closed;
  });

  group('link isolate', () {
    late ReceivePort uiPort;
    late List<JsonMap> ui;
    BridgeBackend? uiBackend;
    setUp(() {
      uiPort = ReceivePort();
      ui = [];
      uiBackend = null;
      uiPort.listen((data) {
        ui.add(jsonMap(data));
        uiBackend?.receive(data);
      });
      IsolateNameServer.removePortNameMapping(_uiName);
      IsolateNameServer.registerPortWithName(uiPort.sendPort, _uiName);
    });
    tearDown(() {
      IsolateNameServer.removePortNameMapping(_uiName);
      uiPort.close();
    });

    test('runs the host in another isolate, acknowledges and closes', () async {
      final service = <JsonMap>[];
      final worker = await LinkWorker.spawn(service.add, entry: _linkEntry);
      expect(await worker.request(_configure()), true);
      await _until(() => ui.any((j) => _phase(j) == 'online'));
      await _until(() => service.any((j) => j['type'] == 'phase' && j['phase'] == 'online'));
      worker.send({
        'op': 'chat.ready',
        'id': 'c:1',
        'params': const ChatReadyParams(agent: 'claude', session: 's').toJson(),
      });
      await _until(() => ui.any((j) => j['type'] == 'result' && j['id'] == 'c:1'));
      expect(jsonMap(ui.firstWhere((j) => j['id'] == 'c:1')['result'])['ready'], true);
      await worker.close();
      await worker.exited;
      expect(_phase(ui.last), 'stopped');
      expect(await worker.request({'op': 'drop'}), false);
      expect(jsonEncode([ui, service]), isNot(contains(_key)));
    });

    test('search and forward history cross the link isolate with typed results and RPC errors', () async {
      final worker = await LinkWorker.spawn((_) {}, entry: _linkEntry);
      addTearDown(worker.close);
      final backend = uiBackend = BridgeBackend(send: worker.send);
      addTearDown(backend.dispose);
      expect(await worker.request(_configure()), true);
      await _until(() => backend.status.value.phase == LinkPhase.online);
      final chat = backend.openChat(agent: 'claude', path: _searchPath);
      await chat.updates.firstWhere((update) => update.reset).timeout(const Duration(seconds: 5));

      final history = await chat.history(after: 100);
      expect(history.start, 100);
      expect(history.end, 130);

      final cancelled = expectLater(
        chat.search(text: 'superseded'),
        throwsA(isA<RpcError>().having((e) => e.code, 'code', 2002).having((e) => e.reason, 'reason', 'cancelled')),
      );
      final search = await chat.search(text: 'login', scope: SearchScope.all, before: 130);
      expect(search.end, 130);
      expect(search.hits.single.tool, 'Read');
      expect(search.hits.single.match, 'login');
      await cancelled;

      final sessions = await backend.sessionsSearch(const SessionsSearchParams(text: 'login', cursor: 'page'));
      expect(sessions.conversations.single.record.id, 'conv-1');
      expect(sessions.conversations.single.hits.single.index, 1);
      expect(sessions.conversations.single.more, true);
      expect(sessions.next, 'page');
      await expectLater(
        backend.sessionsSearch(const SessionsSearchParams(text: 'old helper')),
        throwsA(isA<RpcError>().having((e) => e.code, 'code', -32601)),
      );
    });

    test('close does not wait past its grace, and what was pending completes false', () async {
      final worker = await LinkWorker.spawn((_) {}, entry: _linkEntry);
      expect(await worker.request(_configure()), true);
      await _until(() => ui.any((j) => _phase(j) == 'online'));
      final pending = worker.request({'op': 'poke'}); // Never acknowledged.
      final watch = Stopwatch()..start();
      await worker.close(grace: Duration.zero);
      await worker.exited;
      expect(watch.elapsed, lessThan(const Duration(seconds: 2)));
      expect(await pending, false);
    });

    test('stays while the isolate that spawned it answers', () async {
      final worker = await LinkWorker.spawn((_) {}, entry: _shortProbeEntry);
      await Future<void>.delayed(const Duration(milliseconds: 700));
      expect(await worker.request(_configure()), true);
      await _until(() => ui.any((j) => _phase(j) == 'online'));
      await worker.close();
    });

    Future<({SendPort port, Future<Object?> exited})> spawnOwnedBy(
      Isolate owner,
      void Function(LinkIsolateStart) entry,
    ) async {
      final inbox = ReceivePort(), exit = ReceivePort();
      addTearDown(inbox.close);
      addTearDown(exit.close);
      final exited = exit.first;
      await Isolate.spawn(entry, (service: inbox.sendPort, owner: owner.controlPort), onExit: exit.sendPort);
      final port = await inbox.firstWhere((m) => m is SendPort) as SendPort;
      return (port: port, exited: exited);
    }

    test('ends by itself when the isolate it belongs to is gone', () async {
      final owner = await Isolate.spawn(_idle, null);
      final link = await spawnOwnedBy(owner, _linkEntry);
      link.port.send(_configure());
      await _until(() => ui.any((j) => _phase(j) == 'online'));
      owner.kill(priority: Isolate.immediate);
      await link.exited.timeout(const Duration(seconds: 5));
      expect(_phase(ui.last), 'stopped');
    });

    test('ends by itself when that isolate was gone before it could watch', () async {
      final owner = await Isolate.spawn(_idle, null);
      final gone = ReceivePort();
      owner.addOnExitListener(gone.sendPort);
      owner.kill(priority: Isolate.immediate);
      await gone.first;
      final link = await spawnOwnedBy(owner, _shortProbeEntry);
      await link.exited.timeout(const Duration(seconds: 5));
    });
  });
}
