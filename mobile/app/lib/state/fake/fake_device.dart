import 'package:flutter/foundation.dart';

import '../device.dart';

/// Canvas G3: one switch to confirm, two drops in the last 24 hours.
class FakeDevice extends ValueNotifier<KeepAliveView> implements DeviceSource {
  FakeDevice(DateTime now) : super(typicalKeepAlive(now));

  final opened = <String>[];
  int refreshes = 0;

  @override
  Future<void> refresh() async => refreshes++;

  @override
  Future<void> open(SystemSwitch kind) async => opened.add(kind.name);

  @override
  void confirm(SystemSwitch kind, bool on) {
    value = KeepAliveView(
      switches: [
        for (final s in value.switches)
          s.kind == kind && (s.state == SwitchState.unknown || s.state == SwitchState.confirmed)
              ? SwitchView(kind, on ? SwitchState.confirmed : SwitchState.unknown, lockScreen: s.lockScreen)
              : s,
      ],
      since: value.since,
      until: value.until,
      online: value.online,
      drops: value.drops,
      longestDrop: value.longestDrop,
      allRecovered: value.allRecovered,
      longestScreenOff: value.longestScreenOff,
      servers: value.servers,
    );
  }

  @override
  Future<void> openChannel() async => opened.add('channel');

  @override
  Future<void> openTextSize() async => opened.add('textSize');

  @override
  Future<void> openAnimations() async => opened.add('animations');
}

KeepAliveView typicalKeepAlive(DateTime now) {
  final since = now.subtract(const Duration(hours: 24));
  final drop1 = now.subtract(const Duration(hours: 9, minutes: 12));
  final drop2 = now.subtract(const Duration(hours: 2, minutes: 40));
  return KeepAliveView(
    switches: const [
      SwitchView(SystemSwitch.notifications, SwitchState.on),
      SwitchView(SystemSwitch.battery, SwitchState.on),
      SwitchView(SystemSwitch.background, SwitchState.unknown),
      SwitchView(SystemSwitch.lockScreen, SwitchState.on, lockScreen: LockScreenNotices.all),
    ],
    since: since,
    until: now,
    online: [
      Span(since, drop1),
      Span(drop1.add(const Duration(seconds: 48)), drop2),
      Span(drop2.add(const Duration(seconds: 6)), now),
    ],
    drops: 2,
    longestDrop: const Duration(seconds: 48),
    longestScreenOff: const Duration(hours: 3, minutes: 12),
  );
}
