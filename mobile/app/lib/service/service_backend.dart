import 'dart:async';

import 'package:flutter/widgets.dart';
import 'package:flutter_foreground_task/flutter_foreground_task.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/spawns.dart';
import 'android_platform.dart';
import 'backend.dart';
import 'bridge.dart';
import 'live_connection.dart';
import 'notices.dart';
import 'spawn_bridge.dart';
import 'spawn_preferences.dart';
import 'storage.dart';
import 'task.dart';

/// A tapped notice: the session (tmux's name) and its server's id; an empty
/// id from before ADR-0087 is the first server's.
typedef OpenedNotice = ({String server, String session});

/// Activity-isolate endpoint of the foreground service. Each server has its
/// own [BridgeBackend] over the one port, its messages tagged with the
/// server's id both ways (ADR-0087 §10). Construction attaches the message
/// port before a service can publish its first state; resume performs a full
/// reconciliation.
class ServiceBackend with WidgetsBindingObserver implements ConnectionDriver {
  ServiceBackend._(this.platform) {
    FlutterForegroundTask.initCommunicationPort();
    FlutterForegroundTask.addTaskDataCallback(receive);
    WidgetsBinding.instance.addObserver(this);
    AndroidPlatform.channel.setMethodCallHandler((call) async {
      if (call.method == 'opened') await _openedNotice();
    });
  }
  final AndroidPlatform platform;
  final PhoneStorage _spawnStorage = PreferencesStorage();
  final _backends = <String, BridgeBackend>{};
  bool _stopped = false, _disposed = false, _steps = false;
  Future<void> _controls = Future.value();
  Timer? _lease;
  final _unopened = <OpenedNotice>[];
  late final StreamController<OpenedNotice> _opened = StreamController<OpenedNotice>.broadcast(
    onListen: () {
      scheduleMicrotask(() {
        if (_disposed || !_opened.hasListener) return;
        for (final notice in _unopened) {
          _opened.add(notice);
        }
        _unopened.clear();
      });
    },
  );

  /// Notices the user tapped: the interface opens that conversation.
  Stream<OpenedNotice> get opened => _opened.stream;

  static Future<ServiceBackend> create({required bool stopped, AndroidPlatform? platform, bool start = true}) async {
    final backend = ServiceBackend._(platform ?? AndroidPlatform()).._stopped = stopped;
    backend._configure();
    await backend.platform.bootEnabled(!stopped);
    if (!stopped && start) await backend.activate();
    return backend;
  }

  /// A server's end of the bridge, made the first time it is asked for.
  BridgeBackend backend(String server) => _backends.putIfAbsent(server, () {
    final made = BridgeBackend(
      send: (j) {
        if (j['op'] == 'spawnEdit') {
          _editSpawns(server, j);
        } else {
          FlutterForegroundTask.sendDataToTask({...j, 'server': server});
        }
      },
    );
    if (_steps) made.steps = true;
    made.sync();
    return made;
  });

  void _editSpawns(String server, JsonMap j) {
    // When every server is stopped there is no service to own these edits.
    // Use the same queue as service start/stop before accessing preferences.
    _controls = _controls
        .catchError((Object _) {})
        .then((_) async {
          if (await FlutterForegroundTask.isRunningService) {
            FlutterForegroundTask.sendDataToTask({...j, 'server': server});
            return;
          }
          final key = j['key'] as String;
          final old = SpawnPreferences.decode(await _spawnStorage.read(key));
          final preferences = old.edit(jsonMap(j['edit']));
          if (!identical(old, preferences)) await _spawnStorage.write(key, preferences.encode());
          final SpawnSettings settings = (
            key: key,
            preferences: preferences,
            state: preferences.enabled ? StandinState.idle : StandinState.off,
          );
          _backends[server]?.receive({'type': 'spawnSettings', 'settings': settings});
        })
        .catchError((Object _) {});
  }

  /// A server the phone no longer keeps.
  Future<void> forget(String server) async => _backends.remove(server)?.dispose();

  Future<void> activate() async {
    await platform.bootEnabled(!_stopped);
    await _ensureStarted();
    sync();
  }

  void receive(Object data) {
    if (_disposed || data is! Map) return;
    final server = data['server'];
    // The service's own failure is every server's.
    final to = server is String ? [?_backends[server]] : _backends.values.toList();
    for (final backend in to) {
      final before = backend.status.value.phase;
      backend.receive(data);
      if (before != LinkPhase.online && backend.status.value.phase == LinkPhase.online) backend.sync();
    }
  }

  void sync() {
    for (final backend in _backends.values) {
      backend.sync();
    }
  }

  void _setSteps(bool on) {
    _steps = on;
    for (final backend in _backends.values) {
      backend.setSteps(on);
    }
  }

