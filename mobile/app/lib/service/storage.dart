import 'dart:convert';

import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:phroura_core/phroura_core.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../glass/glass.dart';
import '../state/connection.dart' show hostShortName;
import '../state/settings.dart';
import 'backend.dart';

/// Uncached preferences: the activity and service have different Dart heaps.
class PreferencesStorage implements PhoneStorage {
  final _preferences = SharedPreferencesAsync();
  @override
  Future<String?> read(String key) => _preferences.getString('phroura.$key');
  @override
  Future<void> write(String key, String? value) async {
    if (value == null) {
      await _preferences.remove('phroura.$key');
    } else {
      await _preferences.setString('phroura.$key', value);
    }
  }
}

abstract class KeyStorage {
  Future<String?> read();
  Future<void> write(String privatePem);
}

class SecureKeyStorage implements KeyStorage {
  static const _storage = FlutterSecureStorage(aOptions: AndroidOptions(resetOnError: false));
  static const key = 'phroura.phone.privateKey';
  @override
  Future<String?> read() => _storage.read(key: key);
  @override
  Future<void> write(String privatePem) => _storage.write(key: key, value: privatePem);
}

/// Public connection metadata only. The private key never enters preferences
/// or a message to the interface; the service hands it to its own link
/// isolate (ADR-0058) and to nothing else.
class PhoneConfig {
  String host = '', user = '';

  /// The user's name for the server, empty when none (§3.5).
  String name = '';
  int port = 22;
  String? trustedKey, seenKey, keyType, publicLine;
  DateTime? trustedAt, manualConnectAt;
  bool stopped = false, activated = false;

  bool get serverSet => host.isNotEmpty && user.isNotEmpty;
  bool get complete => serverSet && trustedKey != null && publicLine != null;

  /// The user's name for it, or the host's first label (`dev-hk` of
  /// `dev-hk.example.com`); an IP address whole.
  String get server => name.isNotEmpty ? name : hostShortName(host);
  String get address => serverSet ? '$user@$host:$port' : '';

  factory PhoneConfig.fromJson(JsonMap j) => PhoneConfig()
    ..host = j['host'] as String? ?? ''
    ..user = j['user'] as String? ?? ''
    ..name = j['name'] as String? ?? ''
    ..port = j['port'] as int? ?? 22
    ..trustedKey = j['trustedKey'] as String?
    ..seenKey = j['seenKey'] as String?
    ..keyType = j['keyType'] as String?
    ..publicLine = j['publicLine'] as String?
    ..trustedAt = jsonTime(j['trustedAt'])
    ..manualConnectAt = jsonTime(j['manualConnectAt'])
    ..stopped = j['stopped'] == true
    ..activated = j['activated'] == true;
  PhoneConfig();
  JsonMap toJson() => {
    'host': host,
    'user': user,
    'name': name,
    'port': port,
    'trustedKey': trustedKey,
    'seenKey': seenKey,
    'keyType': keyType,
    'trustedAt': trustedAt?.toUtc().toIso8601String(),
    'manualConnectAt': manualConnectAt?.toUtc().toIso8601String(),
    'publicLine': publicLine,
    'stopped': stopped,
    'activated': activated,
  };
}

class PhoneRepository {
  PhoneRepository(this.storage, this.keys);
  final PhoneStorage storage;
  final KeyStorage keys;
  static const configKey = 'connection.v1', settingsKey = 'settings.v1';

  Future<PhoneConfig> loadConfig() async => PhoneConfig.fromJson(_decode(await storage.read(configKey)));
  Future<void> saveConfig(PhoneConfig config) => storage.write(configKey, jsonEncode(config.toJson()));
  Future<AppSettings> loadSettings() async => settingsFromJson(_decode(await storage.read(settingsKey)));
  Future<void> saveSettings(AppSettings settings) => storage.write(settingsKey, jsonEncode(settingsJson(settings)));
}

JsonMap _decode(String? encoded) {
  if (encoded == null) return {};
  try {
    return jsonMap(jsonDecode(encoded));
  } on FormatException {
    return {};
  } on TypeError {
    return {};
  }
}

JsonMap settingsJson(AppSettings s) => {
  'theme': s.theme.name,
  'material': s.material.name,
  'fullCards': s.fullCards,
  'showImages': s.showImages,
  'notifyWaiting': s.notifyWaiting,
  'notifyTurnEnded': s.notifyTurnEnded,
  'notifySubagents': s.notifySubagents,
};

AppSettings settingsFromJson(JsonMap j) => AppSettings(
  theme: ThemeChoice.values.where((v) => v.name == j['theme']).firstOrNull ?? ThemeChoice.dark,
  material: GlassMaterial.values.where((v) => v.name == j['material']).firstOrNull ?? GlassMaterial.glass,
  fullCards: j['fullCards'] == true,
  showImages: j['showImages'] != false,
  notifyWaiting: j['notifyWaiting'] != false,
  notifyTurnEnded: j['notifyTurnEnded'] != false,
  notifySubagents: j['notifySubagents'] == true,
);
