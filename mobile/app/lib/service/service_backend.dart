import 'dart:async';

import 'package:flutter/widgets.dart';
import 'package:flutter_foreground_task/flutter_foreground_task.dart';
import 'package:phroura_core/phroura_core.dart';

import 'android_platform.dart';
import 'bridge.dart';
import 'live_connection.dart';
import 'notices.dart';
import 'task.dart';

/// Activity-isolate endpoint. Construction attaches the message port before a
/// service can publish its first state; resume performs a full reconciliation.
class ServiceBackend extends BridgeBackend with WidgetsBindingObserver implements ConnectionDriver {
  ServiceBackend._(this.platform) : super(send: FlutterForegroundTask.sendDataToTask) {
    FlutterForegroundTask.initCommunicationPort();
    FlutterForegroundTask.addTaskDataCallback(receive);
    WidgetsBinding.instance.addObserver(this);
    AndroidPlatform.channel.setMethodCallHandler((call) async {
      if (call.method == 'opened') await _openedNotice();
    });
  }
  final AndroidPlatform platform;
  bool _stopped = false;
  Future<void> _controls = Future.value();
  Timer? _lease;

  static Future<ServiceBackend> create({required bool stopped, AndroidPlatform? platform, bool start = true}) async {
    final backend = ServiceBackend._(platform ?? AndroidPlatform()).._stopped = stopped;
    backend._configure();
    await backend.platform.bootEnabled(!stopped);
    if (!stopped && start) await backend.activate();
    return backend;
  }

  Future<void> activate() async {
    await platform.bootEnabled(!_stopped);
    await _ensureStarted();
    sync();
  }

  @override
  void receive(Object data) {
    final before = status.value.phase;
    super.receive(data);
    if (before != LinkPhase.online && status.value.phase == LinkPhase.online) sync();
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
  Future<void> reload() {
    _stopped = false;
    return _controls = _controls.catchError((Object _) {}).then((_) async {
      _configure();
      await platform.bootEnabled(true);
      await _ensureStarted();
      send({'op': 'reload'});
      sync();
    });
  }

  @override
  Future<void> stop() {
    _stopped = true;
    failPending(const LinkFailure('stopped'));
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
  void retry() {
    if (!_stopped) send({'op': 'retry'});
  }

  @override
  void rename(String name) {
    if (!_stopped) send({'op': 'rename', 'name': name});
  }

  void settingsChanged(JsonMap settings) => send({'op': 'settings', 'settings': settings});
  Future<void> _openedNotice() async {
    final session = await platform.consumeOpened();
    if (session != null) receive({'type': 'opened', 'session': session});
  }

  /// Call after live sources subscribe to opened; also called on every resume.
  Future<void> foreground() async {
    await _ensureStarted();
    setSteps(true);
    _lease?.cancel();
    _lease = Timer.periodic(const Duration(seconds: 20), (_) => send({'op': 'uiLease', 'on': true}));
    sync();
    await _openedNotice();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) {
      unawaited(foreground().catchError((Object _) {}));
    } else {
      _lease?.cancel();
      setSteps(false);
    }
  }

  @override
  Future<void> dispose() async {
    _lease?.cancel();
    setSteps(false);
    WidgetsBinding.instance.removeObserver(this);
    FlutterForegroundTask.removeTaskDataCallback(receive);
    AndroidPlatform.channel.setMethodCallHandler(null);
    await super.dispose();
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
