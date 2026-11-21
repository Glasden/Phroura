import 'dart:convert';
import 'dart:math';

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

/// The id of the one server the phone had before it could have several
/// (ADR-0087 §10): fixed, so that the interface and the service, which each
/// read the old record, call it the same without either writing.
const legacyServerId = 'main';

/// A new server's id: never shown, only told apart.
String newServerId() {
  final random = Random.secure();
  return List.generate(8, (_) => random.nextInt(16).toRadixString(16)).join();
}

/// One server's public connection metadata. The private key never enters
/// preferences or a message to the interface; the service hands it to its own
/// link isolate (ADR-0058) and to nothing else.
class PhoneConfig {
  PhoneConfig({String? id}) : id = id ?? newServerId();

  /// Stable while the phone keeps the server; [legacyServerId] for the one
  /// from before.
  final String id;
  String host = '', user = '';

  /// The user's name for the server, empty when none (§3.5).
  String name = '';
  int port = 22;
  String? trustedKey, seenKey, keyType;
  DateTime? trustedAt, manualConnectAt;

  /// [activated]: the user finished setting it up and connected once; a
  /// server being added is not one yet (DESIGN-mobile §16). [stopped]: the
  /// user disconnected it.
  bool stopped = false, activated = false;

  bool get serverSet => host.isNotEmpty && user.isNotEmpty;
  bool get complete => serverSet && trustedKey != null;

  /// What the service connects to.
  bool get live => complete && activated && !stopped;

  /// The user's name for it, or the host's first label (`dev-hk` of
  /// `dev-hk.example.com`); an IP address whole.
  String get server => name.isNotEmpty ? name : hostShortName(host);
  String get address => serverSet ? '$user@$host:$port' : '';

  factory PhoneConfig.fromJson(JsonMap j, {String? id}) => PhoneConfig(id: id ?? j['id'] as String?)
    ..host = j['host'] as String? ?? ''
    ..user = j['user'] as String? ?? ''
    ..name = j['name'] as String? ?? ''
    ..port = j['port'] as int? ?? 22
    ..trustedKey = j['trustedKey'] as String?
    ..seenKey = j['seenKey'] as String?
    ..keyType = j['keyType'] as String?
    ..trustedAt = jsonTime(j['trustedAt'])
    ..manualConnectAt = jsonTime(j['manualConnectAt'])
    ..stopped = j['stopped'] == true
    ..activated = j['activated'] == true;
  JsonMap toJson() => {
    'id': id,
    'host': host,
    'user': user,
    'name': name,
    'port': port,
    'trustedKey': trustedKey,
    'seenKey': seenKey,
    'keyType': keyType,
    'trustedAt': trustedAt?.toUtc().toIso8601String(),
    'manualConnectAt': manualConnectAt?.toUtc().toIso8601String(),
    'stopped': stopped,
    'activated': activated,
  };
}

/// The servers, in the order the user added them, and this phone's one key
/// (ADR-0087 §10: its public line goes into every server).
class PhoneServers {
  PhoneServers({this.publicLine, List<PhoneConfig>? servers}) : servers = servers ?? [];

  /// The most a phone keeps (DESIGN-mobile §16.5).
  static const most = 5;
  String? publicLine;
  final List<PhoneConfig> servers;

  PhoneConfig? byId(String id) => servers.where((s) => s.id == id).firstOrNull;

  /// The ones the user finished setting up: what the interface shows, and
  /// whether it shows a server layer at all (more than one).
  List<PhoneConfig> get activated => servers.where((s) => s.activated).toList();

  factory PhoneServers.fromJson(JsonMap j) {
    final servers = <PhoneConfig>[];
    for (final item in j['servers'] as List? ?? const []) {
      try {
        final server = PhoneConfig.fromJson(jsonMap(item));
        if (server.id.isNotEmpty && servers.every((s) => s.id != server.id)) servers.add(server);
      } catch (_) {
        // One damaged entry does not take the others with it.
      }
    }
    return PhoneServers(publicLine: j['publicLine'] as String?, servers: servers);
  }
  JsonMap toJson() => {'publicLine': publicLine, 'servers': servers.map((s) => s.toJson()).toList()};
}

class PhoneRepository {
  PhoneRepository(this.storage, this.keys);
  final PhoneStorage storage;
  final KeyStorage keys;
  static const serversKey = 'servers.v1', settingsKey = 'settings.v1';

  /// Before ADR-0087: one server, with the key's public line in it.
  static const legacyConfigKey = 'connection.v1';

  /// The servers; the old one-server record read as [legacyServerId] until the
  /// interface first saves the list. Reading never writes: the service reads
  /// too.
  Future<PhoneServers> loadServers() async {
    final saved = await storage.read(serversKey);
    if (saved != null) return PhoneServers.fromJson(_decode(saved));
    final legacy = _decode(await storage.read(legacyConfigKey));
    // Before several, a server with a trusted fingerprint was set up.
    final one = PhoneConfig.fromJson(legacy, id: legacyServerId);
    one.activated = one.complete;
    // A record half set up keeps its id too: its history is under it.
    return PhoneServers(publicLine: legacy['publicLine'] as String?, servers: [if (legacy.isNotEmpty) one]);
  }

  Future<void> saveServers(PhoneServers servers) => storage.write(serversKey, jsonEncode(servers.toJson()));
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
