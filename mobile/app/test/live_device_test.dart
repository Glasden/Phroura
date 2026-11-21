// Check: /home/ubuntu/sdk/flutter/bin/flutter test test/live_device_test.dart
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/keep_alive.dart';
import 'package:phroura/service/storage.dart' show legacyServerId;
import 'package:phroura/service/live_device.dart';
import 'package:phroura/state/device.dart';
import 'package:phroura_core/phroura_core.dart';

class _Platform implements DevicePlatform {
  JsonMap values = {};
  final opened = <String>[];
  bool fail = false;
  @override
  Future<JsonMap> read() async => values;
  @override
  Future<void> open(String page) async {
    opened.add(page);
    if (fail) throw Exception('unavailable');
  }
}

void main() {
  final now = DateTime.utc(2026, 11, 14, 12);
  DateTime ago(int hours) => now.subtract(Duration(hours: hours));
  KeepAliveEvent event(int hours, String kind) => KeepAliveEvent(ago(hours), kind);
  test('clips online and drop intervals across the 24-hour boundary', () {
    final v = keepAliveView(
      now: now,
      startedAt: ago(30),
      events: [event(30, 'online'), event(26, 'down'), event(22, 'online')],
    );
    expect(v.since, ago(24));
    expect(v.online.single.from, ago(22));
    expect(v.online.single.to, now);
    expect(v.drops, 1);
    expect(v.longestDrop, const Duration(hours: 2));
    expect(v.allRecovered, true);
    final trimmed = trimEvents([
      event(30, 'online'),
      event(26, 'down'),
      event(25, 'manual'),
      event(22, 'online'),
    ], ago(24));
    expect(trimmed.every((e) => !e.at.isBefore(ago(24))), true);
    expect(keepAliveView(now: now, startedAt: ago(30), events: trimmed).allRecovered, false);
  });
  test('an ongoing drop is not recovered; future events do not close it', () {
    final v = keepAliveView(
      now: now,
      startedAt: ago(5),
      events: [event(5, 'online'), event(2, 'down'), KeepAliveEvent(now.add(const Duration(hours: 1)), 'online')],
    );
    expect(v.drops, 1);
    expect(v.longestDrop, const Duration(hours: 2));
    expect(v.allRecovered, false);
  });
  test('user disconnect is not a drop; manually recovered drops are counted', () {
    final stopped = keepAliveView(
      now: now,
      startedAt: ago(6),
      events: [event(6, 'online'), event(4, 'stopped'), event(2, 'manual'), event(1, 'online')],
    );
    expect(stopped.drops, 0);
    expect(stopped.online.length, 2);
    expect(stopped.allRecovered, true);
    final manual = keepAliveView(
      now: now,
      startedAt: ago(6),
      events: [event(6, 'online'), event(4, 'down'), event(2, 'manual'), event(1, 'online')],
    );
    expect(manual.drops, 1);
    expect(manual.longestDrop, const Duration(hours: 3));
    expect(manual.allRecovered, false);
  });
  test('screen-off spans cross boundary, remain open and ignore older spans', () {
    final v = keepAliveView(
      now: now,
      startedAt: ago(30),
      screen: [event(30, 'off'), event(28, 'on'), event(26, 'off'), event(20, 'on'), event(3, 'off')],
    );
    expect(v.longestScreenOff, const Duration(hours: 4));
  });
  test('no records means an empty timeline starting now', () {
    final v = keepAliveView(now: now);
    expect(v.since, now);
    expect(v.online, isEmpty);
    expect(v.drops, 0);
    expect(v.longestDrop, null);
    expect(v.longestScreenOff, null);
    expect(v.allRecovered, true);
  });
  test('recorder coalesces transitions and preserves manual recovery across service restart', () async {
    final storage = MemoryStorage();
    var time = ago(5);
    final history = ConnectionHistory(storage, legacyServerId, clock: () => time);
    await history.load();
    history.status(const LinkStatus(phase: LinkPhase.online));
    await history.flush();
    time = ago(4);
    history.status(const LinkStatus(phase: LinkPhase.retrying));
    time = ago(3);
    history.manual(time);
    await history.flush();
    final restored = ConnectionHistory(storage, legacyServerId, clock: () => time);
    await restored.load();
    time = ago(1);
    restored.status(const LinkStatus(phase: LinkPhase.online));
    await restored.flush();
    final j = decodeHistory(await storage.read(historyKey(legacyServerId)));
    expect(keepAliveView(now: now, startedAt: recordTime(j['since']), events: readEvents(j)).allRecovered, false);
    expect(jsonEncode(j), isNot(contains('reason')));
    history.status(const LinkStatus(phase: LinkPhase.stopped), intentional: true);
    await history.flush();
  });
  test('retryNow is a manual recovery and a crash resumes from the last checkpoint', () async {
    final storage = MemoryStorage();
    var time = ago(5);
    final history = ConnectionHistory(storage, legacyServerId, clock: () => time);
    await history.load();
    history.status(const LinkStatus(phase: LinkPhase.online));
    await history.flush();
    time = ago(2);
    final restarted = ConnectionHistory(storage, legacyServerId, clock: () => time);
    await restarted.load();
    expect(restarted.events.last.at, ago(5));
    restarted.manualRetry();
    time = ago(1);
    restarted.status(const LinkStatus(phase: LinkPhase.online));
    await restarted.flush();
    final j = decodeHistory(await storage.read(historyKey(legacyServerId)));
    final view = keepAliveView(now: now, startedAt: recordTime(j['since']), events: readEvents(j));
    expect(view.drops, 1);
    expect(view.allRecovered, false);
    expect(view.longestDrop, const Duration(hours: 4));
  });

  test('known system states override confirmations; unknowns persist confirmation and actions fail quietly', () async {
    final storage = MemoryStorage(), platform = _Platform();
    platform.values = {
      'notifications': {'state': 'off'},
      'battery': {'state': 'on'},
      'background': {'state': 'unknown'},
      'lockScreen': {'state': 'on', 'lockScreen': 'hideContent'},
    };
    final d = LiveDevice(storage, platform: platform, clock: () => now, periodic: false);
    await d.refresh();
    d.confirm(SystemSwitch.notifications, true);
    await d.saved;
    d.confirm(SystemSwitch.background, true);
    await d.saved;
    await d.refresh();
    expect(d.value.switches[0].state, SwitchState.off);
    expect(d.value.switches[2].state, SwitchState.confirmed);
    expect(d.value.switches[3].lockScreen, LockScreenNotices.hideContent);
    d.dispose();
    final restored = LiveDevice(storage, platform: platform, clock: () => now, periodic: false);
    await restored.refresh();
    expect(restored.value.switches[2].state, SwitchState.confirmed);
    platform.values['background'] = {'state': 'off'};
    await restored.refresh();
    expect(restored.value.switches[2].state, SwitchState.off);
    platform.fail = true;
    await restored.open(SystemSwitch.battery);
    await restored.openChannel();
    await restored.openTextSize();
    await restored.openAnimations();
    expect(platform.opened, ['battery', 'channel', 'textSize', 'animations']);
    restored.dispose();
  });
}