  void _configure() {
    final l = AndroidPlatform.l10n;
    FlutterForegroundTask.init(
      androidNotificationOptions: AndroidNotificationOptions(
        channelId: linkChannel,
        channelName: l.noticeLinkChannel,
        onlyAlertOnce: true,
        channelImportance: NotificationChannelImportance.LOW,
        priority: NotificationPriority.LOW,
        playSound: false,
        enableVibration: false,
        visibility: NotificationVisibility.VISIBILITY_SECRET,
      ),
      iosNotificationOptions: const IOSNotificationOptions(showNotification: false),
      foregroundTaskOptions: taskOptions(stopped: _stopped),
    );
  }

  Future<void> _ensureStarted() async {
    if (_stopped) return;
    if (!await FlutterForegroundTask.isRunningService) {
      await FlutterForegroundTask.requestNotificationPermission();
      final l = AndroidPlatform.l10n;
      final result = await FlutterForegroundTask.startService(
        serviceId: linkServiceId,
        serviceTypes: [ForegroundServiceTypes.specialUse],
        notificationTitle: l.noticeConnecting,
        notificationText: l.noticeSetupBody,
        callback: startCallback,
      );
      if (result is ServiceRequestFailure) throw const LinkFailure('service unavailable');
    }
  }

  @override
  Future<void> reload({String? server}) {
    _stopped = false;
    return _controls = _controls.catchError((Object _) {}).then((_) async {
      _configure();
      await platform.bootEnabled(true);
      await _ensureStarted();
      FlutterForegroundTask.sendDataToTask({'op': 'reload', 'server': ?server});
      // One server's: the others' open conversations are left alone.
      if (server == null) {
        sync();
      } else {
        _backends[server]?.sync();
      }
    });
  }

  @override
  void cancelNotices(String server) => unawaited(platform.cancelNotices(server: server).catchError((Object _) {}));

  @override
  Future<void> stop() {
    _stopped = true;
    for (final backend in _backends.values) {
      backend.failPending(const LinkFailure('stopped'));
    }
    return _controls = _controls.catchError((Object _) {}).then((_) async {
      _configure();
      await platform.bootEnabled(false);
      // Persist the no-boot policy before stopping, including a killed service.
      if (await FlutterForegroundTask.isRunningService) {
        await FlutterForegroundTask.updateService(foregroundTaskOptions: taskOptions(stopped: true));
        await FlutterForegroundTask.stopService();
      }
      await platform.cancelNotices();
      receive({'type': 'status', 'status': const LinkStatus(phase: LinkPhase.stopped).toJson()});
    });
  }

  @override
  void retry(String server) {
    if (!_stopped) FlutterForegroundTask.sendDataToTask({'op': 'retry', 'server': server});
  }

  @override
  void rename(String server, String name) {
    if (!_stopped) FlutterForegroundTask.sendDataToTask({'op': 'rename', 'server': server, 'name': name});
  }

  void settingsChanged(JsonMap settings) =>
      FlutterForegroundTask.sendDataToTask({'op': 'settings', 'settings': settings});

  Future<void> _openedNotice() async {
    final notice = await platform.consumeOpened();
    if (notice == null || _disposed) return;
    if (_opened.hasListener) {
      _opened.add(notice);
    } else {
      _unopened
        ..clear()
        ..add(notice);
    }
  }

  /// Call after live sources subscribe to opened; also called on every resume.
  Future<void> foreground() async {
    await _ensureStarted();
    _setSteps(true);
    _lease?.cancel();
    _lease = Timer.periodic(
      const Duration(seconds: 20),
      (_) => FlutterForegroundTask.sendDataToTask({'op': 'uiLease', 'on': true}),
    );
    sync();
    await _openedNotice();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      unawaited(foreground().catchError((Object _) {}));
    } else {
      _lease?.cancel();
      _setSteps(false);
    }
  }

  Future<void> dispose() async {
    _lease?.cancel();
    _setSteps(false);
    _disposed = true;
    WidgetsBinding.instance.removeObserver(this);
    FlutterForegroundTask.removeTaskDataCallback(receive);
    AndroidPlatform.channel.setMethodCallHandler(null);
    await _controls;
    for (final backend in _backends.values.toList()) {
      await backend.dispose();
    }
    _backends.clear();
    await _opened.close();
  }
}

ForegroundTaskOptions taskOptions({required bool stopped}) => ForegroundTaskOptions(
  eventAction: ForegroundTaskEventAction.repeat(60000),
  autoRunOnBoot: !stopped,
  autoRunOnMyPackageReplaced: !stopped,
  allowAutoRestart: !stopped,
  allowWakeLock: true,
  allowWifiLock: true,
);
