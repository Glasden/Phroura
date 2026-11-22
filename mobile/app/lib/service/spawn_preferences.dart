import 'dart:convert';

import 'package:phroura_core/phroura_core.dart';

import '../state/spawns.dart';

const spawnPreferencesKey = 'spawns.v1';
String spawnStorageKey(String address) => 'server[$address].$spawnPreferencesKey';

/// Kept per server address, apart from SSH configuration and chat history.
class SpawnPreferences {
  const SpawnPreferences({this.enabled = true, this.places = const []});

  final bool enabled;
  final List<SpawnPlace> places;

  static SpawnPreferences decode(String? value) {
    if (value == null) return const SpawnPreferences();
    try {
      final j = jsonMap(jsonDecode(value));
      return SpawnPreferences(
        // An older version's "trust" list is dropped: the desktop's published
        // levels decide now (ADR-0097).
        enabled: j['enabled'] != false,
        places: _read(j['places'], (j) {
          final place = SpawnsPlace.fromJson(j);
          return SpawnPlace(repo: place.repo, dir: place.dir, at: DateTime.parse(j['at'] as String));
        }),
      );
    } on FormatException {
      return const SpawnPreferences();
    } on TypeError {
      return const SpawnPreferences();
    }
  }

  // One damaged entry should not erase the switch or the other entries.
  static List<T> _read<T>(Object? list, T Function(JsonMap) read) {
    if (list is! List) return const [];
    final values = <T>[];
    for (final item in list) {
      try {
        values.add(read(jsonMap(item)));
      } on FormatException {
        continue;
      } on TypeError {
        continue;
      }
    }
    return List.unmodifiable(values);
  }

  String encode() => jsonEncode({
    'enabled': enabled,
    'places': [
      for (final p in places) {'repo': ?p.repo, 'dir': ?p.dir, 'at': p.at.toUtc().toIso8601String()},
    ],
  });

  SpawnsAcceptParams get params => SpawnsAcceptParams(
    places: [for (final p in places) SpawnsPlace(repo: p.repo, dir: p.dir)],
  );

  /// The editor sends only an operation and the identity the user acted on.
  SpawnPreferences edit(JsonMap edit) {
    switch (edit['action']) {
      case 'enable':
        final on = edit['value'] == true;
        return enabled == on ? this : SpawnPreferences(enabled: on, places: places);
      case 'revokePlace':
        final remaining = places.where((p) => p.repo != edit['repo'] || p.dir != edit['dir']);
        final next = List<SpawnPlace>.unmodifiable(remaining);
        return next.length == places.length ? this : SpawnPreferences(enabled: enabled, places: next);
      default:
        return this;
    }
  }

  SpawnPreferences withAnswer(SpawnsAnswerResult result, DateTime at) {
    if (result.places.isEmpty) return this;
    final nextPlaces = {for (final p in places) (p.repo, p.dir): p};
    for (final p in result.places) {
      nextPlaces.remove((p.repo, p.dir));
      nextPlaces[(p.repo, p.dir)] = SpawnPlace(repo: p.repo, dir: p.dir, at: at);
    }
    // §6.32 caps the list. Keep the most recently added places.
    return SpawnPreferences(
      enabled: enabled,
      places: List.unmodifiable(nextPlaces.values.skip(nextPlaces.length > 256 ? nextPlaces.length - 256 : 0)),
    );
  }
}
