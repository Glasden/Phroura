import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/device.dart';
import 'backend.dart';
import 'keep_alive.dart';
import 'notices.dart';

abstract class DevicePlatform {
  Future<JsonMap> read();
  Future<void> open(String page);
}

class AndroidDevicePlatform implements DevicePlatform {
  static const channel = MethodChannel('dev.phroura.mobile/device');
  @override
  Future<JsonMap> read() async => jsonMap(await channel.invokeMethod<Object>('read'));
  @override
  Future<void> open(String page) => channel.invokeMethod('open', {'page': page, 'channel': linkChannel});
}

class LiveDevice extends ValueNotifier<KeepAliveView> with WidgetsBindingObserver implements DeviceSource {
  LiveDevice(this.storage, {DevicePlatform? platform, DateTime Function()? clock, bool periodic = true})
    : platform = platform ?? AndroidDevicePlatform(),
      clock = clock ?? DateTime.now,
      super(KeepAliveView(since: (clock ?? DateTime.now)(), until: (clock ?? DateTime.now)())) {
    if (periodic) {
      _timer = Timer.periodic(const Duration(minutes: 1), (_) => unawaited(refresh()));
      WidgetsBinding.instance.addObserver(this);
      _observing = true;
    }
  }
  static const confirmationsKey = 'device.confirmations.v1';
  final PhoneStorage storage;
  final DevicePlatform platform;
  final DateTime Function() clock;
  Timer? _timer;
  bool _disposed = false, _observing = false;
  Future<void> _writes = Future.value();
  Future<void>? _refreshing;
  final _confirmations = <String, bool>{};

  @override
  Future<void> refresh() => _refreshing ??= _refresh().whenComplete(() => _refreshing = null);
  Future<void> _refresh() async {
    JsonMap system = {};
    try {
      system = await platform.read();
    } catch (_) {}
    final connection = decodeHistory(await _read(ConnectionHistory.key));
    final confirmed = decodeHistory(await _read(confirmationsKey));
    for (final key in confirmed.keys) {
      _confirmations.putIfAbsent(key, () => confirmed[key] == true);
    }
    final switches = [for (final kind in SystemSwitch.values) _switch(kind, system)];
    final screen = optionalMap(system['screen']) ?? {};
    if (!_disposed) {
      value = keepAliveView(
        now: clock(),
        startedAt: recordTime(connection['since']),
        events: readEvents(connection),
        screen: readEvents(screen),
        switches: switches,
      );
    }
  }

  Future<String?> _read(String key) async {
    try {
      return await storage.read(key);
    } catch (_) {
      return null;
    }
  }

  SwitchView _switch(SystemSwitch kind, JsonMap system) {
    final j = optionalMap(system[kind.name]) ?? {};
    var state = SwitchState.values.where((v) => v.name == j['state']).firstOrNull ?? SwitchState.unknown;
    if (state == SwitchState.unknown && _confirmations[kind.name] == true) state = SwitchState.confirmed;
    return SwitchView(
      kind,
      state,
      lockScreen: LockScreenNotices.values.where((v) => v.name == j['lockScreen']).firstOrNull,
    );
  }

  @override
  void confirm(SystemSwitch kind, bool on) {
    final state = value.switches.where((s) => s.kind == kind).firstOrNull?.state;
    if (state != SwitchState.unknown && state != SwitchState.confirmed) return;
    _confirmations[kind.name] = on;
    final encoded = jsonEncode(_confirmations);
    _writes = _writes.catchError((Object _) {}).then((_) => storage.write(confirmationsKey, encoded));
    unawaited(_writes.then((_) => refresh()));
  }

  Future<void> _open(String page) async {
    try {
      await platform.open(page);
    } catch (_) {}
    await refresh();
  }

  @override
  Future<void> open(SystemSwitch kind) => _open(kind.name);
  @override
  Future<void> openChannel() => _open('channel');
  @override
  Future<void> openTextSize() => _open('textSize');
  @override
  Future<void> openAnimations() => _open('animations');
  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed) unawaited(refresh());
  }

  Future<void> get saved => _writes;
  @override
  void dispose() {
    _disposed = true;
    _timer?.cancel();
    if (_observing) WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }
}
