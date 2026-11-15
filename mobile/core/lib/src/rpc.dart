import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'models.dart';
import 'transport.dart';

class RpcError implements Exception {
  const RpcError(this.code, this.reason, {this.data});
  final int code;
  final String? reason;

  /// Structured error data; never included in toString or logs.
  final JsonMap? data;
  @override
  String toString() => 'RpcError($code)';
}

/// A line as JSON, read from its bytes: without the string in between this
/// takes less than half the time, and a page of chat.history is most of a
/// megabyte, read on the thread that draws the interface.
final _decodeLine = const Utf8Decoder().fuse(const JsonDecoder());

class RpcPeer {
  RpcPeer(this.transport, this.onNotification, this.timeout) {
    _subscription = transport.stdout.listen(
      _read,
      onError: (Object _) => fail(const LinkFailure('connection lost')),
      onDone: () async {
        final code = await transport.done
            .then<int?>((value) => value)
            .timeout(const Duration(milliseconds: 100), onTimeout: () => null);
        // An exit status says the helper itself ended. Without one the
        // stream ended under it: the connection was closed, by either end or
        // by something between them.
        fail(
          LinkFailure(
            code == 127
                ? 'helper missing'
                : code != null
                ? 'helper exited'
                : 'connection closed',
            permanent: code == 127,
            exitCode: code,
            ending: transport.ending,
          ),
        );
      },
    );
    transport.done.then((code) {
      // stdout can have buffered final responses; its onDone is authoritative.
      if (code == 127) fail(const LinkFailure('helper missing', permanent: true));
    }, onError: (Object _) => fail(const LinkFailure('connection lost')));
  }
  final ServeTransport transport;
  final void Function(String, JsonMap) onNotification;
  final Duration timeout;
  final _pending = <int, Completer<JsonMap>>{};
  final _resultBoundaries = <int, void Function()>{};
  final _done = Completer<LinkFailure>();
  final _line = BytesBuilder(copy: false);
  late final StreamSubscription<List<int>> _subscription;
  int _id = 0;
  LinkFailure? _failure;
  Future<LinkFailure> get done => _done.future;

  // onResult runs at the wire boundary, before any following notifications.
  Future<JsonMap> call(
    String method, [
    JsonMap params = const {},
    Duration? deadline,
    void Function()? onResult,
  ]) async {
    if (_failure != null) throw _failure!;
    final id = _id++;
    final reply = Completer<JsonMap>();
    _pending[id] = reply;
    if (onResult != null) _resultBoundaries[id] = onResult;
    // Register a timeout/error consumer before writing; a synchronous transport
    // failure can otherwise complete an unobserved error future.
    final answer = reply.future.timeout(deadline ?? timeout);
    try {
      transport.write(utf8.encode('${jsonEncode({'jsonrpc': '2.0', 'id': id, 'method': method, 'params': params})}\n'));
    } catch (_) {
      fail(const LinkFailure('connection lost'));
    }
    try {
      return await answer;
    } finally {
      _pending.remove(id);
      _resultBoundaries.remove(id);
    }
  }

  /// When the last bytes came from the server; null before any did.
  DateTime? lastReadAt;

  void _read(List<int> bytes) {
    if (_failure != null) return;
    lastReadAt = DateTime.now().toUtc();
    try {
      int start = 0;
      while (start < bytes.length) {
        final nl = bytes.indexOf(10, start);
        final end = nl < 0 ? bytes.length : nl;
        if (_line.length + end - start > 1 << 20) throw const FormatException();
        _line.add(bytes.sublist(start, end));
        if (nl < 0) return;
        final message = jsonMap(_decodeLine.convert(_line.takeBytes()));
        if (message['jsonrpc'] != '2.0') throw const FormatException();
        final id = message['id'];
        if (id != null) {
          if (id is! int) throw const FormatException();
          final reply = _pending[id];
          if (reply != null) {
            if (message['error'] != null) {
              final error = jsonMap(message['error']);
              final code = error['code'] as int;
              final data = optionalMap(error['data']);
              final reason = data?['reason'] as String?;
              _pending.remove(id);
              reply.completeError(RpcError(code, reason, data: data));
            } else {
              final result = jsonMap(message['result']);
              _pending.remove(id);
              _resultBoundaries.remove(id)?.call();
              reply.complete(result);
            }
          }
        } else {
          onNotification(message['method'] as String, jsonMap(message['params']));
        }
        start = end + 1;
      }
    } catch (_) {
      fail(const LinkFailure('protocol error'));
    }
  }

  void fail(LinkFailure failure) {
    if (_failure != null) return;
    _failure = failure;
    _line.clear();
    for (final c in _pending.values) {
      c.completeError(failure);
    }
    _pending.clear();
    _resultBoundaries.clear();
    _done.complete(failure);
  }

  Future<void> close() async {
    fail(const LinkFailure('connection lost'));
    await _subscription.cancel();
    await transport.close();
  }
}
