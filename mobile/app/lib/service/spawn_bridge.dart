import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/spawns.dart';
import 'spawn_preferences.dart';

/// A card's bridge identity survives a UI sync and expires with its connection.
typedef SpawnEntry = ({String handle, SpawnCard card, DateTime receivedAt});
typedef SpawnEnding = ({SpawnEnd reason, DateTime until});
typedef SpawnSettings = ({String key, SpawnPreferences preferences, StandinState state});

class SpawnView {
  const SpawnView({this.settings, this.cards = const {}, this.ended = const {}});
  final SpawnSettings? settings;
  final Map<String, SpawnEntry> cards;
  final Map<String, SpawnEnding> ended;
}

abstract interface class SpawnBackend {
  ValueListenable<SpawnView> get spawnView;
  void editSpawns(String key, JsonMap edit);
  Future<SpawnAnswer> answerSpawn(String handle, {required bool allow, required bool trust, required bool allowPlaces});
}
