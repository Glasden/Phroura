import 'dart:async';
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/scheduler.dart';
import 'package:material_ui/material_ui.dart';

import '../app.dart';
import '../l10n/app_localizations.dart';
import '../shell/routes.dart';
import '../state/connection.dart';
import '../state/device.dart';
import '../state/merged.dart';
import '../state/servers.dart';
import '../state/settings.dart';
import '../state/store.dart';
import 'backend.dart';
import 'device_picker.dart';
import 'live.dart';
import 'live_chats.dart';
import 'live_connection.dart';
import 'live_prompts.dart';
import 'live_sessions.dart';
import 'live_shells.dart';
import 'live_spawns.dart';
import 'service_backend.dart' show OpenedNotice;
import 'spawn_preferences.dart';

/// The phone's small values (projects, unread marks, activity) of one server:
/// another server's are apart.
class ServerStorage implements PhoneStorage {
  ServerStorage(this.inner, this.server);
  final PhoneStorage inner;

  /// `user@host:port`.
  final String server;

  String _key(String key) => 'server[$server].$key';

  @override
  Future<String?> read(String key) => inner.read(_key(key));

  @override
  Future<void> write(String key, String? value) => inner.write(_key(key), value);
}

class _ServerParts {
  _ServerParts(
    String server,
    this.address,
    this.backend,
    this.sessions,
    this.chats,
    this.prompts,
    this.name,
    this.shells,
  ) : wrapped = ServerSessions(server, sessions, name: name);
  final String address;
  final Backend backend;
  final LiveSessions sessions;
  final LiveChats chats;
  final LivePrompts prompts;
  final ValueNotifier<String?> name;
  final LiveShells? shells;
  final ServerSessions wrapped;

  void dispose() {
    shells?.dispose();
    wrapped.dispose();
    sessions.dispose();
    prompts.dispose();
    chats.dispose();
    name.dispose();
  }
}

/// The live store (ADR-0053 §4): each server's sources over its own end of
/// the foreground service's bridge, kept apart by [ServerStorage], and the
/// lists of all of them (ADR-0087 §10). It is the store's [ServersSource].
class LiveStore extends ChangeNotifier implements ServersSource {
  LiveStore({
    required this.backendOf,
    required this.servers,
    required this.settings,
    required this.storage,
    required this.device,
    required this.l,
    this.removeServer,
    DateTime Function()? now,
  }) : now = now ?? DateTime.now {
    _spawns = LiveSpawns(storage);
    store = PhoneStore(
      servers: this,
      sessions: _merged,
      chats: MergedChats(() => {for (final e in _parts.entries) e.key: e.value.chats}),
      prompts: MergedPrompts(() => {for (final e in _parts.entries) e.key: e.value.prompts}),
      settings: settings,
      device: device,
      now: this.now,
      picker: DevicePicker(),
      spawns: _spawns,
      shells: MergedShells(() => {for (final e in _parts.entries) e.key: e.value.shells}),
    );
    _sync();
    servers.addListener(_sync);
  }

  /// A server's end of the bridge.
  final Backend Function(String server) backendOf;
  final LiveServers servers;
  final AppSettings settings;
  final PhoneStorage storage;
  final DeviceSource device;
  final L10n l;
  final DateTime Function() now;

  /// Forgets a server with what the phone kept of it; [LiveServers.remove]
  /// when not given.
  final void Function(String id, Future<void> Function() drained)? removeServer;

  late final PhoneStore store;
  late final LiveSpawns _spawns;
  final _merged = MergedSessions();
  final _parts = <String, _ServerParts>{};
  final _watched = <LiveConnection>{};
  List<PhoneServer> _all = const [];
  bool _disposed = false;

  _ServerParts _build(LiveConnection c) {
    late final LiveSessions sessions;
    final backend = backendOf(c.id);
    final chats = LiveChats(backend: backend, resumedCodexPath: (id) => sessions.resumedCodexPath(id));
    final prompts = LivePrompts(backend: backend, chats: chats);
    sessions = LiveSessions(
      backend: backend,
      storage: ServerStorage(storage, c.config.address),
      l: l,
      now: now,
      prompts: prompts,
    );
    final shells = backend is ShellBackend ? LiveShells(backend, now: now) : null;
    return _ServerParts(c.id, c.config.address, backend, sessions, chats, prompts, ValueNotifier(null), shells);
  }

