import 'package:flutter/widgets.dart';

import 'chat.dart';
import 'connection.dart';
import 'device.dart';
import 'prompt.dart';
import 'servers.dart';
import 'sessions.dart';
import 'settings.dart';
import 'shell.dart';
import 'spawns.dart';

/// Everything the interface reads and asks, one source per area so that each
/// area changes its own file. The live store is backed by the foreground
/// service (lib/service/); lib/state/fake/ is the fixed one of the tests and
/// the demo.
class PhoneStore {
  PhoneStore({
    required this.servers,
    required SessionsSource sessions,
    required this.chats,
    required this.prompts,
    required this.settings,
    required this.device,
    this.picker = const NoPicker(),
    SpawnSource? spawns,
    ShellSource? shells,
    DateTime Function()? now,
  }) : spawns = spawns ?? NoSpawns(),
       shells = shells ?? NoShells(),
       sessions = spawns == null ? sessions : SpawnSessions(sessions, spawns),
       now = now ?? DateTime.now;

  /// The servers and their connections (DESIGN-mobile §16).
  final ServersSource servers;

  /// All the servers' sessions in one list, and the conversations and
  /// prompts by those sessions' ids. What belongs to one server (its
  /// projects, starting a session) is asked of that server's
  /// [PhoneServer.sessions].
  final SessionsSource sessions;
  final ChatSource chats;
  final PromptSource prompts;
  final AppSettings settings;
  final DeviceSource device;

  /// The system's screens for choosing attachments (ADR-0055 §2).
  final Picker picker;

  /// Spawn cards and what the phone keeps for them per server (ADR-0093).
  final SpawnSource spawns;

  /// Each session's quick shell (ADR-0134): [NoShells] where none is wired,
  /// and the input never goes into command mode.
  final ShellSource shells;

  /// The clock the interface reads: fixed in the tests, for the screenshots.
  final DateTime Function() now;
}

extension StoreServers on PhoneStore {
  /// The connection of the server a session is on; null once that server is
  /// gone.
  ConnectionSource? linkOf(String sessionId) => servers.ofSession(sessionId)?.connection;

  /// The server a session is on is connected.
  bool onlineFor(String sessionId) => linkOf(sessionId)?.value.state == LinkState.online;
}

/// Hands the store down the tree.
class StoreScope extends InheritedWidget {
  const StoreScope({super.key, required this.store, required super.child});
  final PhoneStore store;

  static PhoneStore of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<StoreScope>()!.store;

  @override
  bool updateShouldNotify(StoreScope old) => old.store != store;
}
