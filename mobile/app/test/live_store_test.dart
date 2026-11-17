import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/device_picker.dart';
import 'package:phroura/service/live_root.dart';
import 'package:phroura/state/connection.dart';
import 'package:phroura/state/fake/fake_connection.dart';
import 'package:phroura/state/fake/fake_device.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  final now = DateTime.utc(2026, 11, 14, 12);
  late FakeBackend backend;
  late FakeConnection connection;
  late MemoryStorage storage;
  late LiveStore live;

  ConnectionView at(String address) => ConnectionView(state: LinkState.online, server: 'dev', address: address);
  Future<void> settle() => Future<void>.delayed(const Duration(milliseconds: 20));

  setUp(() {
    backend = FakeBackend();
    connection = FakeConnection(at('u@a.example:22'));
    storage = MemoryStorage();
    live = LiveStore(
      backend: backend,
      connection: connection,
      settings: AppSettings(),
      storage: storage,
      device: FakeDevice(now),
      l: lookupL10n(const Locale('zh')),
      now: () => now,
    );
  });

  tearDown(() => live.dispose());

  test('live store provides the system picker', () {
    expect(live.store.picker, isA<DevicePicker>());
  });

  test('each server keeps its own projects; another server gets new sources', () async {
    final first = live.store;
    await settle();
    first.sessions.addProject('/srv/app');
    await settle();
    expect(storage.values.keys.where((k) => k.startsWith('server[u@a.example:22].')), isNotEmpty);

    var rebuilt = 0;
    live.addListener(() => rebuilt++);
    connection.value = at('u@a.example:22'); // the same server: nothing changes
    expect(rebuilt, 0);
    connection.value = at('u@b.example:22');
    expect(rebuilt, 1);
    expect(identical(live.store, first), isFalse);
    await settle();
    expect(live.store.sessions.projects, isEmpty);
    // Back on the first server, its projects are there again.
    connection.value = at('u@a.example:22');
    await settle();
    expect(live.store.sessions.projects.single.path, '/srv/app');
  });

  test('assembled chats read the rollout selected by a phone Codex resume', () async {
    backend.onList = (_) async => [
      SessionRecord(agent: 'codex', id: 'record', transcriptPath: '/saved/rollout.jsonl', updatedAt: now),
    ];
    await settle();
    backend.onLaunchStart = (_) async {
      backend.snapshot.value = TmuxSnapshot(
        sessions: [testSession(name: 'ph-new-1', kind: 'codex', state: null, sessionId: null, transcript: null)],
      );
      return const LaunchStartResult(name: 'ph-new-1');
    };
    final result = await live.store.sessions.start(AgentKind.codex, '/app', resume: 'record');
    final chat = live.store.chats.open(result.sessionId!);
    expect(chat.error, isNull);
    expect(backend.feeds.single.path, '/saved/rollout.jsonl');
    await chat.send('Continue');
    expect(backend.sendRequests.single.transcriptPath, isNull);
    chat.close();
  });

  test('a tapped notice waits for its session to be there', () async {
    await settle();
    final found = live.sessionNamed('ph-atlas-1');
    await settle();
    backend.snapshot.value = TmuxSnapshot(
      sessions: [TmuxSession(id: r'$7', name: 'ph-atlas-1', path: '/srv/atlas', windows: const [])],
    );
    expect(await found, r'$7');
    expect(await live.sessionNamed('ph-none', within: const Duration(milliseconds: 50)), isNull);
  });
}
