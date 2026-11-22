import 'models.dart';

/// A preset's execution identity. The phone keeps the display fields separately.
class SpawnsTrust {
  const SpawnsTrust({required this.kind, required this.name, required this.fp});
  final String kind, name, fp;

  factory SpawnsTrust.fromJson(JsonMap j) =>
      SpawnsTrust(kind: j['kind'] as String, name: j['name'] as String, fp: j['fp'] as String);
  JsonMap toJson() => {'kind': kind, 'name': name, 'fp': fp};
}

class SpawnsPlace {
  const SpawnsPlace({this.repo, this.dir}) : assert((repo == null) != (dir == null));
  final String? repo, dir;

  factory SpawnsPlace.fromJson(JsonMap j) {
    final repo = j['repo'] as String?, dir = j['dir'] as String?;
    if ((repo == null) == (dir == null)) throw const FormatException('invalid spawn place');
    return SpawnsPlace(repo: repo, dir: dir);
  }
  JsonMap toJson() => {'repo': ?repo, 'dir': ?dir};
}

class SpawnsAcceptParams {
  const SpawnsAcceptParams({this.trust = const [], this.places = const []});
  final List<SpawnsTrust> trust;
  final List<SpawnsPlace> places;

  factory SpawnsAcceptParams.fromJson(JsonMap j) => SpawnsAcceptParams(
    trust: jsonList(j['trust'], SpawnsTrust.fromJson),
    places: jsonList(j['places'], SpawnsPlace.fromJson),
  );
  JsonMap toJson() => {
    'trust': trust.map((t) => t.toJson()).toList(),
    'places': places.map((p) => p.toJson()).toList(),
  };
}

class SpawnsAcceptResult {
  const SpawnsAcceptResult({required this.listening});
  final bool listening;

  factory SpawnsAcceptResult.fromJson(JsonMap j) => SpawnsAcceptResult(listening: j['listening'] as bool);
  JsonMap toJson() => {'listening': listening};
}

/// One child in a pending batch. All strings from the server are untrusted.
class SpawnsPendingChild {
  const SpawnsPendingChild({
    required this.name,
    required this.kind,
    required this.preset,
    required this.mode,
    required this.level,
    required this.fp,
    this.command = '',
    this.resume = '',
    this.delegateCommand = '',
    this.delegateResume = '',
    this.systemPayload = '',
    this.system = '',
    this.systemCut = false,
    this.run = '',
    required this.cwd,
    this.worktree = '',
    this.repo = '',
    this.others = const [],
    this.prompt = '',
    this.promptBytes = 0,
    this.round = 0,
    this.replaces = '',
    this.recentInput = false,
    this.outside = false,
    this.writes = const [],
    this.checks = const [],
    this.trustable = false,
  });

  final String name, kind, preset, mode, level, fp;
  final String command, resume, delegateCommand, delegateResume, systemPayload, system, run;
  final String cwd, worktree, repo, prompt, replaces;
  final int promptBytes, round;
  final List<String> others, writes, checks;
  final bool systemCut, recentInput, outside, trustable;

  factory SpawnsPendingChild.fromJson(JsonMap j) => SpawnsPendingChild(
    name: j['name'] as String,
    kind: j['kind'] as String,
    preset: j['preset'] as String,
    mode: j['mode'] as String,
    level: j['level'] as String,
    fp: j['fp'] as String,
    command: j['command'] as String? ?? '',
    resume: j['resume'] as String? ?? '',
    delegateCommand: j['delegateCommand'] as String? ?? '',
    delegateResume: j['delegateResume'] as String? ?? '',
    systemPayload: j['systemPayload'] as String? ?? '',
    system: j['system'] as String? ?? '',
    systemCut: j['systemCut'] == true,
    run: j['run'] as String? ?? '',
    cwd: j['cwd'] as String,
    worktree: j['worktree'] as String? ?? '',
    repo: j['repo'] as String? ?? '',
    others: List<String>.unmodifiable(j['others'] as List? ?? const []),
    prompt: j['prompt'] as String? ?? '',
    promptBytes: j['promptBytes'] as int? ?? 0,
    round: j['round'] as int? ?? 0,
    replaces: j['replaces'] as String? ?? '',
    recentInput: j['recentInput'] == true,
    outside: j['outside'] == true,
    writes: List<String>.unmodifiable(j['writes'] as List? ?? const []),
    checks: List<String>.unmodifiable(j['checks'] as List? ?? const []),
    trustable: j['trustable'] == true,
  );
  JsonMap toJson() => {
    'name': name,
    'kind': kind,
    'preset': preset,
    'mode': mode,
    'level': level,
    'fp': fp,
    'command': command,
    'resume': resume,
    'delegateCommand': delegateCommand,
    'delegateResume': delegateResume,
    'systemPayload': systemPayload,
    'system': system,
    'systemCut': systemCut,
    'run': run,
    'cwd': cwd,
    'worktree': worktree,
    'repo': repo,
    'others': others,
    'prompt': prompt,
    'promptBytes': promptBytes,
    'round': round,
    'replaces': replaces,
    'recentInput': recentInput,
    'outside': outside,
    if (writes.isNotEmpty) 'writes': writes,
    if (checks.isNotEmpty) 'checks': checks,
    'trustable': trustable,
  };
}

