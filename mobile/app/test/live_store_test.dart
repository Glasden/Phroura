import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/l10n/app_localizations.dart';
import 'package:phroura/service/backend.dart';
import 'package:phroura/service/bridge.dart';
import 'package:phroura/service/device_picker.dart';
import 'package:phroura/service/live_connection.dart';
import 'package:phroura/service/live_root.dart';
import 'package:phroura/service/storage.dart';
import 'package:phroura/state/fake/fake_device.dart';
import 'package:phroura/state/models.dart';
import 'package:phroura/state/servers.dart';
import 'package:phroura/state/settings.dart';
import 'package:phroura/state/shell.dart';
import 'package:phroura_core/phroura_core.dart';

import 'support/fake_backend.dart';
import 'support/wire.dart';

class _Keys implements KeyStorage {
  String? value;
  @override
  Future<String?> read() async => value;
  @override
  Future<void> write(String privatePem) async => value = privatePem;
}

class _Driver implements ConnectionDriver {
  final cancelled = <String>[];
  @override
  void cancelNotices(String server) => cancelled.add(server);
  @override
  Future<void> reload({String? server}) async {}
  @override
  Future<void> stop() async {}
  @override
  void retry(String server) {}
  @override
  void rename(String server, String name) {}
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  final now = DateTime.utc(2026, 11, 14, 12);
  final online = ValueNotifier(const LinkStatus(phase: LinkPhase.online));
  late Map<String, FakeBackend> backends;
  late MemoryStorage storage;
  late LiveServers servers;
  late LiveStore live;

  Future<void> settle() => Future<void>.delayed(const Duration(milliseconds: 20));

  /// Sets [c] up on [host] and connects it.
  Future<void> connectOn(LiveConnection c, String host) async {
    c.setServer(host: host, port: 22, user: 'u');
    await servers.settled;
    c.trustHostKey('SHA256:k');
    c.connect();
    await servers.settled;
  }

  FakeBackend backendOf(int i) => backends[live.all[i].id]!;

  setUp(() async {
    backends = {};
    storage = MemoryStorage();
    servers = await LiveServers.load(
      repository: PhoneRepository(storage, _Keys()),
      driver: _Driver(),
      statusOf: (_) => online,
      appVersion: '1',
      clock: () => now,
      probe: (_, _) async => const HostKeyProbe('SHA256:k'),
    );
    await connectOn(servers.adding!, 'a.example');
    live = LiveStore(
      backendOf: (id) => backends.putIfAbsent(id, FakeBackend.new),
      servers: servers,
      settings: AppSettings(),
      storage: storage,
      device: FakeDevice(now),
      l: lookupL10n(const Locale('zh')),
      now: () => now,
    );
  });

  tearDown(() {
    live.dispose();
    servers.dispose();
  });

  test('live store provides the system picker', () {
    expect(live.store.picker, isA<DevicePicker>());
  });

  test('live store supplies the server’s quick shell to Chat', () async {
    final requests = <JsonMap>[];
    late final BridgeBackend backend;
    backend = BridgeBackend(
      send: wired((j) {
        requests.add(j);
        if (j['id'] case final id?) {
          backend.receive({
            'type': 'result',
            'id': id,
            'result': {'reason': 'noAgent'},
          });
        }
      }),
    );
    backend.receive({
      'type': 'state',
      'status': const LinkStatus(phase: LinkPhase.online).toJson(),
      'snapshot': TmuxSnapshot(sessions: [testSession(name: 'ph-a-1')]).toJson(),
    });
    final assembled = LiveStore(
      backendOf: (_) => backend,
      servers: servers,
      settings: AppSettings(),
      storage: storage,
      device: FakeDevice(now),
      l: lookupL10n(const Locale('zh')),
      now: () => now,
    );
    addTearDown(() async {
      assembled.dispose();
      await backend.dispose();
    });
    final key = sessionKey(assembled.all.single.id, r'$1');
    final shell = assembled.store.shells.of(key);
    expect(shell.available, isTrue);
    expect(assembled.store.shells.of(r'$1'), same(shell));
    expect(assembled.store.shells.of(sessionKey('unknown', r'$1')).available, isFalse);
    expect(live.store.shells.of(key).available, isFalse);
    shell.run('pwd', agent: AgentKind.claude);
    await settle();
    expect(shell.runs.single.started, now);
    expect(shell.runs.single.refusal, ShellRefusal.noAgent);
    expect(requests.singleWhere((j) => j['op'] == 'shell.run')['params'], containsPair('session', 'ph-a-1'));
  });

  test('each server keeps its own projects; another address gets new sources', () async {
    await settle();
    final store = live.store;
    store.sessions.addProject('/srv/app');
    await settle();
    expect(storage.values.keys.where((k) => k.startsWith('server[u@a.example:22].')), isNotEmpty);

    // A second server: its own, empty; the list of all of them has the first's.
    await connectOn(servers.add(), 'b.example');
    await settle();
    expect(live.all, hasLength(2));
    expect(identical(live.store, store), isTrue);
    expect(live.all[0].sessions.projects.single.path, '/srv/app');
    expect(live.all[1].sessions.projects, isEmpty);
    expect(store.sessions.projects.single.server, live.all[0].id);

    // The first one at another address keeps nothing of the old one; back
    // there, its projects are there again.
    final first = servers.byId(live.all[0].id)!;
    await connectOn(first, 'c.example');
    await settle();
    expect(live.all.map((s) => s.connection), [servers.all[0], servers.all[1]]);
    expect(live.byId(first.id)!.sessions.projects, isEmpty);
    await connectOn(first, 'a.example');
    await settle();
    expect(live.byId(first.id)!.sessions.projects.single.path, '/srv/app');
  });

  test('with several servers, sessions are on one list, named by their server, each over its own bridge', () async {
    await connectOn(servers.add(), 'b.example');
    await settle();
    backendOf(0).snapshot.value = TmuxSnapshot(
      sessions: [testSession(name: 'ph-a-1', path: '/a')],
    );
    backendOf(1).snapshot.value = TmuxSnapshot(
      sessions: [testSession(name: 'ph-b-1', path: '/b')],
    );
    await settle();
    final sessions = live.store.sessions.sessions;
    expect(sessions.map((s) => s.id).toSet(), {sessionKey(live.all[0].id, r'$1'), sessionKey(live.all[1].id, r'$1')});
    expect(sessions.map((s) => s.serverName).toSet(), {'a', 'b'});
    expect(live.store.servers.ofSession(sessionKey(live.all[1].id, r'$1'))!.name, 'b');

    // The second's goes to the second's bridge.
    final second = sessions.firstWhere((s) => s.server == live.all[1].id);
    final chat = live.store.chats.open(second.id);
    await settle();
    expect(backendOf(1).feeds, isNotEmpty);
    expect(backendOf(0).feeds, isEmpty);
    chat.close();

    // Back to one: no names.
    live.remove(live.all[1].id);
    await settle();
    expect(live.store.sessions.sessions.single.serverName, isNull);
  });

  test('assembled chats read the rollout selected by a phone Codex resume', () async {
    final backend = backendOf(0);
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
    final found = live.sessionNamed('', 'ph-atlas-1');
    await settle();
    backendOf(0).snapshot.value = TmuxSnapshot(
      sessions: [TmuxSession(id: r'$7', name: 'ph-atlas-1', path: '/srv/atlas', windows: const [])],
    );
    expect(await found, sessionKey(live.all[0].id, r'$7'));
    expect(await live.sessionNamed('', 'ph-none', within: const Duration(milliseconds: 50)), isNull);
  });
}
