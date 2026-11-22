import 'dart:convert';

import 'package:phroura_core/phroura_core.dart';

import '../state/spawns.dart';

const spawnPreferencesKey = 'spawns.v1';
String spawnStorageKey(String address) => 'server[$address].$spawnPreferencesKey';

/// Kept per server address, apart from SSH configuration and chat history.
class SpawnPreferences {
  const SpawnPreferences({this.enabled = true, this.trust = const [], this.places = const []});

  final bool enabled;
  final List<SpawnTrust> trust;
  final List<SpawnPlace> places;

  static SpawnPreferences decode(String? value) {
    if (value == null) return const SpawnPreferences();
    try {
      final j = jsonMap(jsonDecode(value));
      return SpawnPreferences(
        enabled: j['enabled'] != false,
        trust: _read(j['trust'], (j) {
          final identity = SpawnsTrust.fromJson(j);
          final fields = optionalMap(j['fields']) ?? const {};
          return SpawnTrust(
            kind: identity.kind,
            name: identity.name,
            fp: identity.fp,
            fields: Map.unmodifiable({
              for (final field in SpawnField.values)
                if (fields[field.name] case final String value) field: value,
            }),
            at: DateTime.parse(j['at'] as String),
          );
        }),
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
    'trust': [
      for (final t in trust)
        {
          'kind': t.kind,
          'name': t.name,
          'fp': t.fp,
          'fields': t.fields.map((field, value) => MapEntry(field.name, value)),
          'at': t.at.toUtc().toIso8601String(),
        },
    ],
    'places': [
      for (final p in places) {'repo': ?p.repo, 'dir': ?p.dir, 'at': p.at.toUtc().toIso8601String()},
    ],
  });

  SpawnsAcceptParams get params => SpawnsAcceptParams(
    trust: [for (final t in trust) SpawnsTrust(kind: t.kind, name: t.name, fp: t.fp)],
    places: [for (final p in places) SpawnsPlace(repo: p.repo, dir: p.dir)],
  );

  /// The editor sends only an operation and the identity the user acted on.
  SpawnPreferences edit(JsonMap edit) {
    switch (edit['action']) {
      case 'enable':
        final on = edit['value'] == true;
        return enabled == on ? this : SpawnPreferences(enabled: on, trust: trust, places: places);
      case 'revokeTrust':
        final remaining = trust.where((t) => t.kind != edit['kind'] || t.name != edit['name'] || t.fp != edit['fp']);
        final next = List<SpawnTrust>.unmodifiable(remaining);
        return next.length == trust.length ? this : SpawnPreferences(enabled: enabled, trust: next, places: places);
      case 'revokePlace':
        final remaining = places.where((p) => p.repo != edit['repo'] || p.dir != edit['dir']);
        final next = List<SpawnPlace>.unmodifiable(remaining);
        return next.length == places.length ? this : SpawnPreferences(enabled: enabled, trust: trust, places: next);
      default:
        return this;
    }
  }

  SpawnPreferences withAnswer(SpawnsAnswerResult result, List<SpawnsPendingChild> children, DateTime at) {
    if (result.trusted.isEmpty && result.places.isEmpty) return this;
    final nextTrust = {for (final t in trust) (t.kind, t.name): t};
    final nextPlaces = {for (final p in places) (p.repo, p.dir): p};
    for (final t in result.trusted) {
      final child = children.where((c) => c.kind == t.kind && c.preset == t.name && c.fp == t.fp).firstOrNull;
      // Keep only what the card the user answered showed.
      if (child == null) continue;
      nextTrust.remove((t.kind, t.name));
      nextTrust[(t.kind, t.name)] = SpawnTrust(
        kind: t.kind,
        name: t.name,
        fp: t.fp,
        fields: spawnFields(child),
        at: at,
      );
    }
    for (final p in result.places) {
      nextPlaces.remove((p.repo, p.dir));
      nextPlaces[(p.repo, p.dir)] = SpawnPlace(repo: p.repo, dir: p.dir, at: at);
    }
    // §6.32 caps each list. Keep the most recently added records.
    return SpawnPreferences(
      enabled: enabled,
      trust: List.unmodifiable(nextTrust.values.skip(nextTrust.length > 256 ? nextTrust.length - 256 : 0)),
      places: List.unmodifiable(nextPlaces.values.skip(nextPlaces.length > 256 ? nextPlaces.length - 256 : 0)),
    );
  }
}

/// What changed since [saved] was trusted. A different fingerprint always
/// reads as changed, even when no kept field shows it (cut text, an older
/// record).
List<SpawnField> spawnChanged(SpawnTrust? saved, SpawnsPendingChild child) {
  if (saved == null || saved.fp == child.fp) return const [];
  final fields = spawnFields(child);
  final shown = [
    for (final field in fields.keys)
      if (saved.fields.containsKey(field) && saved.fields[field] != fields[field]) field,
  ];
  return List.unmodifiable(shown.isEmpty ? const [SpawnField.other] : shown);
}

Map<SpawnField, String> spawnFields(SpawnsPendingChild child) => Map.unmodifiable({
  SpawnField.mode: child.mode,
  SpawnField.command: child.command,
  SpawnField.resume: child.resume,
  SpawnField.delegateCommand: child.delegateCommand,
  SpawnField.delegateResume: child.delegateResume,
  SpawnField.system: child.system,
  SpawnField.systemPayload: child.systemPayload,
});