class SpawnsPendingParams {
  const SpawnsPendingParams({
    required this.requestId,
    required this.session,
    this.agent,
    this.offered = false,
    this.quiet = false,
    required this.expiresAt,
    required this.children,
  });

  final String requestId, session;
  final String? agent;
  final bool offered, quiet;
  final DateTime expiresAt;
  final List<SpawnsPendingChild> children;

  factory SpawnsPendingParams.fromJson(JsonMap j) => SpawnsPendingParams(
    requestId: j['requestId'] as String,
    session: j['session'] as String,
    agent: j['agent'] as String?,
    offered: j['offered'] == true,
    quiet: j['quiet'] == true,
    expiresAt: DateTime.parse(j['expiresAt'] as String),
    children: jsonList(j['children'], SpawnsPendingChild.fromJson),
  );
  JsonMap toJson() => {
    'requestId': requestId,
    'session': session,
    'agent': ?agent,
    'offered': offered,
    'quiet': quiet,
    'expiresAt': expiresAt.toUtc().toIso8601String().replaceFirst(RegExp(r'\.000Z$'), 'Z'),
    'children': children.map((c) => c.toJson()).toList(),
  };
}

class SpawnsAnswerParams {
  const SpawnsAnswerParams({
    required this.requestId,
    required this.allow,
    this.trust = false,
    this.allowPlaces = false,
  });
  final String requestId;
  final bool allow, trust, allowPlaces;

  factory SpawnsAnswerParams.fromJson(JsonMap j) => SpawnsAnswerParams(
    requestId: j['requestId'] as String,
    allow: j['allow'] as bool,
    trust: j['trust'] == true,
    allowPlaces: j['allowPlaces'] == true,
  );
  JsonMap toJson() => {'requestId': requestId, 'allow': allow, 'trust': trust, 'allowPlaces': allowPlaces};
}

class SpawnsAnswerResult {
  const SpawnsAnswerResult({this.trusted = const [], this.places = const []});
  final List<SpawnsTrust> trusted;
  final List<SpawnsPlace> places;

  factory SpawnsAnswerResult.fromJson(JsonMap j) => SpawnsAnswerResult(
    trusted: jsonList(j['trusted'], SpawnsTrust.fromJson),
    places: jsonList(j['places'], SpawnsPlace.fromJson),
  );
  JsonMap toJson() => {
    'trusted': trusted.map((t) => t.toJson()).toList(),
    'places': places.map((p) => p.toJson()).toList(),
  };
}

class SpawnsEndedParams {
  const SpawnsEndedParams({required this.requestId, required this.reason});
  final String requestId, reason;

  factory SpawnsEndedParams.fromJson(JsonMap j) =>
      SpawnsEndedParams(requestId: j['requestId'] as String, reason: j['reason'] as String);
  JsonMap toJson() => {'requestId': requestId, 'reason': reason};
}

class SpawnsStateParams {
  const SpawnsStateParams({required this.listening, required this.reason});
  final bool listening;
  final String reason;

  factory SpawnsStateParams.fromJson(JsonMap j) =>
      SpawnsStateParams(listening: j['listening'] as bool, reason: j['reason'] as String);
  JsonMap toJson() => {'listening': listening, 'reason': reason};
}
