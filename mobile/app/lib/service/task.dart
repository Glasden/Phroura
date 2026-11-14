import 'dart:async';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_foreground_task/flutter_foreground_task.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/settings.dart';
import 'android_platform.dart';
import 'bridge.dart';
import 'notices.dart';
import 'keep_alive.dart';
import 'storage.dart';

@pragma('vm:entry-point')
void startCallback() {
  WidgetsFlutterBinding.ensureInitialized();
  FlutterForegroundTask.setTaskHandler(LinkTask());
}

class _QuietLog implements EventSink {
  @override
  void add(String kind, [Map<String, Object?> data = const {}]) {}
}

/// Only this isolate holds a production Link. No diagnostic uploads, chat
/// content logs, private keys in preferences, or UI-isolate key forwarding.
class LinkTask extends TaskHandler {
  final _repository = PhoneRepository(PreferencesStorage(), SecureKeyStorage());
  final _platform = AndroidPlatform();
  late final _bridge = LinkBridge(FlutterForegroundTask.sendDataToMain);
  Link? _link;
  NoticeCoordinator? _notices;
  late final _history = ConnectionHistory(_repository.storage);
  PhoneConfig _config = PhoneConfig();
  AppSettings _settings = AppSettings();
  StreamSubscription<List<ConnectivityResult>>? _network;
  final _subscriptions = <StreamSubscription<Object?>>[];
  Future<void> _controls = Future.value();
  bool _destroyed = false;
  String _shown = '';

  @override
  Future<void> onStart(DateTime timestamp, TaskStarter starter) async {
    try {
      await _platform.initNotices(AndroidPlatform.l10n);
    } catch (_) {
      /* SSH still works without notices. */
    }
    try {
      _network = Connectivity().onConnectivityChanged.listen((_) => _link?.poke());
    } catch (_) {}
    await _history.load();
    await _history.flush();
    _controls = _reload().catchError((Object _) => _failed());
    await _controls;
  }

  Future<void> _reload() async {
    if (_destroyed) return;
    _notices?.dispose();
    final old = _link;
    _link = null;
    for (final sub in _subscriptions) {
      await sub.cancel();
    }
    _subscriptions.clear();
    // stop first: Chat unsubscribe must not keep teardown waiting on a dead SSH.
    await old?.stop();
    _config = await _repository.loadConfig();
    if (_config.stopped || !_config.activated || !_config.complete) {
      _history.status(const LinkStatus(phase: LinkPhase.stopped), intentional: true);
    } else {
      _history.status(const LinkStatus(phase: LinkPhase.connecting));
      _history.manual(_config.manualConnectAt);
    }
    final settings = await _repository.loadSettings();
    _settings.dispose();
    _settings = settings;
    final privateKey = await _repository.keys.read();
    if (_config.stopped || !_config.complete || !_config.activated || privateKey == null) {
      await _bridge.attach(null);
      await old?.dispose();
      _refresh(configured: _config.complete && _config.activated && privateKey != null);
      if (_config.stopped) await FlutterForegroundTask.stopService();
      return;
    }
    final link = _link = Link(
      target: SshTarget(
        host: _config.host,
        port: _config.port,
        user: _config.user,
        privateKeyPem: privateKey,
        hostKey: _config.trustedKey,
      ),
      log: _QuietLog(),
      options: LinkOptions(terminal: 'mobile ${await _platform.version()}'),
    );
    await _bridge.attach(link);
    await old?.dispose();
    _subscriptions.add(
      link.statuses.listen((s) {
        _history.status(s);
        _refresh();
      }),
    );
    _subscriptions.add(link.snapshots.listen((_) => _refresh()));
    final coordinator = _notices = NoticeCoordinator(
      snapshot: () => link.snapshot,
      turns: () => link.turns,
      settings: () => _settings,
      l10n: () => AndroidPlatform.l10n,
      emit: (notice) => unawaited(_platform.post(notice).catchError((Object _) {})),
    );
    _subscriptions.add(link.agentEvents.listen(coordinator.event));
    _subscriptions.add(link.turnsChanges.listen((_) => coordinator.changed()));
    if (_destroyed) {
      await link.stop();
      return;
    }
    unawaited(link.start());
  }

  void _refresh({bool configured = true}) {
    final text = ongoingNotice(
      _link?.status,
      _link?.snapshot,
      _config.server,
      AndroidPlatform.l10n,
      configured: configured,
    );
    final shown = '${text.title}\n${text.body}';
    if (shown == _shown) return;
    _shown = shown;
    unawaited(FlutterForegroundTask.updateService(notificationTitle: text.title, notificationText: text.body));
  }

  void _failed() {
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
        _link?.retryNow();
      case 'poke':
        _link?.poke();
      case 'settings':
        // Use the message immediately; also persisted by the activity, for boot.
        _settings.dispose();
        _settings = settingsFromJson(jsonMap(j['settings']));
      case 'sync' || 'openChat' || 'closeChat':
        _control(() => _bridge.receive(j));
      default:
        // Do not serialize RPCs behind one another: a hung request cannot block
        // a newer one, sync, shutdown or a network-change heartbeat.
        unawaited(_bridge.receive(j));
    }
  }

  @override
  void onRepeatEvent(DateTime timestamp) {
    // Sync is also an acknowledged readiness handshake. If the activity's first
    // sync preceded onStart, later ticks still bring it up to date.
    _bridge.state();
    unawaited(_history.flush().catchError((Object _) {}));
  }

  @override
  void onNotificationPressed() => FlutterForegroundTask.launchApp();
  @override
  Future<void> onDestroy(DateTime timestamp, bool isTimeout) async {
    _destroyed = true;
    _notices?.dispose();
    await _network?.cancel();
    await _link?.stop();
    await _controls;
    for (final sub in _subscriptions) {
      await sub.cancel();
    }
    await _link?.stop();
    await _bridge.dispose();
    await _link?.dispose();
    final saved = await _repository.loadConfig();
    _history.status(
      const LinkStatus(phase: LinkPhase.stopped),
      intentional: saved.stopped || !saved.activated || !saved.complete,
    );
    await _history.flush();
    _settings.dispose();
  }
}
