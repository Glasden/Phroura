import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart' show JsonMap;

import '../state/spawns.dart';
import 'backend.dart';
import 'spawn_bridge.dart';
import 'spawn_preferences.dart';

/// The interface's projection of the connection isolate's spawn state.
class LiveSpawns extends ChangeNotifier implements SpawnSource {
  LiveSpawns(this.storage);
  final PhoneStorage storage;
  final _servers = <String, _SpawnServer>{};
  final _handles = Expando<String>();

  void sync(Map<String, ({String address, Backend backend})> servers) {
    for (final id in _servers.keys.toList()) {
      final server = servers[id];
      if (server == null || _servers[id]!.key != spawnStorageKey(server.address)) {
        _servers.remove(id)!.backend.spawnView.removeListener(notifyListeners);
      }
    }
    for (final e in servers.entries) {
      final backend = e.value.backend;
      if (backend is! SpawnBackend || _servers.containsKey(e.key)) continue;
      final source = backend as SpawnBackend;
      final server = _SpawnServer(spawnStorageKey(e.value.address), source);
      _servers[e.key] = server;
      source.spawnView.addListener(notifyListeners);
      unawaited(_readFallback(e.key, server));
    }
    notifyListeners();
  }

  Future<void> _readFallback(String id, _SpawnServer server) async {
    try {
      final saved = await storage.read(server.key);
      if (!identical(_servers[id], server) || server.settings != null) return;
      server.fallback = SpawnPreferences.decode(saved);
      notifyListeners();
    } catch (_) {}
  }

  @override
  List<SpawnCard> get cards {
    final entries = [for (final server in _servers.values) ...server.view.cards.values]
      ..sort((a, b) => a.receivedAt.compareTo(b.receivedAt));
    for (final entry in entries) {
      _handles[entry.card] = entry.handle;
    }
    return List.unmodifiable(entries.map((entry) => entry.card));
  }

  @override
  SpawnEnd? endOf(String requestId) {
    SpawnEnding? latest;
    for (final server in _servers.values) {
      final view = server.view;
      if (view.cards.values.any((e) => e.card.requestId == requestId)) return null;
      final ended = view.ended[requestId];
      if (ended != null && (latest == null || ended.until.isAfter(latest.until))) latest = ended;
    }
    return latest != null && latest.until.isAfter(DateTime.now()) ? latest.reason : null;
  }

  @override
  Future<SpawnAnswer> answer(
    SpawnCard card, {
    required bool allow,
    bool trust = false,
    bool allowPlaces = false,
  }) async {
    final server = _servers[card.serverId], handle = _handles[card];
    if (server == null || handle == null || !server.view.cards.containsKey(handle)) return SpawnAnswer.gone;
    return server.backend.answerSpawn(handle, allow: allow, trust: trust, allowPlaces: allowPlaces);
  }

  @override
  bool enabled(String serverId) => _servers[serverId]?.preferences.enabled ?? true;

  @override
  StandinState state(String serverId) =>
      _servers[serverId]?.settings?.state ?? (enabled(serverId) ? StandinState.idle : StandinState.off);

  @override
  List<SpawnTrust> trusted(String serverId) => _servers[serverId]?.preferences.trust ?? const [];

  @override
  List<SpawnPlace> places(String serverId) => _servers[serverId]?.preferences.places ?? const [];

  void _edit(String serverId, JsonMap edit) {
    final server = _servers[serverId];
    server?.backend.editSpawns(server.key, edit);
  }

  @override
  void setEnabled(String serverId, bool on) => _edit(serverId, {'action': 'enable', 'value': on});

  @override
  void revokeTrust(String serverId, SpawnTrust trust) =>
      _edit(serverId, {'action': 'revokeTrust', 'kind': trust.kind, 'name': trust.name, 'fp': trust.fp});

  @override
  void revokePlace(String serverId, SpawnPlace place) =>
      _edit(serverId, {'action': 'revokePlace', 'repo': ?place.repo, 'dir': ?place.dir});

  @override
  void dispose() {
    for (final server in _servers.values) {
      server.backend.spawnView.removeListener(notifyListeners);
    }
    _servers.clear();
    super.dispose();
  }
}

class _SpawnServer {
  _SpawnServer(this.key, this.backend);
  final String key;
  final SpawnBackend backend;
  SpawnPreferences fallback = const SpawnPreferences();
  SpawnSettings? get settings => backend.spawnView.value.settings?.key == key ? backend.spawnView.value.settings : null;
  SpawnPreferences get preferences => settings?.preferences ?? fallback;
  SpawnView get view =>
      backend.spawnView.value.settings?.key == null || settings != null ? backend.spawnView.value : const SpawnView();
}
