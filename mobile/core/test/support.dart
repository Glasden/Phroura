import 'dart:async';
import 'dart:convert';

import 'package:phroura_core/phroura_core.dart';

const target = SshTarget(host: 'fixture.invalid', user: 'fixture', privateKeyPem: 'fixture');
const fast = LinkOptions(
  heartbeatInterval: Duration(milliseconds: 30),
  heartbeatTimeout: Duration(milliseconds: 25),
  backoffMin: Duration(milliseconds: 10),
  backoffMax: Duration(milliseconds: 40),
  requestTimeout: Duration(milliseconds: 200),
);

class MemoryLog implements EventSink {
  final entries = <Map<String, Object?>>[];
  @override
  void add(String kind, [Map<String, Object?> data = const {}]) => entries.add({...data, 'kind': kind});
}

class FakeTransport extends ServeTransport {
  final output = StreamController<List<int>>();
  final exit = Completer<int?>();
  final calls = <Map<String, Object?>>[];
  bool closed = false, answerHeartbeat = true;
  void Function(Map<String, Object?>)? handler;
  Map<String, Object?> initial = {'socket': '/fixture/socket', 'sessions': []};
  @override
  String get hostKey => 'SHA256:fixture';
  @override
  Stream<List<int>> get stdout => output.stream;
  @override
  Future<int?> get done => exit.future;
  void emit(Object message) => output.add(utf8.encode('${jsonEncode(message)}\n'));
  void notify(String method, Object params) => emit({'jsonrpc': '2.0', 'method': method, 'params': params});
  void result(Map<String, Object?> req, Object result) => emit({'jsonrpc': '2.0', 'id': req['id'], 'result': result});
  void error(Map<String, Object?> req, int code, [String? reason]) => emit({
    'jsonrpc': '2.0',
    'id': req['id'],
    'error': {
      'code': code,
      'message': 'sensitive server message',
      'data': {'reason': reason},
    },
  });
  @override
  void write(List<int> bytes) {
    final req = jsonMap(jsonDecode(utf8.decode(bytes)));
    calls.add(req);
    if (handler != null) {
      handler!(req);
      return;
    }
    respond(req);
  }

  void respond(Map<String, Object?> req) {
    switch (req['method']) {
      case 'hello':
        result(req, {'protocol': 1, 'home': '/private', 'user': 'fixture'});
      case 'tmux.subscribe':
        result(req, initial);
      case 'turns.subscribe':
        result(req, {'panes': []});
      case 'mobile.heartbeat':
        if (answerHeartbeat) error(req, -32601, 'method_not_found');
      case 'chat.subscribe' || 'chat.unsubscribe':
        result(req, {});
      case 'chat.history':
        result(req, {'start': 0, 'rows': []});
    }
  }

  Future<void> disconnect([int? code]) async {
    if (!exit.isCompleted) exit.complete(code);
    await close();
  }

  @override
  Future<void> close() async {
    if (closed) return;
    closed = true;
    if (!exit.isCompleted) exit.complete(null);
    unawaited(output.close());
  }
}

class FakeConnector extends ServeConnector {
  final transports = <FakeTransport>[];
  FakeTransport Function(int)? create;
  LinkFailure? failure;
  int attempts = 0;
  @override
  Future<ServeTransport> connect(SshTarget target, LinkOptions options) async {
    attempts++;
    if (failure != null) throw failure!;
    final t = create?.call(attempts) ?? FakeTransport();
    transports.add(t);
    return t;
  }
}

Future<void> until(bool Function() condition, [Duration timeout = const Duration(seconds: 3)]) async {
  final watch = Stopwatch()..start();
  while (!condition()) {
    if (watch.elapsed > timeout) throw TimeoutException('condition timed out');
    await Future<void>.delayed(const Duration(milliseconds: 2));
  }
}
