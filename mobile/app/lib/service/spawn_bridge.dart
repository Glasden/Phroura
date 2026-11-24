import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart';

import '../state/spawns.dart';
import 'spawn_preferences.dart';

/// A card's bridge identity survives a UI sync and expires with its connection.
typedef SpawnEntry = ({String handle, SpawnCard card, DateTime receivedAt});
typedef SpawnEnding = ({SpawnEnd reason, DateTime until});
typedef SpawnSettings = ({String key, SpawnPreferences preferences, StandinState state});

// The link isolate's messages reach the interface across isolate groups: the
// service runs in an engine of its own, and SendPort.send between groups
// throws on records, enums, DateTime and other objects. So the spawn messages
// carry plain JSON and the interface rebuilds the values from it.

JsonMap spawnSettingsJson(SpawnSettings s) => {
  'key': s.key,
  'preferences': s.preferences.encode(),
  'state': s.state.name,
};

SpawnSettings spawnSettingsFromJson(JsonMap j) => (
  key: j['key'] as String,
  preferences: SpawnPreferences.decode(j['preferences'] as String?),
  state: StandinState.values.byName(j['state'] as String),
);

JsonMap spawnEndingJson(SpawnEnding e) => {'reason': e.reason.name, 'until': e.until.microsecondsSinceEpoch};

SpawnEnding spawnEndingFromJson(JsonMap j) => (
  reason: SpawnEnd.values.byName(j['reason'] as String),
  until: DateTime.fromMicrosecondsSinceEpoch(j['until'] as int),
);

/// [data] is what [SpawnEntry.card] was made from with [spawnCardOf].
JsonMap spawnEntryJson(SpawnEntry e, SpawnsPendingParams data) => {
  'handle': e.handle,
  'receivedAt': e.receivedAt.microsecondsSinceEpoch,
  'serverId': e.card.serverId,
  'sessionId': ?e.card.sessionId,
  'params': data.toJson(),
};

SpawnEntry spawnEntryFromJson(JsonMap j) => (
  handle: j['handle'] as String,
  card: spawnCardOf(
    server: j['serverId'] as String,
    data: SpawnsPendingParams.fromJson(jsonMap(j['params'])),
    sessionId: j['sessionId'] as String?,
  ),
  receivedAt: DateTime.fromMicrosecondsSinceEpoch(j['receivedAt'] as int),
);

/// The card a pending batch shows; [sessionId] is the parent's id in the
/// store when the snapshot has it.
SpawnCard spawnCardOf({required String server, required SpawnsPendingParams data, String? sessionId}) => SpawnCard(
  serverId: server,
  requestId: data.requestId,
  session: data.session,
  sessionId: sessionId,
  agent: data.agent,
  offered: data.offered,
  quiet: data.quiet,
  expiresAt: data.expiresAt,
  children: List.unmodifiable(data.children.map(_projectChild)),
);

SpawnChild _projectChild(SpawnsPendingChild c) => SpawnChild(
  name: c.name,
  kind: c.kind,
  preset: c.preset,
  mode: c.mode,
  level: c.level,
  command: c.command,
  resume: c.resume,
  delegateCommand: c.delegateCommand,
  delegateResume: c.delegateResume,
  system: c.system,
  systemPayload: c.systemPayload,
  systemCut: c.systemCut,
  run: c.run,
  cwd: c.cwd,
  worktree: c.worktree,
  repo: c.repo,
  others: c.others,
  prompt: c.prompt,
  promptBytes: c.promptBytes,
  round: c.round,
  replaces: c.replaces,
  recentInput: c.recentInput,
  outside: c.outside,
  writes: c.writes,
  checks: c.checks,
);

class SpawnView {
  const SpawnView({this.settings, this.cards = const {}, this.ended = const {}});
  final SpawnSettings? settings;
  final Map<String, SpawnEntry> cards;
  final Map<String, SpawnEnding> ended;
}

abstract interface class SpawnBackend {
  ValueListenable<SpawnView> get spawnView;
  void editSpawns(String key, JsonMap edit);
  Future<SpawnAnswer> answerSpawn(String handle, {required bool allow, required bool allowPlaces});
}
