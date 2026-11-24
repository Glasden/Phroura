// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/service_bridge_test.dart
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart' show Uint8List;
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/bridge.dart';
import 'package:phroura/service/live_prompts.dart';
import 'package:phroura/service/local_backend.dart';
import 'package:phroura/state/prompt.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/wire.dart';

class _Log implements EventSink {
  @override
  void add(String kind, [JsonMap data = const {}]) {}
}

class _UploadFile implements UploadFile {
  _UploadFile(this.gate);
  final Completer<void>? gate;
  int bytes = 0;
  bool closed = false;
  @override
  Future<void> write(Uint8List data, int offset) async {
    bytes += data.length;
    await gate?.future;
  }

  @override
  Future<void> close() async {
    closed = true;
    if (gate != null && !gate!.isCompleted) gate!.complete();
  }
}

class _UploadSftp implements UploadSftp {
  final entries = <String, UploadEntry>{};
  final files = <String, _UploadFile>{};
  final removed = <String>[];
  bool block = false;
  @override
  Future<String> absolute(String path) async => '/home/test';
  @override
  Future<UploadEntry?> lstat(String path) async => entries[path];
  @override
  Future<void> mkdir(String path) async {
    entries[path] = UploadEntry.directory;
  }

  @override
  Future<UploadFile> createExclusive(String path) async {
    if (entries.containsKey(path)) throw const UploadConflict();
    entries[path] = UploadEntry.file;
    return files[path] = _UploadFile(block ? Completer<void>() : null);
  }

  @override
  Future<void> remove(String path) async {
    removed.add(path);
    entries.remove(path);
  }
}

class _Transport extends ServeTransport {
  final sftp = _UploadSftp();
  @override
  Future<UploadSftp> uploadSftp() async => sftp;
  final output = StreamController<List<int>>();
  final exit = Completer<int?>();
  final calls = <JsonMap>[];
  final chatIds = <String>[];
  bool ignore = false, closed = false, failUnsubscribe = false;
  JsonMap modelResult = {'sent': true, 'command': '/effort max'};
  JsonMap fillResult = {'sent': true};
  JsonMap sendNowResult = {'sent': true};
  JsonMap withdrawResult = {'withdrawn': []};
  JsonMap? fillError;
  @override
  Stream<List<int>> get stdout => output.stream;
  @override
  Future<int?> get done => exit.future;
  @override
  String get hostKey => 'SHA256:fixture';
  void emit(JsonMap j) => output.add(utf8.encode('${jsonEncode(j)}\n'));
  void result(JsonMap j, Object data) => emit({'jsonrpc': '2.0', 'id': j['id'], 'result': data});
  @override
  void write(List<int> bytes) {
    final j = jsonMap(jsonDecode(utf8.decode(bytes)));
    calls.add(j);
    if (ignore) return;
    final p = optionalMap(j['params']) ?? {};
    switch (j['method']) {
      case 'hello':
        result(j, {'protocol': 1, 'home': '/home/test', 'helper': 'fixture'});
      case 'tmux.subscribe':
        result(j, {'sessions': []});
      case 'turns.subscribe':
        result(j, {'panes': []});
      case 'launch.get':
        result(j, {
          'agents': [
            {
              'kind': 'codex',
              'command': 'wrapper codex',
              'resume': 'resume {id}',
              'roots': ['~/records'],
              'source': 'terminal',
            },
          ],
          'order': ['codex'],
        });
      case 'launch.start':
        if (p['cwd'] == '/missing') {
          emit({
            'jsonrpc': '2.0',
            'id': j['id'],
            'error': {
              'code': 3001,
              'message': 'private server text',
              'data': {'reason': 'not_found'},
            },
          });
        } else {
          result(j, {'name': 'ph-project-2'});
        }
      case 'tmux.killSession':
        result(j, {});
      case 'sessions.list':
        result(j, {
          'sessions': [
            {'agent': 'claude', 'id': 's1', 'title': 'Test'},
          ],
        });
      case 'chat.image':
        result(j, {
          'mediaType': 'image/png',
          'size': 3,
          'from': 0,
          'data': base64Encode([1, 2, 3]),
          'eof': true,
        });
      case 'chat.subscribe':
        final id = p['subscriptionId'] as String;
        chatIds.add(id);
        result(j, {});
        rows(id, 0, reset: true);
      case 'chat.unsubscribe':
        if (failUnsubscribe) {
          emit({
            'jsonrpc': '2.0',
            'id': j['id'],
            'error': {'code': -32603, 'message': 'internal'},
          });
        } else {
          result(j, {});
        }
      case 'chat.history':
        result(j, {'start': 2, 'rows': []});
      case 'chat.ready':
        result(j, {'ready': true});
      case 'chat.prompt':
        emit({
          'jsonrpc': '2.0',
          'id': j['id'],
          'error': {
            'code': 3001,
            'message': 'do not forward server text',
            'data': {'reason': 'missing'},
          },
        });
      case 'chat.send':
        result(j, {'sent': true, if (p['running'] != null) 'queued': true});
      case 'chat.sendNow':
        result(j, sendNowResult);
      case 'chat.withdraw':
        result(j, withdrawResult);
      case 'chat.fill':
        final error = fillError;
        if (error == null) {
          result(j, fillResult);
        } else {
          emit({'jsonrpc': '2.0', 'id': j['id'], 'error': error});
        }
      case 'chat.model':
        result(j, modelResult);
      case 'chat.models':
        result(j, {
          'models': [
            {
              'id': 'gpt-6.1-sol',
              'name': 'Sol',
              'efforts': ['high', 'ultra'],
              'defaultEffort': 'high',
            },
            {
              'id': 'bad id',
              'efforts': ['high'],
            },
          ],
        });
      case 'mobile.heartbeat':
        emit({
          'jsonrpc': '2.0',
          'id': j['id'],
          'error': {'code': -32601, 'message': 'unknown'},
        });
    }
  }

