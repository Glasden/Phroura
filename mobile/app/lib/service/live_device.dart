import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/device.dart';
import 'backend.dart';
import 'keep_alive.dart';
import 'notices.dart';
import 'storage.dart' show legacyServerId;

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
  LiveDevice(
    this.storage, {
    DevicePlatform? platform,
    DateTime Function()? clock,
    bool periodic = true,
    List<({String id, String name})> Function()? servers,
  }) : platform = platform ?? AndroidDevicePlatform(),
       servers = servers ?? _legacyOnly,
       clock = clock ?? DateTime.now,
       super(KeepAliveView(since: (clock ?? DateTime.now)(), until: (clock ?? DateTime.now)())) {
    if (periodic) {
      _timer = Timer.periodic(const Duration(minutes: 1), (_) => unawaited(refresh()));
      WidgetsBinding.instance.addObserver(this);
      _observing = true;
    }
  }
  static const confirmationsKey = 'device.confirmations.v1';
  static List<({String id, String name})> _legacyOnly() => const [(id: legacyServerId, name: '')];
  final PhoneStorage storage;

  /// The servers set up, in their order: each has its own connection history.
  final List<({String id, String name})> Function() servers;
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
    final servers = this.servers();
    final histories = [for (final s in servers) decodeHistory(await _readWith(() => readHistory(storage, s.id)))];
    final confirmed = decodeHistory(await _read(confirmationsKey));
    for (final key in confirmed.keys) {
      _confirmations.putIfAbsent(key, () => confirmed[key] == true);
    }
    final switches = [for (final kind in SystemSwitch.values) _switch(kind, system)];
    final screen = optionalMap(system['screen']) ?? {};
    if (_disposed) return;
    final now = clock();
    final views = [
      for (final h in histories.isEmpty ? [<String, Object?>{}] : histories)
        keepAliveView(
          now: now,
          startedAt: recordTime(h['since']),
          events: readEvents(h),
          screen: readEvents(screen),
          switches: switches,
        ),
    ];
    final first = views.first;
    // The window starts when the earliest record does.
    final since = views.map((v) => v.since).reduce((a, b) => a.isBefore(b) ? a : b);
    value = KeepAliveView(
      switches: first.switches,
      since: views.length > 1 ? since : first.since,
      until: first.until,
      online: first.online,
      drops: first.drops,
      longestDrop: first.longestDrop,
      allRecovered: first.allRecovered,
      longestScreenOff: first.longestScreenOff,
      servers: views.length > 1
          ? [
              for (var i = 0; i < views.length; i++)
                ServerTrack(
                  id: servers[i].id,
                  name: servers[i].name,
                  since: views[i].since,
                  online: views[i].online,
                  drops: views[i].drops,
                  longestDrop: views[i].longestDrop,
                  allRecovered: views[i].allRecovered,
                ),
            ]
          : const [],
    );
  }

  Future<String?> _read(String key) => _readWith(() => storage.read(key));

  Future<String?> _readWith(Future<String?> Function() read) async {
    try {
      return await read();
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
