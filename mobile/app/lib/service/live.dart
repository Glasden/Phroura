import 'dart:async';
import 'dart:convert';

import 'package:flutter/widgets.dart';

import '../state/settings.dart';
import 'android_platform.dart';
import 'backend.dart';
import 'live_connection.dart';
import 'live_device.dart';
import 'service_backend.dart';
import 'storage.dart';

/// Await before constructing the live sources/PhoneStore. After they subscribe
/// to backend.opened, call parts.backend.foreground() once to consume a cold
/// notification launch; lifecycle resumes do this automatically thereafter.
Future<LiveParts> startLive() async {
  WidgetsFlutterBinding.ensureInitialized();
  final storage = PreferencesStorage();
  final repository = PhoneRepository(storage, SecureKeyStorage());
  final config = await repository.loadConfig();
  final settings = await repository.loadSettings();
  final platform = AndroidPlatform();
  // Make/read the key before the service starts: a cold service may otherwise
  // read incomplete preferences while the first-run key is being generated.
  final backend = await ServiceBackend.create(stopped: config.stopped, platform: platform, start: false);
  final connection = await LiveConnection.load(
    repository: repository,
    driver: backend,
    status: backend.status,
    appVersion: await platform.version(),
  );
  final parts = LiveParts._(backend, connection, settings, storage, LiveDevice(storage));
  if (!connection.config.stopped) await backend.activate();
  await parts.device.refresh();
  return parts;
}

class LiveParts {
  LiveParts._(this.backend, this.connection, this.settings, this.storage, this.device) {
    settings.addListener(_saveSettings);
  }
  final ServiceBackend backend;
  final LiveConnection connection;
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

  /// Disposes the UI end only. Explicit ConnectionSource.disconnect stops SSH
  /// and the service; closing the activity leaves the foreground owner alive.
  Future<void> dispose() async {
    device.dispose();
    await device.saved;
    settings.removeListener(_saveSettings);
    await _writes;
    await connection.settled;
    connection.dispose();
    settings.dispose();
    await backend.dispose();
  }
}
