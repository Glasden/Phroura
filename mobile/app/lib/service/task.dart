import 'dart:async';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_foreground_task/flutter_foreground_task.dart';
import 'package:phroura_core/phroura_core.dart';

import 'android_platform.dart';
import 'keep_alive.dart';
import 'link_host.dart' show sendUnavailableServer;
import 'link_isolate.dart';
import 'notices.dart';
import 'spawn_preferences.dart';
import 'storage.dart';

@pragma('vm:entry-point')
void startCallback() {
  WidgetsFlutterBinding.ensureInitialized();
  FlutterForegroundTask.setTaskHandler(LinkTask());
}

/// Configuration for the link isolate in settings order. The private key is
/// carried only in this command and is shared by all live targets.
JsonMap configureServers(
  PhoneServers saved,
  String? privateKey, {
  required String lang,
  required String terminal,
  Map<String, String?> spawnData = const {},
}) {
  final activated = saved.activated;
  return {
    'op': 'configure',
    'lang': lang,
    'configured': privateKey != null && activated.any((s) => s.complete),
    'servers': [
      for (final server in activated)
        {
          'id': server.id,
          'name': server.server,
          if (spawnData.containsKey(server.id)) ...{
            'spawnKey': spawnStorageKey(server.address),
            'spawns': spawnData[server.id],
          },
          if (privateKey != null && server.live)
            'link': {
              'host': server.host,
              'port': server.port,
              'user': server.user,
              'key': privateKey,
              'hostKey': server.trustedKey,
              'terminal': terminal,
            },
        },
    ],
  };
}

Set<String> removedHistoryIds(PhoneServers saved, Iterable<String> ids) =>
    ids.toSet().difference(saved.servers.map((server) => server.id).toSet());

/// The foreground task reads storage, posts notifications, records connection
/// history and forwards the interface's messages. It spawns one isolate
/// (ADR-0058) to run all SSH connections off the thread that draws.
class LinkTask extends TaskHandler {
  final _repository = PhoneRepository(PreferencesStorage(), SecureKeyStorage());
  final _platform = AndroidPlatform();
  LinkWorker? _worker;
  final _histories = <String, ConnectionHistory>{};
  PhoneServers _servers = PhoneServers();
  StreamSubscription<List<ConnectivityResult>>? _network;
  Future<void> _controls = Future.value();
  Future<void> _spawnWrites = Future.value(), _noticeWrites = Future.value();
  final _spawnNotices = <({int id, String tag})>{};
  bool _destroyed = false;

  @override
  Future<void> onStart(DateTime timestamp, TaskStarter starter) async {
    try {
      await _platform.initNotices(AndroidPlatform.l10n);
    } catch (_) {
      /* SSH still works without notices. */
    }
    if (_destroyed) return;
    try {
      _network = Connectivity().onConnectivityChanged.listen((_) => _worker?.send({'op': 'poke'}));
    } catch (_) {}
    // Use the same chain as reloads received during startup.
    _control(_reload);
    await _controls;
  }

  Future<LinkWorker> _ensureWorker() async {
    final existing = _worker;
    if (existing != null) return existing;
    LinkWorker? made;
    final worker = made = await LinkWorker.spawn((j) {
      if (identical(_worker, made)) _fromLink(j);
    });
    if (_destroyed) {
      await worker.close();
      throw const LinkFailure('service unavailable');
    }
    _worker = worker;
    unawaited(
      worker.exited.then((_) {
        if (_destroyed || !identical(_worker, worker)) return;
        // The next tick or the user's retry starts another.
        _worker = null;
        _failed();
      }),
    );
    return worker;
  }

  Future<void> _reload([String? id]) async {
    if (_destroyed) return;
    final worker = await _ensureWorker();
    // Stop the affected connections before reading the new targets.
    if (!await worker.request({
      'op': 'halt',
      if (id != null) 'servers': [id],
    })) {
      throw const LinkFailure('service unavailable');
    }
    try {
      await _spawnWrites;
      final previous = _servers;
      _servers = await _repository.loadServers();
      for (final server in previous.servers) {
        if (_servers.servers.every((s) => s.address != server.address)) {
          await _repository.storage.write(spawnStorageKey(server.address), null);
        }
      }
      await _reconcileHistories(removed: id);
      final settings = await _repository.loadSettings();
      // Send these before reading the key so UI settings received during
      // that read can take precedence over the saved settings.
      worker.send({'op': 'settings', 'settings': settingsJson(settings)});
      settings.dispose();
      final privateKey = await _repository.keys.read();
      if (privateKey == null) {
        for (final history in _histories.values) {
          history.status(const LinkStatus(phase: LinkPhase.stopped));
        }
      }
      final terminal = privateKey != null && _servers.activated.any((s) => s.live)
          ? 'mobile ${await _platform.version()}'
          : 'mobile';
      final spawnData = <String, String?>{
        for (final server in _servers.activated)
          server.id: await _repository.storage.read(spawnStorageKey(server.address)),
      };
      final command = configureServers(
        _servers,
        privateKey,
        lang: AndroidPlatform.language,
        terminal: terminal,
        spawnData: spawnData,
      );
      if (!await worker.request(command)) throw const LinkFailure('service unavailable');
    } catch (_) {
      // The previous targets may no longer match what the user set.
      await worker.request({'op': 'drop'});
      rethrow;
    }
    final activated = _servers.activated;
    if (!_destroyed && activated.isNotEmpty && activated.every((s) => s.stopped)) {
      await FlutterForegroundTask.stopService();
    }
  }

