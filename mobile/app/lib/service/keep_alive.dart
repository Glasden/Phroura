import 'dart:async';
import 'dart:convert';

import 'package:phroura_core/phroura_core.dart';

import '../state/device.dart';
import 'backend.dart';
import 'storage.dart' show legacyServerId;

DateTime? recordTime(Object? value) =>
    value is num ? DateTime.fromMillisecondsSinceEpoch(value.toInt(), isUtc: true) : jsonTime(value);

class KeepAliveEvent {
  const KeepAliveEvent(this.at, this.kind);
  final DateTime at;

  /// online, down, stopped, manual; screen history uses off/on.
  final String kind;
  factory KeepAliveEvent.fromJson(JsonMap j) => KeepAliveEvent(recordTime(j['at'])!, j['kind'] as String);
  JsonMap toJson() => {'at': at.toUtc().toIso8601String(), 'kind': kind};
}

/// Keep the mode immediately before the cutoff as a baseline. A pending drop's
/// manual marker is independent, so keep its latest preceding marker too.
List<KeepAliveEvent> trimEvents(List<KeepAliveEvent> events, DateTime cutoff) {
  final before = events.where((e) => e.at.isBefore(cutoff)).toList();
  final baseline = before.where((e) => e.kind != 'manual').lastOrNull;
  final manual = before.where((e) => e.kind == 'manual').lastOrNull;
  return [
    if (baseline != null) KeepAliveEvent(cutoff, baseline.kind),
    if (manual != null && baseline?.kind == 'down' && !manual.at.isBefore(baseline!.at))
      KeepAliveEvent(cutoff, 'manual'),
    ...events.where((e) => !e.at.isBefore(cutoff)),
  ];
}

/// Pure conversion, shared by the UI and tests. Intentional stops are a separate
/// mode, never inferred as drops from a gap in the online spans.
KeepAliveView keepAliveView({
  required DateTime now,
  DateTime? startedAt,
  List<KeepAliveEvent> events = const [],
  List<KeepAliveEvent> screen = const [],
  List<SwitchView> switches = const [],
}) {
  final cutoff = now.subtract(const Duration(hours: 24));
  final since = startedAt == null || startedAt.isAfter(now) ? now : (startedAt.isAfter(cutoff) ? startedAt : cutoff);
  final online = <Span>[];
  var mode = 'stopped', manual = false, drops = 0, allRecovered = true;
  DateTime? began;
  Duration? longestDrop, longestScreenOff;
  DateTime bound(DateTime at) => at.isBefore(since) ? since : (at.isAfter(now) ? now : at);
  void close(DateTime at, {required bool automatic}) {
    if (began == null) return;
    final from = bound(began), until = bound(at);
    if (!until.isAfter(from)) return;
    if (mode == 'online') online.add(Span(from, until));
    if (mode == 'down') {
      drops++;
      final length = until.difference(from);
      if (longestDrop == null || length > longestDrop!) longestDrop = length;
      if (!automatic || manual) allRecovered = false;
    }
  }

  for (final e in _ordered(events)) {
    if (e.at.isAfter(now)) continue;
    if (e.kind == 'manual') {
      if (mode == 'down') manual = true;
      continue;
    }
    if (!const ['online', 'down', 'stopped'].contains(e.kind) || e.kind == mode) continue;
    close(e.at, automatic: e.kind == 'online');
    mode = e.kind;
    began = e.at;
    manual = false;
  }
  close(now, automatic: false);
  DateTime? off;
  for (final e in _ordered(screen)) {
    if (e.at.isAfter(now)) continue;
    if (e.kind == 'off') {
      off ??= e.at;
    }
    if (e.kind == 'on' && off != null) {
      final length = bound(e.at).difference(bound(off));
      if (length > Duration.zero && (longestScreenOff == null || length > longestScreenOff)) longestScreenOff = length;
      off = null;
    }
  }
  if (off != null) {
    final length = now.difference(bound(off));
    if (length > Duration.zero && (longestScreenOff == null || length > longestScreenOff)) longestScreenOff = length;
  }
  return KeepAliveView(
    since: since,
    until: now,
    online: online,
    drops: drops,
    longestDrop: longestDrop,
    allRecovered: allRecovered,
    longestScreenOff: longestScreenOff,
    switches: switches,
  );
}

/// Where each server's connection history is kept (DESIGN-mobile §16.5).
String historyKey(String server) => '${ConnectionHistory.key}[$server]';

