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
import '../state/settings.dart';
import '../state/store.dart';
import 'backend.dart';
import 'device_picker.dart';
import 'live.dart';
import 'live_chats.dart';
import 'live_prompts.dart';
import 'live_sessions.dart';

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

/// The live store (ADR-0053 §4): the sources over the foreground service's
/// backend, made again for another server.
class LiveStore extends ChangeNotifier {
  LiveStore({
    required this.backend,
    required this.connection,
    required this.settings,
    required this.storage,
    required this.device,
    required this.l,
    DateTime Function()? now,
  }) : now = now ?? DateTime.now {
    _build();
    connection.addListener(_connection);
  }

  final Backend backend;
  final ConnectionSource connection;
  final AppSettings settings;
  final PhoneStorage storage;
  final DeviceSource device;
  final L10n l;
  final DateTime Function() now;

  late PhoneStore _store;
  PhoneStore get store => _store;
  late String _server;
  late LiveSessions _sessions;
  late LiveChats _chats;
  late LivePrompts _prompts;

  void _build() {
    _server = connection.value.address;
    late final LiveSessions sessions;
    _chats = LiveChats(backend: backend, resumedCodexPath: (id) => sessions.resumedCodexPath(id));
    _prompts = LivePrompts(backend: backend, chats: _chats);
    sessions = _sessions = LiveSessions(
      backend: backend,
      storage: ServerStorage(storage, _server),
      l: l,
      now: now,
      prompts: _prompts,
    );
    _store = PhoneStore(
      connection: connection,
      sessions: _sessions,
      chats: _chats,
      prompts: _prompts,
      settings: settings,
      device: device,
      now: now,
      picker: DevicePicker(),
    );
  }

  void _connection() {
    final server = connection.value.address;
    if (server.isEmpty || server == _server) return;
    final (sessions, chats, prompts) = (_sessions, _chats, _prompts);
    _build();
    notifyListeners();
    // The pages let go of the old ones as they rebuild with the new store.
    SchedulerBinding.instance.addPostFrameCallback((_) => _dispose(sessions, chats, prompts));
  }

  static void _dispose(LiveSessions sessions, LiveChats chats, LivePrompts prompts) {
    sessions.dispose();
    prompts.dispose();
    chats.dispose();
  }

  /// Where a tapped notice leads: its session's id, once the sessions have
  /// it (a cold start waits for the first snapshot), or null after [within].
  Future<String?> sessionNamed(String name, {Duration within = const Duration(seconds: 15)}) async {
    String? find() => store.sessions.sessions.where((s) => s.name == name).firstOrNull?.id;
    final found = find();
    if (found != null) return found;
    final sessions = store.sessions;
    final done = Completer<String?>();
    void check() {
      final id = find();
      if (id != null && !done.isCompleted) done.complete(id);
    }

    sessions.addListener(check);
    final timer = Timer(within, () {
      if (!done.isCompleted) done.complete(null);
    });
    try {
      return await done.future;
    } finally {
      timer.cancel();
      sessions.removeListener(check);
    }
  }

  @override
  void dispose() {
    connection.removeListener(_connection);
    _dispose(_sessions, _chats, _prompts);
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
  StreamSubscription<String>? _opened;

  @override
  void initState() {
    super.initState();
    final parts = widget.parts;
    final locale = basicLocaleListResolution(WidgetsBinding.instance.platformDispatcher.locales, L10n.supportedLocales);
    _live = LiveStore(
      backend: parts.backend,
      connection: parts.connection,
      settings: parts.settings,
      storage: parts.storage,
      device: parts.device,
      l: lookupL10n(locale),
    );
    _opened = parts.backend.opened.listen((name) => unawaited(_open(name)));
    // A notice tapped while the app was not running: now that it is heard.
    unawaited(parts.backend.foreground().catchError((Object _) {}));
  }

  Future<void> _open(String name) async {
    final id = await _live.sessionNamed(name);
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
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: _live,
    builder: (context, _) =>
        PhrouraApp(store: _live.store, program: widget.program, light: widget.light, navigatorKey: _navigator),
  );
}