  void _sync() {
    if (_disposed) return;
    final all = servers.all;
    final several = all.length > 1;
    final next = <String, _ServerParts>{};
    final dropped = <_ServerParts>[];
    for (final c in all) {
      var parts = _parts[c.id];
      // The same server at another address keeps nothing of the old one.
      if (parts != null && parts.address != c.config.address) {
        parts = null;
      }
      parts ??= _build(c);
      parts.name.value = several ? c.value.server : null;
      next[c.id] = parts;
      if (_watched.add(c)) c.addListener(_renamed);
    }
    for (final e in _parts.entries) {
      if (next[e.key] != e.value) dropped.add(e.value);
    }
    for (final c in _watched.where((c) => !all.contains(c)).toList()) {
      c.removeListener(_renamed);
      _watched.remove(c);
    }
    _parts
      ..clear()
      ..addAll(next);
    _all = List.unmodifiable([
      for (final c in all) PhoneServer(id: c.id, connection: c, sessions: next[c.id]!.wrapped),
    ]);
    _merged.parts = [for (final c in all) next[c.id]!.wrapped];
    _spawns.sync({for (final e in next.entries) e.key: (address: e.value.address, backend: e.value.backend)});
    notifyListeners();
    if (dropped.isEmpty) return;
    // The pages let go of the old ones as they rebuild.
    SchedulerBinding.instance.addPostFrameCallback((_) {
      for (final parts in dropped) {
        parts.dispose();
      }
    });
  }

  void _renamed() {
    if (_disposed) return;
    final several = _all.length > 1;
    for (final s in _all) {
      _parts[s.id]?.name.value = several ? s.connection.value.server : null;
    }
  }

  @override
  List<PhoneServer> get all => _all;
  @override
  ConnectionSource? get adding => servers.adding;
  @override
  ConnectionSource add() => servers.add();
  @override
  void cancelAdd() => servers.cancelAdd();

  @override
  void removeAdding() {
    final id = servers.adding?.config.id;
    if (id != null && servers.all.isNotEmpty) remove(id);
  }

  @override
  void remove(String id) {
    final sessions = _parts[id]?.sessions;
    Future<void> drained() async {
      sessions?.closeWrites();
      await sessions?.persisted;
    }

    if (removeServer != null) {
      removeServer!(id, drained);
    } else {
      servers.remove(id, perServerKeys: [...LiveSessions.storageKeys, spawnPreferencesKey], drained: drained);
    }
    // Taken off the list: from now on it writes nothing (removal is refused
    // for the last one, which keeps writing).
    if (!servers.all.any((c) => c.id == id) && servers.adding?.id != id) sessions?.closeWrites();
  }

  /// Where a tapped notice leads: its session's id, once its server's
  /// sessions have it (a cold start waits for the first snapshot), or null
  /// after [within]. An empty [server] is the first one's.
  Future<String?> sessionNamed(String server, String name, {Duration within = const Duration(seconds: 15)}) async {
    String? find() => store.servers.of(server)?.sessions.sessions.where((s) => s.name == name).firstOrNull?.id;
    final found = find();
    if (found != null) return found;
    final done = Completer<String?>();
    void check() {
      final id = find();
      if (id != null && !done.isCompleted) done.complete(id);
    }

    _merged.addListener(check);
    addListener(check);
    final timer = Timer(within, () {
      if (!done.isCompleted) done.complete(null);
    });
    try {
      return await done.future;
    } finally {
      timer.cancel();
      _merged.removeListener(check);
      removeListener(check);
    }
  }

  @override
  void dispose() {
    _disposed = true;
    servers.removeListener(_sync);
    for (final c in _watched) {
      c.removeListener(_renamed);
    }
    _merged.dispose();
    _spawns.dispose();
    for (final parts in _parts.values) {
      parts.dispose();
    }
    super.dispose();
  }
}

/// The app on the live store: a tapped notice opens its conversation over
/// whatever page was open.
class LiveRoot extends StatefulWidget {
  const LiveRoot({super.key, required this.parts, this.program, this.light});
  final LiveParts parts;
  final ui.FragmentProgram? program;
  final ValueListenable<List<double>>? light;

  @override
  State<LiveRoot> createState() => _LiveRootState();
}

class _LiveRootState extends State<LiveRoot> {
  final _navigator = GlobalKey<NavigatorState>();
  late final LiveStore _live;
  StreamSubscription<OpenedNotice>? _opened;

  @override
  void initState() {
    super.initState();
    final parts = widget.parts;
    final locale = basicLocaleListResolution(WidgetsBinding.instance.platformDispatcher.locales, L10n.supportedLocales);
    _live = LiveStore(
      backendOf: parts.backend.backend,
      servers: parts.servers,
      settings: parts.settings,
      storage: parts.storage,
      device: parts.device,
      l: lookupL10n(locale),
      removeServer: parts.remove,
    );
    _opened = parts.backend.opened.listen((notice) => unawaited(_open(notice)));
    // A notice tapped while the app was not running: now that it is heard.
    unawaited(parts.backend.foreground().catchError((Object _) {}));
  }

  Future<void> _open(OpenedNotice notice) async {
    final id = await _live.sessionNamed(notice.server, notice.session);
    final navigator = _navigator.currentState;
    if (id == null || navigator == null || !mounted) return;
    navigator.popUntil((route) => route.isFirst);
    _live.store.sessions.markSeen(id);
    await openChat(navigator.context, id);
  }

  @override
  void dispose() {
    unawaited(_opened?.cancel());
    _live.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      PhrouraApp(store: _live.store, program: widget.program, light: widget.light, navigatorKey: _navigator);
}