/// A server's history as stored: the one-server record from before ADR-0087
/// is [legacyServerId]'s until its own key is written.
Future<String?> readHistory(PhoneStorage storage, String server) async =>
    await storage.read(historyKey(server)) ??
    (server == legacyServerId ? await storage.read(ConnectionHistory.key) : null);

/// Only the foreground isolate writes connection history. Coalesced transition
/// writes and minute checkpoints; no paths, names, reasons or agent text.
class ConnectionHistory {
  ConnectionHistory(this.storage, this.server, {DateTime Function()? clock}) : clock = clock ?? DateTime.now;
  static const key = 'keepAlive.connection.v1';
  final PhoneStorage storage;
  final String server;
  final DateTime Function() clock;
  DateTime? since, observedAt, manualAt;
  final events = <KeepAliveEvent>[];
  Timer? _timer;
  Future<void> _writes = Future.value();
  bool _discarded = false;
  String get mode => events.where((e) => e.kind != 'manual').lastOrNull?.kind ?? 'stopped';
  Future<void> load() async {
    final j = decodeHistory(await readHistory(storage, server));
    since = recordTime(j['since']) ?? clock();
    observedAt = recordTime(j['observedAt']);
    manualAt = recordTime(j['manualAt']);
    events.addAll(readEvents(j));
    // A killed service cannot close its online span. Last checkpoint is the
    // last known observation, not evidence that it stayed online until reboot.
    if (mode == 'online') events.add(KeepAliveEvent(observedAt ?? clock(), 'down'));
  }

  void manual(DateTime? at) {
    if (at == null || at == manualAt) return;
    manualAt = at;
    // Apply at receipt: a stale clock or delayed restart cannot reorder events.
    events.add(KeepAliveEvent(clock(), 'manual'));
    _schedule();
  }

  void manualRetry() {
    if (mode != 'down') return;
    events.add(KeepAliveEvent(clock(), 'manual'));
    _schedule();
  }

  void status(LinkStatus status, {bool intentional = false}) {
    final next = intentional
        ? 'stopped'
        : status.phase == LinkPhase.online
        ? 'online'
        : mode == 'online'
        ? 'down'
        : mode;
    if (next != mode) {
      events.add(KeepAliveEvent(clock(), next));
      _schedule();
    }
  }

  void _schedule() {
    if (_discarded) return;
    _timer ??= Timer(const Duration(seconds: 1), () {
      _timer = null;
      unawaited(flush().catchError((Object _) {}));
    });
  }

  Future<void> flush() {
    if (_discarded) return Future.value();
    _timer?.cancel();
    _timer = null;
    observedAt = clock();
    final trimmed = trimEvents(events, clock().subtract(const Duration(hours: 24)));
    events
      ..clear()
      ..addAll(trimmed);
    final encoded = jsonEncode({
      'since': since?.toUtc().toIso8601String(),
      'observedAt': observedAt!.toUtc().toIso8601String(),
      'manualAt': manualAt?.toUtc().toIso8601String(),
      'events': events.map((e) => e.toJson()).toList(),
    });
    return _writes = _writes.catchError((Object _) {}).then((_) {
      if (!_discarded) return storage.write(historyKey(server), encoded);
    });
  }

  /// Wait out a write already in progress so it cannot restore a deleted key.
  Future<void> discard() {
    _discarded = true;
    _timer?.cancel();
    _timer = null;
    return _writes.catchError((Object _) {});
  }
}

JsonMap decodeHistory(String? text) {
  try {
    return text == null ? {} : jsonMap(jsonDecode(text));
  } catch (_) {
    return {};
  }
}

List<KeepAliveEvent> readEvents(JsonMap j) {
  final result = <KeepAliveEvent>[];
  for (final item in j['events'] as List? ?? []) {
    try {
      result.add(KeepAliveEvent.fromJson(jsonMap(item)));
    } catch (_) {
      /* Skip a damaged entry. */
    }
  }
  return result;
}

// Preserve wire order when multiple transitions share a millisecond.
Iterable<KeepAliveEvent> _ordered(List<KeepAliveEvent> events) {
  final indexed = events.indexed.toList()
    ..sort((a, b) {
      final time = a.$2.at.compareTo(b.$2.at);
      return time != 0 ? time : a.$1.compareTo(b.$1);
    });
  return indexed.map((e) => e.$2);
}
