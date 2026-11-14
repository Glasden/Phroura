// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/service_bridge_test.dart
import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart' show Uint8List;
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/bridge.dart';
import 'package:phroura/service/local_backend.dart';
import 'package:phroura_core/phroura_core.dart';

class _Log implements EventSink {
  @override
  void add(String kind, [JsonMap data = const {}]) {}
}

class _Transport extends ServeTransport {
  final output = StreamController<List<int>>();
  final exit = Completer<int?>();
  final calls = <JsonMap>[];
  final chatIds = <String>[];
  bool ignore = false, closed = false;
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
        result(j, {});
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
        result(j, {'sent': true});
      case 'mobile.heartbeat':
        emit({
          'jsonrpc': '2.0',
          'id': j['id'],
          'error': {'code': -32601, 'message': 'unknown'},
        });
    }
  }

  void rows(String id, int end, {bool reset = false}) => emit({
    'jsonrpc': '2.0',
    'method': 'chat.rows',
    'params': {'subscriptionId': id, 'reset': reset, 'start': 0, 'end': end, 'rows': []},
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

void main() {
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
    final a = backend.openChat(agent: 'claude', path: '/a'), b = backend.openChat(agent: 'claude', path: '/b');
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
