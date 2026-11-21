import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/keep_alive.dart';
import 'package:phroura/service/storage.dart' show legacyServerId;
import 'package:phroura_core/phroura_core.dart';

class _SlowStorage extends MemoryStorage {
  final started = Completer<void>();
  final resume = Completer<void>();
  int writes = 0;

  @override
  Future<void> write(String key, String? value) async {
    if (value != null) {
      writes++;
      if (!started.isCompleted) started.complete();
      await resume.future;
    }
    await super.write(key, value);
  }
}

void main() {
  final now = DateTime.utc(2026, 11, 20, 12);
  const online = LinkStatus(phase: LinkPhase.online), stopped = LinkStatus(phase: LinkPhase.stopped);

  test('connection histories have independent keys and events', () async {
    final storage = MemoryStorage();
    var time = now;
    final dev = ConnectionHistory(storage, 'dev', clock: () => time);
    final box = ConnectionHistory(storage, 'box', clock: () => time);
    await dev.load();
    await box.load();
    dev.status(online);
    time = time.add(const Duration(minutes: 1));
    box.status(online);
    time = time.add(const Duration(minutes: 1));
    dev.status(stopped, intentional: true);
    await Future.wait([dev.flush(), box.flush()]);

    final devEvents = readEvents(decodeHistory(await storage.read(historyKey('dev'))));
    final boxEvents = readEvents(decodeHistory(await storage.read(historyKey('box'))));
    expect(devEvents.map((e) => e.kind), ['online', 'stopped']);
    expect(devEvents.first.at, now);
    expect(boxEvents.map((e) => e.kind), ['online']);
    expect(boxEvents.single.at, now.add(const Duration(minutes: 1)));
    expect(await storage.read(ConnectionHistory.key), isNull);
  });

  test('main resumes legacy history and then uses its own key', () async {
    final storage = MemoryStorage();
    final since = now.subtract(const Duration(hours: 1));
    final observed = now.subtract(const Duration(minutes: 5));
    final legacy = jsonEncode({
      'since': since.toIso8601String(),
      'observedAt': observed.toIso8601String(),
      'events': [KeepAliveEvent(since, 'online').toJson()],
    });
    await storage.write(ConnectionHistory.key, legacy);
    final main = ConnectionHistory(storage, legacyServerId, clock: () => now);
    final other = ConnectionHistory(storage, 'other', clock: () => now);
    await main.load();
    await other.load();

    expect(main.since, since);
    expect(main.observedAt, observed);
    expect(main.events.map((e) => e.kind), ['online', 'down']);
    expect(main.events.last.at, observed);
    expect(other.since, now);
    expect(other.events, isEmpty);
    expect(await readHistory(storage, 'other'), isNull);
    expect(await storage.read(historyKey(legacyServerId)), isNull);

    await main.flush();
    final migrated = await storage.read(historyKey(legacyServerId));
    expect(migrated, isNotNull);
    expect(await readHistory(storage, legacyServerId), migrated);
    expect(await storage.read(ConnectionHistory.key), legacy);
  });

  test('discard drains the active write and skips queued and later checkpoints', () async {
    final storage = _SlowStorage();
    final history = ConnectionHistory(storage, 'removed', clock: () => now);
    await history.load();
    history.status(online);
    final writing = history.flush();
    await storage.started.future;
    final queued = history.flush();
    final discarded = history.discard();
    storage.resume.complete();
    await discarded;
    await storage.write(historyKey('removed'), null);
    await Future.wait([writing, queued, history.flush()]);
    expect(storage.writes, 1);
    expect(await readHistory(storage, 'removed'), isNull);
  });
}