  void rows(String id, int end, {bool reset = false, JsonMap? queue}) => emit({
    'jsonrpc': '2.0',
    'method': 'chat.rows',
    'params': {'subscriptionId': id, 'reset': reset, 'start': 0, 'end': end, 'rows': [], 'queue': ?queue},
  });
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
  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    final t = _Transport();
    transports.add(t);
    return t;
  }
}

Future<void> _until(bool Function() test) async {
  final watch = Stopwatch()..start();
  while (!test()) {
    if (watch.elapsed > const Duration(seconds: 2)) throw TimeoutException('condition timed out');
    await Future<void>.delayed(const Duration(milliseconds: 2));
  }
}

LocalBackend _local(_Connector connector) => LocalBackend(
  Link(
    target: const SshTarget(host: 'fixture.invalid', user: 'fixture', privateKeyPem: 'fixture'),
    log: _Log(),
    connector: connector,
    options: const LinkOptions(
      heartbeatInterval: Duration(hours: 1),
      backoffMin: Duration(hours: 1),
      backoffMax: Duration(hours: 1),
    ),
  ),
);

void main() {
  test('queue actions and queue-only updates cross both bridge halves', () async {
    final connector = _Connector();
    final backend = _local(connector);
    addTearDown(backend.dispose);
    await _until(() => backend.status.value.phase == LinkPhase.online);
    final transport = connector.transports.single;
    final chat = backend.openChat(agent: 'codex', path: '/rollout', session: 'ph-codex');
    final updates = <ChatUpdate>[];
    final sub = chat.updates.listen(updates.add);
    addTearDown(sub.cancel);
    await _until(() => updates.isNotEmpty);

    expect(updates.single.queue, isNull);
    const queue = {
      'items': [
        {'text': 'follow up', 'when': 'turn', 'withdrawable': true},
      ],
    };
    transport.rows(transport.chatIds.single, 0, queue: queue);
    await _until(() => updates.length == 2);
    expect(updates.last.queue?.toJson(), queue);
    expect(updates.last.rows, isEmpty);
    transport.rows(transport.chatIds.single, 0, queue: {'items': []});
    await _until(() => updates.length == 3);
    expect(updates.last.queue!.items, isEmpty);

    final running = await backend.chatSend(
      const ChatSendParams(agent: 'codex', session: 'ph-codex', text: 'follow up', running: 'turn'),
    );
    expect((running.sent, running.queued), (true, true));
    expect(jsonMap(transport.calls.last['params'])['running'], 'turn');

    const target = ChatQueueParams(agent: 'codex', session: 'ph-codex', transcriptPath: '/rollout');
    transport.sendNowResult = {'sent': false, 'reason': 'empty'};
    expect((await backend.chatSendNow(target)).reason, 'empty');
    expect(transport.calls.last['method'], 'chat.sendNow');
    expect(transport.calls.last['params'], target.toJson());

    transport.withdrawResult = {
      'withdrawn': ['first', 'second'],
      'left': true,
      'reason': 'waiting',
    };
    final timers = <Duration>[];
    final pulled = await runZoned(
      () => backend.chatWithdraw(target),
      zoneSpecification: ZoneSpecification(
        createTimer: (self, parent, zone, duration, callback) {
          timers.add(duration);
          return parent.createTimer(zone, duration, callback);
        },
      ),
    );
    expect(pulled.toJson(), transport.withdrawResult);
    expect(transport.calls.last['method'], 'chat.withdraw');
    expect(transport.calls.last['params'], target.toJson());
    expect(timers, contains(backend.timeout + const Duration(seconds: 32)));
  });

  test('prompt fill crosses both bridge halves and preserves replies and fallback reasons', () async {
    final connector = _Connector();
    final backend = _local(connector);
    addTearDown(backend.dispose);
    await _until(() => backend.status.value.phase == LinkPhase.online);
    backend.receive({
      'type': 'snapshot',
      'snapshot': const TmuxSnapshot(
        sessions: [
          TmuxSession(
            id: r'$1',
            name: 'ph-web-1',
            windows: [
              TmuxWindow(
                panes: [TmuxPane(agent: PaneAgent(kind: 'claude'))],
              ),
            ],
          ),
        ],
      ).toJson(),
    });
    final prompts = LivePrompts(backend: backend);
    addTearDown(prompts.dispose);
    final t = connector.transports.single;
    final token = 'a' * 64;
    const text = '自定义回答\n第二行';
    Future<Sent> fill() => prompts.fill(r'$1', token: token, text: text);

    expect((await fill()).sent, isTrue);
    expect(t.calls.singleWhere((j) => j['method'] == 'chat.fill')['params'], {
      'session': 'ph-web-1',
      'agent': 'claude',
      'token': token,
      'text': text,
    });
    t.fillResult = {'sent': false, 'reason': 'unconfirmed', 'pasted': true};
    final unconfirmed = await fill();
    expect(unconfirmed.reason, NotSent.unconfirmed);
    expect(unconfirmed.pasted, isTrue);
    t.fillResult = {'sent': false, 'reason': 'noInput'};
    expect((await fill()).reason, NotSent.noInput);

    t.fillError = {'code': -32601, 'message': 'unknown method'};
    expect((await fill()).reason, NotSent.noInput);
    t.fillError = {
      'code': 4001,
      'message': 'unsupported',
      'data': {'reason': 'unsupported'},
    };
    // A failed tmux read, not a box without input.
    expect((await fill()).reason, NotSent.other);
    t.fillError = {'code': -32603, 'message': 'internal'};
    expect((await fill()).reason, NotSent.other);
    expect(t.calls.where((j) => j['method'] == 'chat.keys' || j['method'] == 'chat.send'), isEmpty);

    await t.close();
    await _until(() => backend.status.value.phase == LinkPhase.retrying);
    expect((await fill()).reason, NotSent.offline);
    expect(t.calls.where((j) => j['method'] == 'chat.fill'), hasLength(6));
  });

  test('launch and close preserve typed requests and errors over both bridge halves', () async {
    final connector = _Connector();
    final live = _local(connector);
    try {
      await _until(() => live.status.value.phase == LinkPhase.online);
      final launch = await live.launchGet();
      expect(launch.order, ['codex']);
      expect(launch.agents.single.roots, ['~/records']);
      const params = LaunchStartParams(agent: 'codex', cwd: '/project', resume: 'record', cols: 120, rows: 36);
      expect((await live.launchStart(params)).name, 'ph-project-2');
      final killed = TmuxKillSessionParams(name: 'ph-project-2', id: r'$7', created: DateTime.utc(2026, 11, 17));
      await live.tmuxKillSession(killed);
      final calls = connector.transports.single.calls;
      expect(calls.singleWhere((c) => c['method'] == 'launch.start')['params'], params.toJson());
      expect(calls.singleWhere((c) => c['method'] == 'tmux.killSession')['params'], {
        'name': 'ph-project-2',
        'id': r'$7',
        'created': '2026-11-17T00:00:00Z',
      });
      await expectLater(
        live.launchStart(const LaunchStartParams(agent: 'codex', cwd: '/missing')),
        throwsA(isA<RpcError>().having((e) => e.code, 'code', 3001).having((e) => e.reason, 'reason', 'not_found')),
      );
    } finally {
      await live.dispose();
    }
  });
  test('upload wire pairs progress, result, cancellation and deletion over LocalBackend', () async {
    final temp = await Directory.systemTemp.createTemp('ph-bridge-upload-');
    final file = await File('${temp.path}/a').writeAsBytes([1, 2, 3]);
    final connector = _Connector();
    final live = _local(connector);
    try {
      await _until(() => live.status.value.phase == LinkPhase.online);
      final upload = live.upload(localPath: file.path, name: 'photo.jpg', day: '20261114');
      final progress = <int>[];
      final sub = upload.progress.listen(progress.add);
      final path = await upload.result;
      expect(path, '/home/test/.phroura/uploads/20261114/photo.jpg');
      await _until(() => progress.isNotEmpty);
      expect(progress.last, 3);
      await expectLater(
        live.request('removeUpload', {'path': path, 'hostKey': 'other-server'}),
        throwsA(isA<LinkFailure>()),
      );
      expect(connector.transports.single.sftp.removed, isEmpty);
      await live.removeUpload(path);
      expect(connector.transports.single.sftp.removed, [path]);
      await sub.cancel();
      final sftp = connector.transports.single.sftp..block = true;
      final pending = live.upload(localPath: file.path, name: 'pending', day: '20261114');
      final check = expectLater(pending.result, throwsA(isA<UploadCancelled>()));
      await _until(() => sftp.files.values.any((f) => !f.closed && f.bytes > 0));
      await pending.cancel();
      await check;
      expect(sftp.removed.last, '/home/test/.phroura/uploads/20261114/pending');
    } finally {
      await live.dispose();
      await temp.delete(recursive: true);
    }
  });
  for (final detach in ['dispose', 'attach', 'new client']) {
    test('service cancels UI uploads on $detach', () async {
      final temp = await Directory.systemTemp.createTemp('ph-bridge-detach-');
      final file = await File('${temp.path}/a').writeAsBytes([1]);
      final connector = _Connector();
      final live = _local(connector);
      try {
        await _until(() => live.status.value.phase == LinkPhase.online);
        final sftp = connector.transports.single.sftp..block = true;
        final upload = live.upload(localPath: file.path, name: 'pending', day: '20261114');
        final check = expectLater(upload.result, throwsA(isA<UploadCancelled>()));
        await _until(() => sftp.files.values.any((f) => f.bytes > 0));
        // Resuming the same UI while the chooser was open keeps its upload.
        live.sync();
        await Future<void>.delayed(Duration.zero);
        expect(sftp.files.values.single.closed, false);
        switch (detach) {
          case 'dispose':
            await live.dispose();
          case 'attach':
            await live.bridge.attach(live.link);
          case 'new client':
            await live.bridge.receive({'op': 'sync', 'client': 'replacement', 'uploads': [], 'chats': []});
        }
        await check;
        await _until(() => sftp.removed.isNotEmpty);
        expect(sftp.files.values.single.closed, true);
      } finally {
        if (detach != 'dispose') await live.dispose();
        await temp.delete(recursive: true);
      }
    });
  }
  test('upload errors survive codec, late events are ignored and disposed backend fails', () async {
    final sent = <JsonMap>[];
    final backend = BridgeBackend(send: sent.add);
    final upload = backend.upload(localPath: '/cache/a', name: 'a', day: '20261114');
    final check = expectLater(upload.result, throwsA(isA<LinkFailure>()));
    backend.receive({
      'type': 'uploadFailed',
      'upload': sent.single['upload'],
      'error': bridgeError(const LinkFailure('connection lost')),
    });
    await check;
    backend.receive({'type': 'uploadProgress', 'upload': sent.single['upload'], 'bytes': 9});
    expect(readBridgeError(bridgeError(const UploadCancelled())), isA<UploadCancelled>());
    await backend.dispose();
    await expectLater(
      backend.upload(localPath: '/cache/a', name: 'a', day: '20261114').result,
      throwsA(isA<LinkFailure>()),
    );
  });
  test('wire request IDs pair out-of-order and ignore duplicate replies', () async {
    final sent = <JsonMap>[];
    final backend = BridgeBackend(send: sent.add);
    final a = backend.request('a'), b = backend.request('b');
    backend.receive(
      jsonDecode(
        jsonEncode({
          'type': 'result',
          'id': sent[1]['id'],
          'result': {'n': 2},
        }),
      ),
    );
    backend.receive({
      'type': 'result',
      'id': sent[0]['id'],
      'result': {'n': 1},
    });
    expect(await a, {'n': 1});
    expect(await b, {'n': 2});
    backend.receive({'type': 'result', 'id': sent[0]['id'], 'result': {}});
    await backend.dispose();
  });
  test('timeout and offline status fail requests; late replies cannot match newer IDs', () async {
    final sent = <JsonMap>[];
    final backend = BridgeBackend(send: sent.add, timeout: const Duration(milliseconds: 10));
    await expectLater(
      backend.request('never'),
      throwsA(isA<LinkFailure>().having((e) => e.reason, 'reason', 'request timed out')),
    );
    final check = expectLater(backend.request('pending'), throwsA(isA<LinkFailure>()));
    backend.receive({'type': 'status', 'status': const LinkStatus(phase: LinkPhase.retrying).toJson()});
    await check;
    final after = backend.request('after');
    backend.receive({
      'type': 'result',
      'id': sent[1]['id'],
      'result': {'stale': true},
    });
    backend.receive({
      'type': 'result',
      'id': sent.last['id'],
      'result': {'fresh': true},
    });
    expect(await after, {'fresh': true});
    await backend.dispose();
  });
  test('a restarted UI cannot reuse request or Chat identities', () async {
    final first = <JsonMap>[], second = <JsonMap>[];
    final a = BridgeBackend(send: first.add), b = BridgeBackend(send: second.add);
    final pendingA = a.request('read'), pendingB = b.request('read');
    expect(first.single['id'] == second.single['id'], false);
    b.receive({
      'type': 'result',
      'id': first.single['id'],
      'result': {'stale': true},
    });
    a.receive({'type': 'result', 'id': first.single['id'], 'result': {}});
    b.receive({
      'type': 'result',
      'id': second.single['id'],
      'result': {'fresh': true},
    });
    expect(await pendingA, isEmpty);
    expect(await pendingB, {'fresh': true});
    a.openChat(agent: 'claude', path: '/a');
    b.openChat(agent: 'claude', path: '/b');
    expect(first.last['chat'] == second.last['chat'], false);
    await a.dispose();
    await b.dispose();
  });

  test('image response preserves typed bytes without base64 or another byte copy', () async {
    final sent = <JsonMap>[];
    final backend = BridgeBackend(send: sent.add);
    final chat = backend.openChat(agent: 'claude', path: '/fixture');
    final bytes = Uint8List.fromList([1, 2, 3]);
    final image = chat.image(offset: 42, toolId: 'tool1', index: 2);
    final request = sent.last;
    expect(request['op'], 'chat.image');
    expect(jsonMap(request['params'])['index'], 2);
    backend.receive({
      'type': 'result',
      'id': request['id'],
      'result': {'mediaType': 'image/png', 'bytes': bytes},
    });
    expect(identical((await image)!.bytes, bytes), true);
    final missing = chat.image(offset: 43, index: 0);
    backend.receive({'type': 'result', 'id': sent.last['id'], 'result': {}});
    expect(await missing, null);
    await backend.dispose();
  });

  testWidgets('steps lease expires without UI sync and can be renewed', (tester) async {
    final bridge = LinkBridge((_) {}, leaseDuration: const Duration(seconds: 45));
    await bridge.receive({'op': 'steps', 'on': true});
    expect(bridge.steps, true);
    await tester.pump(const Duration(seconds: 30));
    await bridge.receive({'op': 'uiLease', 'on': true});
    await tester.pump(const Duration(seconds: 30));
    expect(bridge.steps, true);
    await tester.pump(const Duration(seconds: 15));
    expect(bridge.steps, false);
    await bridge.dispose();
  });

  test('error codec forwards known fields only', () {
    final rpc = readBridgeError(jsonDecode(jsonEncode(bridgeError(const RpcError(3001, 'missing')))));
    expect(rpc, isA<RpcError>().having((e) => e.code, 'code', 3001).having((e) => e.reason, 'reason', 'missing'));
    expect(jsonEncode(bridgeError(Exception('PRIVATE-SENTINEL'))), isNot(contains('PRIVATE-SENTINEL')));
    expect(readBridgeError(bridgeError(UnsupportedError('hidden'))), isA<UnsupportedError>());
  });
  test('LocalBackend with core fake transport: RPC, Chat dispatch, sync and disconnect', () async {
    final connector = _Connector();
    final link = Link(
      target: const SshTarget(host: 'fixture.invalid', user: 'fixture', privateKeyPem: 'fixture'),
      log: _Log(),
      connector: connector,
      options: const LinkOptions(
        heartbeatInterval: Duration(hours: 1),
        requestTimeout: Duration(milliseconds: 100),
        backoffMin: Duration(hours: 1),
        backoffMax: Duration(hours: 1),
      ),
    );
    final backend = LocalBackend(link, timeout: const Duration(milliseconds: 150));
    addTearDown(backend.dispose);
    await _until(() => backend.status.value.phase == LinkPhase.online);
    expect(backend.status.value.hello?['home'], '/home/test');
    expect((await backend.chatReady(const ChatReadyParams(agent: 'claude', session: 's'))).accepted, true);
    await expectLater(
      backend.chatPrompt(const ChatPromptParams(agent: 'claude', session: 's')),
      throwsA(isA<RpcError>().having((e) => e.reason, 'reason', 'missing')),
    );
    final a = backend.openChat(agent: 'claude', path: '/a');
    final b = backend.openChat(agent: 'pi', path: '/b', session: 'ph-pi-1');
    final first = <ChatUpdate>[], second = <ChatUpdate>[];
    final subA = a.updates.listen(first.add), subB = b.updates.listen(second.add);
    await _until(() => first.isNotEmpty && second.isNotEmpty);
    final t = connector.transports.single;
    t.rows(t.chatIds[0], 12);
    t.rows(t.chatIds[1], 34);
    await _until(() => first.length == 2 && second.length == 2);
    expect(first.last.end, 12);
    expect(second.last.end, 34);
    expect((await a.history(before: 10)).start, 2);
    backend.sync();
    await _until(() => t.chatIds.length == 4);
    await _until(() => first.length >= 3 && second.length >= 3);
    final subscriptions = [
      for (final call in t.calls.where((c) => c['method'] == 'chat.subscribe')) jsonMap(call['params']),
    ];
    expect(subscriptions.where((p) => p['agent'] == 'pi').map((p) => p['session']), ['ph-pi-1', 'ph-pi-1']);
    expect(subscriptions.where((p) => p['agent'] == 'claude').every((p) => !p.containsKey('session')), true);
    expect(first.last.reset, true);
    expect(second.last.reset, true);
    expect((await a.image(offset: 0, index: 0))!.bytes, [1, 2, 3]);
    expect((await backend.sessionsList(const SessionsListParams())).single.id, 's1');
    expect(backend.turns.value, isEmpty);
    backend.setSteps(true);
    expect(backend.steps, true);
    await _until(
      () => t.calls.where((c) => c['method'] == 'turns.subscribe').any((c) => jsonMap(c['params'])['steps'] == true),
    );
    t.emit({
      'jsonrpc': '2.0',
      'method': 'turns.changed',
      'params': {
        'panes': [
          {
            'pane': '%1',
            'path': '/a',
            'turns': [
              {'reply': 'hello', 'end': 'done'},
            ],
          },
        ],
      },
    });
    await _until(() => backend.turns.value.containsKey('%1'));
    backend.sync();
    await _until(() => t.chatIds.length == 6);
    expect(backend.turns.value['%1']!.last!.reply, 'hello');
    t.ignore = true;
    final failed = expectLater(
      backend.chatReady(const ChatReadyParams(agent: 'claude', session: 's')),
      throwsA(isA<LinkFailure>()),
    );
    await t.close();
    await failed;
    await _until(() => backend.status.value.phase == LinkPhase.retrying);
    expect(backend.snapshot.value, isNotNull);
    expect(backend.turns.value['%1']!.path, '/a');
    await a.close();
    await b.close();
    await subA.cancel();
    await subB.cancel();
  });
  test('model switches and catalogs pass both bridge halves and use each live subscription ID', () async {
    final connector = _Connector();
    final backend = _local(connector);
    addTearDown(backend.dispose);
    await _until(() => backend.status.value.phase == LinkPhase.online);
    final t = connector.transports.single;
    final a = backend.openChat(agent: 'codex', path: '/a');
    final b = backend.openChat(agent: 'codex', path: '/b');
    await _until(() => t.chatIds.length == 2);
    final catalog = await a.models(session: 'ph-a-1');
    expect(catalog.models.single.toJson(), {
      'id': 'gpt-6.1-sol',
      'name': 'Sol',
      'efforts': ['high', 'ultra'],
      'defaultEffort': 'high',
    });
    expect(jsonMap(t.calls.lastWhere((j) => j['method'] == 'chat.models')['params']), {
      'subscriptionId': t.chatIds[0],
      'session': 'ph-a-1',
    });
    await b.models(session: 'ph-b-1');
    expect(jsonMap(t.calls.lastWhere((j) => j['method'] == 'chat.models')['params']), {
      'subscriptionId': t.chatIds[1],
      'session': 'ph-b-1',
    });
    backend.sync();
    await _until(() => t.chatIds.length == 4);
    await a.models(session: 'ph-a-1');
    expect(jsonMap(t.calls.lastWhere((j) => j['method'] == 'chat.models')['params'])['subscriptionId'], t.chatIds[2]);
    const params = ChatModelParams(session: 'ph-a-1', agent: 'claude', effort: 'max', transcriptPath: '/a');
    expect((await backend.chatModel(params)).toJson(), t.modelResult);
    expect(jsonMap(t.calls.lastWhere((j) => j['method'] == 'chat.model')['params']), params.toJson());
    t.modelResult = {'sent': false, 'reason': 'waiting', 'pasted': true};
    final rejected = await backend.chatModel(const ChatModelParams(session: 's', agent: 'claude', ultracode: false));
    expect(rejected.accepted, false);
    expect(rejected.reason, 'waiting');
    expect(rejected.pasted, true);
    expect(jsonMap(t.calls.lastWhere((j) => j['method'] == 'chat.model')['params'])['ultracode'], false);
    await a.close();
    final count = t.calls.where((j) => j['method'] == 'chat.models').length;
    await expectLater(a.models(session: 'ph-a-1'), throwsA(isA<LinkFailure>()));
    expect(t.calls.where((j) => j['method'] == 'chat.models').length, count);
    await expectLater(backend.request('chat.models', {'chat': 'missing', 'session': 's'}), throwsA(isA<LinkFailure>()));
    t.ignore = true;
    final switches = t.calls.where((j) => j['method'] == 'chat.model').length;
    final failed = expectLater(backend.chatModel(params), throwsA(isA<LinkFailure>()));
    await _until(() => t.calls.where((j) => j['method'] == 'chat.model').length > switches);
    await t.close();
    await failed;
    await _until(() => backend.status.value.phase == LinkPhase.retrying);
    await expectLater(b.models(session: 'ph-b-1'), throwsA(isA<LinkFailure>()));
    await b.close();
  });

  test('model bridge preserves RPC errors and times out without replay', () async {
    final sent = <JsonMap>[];
    final backend = BridgeBackend(send: sent.add, timeout: const Duration(milliseconds: 10));
    addTearDown(backend.dispose);
    final chat = backend.openChat(agent: 'codex', path: '/a');
    final failed = expectLater(
      chat.models(session: 's'),
      throwsA(isA<RpcError>().having((e) => e.reason, 'reason', 'unsupported')),
    );
    backend.receive({
      'type': 'result',
      'id': sent.last['id'],
      'error': bridgeError(const RpcError(4001, 'unsupported')),
    });
    await failed;
    await expectLater(
      backend.chatModel(const ChatModelParams(session: 's', agent: 'claude', model: 'opus')),
      throwsA(isA<LinkFailure>()),
    );
    expect(sent.where((j) => j['op'] == 'chat.model'), hasLength(1));
  });
  test('sync and attach reopen every Chat even when closing one fails', () async {
    final connector = _Connector();
    final backend = _local(connector);
    addTearDown(backend.dispose);
    await _until(() => backend.status.value.phase == LinkPhase.online);
    final t = connector.transports.single;
    final a = backend.openChat(agent: 'claude', path: '/a');
    final b = backend.openChat(agent: 'claude', path: '/b');
    final first = <ChatUpdate>[], second = <ChatUpdate>[];
    final subA = a.updates.listen(first.add), subB = b.updates.listen(second.add);
    addTearDown(subA.cancel);
    addTearDown(subB.cancel);
    await _until(() => first.length == 1 && second.length == 1);
    t.failUnsubscribe = true;
    backend.sync();
    await _until(() => t.chatIds.length == 4);
    await _until(() => first.length == 2 && second.length == 2);
    await backend.bridge.attach(backend.link);
    await _until(() => t.chatIds.length == 6);
    await _until(() => first.length == 3 && second.length == 3);
  });
  test('a Chat that sync cannot reopen hears so instead of waiting for rows', () async {
    final sent = <JsonMap>[];
    final bridge = LinkBridge(wired(sent.add));
    await bridge.receive({
      'op': 'sync',
      'client': 'ui',
      'uploads': [],
      'chats': [
        {'chat': 'chat_1', 'agent': 'claude', 'path': '/a', 'maxRows': 200},
      ],
    });
    final error = sent.singleWhere((j) => j['type'] == 'chatError');
    expect(error['chat'], 'chat_1');
    expect(readBridgeError(error['error']), isA<LinkFailure>());
    await bridge.dispose();
  });
  test('Chat subscription errors and tapped notices route to the right stream', () async {
    final backend = BridgeBackend(send: (_) {});
    final a = backend.openChat(agent: 'claude', path: '/a') as BridgeChat;
    final b = backend.openChat(agent: 'claude', path: '/b') as BridgeChat;
    final error = expectLater(a.updates, emitsError(isA<RpcError>()));
    final second = <ChatUpdate>[];
    final sub = b.updates.listen(second.add);
    backend.receive({'type': 'chatError', 'chat': a.id, 'error': bridgeError(const RpcError(3001, 'missing'))});
    await error;
    expect(second, isEmpty);
    backend.receive({'type': 'opened', 'session': 'ph-project-1'});
    final opened = backend.opened.first;
    expect(await opened, 'ph-project-1');
    await sub.cancel();
    await backend.dispose();
  });
}