  Future<void> _reconcileHistories({String? removed}) async {
    final ids = removedHistoryIds(_servers, [..._histories.keys, ?removed]);
    for (final id in ids) {
      await _histories[id]?.discard();
      await _repository.storage.write(historyKey(id), null);
      // Removing the migrated server also removes the record read as its fallback.
      if (id == legacyServerId) await _repository.storage.write(ConnectionHistory.key, null);
      _histories.remove(id);
    }
    final activated = _servers.activated;
    for (final server in activated) {
      var history = _histories[server.id];
      if (history == null) {
        history = ConnectionHistory(_repository.storage, server.id);
        await history.load();
        _histories[server.id] = history;
        await history.flush();
      }
      if (!server.live) {
        history.status(const LinkStatus(phase: LinkPhase.stopped), intentional: true);
      }
    }
    final activeIds = activated.map((s) => s.id).toSet();
    for (final id in _histories.keys.where((id) => !activeIds.contains(id)).toList()) {
      await _histories.remove(id)?.discard();
    }
  }

  /// The link isolate sends only small messages here on the drawing thread.
  void _fromLink(JsonMap j) {
    switch (j['type']) {
      case 'spawnSave':
        _spawnWrites = _spawnWrites
            .then((_) => _repository.storage.write(j['key'] as String, j['data'] as String))
            .catchError((Object _) {});
        return;
      case 'spawnCancel':
        _cancelSpawnNotice((id: j['id'] as int, tag: j['tag'] as String));
        return;
    }
    if (_destroyed) return;
    switch (j['type']) {
      case 'phase':
        final id = j['server'] as String;
        final phase = LinkPhase.values.byName(j['phase'] as String);
        final history = _histories[id];
        history?.status(LinkStatus(phase: phase));
        if (phase == LinkPhase.connecting) history?.manual(_servers.byId(id)?.manualConnectAt);
      case 'ongoing':
        unawaited(
          FlutterForegroundTask.updateService(
            notificationTitle: j['title'] as String,
            notificationText: j['body'] as String,
          ),
        );
      case 'notice':
        final notice = jsonMap(j['notice']);
        if (j['spawn'] == true) {
          _spawnNotices.add((
            id: notice['id'] as int,
            tag: '${notice['channel']}:${notice['server']}:${notice['session']}',
          ));
        }
        _notice(() => _platform.post(notice));
    }
  }

  void _notice(Future<void> Function() work) {
    _noticeWrites = _noticeWrites.then((_) => work()).catchError((Object _) {});
  }

  void _cancelSpawnNotice(({int id, String tag}) notice) {
    _spawnNotices.remove(notice);
    _notice(() => _platform.cancelNotice(id: notice.id, tag: notice.tag));
  }

  void _cancelSpawnNotices() {
    for (final notice in _spawnNotices.toList()) {
      _cancelSpawnNotice(notice);
    }
  }

  void _failed() {
    if (_destroyed) return;
    _cancelSpawnNotices();
    // Storage and plugin exception text can contain sensitive values.
    const failure = LinkStatus(phase: LinkPhase.failed, permanent: true, reason: 'service unavailable');
    for (final history in _histories.values) {
      history.status(failure);
    }
    FlutterForegroundTask.sendDataToMain({'type': 'status', 'status': failure.toJson()});
    final text = ongoingNotice([
      for (final server in _servers.activated)
        (name: server.server, status: failure, snapshot: null, stopped: server.stopped),
    ], AndroidPlatform.l10n);
    unawaited(FlutterForegroundTask.updateService(notificationTitle: text.title, notificationText: text.body));
  }

  void _control(Future<void> Function() work) {
    _controls = _controls.then((_) => work()).catchError((Object _) => _failed());
  }

  void _forward(JsonMap j) {
    final worker = _worker;
    if (worker == null) {
      sendUnavailableServer(j, FlutterForegroundTask.sendDataToMain);
    } else {
      worker.send(j);
    }
  }

  @override
  void onReceiveData(Object data) {
    if (_destroyed || data is! Map) return;
    final j = jsonMap(data);
    switch (j['op']) {
      case 'reload':
        _control(() => _reload(j['server'] as String?));
      case 'retry':
        _histories[j['server']]?.manualRetry();
        final worker = _worker;
        if (worker == null) {
          _control(_reload);
        } else {
          worker.send(j);
        }
      case 'sync' || 'openChat' || 'closeChat' || 'spawnEdit':
        _control(() async => _forward(j));
      case 'rename':
        _control(() async {
          final server = _servers.byId(j['server'] as String);
          if (server == null) return;
          server.name = j['name'] as String;
          _worker?.send({'op': 'server', 'server': server.id, 'name': server.server});
        });
      default:
        _forward(j);
    }
  }

  @override
  void onRepeatEvent(DateTime timestamp) {
    final worker = _worker;
    if (worker == null) {
      _control(_reload);
    } else {
      worker.send({'op': 'tick', 'lang': AndroidPlatform.language});
    }
    for (final history in _histories.values) {
      unawaited(history.flush().catchError((Object _) {}));
    }
  }

  @override
  void onNotificationPressed() => FlutterForegroundTask.launchApp();

  @override
  Future<void> onDestroy(DateTime timestamp, bool isTimeout) async {
    _destroyed = true;
    await _network?.cancel();
    final worker = _worker;
    await worker?.close();
    _worker = null;
    await _controls;
    await _spawnWrites;
    _cancelSpawnNotices();
    await _noticeWrites;
    try {
      _servers = await _repository.loadServers();
      await _reconcileHistories();
    } catch (_) {
      /* Flush the histories already in memory if storage is unavailable. */
    }
    await Future.wait(
      _histories.entries.map((entry) async {
        entry.value.status(
          const LinkStatus(phase: LinkPhase.stopped),
          intentional: _servers.byId(entry.key)?.live != true,
        );
        await entry.value.flush().catchError((Object _) {});
      }),
    );
  }
}
