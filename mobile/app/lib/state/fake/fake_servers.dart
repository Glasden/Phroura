import 'package:flutter/foundation.dart';

import '../connection.dart';
import '../servers.dart';
import '../sessions.dart';
import '../store.dart';
import 'fake_connection.dart';

/// The servers of the tests and the demo.
class FakeServers extends ChangeNotifier implements ServersSource {
  FakeServers(List<PhoneServer> all, {this._adding, this.joining}) : _all = List.of(all) {
    _adding?.addListener(_joined);
  }

  /// One server, as most fixtures have: on the first run, its connection is
  /// the one being set up, and joins with [sessions] once it connects.
  factory FakeServers.one(FakeConnection connection, SessionsSource sessions) =>
      connection.value.state == LinkState.firstRun
      ? FakeServers(const [], adding: connection, joining: sessions)
      : FakeServers([PhoneServer(id: 'main', connection: connection, sessions: sessions)]);

  final List<PhoneServer> _all;
  ConnectionSource? _adding;

  /// The sessions the one being added has once it connects.
  final SessionsSource? joining;

  /// The servers [remove] was asked to forget, and how often [add] made one.
  final removed = <String>[];
  int adds = 0;

  void _joined() {
    final adding = _adding;
    if (adding == null || adding.value.state == LinkState.firstRun || joining == null) return;
    adding.removeListener(_joined);
    _adding = null;
    _all.add(PhoneServer(id: 'added${_all.length}', connection: adding, sessions: joining!));
    notifyListeners();
  }

  @override
  List<PhoneServer> get all => List.unmodifiable(_all);
  @override
  ConnectionSource? get adding => _adding;
  @override
  ConnectionSource add() {
    if (_adding != null) return _adding!;
    adds++;
    final made = _adding = FakeConnection(
      const ConnectionView(state: LinkState.firstRun, publicKeyLine: fakePublicLine),
    )..addListener(_joined);
    notifyListeners();
    return made;
  }

  @override
  void cancelAdd() {
    if (_all.isEmpty || _adding == null) return;
    _adding!.removeListener(_joined);
    _adding = null;
    notifyListeners();
  }

  @override
  void removeAdding() {
    if (_all.isEmpty || _adding == null) return;
    removed.add('adding');
    cancelAdd();
  }

  /// The only one's fingerprint forgotten: it is the one being set up again.
  void backToSettingUp() {
    final only = _all.single;
    _all.clear();
    _adding = only.connection;
    notifyListeners();
  }

  @override
  void remove(String id) {
    if (_all.length <= 1) return;
    removed.add(id);
    _all.removeWhere((s) => s.id == id);
    notifyListeners();
  }
}

/// The fixtures' phone key, as authorized_keys takes it.
const fakePublicLine =
    'restrict ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFakeKeyForTheFixturesOnly00000000000000 phroura-phone-2026-11-14';

/// The first server's connection in a fixture, or the one being set up.
FakeConnection fakeLink(PhoneStore store) =>
    (store.servers.all.firstOrNull?.connection ?? store.servers.adding) as FakeConnection;
