import 'dart:async';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_foreground_task/flutter_foreground_task.dart';
import 'package:phroura_core/phroura_core.dart';

import 'android_platform.dart';
import 'keep_alive.dart';
import 'link_isolate.dart';
import 'notices.dart';
import 'storage.dart';

@pragma('vm:entry-point')
void startCallback() {
  WidgetsFlutterBinding.ensureInitialized();
  FlutterForegroundTask.setTaskHandler(LinkTask());
}

/// The foreground service's isolate keeps what needs a plugin: it reads the
/// configuration and the key, posts the notices, writes the connection
/// history, and passes the interface's messages on. The Link is in the
/// isolate this one spawns (ADR-0058), because this one runs on the thread
/// that draws the interface. The private key goes to that isolate and nowhere
/// else: not into preferences, not to the interface.
class LinkTask extends TaskHandler {
  final _repository = PhoneRepository(PreferencesStorage(), SecureKeyStorage());
  final _platform = AndroidPlatform();
  LinkWorker? _worker;
  late final _history = ConnectionHistory(_repository.storage);
  PhoneConfig _config = PhoneConfig();
  StreamSubscription<List<ConnectivityResult>>? _network;
  Future<void> _controls = Future.value();
  bool _destroyed = false;

  @override
  Future<void> onStart(DateTime timestamp, TaskStarter starter) async {
    try {
      await _platform.initNotices(AndroidPlatform.l10n);
    } catch (_) {
      /* SSH still works without notices. */
    }
    try {
      _network = Connectivity().onConnectivityChanged.listen((_) => _worker?.send({'op': 'poke'}));
    } catch (_) {}
    await _history.load();
    await _history.flush();
    // On the same chain as a reload that came while this was starting: two
    // at once would each spawn a link isolate.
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
      unawaited(worker.close());
      throw const LinkFailure('service unavailable');
    }
    _worker = worker;
    unawaited(
      worker.exited.then((_) {
        if (_destroyed || !identical(_worker, worker)) return;
        // Not asked to. The next tick, or the user's retry, starts another.
        _worker = null;
        _history.status(const LinkStatus(phase: LinkPhase.failed));
        _failed();
      }),
    );
    return worker;
  }

  Future<void> _reload() async {
    if (_destroyed) return;
    final worker = await _ensureWorker();
    // stop first: nothing acts on the old connection, or reports its phase,
    // while what comes next is being read.
    if (!await worker.request({'op': 'halt'})) throw const LinkFailure('service unavailable');
    final JsonMap command;
    try {
      _config = await _repository.loadConfig();
      if (_config.stopped || !_config.activated || !_config.complete) {
        _history.status(const LinkStatus(phase: LinkPhase.stopped), intentional: true);
      } else {
        _history.status(const LinkStatus(phase: LinkPhase.connecting));
        _history.manual(_config.manualConnectAt);
      }
      final settings = await _repository.loadSettings();
      // Before the key is read, and not with configure: a setting the user
      // changes during that read comes after this one and stays.
      worker.send({'op': 'settings', 'settings': settingsJson(settings)});
      settings.dispose();
      final privateKey = await _repository.keys.read();
      final configured = _config.complete && _config.activated && privateKey != null;
      command = {
        'op': 'configure',
        'lang': AndroidPlatform.language,
        'server': _config.server,
        'configured': configured,
        if (configured && !_config.stopped)
          'link': {
            'host': _config.host,
            'port': _config.port,
            'user': _config.user,
            'key': privateKey,
            'hostKey': _config.trustedKey,
            'terminal': 'mobile ${await _platform.version()}',
          },
      };
    } catch (_) {
      // What it was connected with may no longer be what the user set.
      await worker.request({'op': 'drop'});
      rethrow;
    }
    if (!await worker.request(command)) throw const LinkFailure('service unavailable');
    if (_config.stopped) await FlutterForegroundTask.stopService();
  }

  /// What LinkHost leaves to this isolate. Small on purpose: every message
  /// here is read on the thread that draws.
  void _fromLink(JsonMap j) {
    if (_destroyed) return;
    switch (j['type']) {
      case 'phase':
        _history.status(LinkStatus(phase: LinkPhase.values.byName(j['phase'] as String)));
      case 'ongoing':
        unawaited(
          FlutterForegroundTask.updateService(
            notificationTitle: j['title'] as String,
            notificationText: j['body'] as String,
          ),
        );
      case 'notice':
        unawaited(_platform.post(jsonMap(j['notice'])).catchError((Object _) {}));
    }
  }

  void _failed() {
    if (_destroyed) return;
    // Fixed reason only: storage/plugin exceptions can carry sensitive values.
    FlutterForegroundTask.sendDataToMain({
      'type': 'status',
      'status': const LinkStatus(phase: LinkPhase.failed, permanent: true, reason: 'service unavailable').toJson(),
    });
    final text = ongoingNotice(const LinkStatus(phase: LinkPhase.failed), null, _config.server, AndroidPlatform.l10n);
    unawaited(FlutterForegroundTask.updateService(notificationTitle: text.title, notificationText: text.body));
  }

  void _control(Future<void> Function() work) {
    _controls = _controls.then((_) => work()).catchError((Object _) => _failed());
  }

  @override
  void onReceiveData(Object data) {
    if (_destroyed || data is! Map) return;
    final j = jsonMap(data);
    switch (j['op']) {
      case 'reload':
        _control(_reload);
      case 'retry':
        _history.manualRetry();
        final worker = _worker;
        if (worker == null) {
          _control(_reload);
        } else {
          worker.send(j);
        }
      case 'sync' || 'openChat' || 'closeChat':
        // After a reload that is under way, as when the bridge was here.
        _control(() async => _worker?.send(j));
      case 'rename':
        // After a reload under way too: it reads the config the name was
        // saved in before this was sent.
        _control(() async {
          _config.name = j['name'] as String? ?? '';
          _worker?.send({'op': 'server', 'server': _config.server});
        });
      default:
        // Nothing waits for a link isolate that is not there: an action that
        // arrived late would be an action the user no longer expects.
        _worker?.send(j);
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
    unawaited(_history.flush().catchError((Object _) {}));
  }

  @override
  void onNotificationPressed() => FlutterForegroundTask.launchApp();
  @override
  Future<void> onDestroy(DateTime timestamp, bool isTimeout) async {
    _destroyed = true;
    await _network?.cancel();
    final worker = _worker;
    _worker = null;
    await worker?.close();
    await _controls;
    final saved = await _repository.loadConfig();
    _history.status(
      const LinkStatus(phase: LinkPhase.stopped),
      intentional: saved.stopped || !saved.activated || !saved.complete,
    );
    await _history.flush();
  }
}
