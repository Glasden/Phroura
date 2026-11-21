import 'package:flutter/foundation.dart';

import 'connection.dart';
import 'sessions.dart';

export 'sessions.dart' show sessionKey, sessionKeyParts;

/// One server the phone keeps (ADR-0087 §10).
@immutable
class PhoneServer {
  const PhoneServer({required this.id, required this.connection, required this.sessions});

  /// Stable while the phone keeps it; never shown.
  final String id;
  final ConnectionSource connection;

  /// Its own sessions, projects and history, with ids as in the store's list
  /// of all of them: the projects page and the pages for one project ask
  /// this one (DESIGN-mobile §16.4).
  final SessionsSource sessions;

  /// What the interface calls it.
  String get name => connection.value.server;
}

/// The servers the phone keeps (DESIGN-mobile §16). With one, nothing shows
/// a server layer.
abstract class ServersSource implements Listenable {
  /// The servers set up, in the order the user added them; empty on the
  /// first run.
  List<PhoneServer> get all;

  /// The one being set up: on the first run, or after "添加服务器" (§16.5).
  /// It takes the first-run steps (§3.5), and joins [all] once it connects.
  ConnectionSource? get adding;

  /// Starts adding one; the one already being added when there is one.
  ConnectionSource add();

  /// Gives up the one being added; on the first run there is always one.
  void cancelAdd();

  /// Forgets a server and what the phone kept of it (§16.5); not the last.
  void remove(String id);

  /// Forgets the one being set up as [remove] does: one set up before and
  /// left unfinished (§16.5).
  void removeAdding();
}

/// The most servers a phone keeps (§16.5).
const serversMost = 5;

extension ServersLookup on ServersSource {
  /// Several servers: the interface names them (§16).
  bool get several => all.length > 1;

  PhoneServer? byId(String id) => all.where((s) => s.id == id).firstOrNull;

  /// The server of an id's server part; an empty part is the first server's
  /// (the fixed sources of the tests and the demo have one).
  PhoneServer? of(String server) => server.isEmpty ? all.firstOrNull : byId(server);

  /// The server a session is on, by its id ([sessionKey]).
  PhoneServer? ofSession(String sessionId) => of(sessionKeyParts(sessionId).server);
}
