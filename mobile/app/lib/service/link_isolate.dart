import 'dart:async';
import 'dart:isolate';

import 'package:flutter_foreground_task/flutter_foreground_task.dart';
import 'package:phroura_core/phroura_core.dart';

import 'link_host.dart';

/// What the link isolate is started with: where the service isolate listens,
/// and that isolate's control port, to notice when it is gone.
typedef LinkIsolateStart = ({SendPort service, SendPort owner});

/// Entry of the link isolate (ADR-0058). On Android the service's isolate
/// runs on the process's main thread, the one that draws the interface; an
/// isolate it spawns gets a thread of its own. SSH decryption, the JSON of
/// every line and the models built from it happen here, and the bridge's
/// messages go straight to the interface's port: the plugin's own way from
/// the task to the interface is that same named port.
void linkIsolateMain(LinkIsolateStart start) => runLinkHost(start, toUi: FlutterForegroundTask.sendDataToMain);

/// The body of the entry; a test's entry gives its own port and connector.
void runLinkHost(
  LinkIsolateStart start, {
  required void Function(JsonMap) toUi,
  ServeConnector Function()? connector,
  Duration ownerProbe = const Duration(seconds: 30),
}) {
  final inbox = ReceivePort(), owner = ReceivePort();
  // Nothing is printed: an error's text can carry what the server said.
  runZonedGuarded(() {
    final host = LinkHost(toUi: toUi, toService: start.service.send, connector: connector);
    inbox.listen((data) {
      if (data is Map) host.receive(jsonMap(data));
    });
    // An engine torn down without onDestroy must not leave a second
    // connection behind, still telling the interface its own state. An exit
    // that came before the listener is not reported, so the service isolate
    // must also answer once.
    void shutdown() => host.receive({'op': 'shutdown'});
    final probe = Timer(ownerProbe, shutdown);
    owner.listen((message) {
      if (message == 'alive') {
        probe.cancel();
      } else {
        shutdown();
      }
    });
    final service = Isolate(start.owner);
    service.addOnExitListener(owner.sendPort, response: 'gone');
    service.ping(owner.sendPort, response: 'alive');
    unawaited(
      host.closed.whenComplete(() {
        probe.cancel();
        inbox.close();
        owner.close();
      }),
    );
    start.service.send(inbox.sendPort);
  }, (_, _) {});
}

/// The service isolate's handle on the link isolate.
class LinkWorker {
  LinkWorker._(this._isolate, this._inbox, this._exit);
  final Isolate _isolate;
  final ReceivePort _inbox, _exit;
  late final SendPort _port;
  final _pending = <int, Completer<bool>>{};
  final _exited = Completer<void>();
  int _next = 0;

  /// Completes when the isolate is gone, asked to or not.
  Future<void> get exited => _exited.future;

  /// [onMessage] gets what LinkHost sends its service, except `done`.
  static Future<LinkWorker> spawn(
    void Function(JsonMap) onMessage, {
    void Function(LinkIsolateStart) entry = linkIsolateMain,
  }) async {
    final inbox = ReceivePort(), exit = ReceivePort();
    final ready = Completer<SendPort>();
    LinkWorker? worker;
    var gone = false;
    inbox.listen((data) {
      if (data is SendPort) {
        if (!ready.isCompleted) ready.complete(data);
        return;
      }
      if (data is! Map) return;
      final j = jsonMap(data);
      if (j['type'] == 'done') {
        worker?._pending.remove(j['id'])?.complete(j['ok'] == true);
      } else {
        onMessage(j);
      }
    });
    exit.listen((_) {
      gone = true;
      if (!ready.isCompleted) ready.completeError(const LinkFailure('service unavailable'));
      worker?._gone();
    });
    try {
      final isolate = await Isolate.spawn(
        entry,
        (service: inbox.sendPort, owner: Isolate.current.controlPort),
        // An uncaught error is not worth the connection.
        errorsAreFatal: false,
        onExit: exit.sendPort,
        debugName: 'phroura-link',
      );
      final made = worker = LinkWorker._(isolate, inbox, exit);
      if (gone) made._gone();
      made._port = await ready.future;
      return made;
    } catch (_) {
      inbox.close();
      exit.close();
      throw const LinkFailure('service unavailable');
    }
  }

  void _gone() {
    if (_exited.isCompleted) return;
    _exited.complete();
    _inbox.close();
    _exit.close();
    for (final p in _pending.values.toList()) {
      p.complete(false);
    }
    _pending.clear();
  }

  void send(JsonMap j) {
    if (!_exited.isCompleted) _port.send(j);
  }

  /// A command LinkHost acknowledges; false when it failed there or the
  /// isolate went away first.
  Future<bool> request(JsonMap j) {
    if (_exited.isCompleted) return Future.value(false);
    final id = ++_next, done = Completer<bool>();
    _pending[id] = done;
    _port.send({...j, 'id': id});
    return done.future;
  }

  /// Lets the Link close its SSH for [grace], then ends the isolate either way.
  Future<void> close({Duration grace = const Duration(seconds: 5)}) async {
    await request({'op': 'shutdown'}).timeout(grace, onTimeout: () => false);
    _isolate.kill(priority: Isolate.immediate);
    await exited.timeout(const Duration(seconds: 1), onTimeout: _gone);
  }
}
