// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/service_link_host_test.dart
import 'dart:async';
import 'dart:convert';
import 'dart:isolate';
import 'dart:ui' show IsolateNameServer;

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/bridge.dart';
import 'package:phroura/service/link_host.dart';
import 'package:phroura/service/link_isolate.dart';
import 'package:phroura/service/live_shells.dart';
import 'package:phroura/service/notices.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/servers.dart' show sessionKey;
import 'package:phroura/state/shell.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/wire.dart';

const _key = 'PRIVATE-SENTINEL';
const _searchPath = '/search.jsonl';
const _searchHit = {'offset': 100, 'index': 1, 'kind': 'toolUse', 'tool': 'Read', 'match': 'login'};

JsonMap _snapshot(String state, [String? waiting, String? conversation]) => {
  'sessions': [
    {
      'name': 'ph-a-1',
      'id': r'$1',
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
  int _nextShellJob = 0;
  int? shellRunError;
  JsonMap? shellRunResult;
  bool holdShellRun = false, holdShellForward = false;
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
      case 'shell.run':
        if (holdShellRun) return;
        if (shellRunError case final int code) {
          emit({
            'jsonrpc': '2.0',
            'id': j['id'],
            'error': {
              'code': code,
              'message': p['command'],
              'data': {'reason': p['command']},
            },
          });
        } else if (shellRunResult case final reply?) {
          result(reply);
        } else {
          final job = 'sj_${++_nextShellJob}';
          notify('shell.job', {'job': job, 'state': 'running', 'output': '${p['command']} output\n'});
          result({'job': job, 'cwd': '/home/u/proj'});
        }
      case 'shell.cancel':
        result(<String, Object?>{});
        notify('shell.job', {'job': p['job'], 'state': 'canceled', 'elapsedMs': 2100, 'bytes': 0});
      case 'shell.forward':
        if (holdShellForward) return;
        result({'text': 'Forwarded ${p['job']}', 'file': '/home/u/.phroura/shell/out/job.txt'});
      case 'shell.complete':
        result({
          'cwd': '/home/u/completion',
          'env': 'login',
          'history': [
            {
              'command': 'git status',
              'match': [0, 1],
            },
          ],
          'commands': ['gio', 'git'],
        });
      case 'chat.files':
        result({
          'root': '/home/u/files',
          'files': [
            {
              'path': 'src/app.go',
              'match': [0, 4],
            },
          ],
          'complete': true,
        });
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

class _ShellsOnWire {
  _ShellsOnWire(List<String> servers) {
    host = LinkHost(
      connector: () => connector,
      toService: wired(service.add),
      toUi: wired((j) {
        ui.add(j);
        if (holdRunReplies && j['type'] == 'result' && optionalMap(j['result'])?.containsKey('job') == true) {
          held.add(j);
        } else {
          backends[j['server']]?.receive(j);
        }
      }),
    );
    for (final id in servers) {
      final backend = backends[id] = BridgeBackend(
        send: wired((j) {
          if (failForwardDelivery && j['op'] == 'shell.forward') throw StateError('fixture rejected delivery');
          host.receive({...j, 'server': id});
        }),
      );
      sources[id] = LiveShells(backend, now: DateTime.now);
    }
    host.receive(_configure(servers: servers.map(_server).toList()));
    addTearDown(() async {
      host.receive({'op': 'shutdown'});
      await host.closed;
      for (final source in sources.values) {
        source.dispose();
      }
      await Future.wait(backends.values.map((b) => b.dispose()));
    });
  }

  final _Connector connector = _Connector();
  late final LinkHost host;
  final backends = <String, BridgeBackend>{};
  final sources = <String, LiveShells>{};
  final ui = <JsonMap>[], service = <JsonMap>[], held = <JsonMap>[];
  bool holdRunReplies = false, failForwardDelivery = false;

  Future<void> online() => _until(() => backends.values.every((b) => b.status.value.phase == LinkPhase.online));

  QuickShell shell(String server) => MergedShells(() => sources).of(sessionKey(server, r'$1'));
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

JsonMap _server(String id, {String? name, bool link = true, String? host}) => {
  'id': id,
  'name': name ?? id,
  if (link)
    'link': {
      'host': host ?? '$id.invalid',
      'port': 22,
      'user': 'fixture',
      'key': _key,
      'hostKey': 'SHA256:fixture',
      'terminal': 'mobile test',
    },
};

JsonMap _configure({bool link = true, String lang = 'en', List<JsonMap>? servers}) => {
  'op': 'configure',
  'lang': lang,
  'configured': link,
  'servers': servers ?? [_server('dev', link: link)],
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
void _toNamedUi(JsonMap j) => wired((j) => IsolateNameServer.lookupPortByName(_uiName)?.send(j))(j);
void _linkEntry(LinkIsolateStart start) => runLinkHost(start, toUi: _toNamedUi, connector: _Connector.new);
void _shortProbeEntry(LinkIsolateStart start) =>
    runLinkHost(start, toUi: _toNamedUi, connector: _Connector.new, ownerProbe: const Duration(milliseconds: 300));
void _idle(Object? _) => ReceivePort();

void main() {
  test('LinkHost: configure, what each side is told, notices, language and shutdown', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: wired(ui.add), toService: service.add, connector: () => connector);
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
      'server': 'dev',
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
    expect(notice['server'], 'dev');
    expect(notice.containsKey('subText'), false);
    expect(ui.every((j) => j['server'] == 'dev'), true);
    expect(service.where((j) => j['type'] == 'phase').every((j) => j['server'] == 'dev'), true);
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
    final host = LinkHost(toUi: wired(ui.add), toService: service.add, connector: () => connector);
    final l = noticeL10n('en');
    String? body() => service.where((j) => j['type'] == 'ongoing').lastOrNull?['body'] as String?;
    host.receive({..._configure(), 'id': 1});
    await _until(() => body() == l.noticeWorkingCount('dev', 1));
    host.receive({'op': 'server', 'server': 'dev', 'name': 'hk box'});
    expect(body(), l.noticeWorkingCount('hk box', 1));
    host.receive({'op': 'shutdown', 'id': 2});
    await host.closed;
  });

  test('LinkHost: a notice calls the session what the interface\'s listing named it', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: wired(ui.add), toService: service.add, connector: () => connector);
    host.receive({..._configure(), 'id': 1});
    await _until(() => ui.any((j) => _phase(j) == 'online'));
    // A filtered listing says nothing of the conversations it leaves out.
    host.receive({
      'op': 'sessions.list',
      'server': 'dev',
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
      'server': 'dev',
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
    final host = LinkHost(toUi: wired(ui.add), toService: service.add, connector: () => connector);
    host.receive(_configure());
    await _until(() => ui.any((j) => _phase(j) == 'online'));
    host.receive({
      'op': 'openChat',
      'server': 'dev',
      'chat': 'chat_a',
      'agent': 'claude',
      'path': '/a',
      'maxRows': 200,
    });
    await _until(() => _subscribed(connector.transports.single).length == 1);

    // While the service reads what comes next, the old connection is closed:
    // a request is refused, a retry starts nothing, no phase is reported.
    host.receive({'op': 'halt', 'id': 1});
    await _until(() => service.any((j) => j['type'] == 'done' && j['id'] == 1));
    expect(connector.transports.single.closed, true);
    expect(_phase(ui.last), 'stopped');
    final phases = service.where((j) => j['type'] == 'phase').length;
    host.receive({'op': 'retry', 'server': 'dev'});
    host.receive({
      'op': 'chat.ready',
      'server': 'dev',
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

  test('a server not kept answers an upload: failed, under its server and upload', () {
    final out = <Map<String, Object?>>[];
    sendUnavailableServer({'op': 'upload', 'server': 'gone', 'upload': 'u1'}, out.add);
    expect(out, hasLength(1));
    expect(out.single['type'], 'uploadFailed');
    expect(out.single['server'], 'gone');
    expect(out.single['upload'], 'u1');
    expect(out.single['error'], isNotNull);
  });

  test('LinkHost: drop closes the link and leaves the notification alone', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: wired(ui.add), toService: service.add, connector: () => connector);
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

  test('LinkHost: routes same-session traffic and only replaces the server that was halted', () async {
    final ui = <JsonMap>[], service = <JsonMap>[];
    final connector = _Connector();
    final host = LinkHost(toUi: wired(ui.add), toService: service.add, connector: () => connector);
    addTearDown(() async {
      host.receive({'op': 'shutdown'});
      await host.closed;
    });
    const dev = 'dev', box = 'box';
    const id = 'request:1';
    Future<void> control(JsonMap command, int id) async {
      host.receive({...command, 'id': id});
      await _until(() => service.any((j) => j['type'] == 'done' && j['id'] == id && j['ok'] == true));
    }

    bool online(String id) => ui.any((j) => j['server'] == id && _phase(j) == 'online');
    List<JsonMap> notices() => service.where((j) => j['type'] == 'notice').map((j) => jsonMap(j['notice'])).toList();

    await control(_configure(servers: [_server(dev), _server(box)]), 1);
    await _until(() => online(dev) && online(box));
    expect(
      service.where((j) => j['type'] == 'phase' && j['phase'] == 'online').map((j) => j['server']),
      unorderedEquals([dev, box]),
    );
    final first = connector.transports.first, second = connector.transports.last;
    List<Object?> stepRequests(_Transport transport) => transport.calls
        .where((j) => j['method'] == 'turns.subscribe')
        .map((j) => jsonMap(j['params'])['steps'])
        .toList();
    host.receive({'op': 'uiLease', 'on': true});
    await _until(() => stepRequests(first).last == true && stepRequests(second).last == true);
    host.receive({'op': 'steps', 'server': dev, 'on': false});
    await _until(() => stepRequests(first).last == false);
    expect(stepRequests(second), [false, true]);
    host.receive({'op': 'steps', 'on': false});
    await _until(() => stepRequests(second).last == false);

    host.receive({'op': 'sessions.list', 'server': dev, 'id': id});
    host.receive({
      'op': 'sessions.list',
      'server': box,
      'id': id,
      'params': {'limit': 1},
    });
    await _until(() => ui.where((j) => j['type'] == 'result' && j['id'] == id).length == 2);
    expect(
      ui.where((j) => j['type'] == 'result' && j['id'] == id).map((j) => j['server']),
      unorderedEquals([dev, box]),
    );
    first.notify('tmux.changed', _snapshot('waiting', 'question', 'conv-1'));
    second.notify('tmux.changed', _snapshot('waiting', 'question', 'conv-1'));
    await _until(() => notices().length == 2);
    final devNotice = notices().singleWhere((j) => j['server'] == dev);
    final boxNotice = notices().singleWhere((j) => j['server'] == box);
    expect(devNotice['title'], 'Fix the login page');
    expect(boxNotice['title'], 'ph-a-1');
    expect(devNotice['subText'], dev);
    expect(boxNotice['subText'], box);
    expect(devNotice['id'], isNot(boxNotice['id']));

    host.receive({'op': 'openChat', 'server': box, 'chat': 'chat_a', 'agent': 'claude', 'path': '/a'});
    await _until(() => _subscribed(second).isNotEmpty);
    final boxPhases = service.where((j) => j['type'] == 'phase' && j['server'] == box).length;
    await control({
      'op': 'halt',
      'servers': [dev],
    }, 2);
    expect(first.closed, true);
    expect(second.closed, false);
    await control(
      _configure(
        servers: [
          _server(box),
          _server(dev, name: 'Dev box'),
        ],
      ),
      3,
    );
    await _until(() => connector.transports.length == 3 && _phase(ui.last) == 'online');
    expect(connector.targets.map((t) => t.host), ['dev.invalid', 'box.invalid', 'dev.invalid']);
    expect(service.where((j) => j['type'] == 'phase' && j['server'] == box).length, boxPhases);
    expect(second.closed, false);
    expect(_subscribed(second), ['/a']);
    expect(second.calls.map((j) => j['method']), isNot(contains('chat.unsubscribe')));
    host.receive({
      'op': 'chat.ready',
      'server': box,
      'id': 'retained:1',
      'params': const ChatReadyParams(agent: 'claude', session: 's').toJson(),
    });
    await _until(() => second.calls.any((j) => j['method'] == 'chat.ready'));
    await _until(() => ui.any((j) => j['id'] == 'retained:1' && j['server'] == box && j['result'] != null));
    host.receive({'op': 'tick', 'lang': 'en'});
    expect(ui.sublist(ui.length - 2).map((j) => j['server']), [box, dev]);
    connector.transports.last.notify('tmux.changed', _snapshot('waiting', 'question', 'conv-1'));
    await _until(() => notices().length == 3);
    expect(notices().last['title'], 'Fix the login page');
    expect(notices().last['subText'], 'Dev box');

    final removedTransport = connector.transports.last;
    await control(_configure(servers: [_server(box)]), 4);
    expect(removedTransport.closed, true);
    expect(second.closed, false);
    expect(ui.lastWhere((j) => j['server'] == dev && j['type'] == 'state')['status'], containsPair('phase', 'stopped'));
    final error = bridgeError(const LinkFailure('chat unavailable'));
    host.receive({'op': 'chat.ready', 'server': dev, 'id': id});
    expect(ui.last, {'type': 'result', 'id': id, 'server': dev, 'error': error});
    host.receive({'op': 'sync', 'server': dev});
    host.receive({'op': 'openChat', 'server': dev, 'chat': 'missing'});
    await _until(() => ui.last['type'] == 'chatError');
    expect(ui[ui.length - 2], {
      'type': 'state',
      'server': dev,
      'status': const LinkStatus(phase: LinkPhase.stopped).toJson(),
    });
    expect(ui.last, {'type': 'chatError', 'server': dev, 'chat': 'missing', 'error': error});

    await control(_configure(servers: [_server(box), _server(dev)]), 5);
    await _until(() => connector.transports.length == 4 && _phase(ui.last) == 'online');
    connector.transports.last.notify('tmux.changed', _snapshot('waiting', 'question', 'conv-1'));
    await _until(() => notices().length == 4);
    expect(notices().last['title'], 'ph-a-1');
    expect(ui.every((j) => j['server'] == dev || j['server'] == box), true);
  });

  test('quick shell runs, cancels, forwards and completes over each server’s bridge', () async {
    final wire = _ShellsOnWire(['dev', 'box']);
    await wire.online();
    final dev = wire.shell('dev'), box = wire.shell('box');
    final [first, second] = wire.connector.transports;
    const agent = AgentKind.claude;
    expect(wire.shell('dev'), same(dev));
    expect(dev.available, isTrue);
    expect(MergedShells(() => wire.sources).of(r'$1').available, isFalse);

    final devKey = dev.run('printf dev', agent: agent);
    final boxKey = box.run('printf box', agent: agent);
    await _until(() => dev.runs.single.job != null && box.runs.single.job != null);
    expect(dev.runs.single.job, 'sj_1');
    expect(box.runs.single.job, 'sj_1');
    expect(dev.runs.single.head, 'printf dev output\n');
    expect(box.runs.single.head, 'printf box output\n');
    expect(dev.dir, '/home/u/proj');
    expect(first.calls.singleWhere((j) => j['method'] == 'shell.run')['params'], {
      'session': 'ph-a-1',
      'agent': 'claude',
      'command': 'printf dev',
    });

    first.notify('shell.job', {'job': 'sj_1', 'state': 'done', 'exit': 0, 'output': 'end\n', 'elapsedMs': 120});
    await _until(() => dev.runs.single.ended);
    expect(dev.runs.single.state, ShellRunState.done);
    expect(dev.runs.single.head, 'printf dev output\nend\n');
    expect(dev.runs.single.exit, 0);
    expect(dev.runs.single.took, const Duration(milliseconds: 120));
    expect(box.runs.single.state, ShellRunState.running);
    expect(await dev.forward(devKey), 'Forwarded sj_1');
    expect(first.calls.singleWhere((j) => j['method'] == 'shell.forward')['params'], {'job': 'sj_1'});

    box.cancel(boxKey);
    await _until(() => box.runs.single.ended);
    expect(box.runs.single.state, ShellRunState.canceled);
    expect(second.calls.singleWhere((j) => j['method'] == 'shell.cancel')['params'], {'job': 'sj_1'});
    expect(first.calls.where((j) => j['method'] == 'shell.cancel'), isEmpty);
    expect(second.calls.where((j) => j['method'] == 'shell.forward'), isEmpty);

    final completion = await dev.complete('gi', agent: agent);
    expect(completion.history.single.command, 'git status');
    expect(completion.history.single.match, [0, 1]);
    expect(completion.commands, ['gio', 'git']);
    expect(completion.env, 'login');
    expect(dev.dir, '/home/u/completion');
    expect(first.calls.singleWhere((j) => j['method'] == 'shell.complete')['params'], {
      'session': 'ph-a-1',
      'agent': 'claude',
      'text': 'gi',
    });
    final files = await box.files('srcapp', agent: agent);
    expect(files.files.single.path, 'src/app.go');
    expect(files.files.single.match, [0, 4]);
    expect(box.dir, '/home/u/files');
    expect(second.calls.singleWhere((j) => j['method'] == 'chat.files')['params'], {
      'session': 'ph-a-1',
      'agent': 'claude',
      'query': 'srcapp',
    });

    dev.run('printf before disconnect', agent: agent);
    await _until(() => dev.runs.last.state == ShellRunState.running);
    await first.close();
    await _until(() => dev.runs.last.state == ShellRunState.lost);
    expect(dev.runs.last.stale, isTrue);
    expect(await dev.forward(devKey), isNull);
    expect(dev.runs.first.forward, ShellForward.gone);
    expect(box.runs.single.stale, isFalse);
    dev.run('printf offline', agent: agent);
    await _until(() => dev.runs.last.ended);
    expect(dev.runs.last.refusal, ShellRefusal.offline);

    final notices = jsonEncode(wire.service);
    for (final private in ['printf dev', 'printf box', '/home/u/proj', 'Forwarded sj_1', 'src/app.go']) {
      expect(notices, isNot(contains(private)));
    }
  });

  test('late shell.run reply becomes lost and leaves a reused job ID’s events for the new run', () async {
    final wire = _ShellsOnWire(['dev']);
    await wire.online();
    final shell = wire.shell('dev');
    final backend = wire.backends['dev']!;
    final first = wire.connector.transports.single;
    final oldConnection = backend.status.value.onlineSince;
    wire.holdRunReplies = true;

    shell.run('printf old', agent: AgentKind.codex);
    await _until(() => wire.held.length == 1);
    expect(shell.runs.single.state, ShellRunState.starting);
    expect(wire.ui.any((j) => j['type'] == 'shellJob' && jsonMap(j['event'])['job'] == 'sj_1'), isTrue);
    await first.close();
    await _until(() => backend.status.value.phase == LinkPhase.retrying);
    expect(shell.runs.first.state, ShellRunState.lost);
    expect(shell.runs.first.job, isNull);
    wire.host.receive({'op': 'retry', 'server': 'dev'});
    await wire.online();

    shell.run('printf new', agent: AgentKind.claude);
    await _until(() => wire.held.length == 2);
    final newTransport = wire.connector.transports.last;
    newTransport.notify('shell.job', {'job': 'sj_1', 'state': 'done', 'exit': 0});
    await _until(() => wire.ui.any((j) => j['type'] == 'shellJob' && jsonMap(j['event'])['state'] == 'done'));

    backend.receive(wire.held.first);
    await _until(() => shell.runs.first.job != null);
    expect(shell.runs.first.state, ShellRunState.lost);
    expect(shell.runs.first.job, 'sj_1');
    expect(shell.runs.first.stale, isTrue);
    expect(shell.runs.first.head, isEmpty);
    backend.receive(wire.held.last);
    await _until(() => shell.runs.last.ended);
    expect(shell.runs.last.state, ShellRunState.done);
    expect(shell.runs.last.job, 'sj_1');
    expect(shell.runs.last.head, 'printf new output\n');

    wired(wire.host.receive)({
      'op': 'shell.cancel',
      'id': 'delayed-cancel',
      'server': 'dev',
      'params': {'job': 'sj_1', 'onlineSince': oldConnection!.toIso8601String()},
    });
    await _until(() => wire.ui.any((j) => j['id'] == 'delayed-cancel' && j['error'] != null));
    expect(newTransport.calls.where((j) => j['method'] == 'shell.cancel'), isEmpty);
  });

  test('a dropped run acknowledgement and forward reply become lost and gone over the bridge', () async {
    final wire = _ShellsOnWire(['dev']);
    await wire.online();
    final shell = wire.shell('dev');
    final transport = wire.connector.transports.single;
    final key = shell.run('printf done', agent: AgentKind.claude);
    await _until(() => shell.runs.single.state == ShellRunState.running);
    transport.notify('shell.job', {'job': 'sj_1', 'state': 'done', 'exit': 0});
    await _until(() => shell.runs.single.ended);
    transport.holdShellRun = transport.holdShellForward = true;
    final forward = shell.forward(key);
    shell.run('printf missing', agent: AgentKind.claude);
    await _until(
      () =>
          transport.calls.where((j) => j['method'] == 'shell.run').length == 2 &&
          transport.calls.any((j) => j['method'] == 'shell.forward'),
    );
    expect(shell.runs.last.state, ShellRunState.starting);
    expect(shell.runs.first.forward, ShellForward.busy);

    await transport.close();
    await _until(() => wire.backends['dev']!.status.value.phase == LinkPhase.retrying);
    expect(shell.runs.last.state, ShellRunState.lost);
    expect(shell.runs.last.job, isNull);
    expect(shell.runs.last.refusal, isNull);
    expect(await forward, isNull);
    expect(shell.runs.first.forward, ShellForward.gone);
  });

  test('forward delivery failure while online is retryable on the same bridge', () async {
    final wire = _ShellsOnWire(['dev']);
    await wire.online();
    final shell = wire.shell('dev');
    final key = shell.run('pwd', agent: AgentKind.claude);
    await _until(() => shell.runs.single.state == ShellRunState.running);
    final transport = wire.connector.transports.single;
    transport.notify('shell.job', {'job': 'sj_1', 'state': 'done', 'exit': 0});
    await _until(() => shell.runs.single.ended);

    wire.failForwardDelivery = true;
    expect(await shell.forward(key), isNull);
    expect(wire.backends['dev']!.status.value.phase, LinkPhase.online);
    expect(shell.runs.single.forward, ShellForward.failed);
    expect(shell.runs.single.forwardable, isTrue);
    wire.failForwardDelivery = false;
    expect(await shell.forward(key), 'Forwarded sj_1');
    expect(shell.runs.single.forward, ShellForward.none);
    expect(transport.calls.where((j) => j['method'] == 'shell.forward'), hasLength(1));
  });

  test('foreground service stop invalidates an in-flight submission before the phase changes', () async {
    final wire = _ShellsOnWire(['dev']);
    await wire.online();
    final shell = wire.shell('dev');
    final backend = wire.backends['dev']!;
    final transport = wire.connector.transports.single..holdShellRun = true;
    shell.run('pwd', agent: AgentKind.claude);
    await _until(() => transport.calls.any((j) => j['method'] == 'shell.run'));
    backend.failPending(const LinkFailure('stopped'));
    await _until(() => shell.runs.single.ended);
    expect(backend.status.value.phase, LinkPhase.online);
    expect(shell.runs.single.state, ShellRunState.lost);
  });

  test('quick shell preserves refusal codes and keeps server error text off the wire', () async {
    final wire = _ShellsOnWire(['dev']);
    await wire.online();
    final shell = wire.shell('dev');
    final transport = wire.connector.transports.single;
    const refusals = {2006: ShellRefusal.busy, 3001: ShellRefusal.noDir, -32601: ShellRefusal.unsupported};
    for (final e in refusals.entries) {
      transport.shellRunError = e.key;
      shell.run('private command', agent: AgentKind.claude);
      await _until(() => shell.runs.last.ended);
      expect(shell.runs.last.refusal, e.value);
      expect(wire.ui.lastWhere((j) => j['type'] == 'result')['error'], {'kind': 'rpc', 'code': e.key});
    }
    transport.shellRunError = null;
    transport.shellRunResult = {'reason': 'noAgent'};
    shell.run('printf nobody', agent: AgentKind.claude);
    await _until(() => shell.runs.last.ended);
    expect(shell.runs.last.refusal, ShellRefusal.noAgent);
    transport.shellRunResult = {'job': false, 'cwd': '/home/u/proj'};
    shell.run('printf invalid reply', agent: AgentKind.claude);
    await _until(() => shell.runs.last.ended);
    expect(shell.runs.last.refusal, ShellRefusal.failed);
    transport.shellRunResult = {'job': '', 'cwd': ''};
    shell.run('printf empty reply', agent: AgentKind.claude);
    await _until(() => shell.runs.last.ended);
    expect(shell.runs.last.refusal, ShellRefusal.failed);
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
      addTearDown(worker.close);
      expect(await worker.request(_configure(servers: [_server('dev'), _server('box')])), true);
      await _until(() => ui.where((j) => _phase(j) == 'online').length == 2);
      await _until(() => service.where((j) => j['type'] == 'phase' && j['phase'] == 'online').length == 2);
      expect(ui.where((j) => _phase(j) == 'online').map((j) => j['server']), unorderedEquals(['dev', 'box']));
      worker.send({
        'op': 'chat.ready',
        'server': 'dev',
        'id': 'c:1',
        'params': const ChatReadyParams(agent: 'claude', session: 's').toJson(),
      });
      await _until(() => ui.any((j) => j['type'] == 'result' && j['id'] == 'c:1'));
      expect(jsonMap(ui.firstWhere((j) => j['id'] == 'c:1')['result'])['ready'], true);
      await worker.close();
      await worker.exited;
      await _until(() => ['dev', 'box'].every((id) => _phase(ui.lastWhere((j) => j['server'] == id)) == 'stopped'));
      expect(await worker.request({'op': 'drop'}), false);
      expect(jsonEncode([ui, service]), isNot(contains(_key)));
    });

    test('search and forward history cross the link isolate with typed results and RPC errors', () async {
      final worker = await LinkWorker.spawn((_) {}, entry: _linkEntry);
      addTearDown(worker.close);
      final backend = uiBackend = BridgeBackend(send: (j) => worker.send({...j, 'server': 'dev'}));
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
