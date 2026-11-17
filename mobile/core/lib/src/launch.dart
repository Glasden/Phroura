import 'models.dart';

/// Effective server-side launch settings (§6.26). Commands and paths are untrusted text.
class LaunchAgent {
  const LaunchAgent({
    required this.kind,
    required this.command,
    this.resume,
    this.roots = const [],
    required this.source,
  });
  final String kind, command;
  final String? resume;
  final List<String> roots;

  /// "terminal" or "default"; retain unknown future values.
  final String source;
  factory LaunchAgent.fromJson(JsonMap j) => LaunchAgent(
    kind: j['kind'] as String,
    command: j['command'] as String,
    resume: j['resume'] as String?,
    roots: List<String>.from(j['roots'] as List? ?? const []),
    source: j['source'] as String,
  );
  JsonMap toJson() => {
    'kind': kind,
    'command': command,
    if (resume != null) 'resume': resume,
    'roots': roots,
    'source': source,
  };
}

class LaunchGetResult {
  const LaunchGetResult({this.agents = const [], this.order = const [], this.at});
  final List<LaunchAgent> agents;
  final List<String> order;
  final DateTime? at;
  factory LaunchGetResult.fromJson(JsonMap j) => LaunchGetResult(
    agents: jsonList(j['agents'], LaunchAgent.fromJson),
    order: List<String>.from(j['order'] as List? ?? const []),
    at: jsonTime(j['at']),
  );
  JsonMap toJson() => {
    'agents': agents.map((a) => a.toJson()).toList(),
    'order': order,
    if (at != null) 'at': at!.toUtc().toIso8601String(),
  };
}

/// The server selects the command and session name; resume is a conversation ID.
class LaunchStartParams {
  const LaunchStartParams({required this.agent, required this.cwd, this.resume, this.cols, this.rows});
  final String agent, cwd;
  final String? resume;
  final int? cols, rows;
  factory LaunchStartParams.fromJson(JsonMap j) => LaunchStartParams(
    agent: j['agent'] as String,
    cwd: j['cwd'] as String,
    resume: j['resume'] as String?,
    cols: j['cols'] as int?,
    rows: j['rows'] as int?,
  );
  JsonMap toJson() => {
    'agent': agent,
    'cwd': cwd,
    if (resume != null) 'resume': resume,
    if (cols != null) 'cols': cols,
    if (rows != null) 'rows': rows,
  };
}

/// Session creation succeeded; the agent may still be starting.
class LaunchStartResult {
  const LaunchStartResult({required this.name});
  final String name;
  factory LaunchStartResult.fromJson(JsonMap j) => LaunchStartResult(name: j['name'] as String);
  JsonMap toJson() => {'name': name};
}

/// Always carry the snapshot identity to avoid closing a replacement session (§6.5).
class TmuxKillSessionParams {
  const TmuxKillSessionParams({required this.name, required this.id, required this.created});
  final String name, id;
  final DateTime created;
  factory TmuxKillSessionParams.fromJson(JsonMap j) => TmuxKillSessionParams(
    name: j['name'] as String,
    id: j['id'] as String,
    created: DateTime.parse(j['created'] as String),
  );
  // tmux snapshot identities use whole-second RFC 3339; the helper compares the
  // timestamp text as well as the ID. Dart otherwise adds a spurious ".000".
  JsonMap toJson() => {
    'name': name,
    'id': id,
    'created': created.toUtc().toIso8601String().replaceFirst(RegExp(r'\.000Z$'), 'Z'),
  };
}
