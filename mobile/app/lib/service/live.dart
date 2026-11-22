import 'dart:async';
import 'dart:convert';

import 'package:flutter/widgets.dart';

import '../state/settings.dart';
import 'android_platform.dart';
import 'backend.dart';
import 'live_connection.dart';
import 'live_device.dart';
import 'live_sessions.dart';
import 'service_backend.dart';
import 'spawn_preferences.dart';
import 'storage.dart';

/// Await before constructing the live sources/PhoneStore. After they subscribe
/// to backend.opened, call parts.backend.foreground() once to consume a cold
/// notification launch; lifecycle resumes do this automatically thereafter.
Future<LiveParts> startLive() async {
  WidgetsFlutterBinding.ensureInitialized();
  final storage = PreferencesStorage();
  final repository = PhoneRepository(storage, SecureKeyStorage());
  final data = await repository.loadServers();
  final settings = await repository.loadSettings();
  final platform = AndroidPlatform();
  final stopped = data.activated.isNotEmpty && data.activated.every((c) => c.stopped);
  // Make/read the key before the service starts: a cold service may otherwise
  // read incomplete preferences while the first-run key is being generated.
  final backend = await ServiceBackend.create(stopped: stopped, platform: platform, start: false);
  final servers = await LiveServers.load(
    repository: repository,
    driver: backend,
    data: data,
    statusOf: (server) => backend.backend(server).status,
    appVersion: await platform.version(),
    forget: backend.forget,
  );
  final device = LiveDevice(storage, servers: () => [for (final c in servers.all) (id: c.id, name: c.value.server)]);
  final parts = LiveParts._(backend, servers, settings, storage, device);
  if (!servers.allStopped) await backend.activate();
  await parts.device.refresh();
  return parts;
}

class LiveParts {
  LiveParts._(this.backend, this.servers, this.settings, this.storage, this.device) {
    settings.addListener(_saveSettings);
  }
  final ServiceBackend backend;
  final LiveServers servers;
  final AppSettings settings;
  final PhoneStorage storage;
  final LiveDevice device;
  Future<void> _writes = Future.value();
  Future<void> get saved => _writes;
  void _saveSettings() {
    final value = settingsJson(settings);
    backend.settingsChanged(value);
    _writes = _writes.catchError((Object _) {}).then((_) async {
      await storage.write(PhoneRepository.settingsKey, jsonEncode(value));
      backend.settingsChanged(value);
    });
  }

  /// Forgets a server and what this phone kept of it (DESIGN-mobile §16.5).
  void remove(String id, Future<void> Function() drained) =>
      servers.remove(id, perServerKeys: [...LiveSessions.storageKeys, spawnPreferencesKey], drained: drained);

  /// Disposes the UI end only. Explicit ConnectionSource.disconnect stops SSH
  /// and the service; closing the activity leaves the foreground owner alive.
  Future<void> dispose() async {
    device.dispose();
    await device.saved;
    settings.removeListener(_saveSettings);
    await _writes;
    await servers.settled;
    servers.dispose();
    settings.dispose();
    await backend.dispose();
  }
}
