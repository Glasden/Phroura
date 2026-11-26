import 'models.dart';

// Recent turns of each agent's conversation (protocol §6.22, ADR-0053).

/// What turns.subscribe returns and turns.changed carries. The result has
/// every pane with a summary; an event only the changed ones, and in [gone]
/// the panes that no longer have one.
class TurnsUpdate {
  const TurnsUpdate({this.panes = const [], this.gone = const []});
  final List<PaneTurns> panes;
  final List<String> gone;
  factory TurnsUpdate.fromJson(JsonMap j) => TurnsUpdate(
    panes: jsonList(j['panes'], PaneTurns.fromJson),
    gone: j['gone'] is List ? List<String>.unmodifiable((j['gone'] as List).whereType<String>()) : const [],
  );
  JsonMap toJson() => {'panes': panes.map((e) => e.toJson()).toList(), if (gone.isNotEmpty) 'gone': gone};
}

/// One pane's summary. Use it only while [path] is the pane's transcriptPath
/// in the snapshot: otherwise the summary has not caught up with it.
class PaneTurns {
  const PaneTurns({
    this.pane = '',
    this.agent = '',
    this.path = '',
    this.lastAt,
    this.turns = const [],
    this.raw = const {},
  });
  final String pane;
  final String agent;
  final String path;

  /// The time of the transcript's last timed row.
  final DateTime? lastAt;

  /// Oldest first, at most 5.
  final List<TurnSummary> turns;

  /// Complete original object, including fields unknown to this client.
  final JsonMap raw;

  TurnSummary? get last => turns.isEmpty ? null : turns.last;

  factory PaneTurns.fromJson(JsonMap j) => PaneTurns(
    pane: j['pane'] as String? ?? '',
    agent: j['agent'] as String? ?? '',
    path: j['path'] as String? ?? '',
    lastAt: jsonTime(j['lastAt']),
    turns: jsonList(j['turns'], TurnSummary.fromJson),
    raw: Map.unmodifiable(j),
  );
  JsonMap toJson() => {
    ...raw,
    'pane': pane,
    'agent': agent,
    'path': path,
    if (lastAt != null) 'lastAt': lastAt!.toUtc().toIso8601String(),
    'turns': turns.map((e) => e.toJson()).toList(),
  };
}

/// How a turn ended (protocol §6.22 `end`); null while it runs.
enum TurnEnding {
  done,
  interrupted,
  error,

  /// The agent stopped to wait for what it left in the background to wake it
  /// (an agy swarm's coordinator on swarm_wait, ADR-0127): no reply, not done.
  parked,

  /// A value this client does not know: ended, somehow.
  other;

  static TurnEnding? of(Object? v) => switch (v) {
    null => null,
    'done' => done,
    'interrupted' => interrupted,
    'error' => error,
    'parked' => parked,
    _ => other,
  };
}

/// One turn. Every field is optional: a running turn in the subscription
/// without steps has only how it began. All text is untrusted.
class TurnSummary {
  const TurnSummary({
    this.startedAt,
    this.origin,
    this.prompt,
    this.images = 0,
    this.partial = false,
    this.endedAt,
    this.end,
    this.durationMs,
    this.error,
    this.reply,
    this.steps,
    this.files,
    this.added,
    this.removed,
    this.step,
    this.raw = const {},
  });

  final DateTime? startedAt;

  /// `user`, `task` or `wake`: the row that began it.
  final String? origin;

  /// The user's words, their start.
  final String? prompt;
  final int images;

  /// Its start was not in what the server read.
  final bool partial;
  final DateTime? endedAt;
  final TurnEnding? end;
  final int? durationMs;

  /// end == error: the API error's text.
  final String? error;

  /// The start of its last text, Markdown as written.
  final String? reply;
  final int? steps;
  final int? files, added, removed;

  /// Running: the last tool call.
  final TurnStep? step;

  /// Complete original object, including fields unknown to this client.
  final JsonMap raw;

  bool get ended => end != null;

  factory TurnSummary.fromJson(JsonMap j) => TurnSummary(
    startedAt: jsonTime(j['startedAt']),
    origin: j['origin'] as String?,
    prompt: j['prompt'] as String?,
    images: j['images'] as int? ?? 0,
    partial: j['partial'] == true,
    endedAt: jsonTime(j['endedAt']),
    end: TurnEnding.of(j['end']),
    durationMs: (j['durationMs'] as num?)?.toInt(),
    error: j['error'] as String?,
    reply: j['reply'] as String?,
    steps: j['steps'] as int?,
    files: j['files'] as int?,
    added: j['added'] as int?,
    removed: j['removed'] as int?,
    step: j['step'] is Map ? TurnStep.fromJson(jsonMap(j['step'])) : null,
    raw: Map.unmodifiable(j),
  );
  JsonMap toJson() => {
    ...raw,
    if (startedAt != null) 'startedAt': startedAt!.toUtc().toIso8601String(),
    if (origin != null) 'origin': origin,
    if (prompt != null) 'prompt': prompt,
    if (images != 0) 'images': images,
    if (partial) 'partial': true,
    if (endedAt != null) 'endedAt': endedAt!.toUtc().toIso8601String(),
    if (end != null && end != TurnEnding.other) 'end': end!.name,
    if (durationMs != null) 'durationMs': durationMs,
    if (error != null) 'error': error,
    if (reply != null) 'reply': reply,
    if (steps != null) 'steps': steps,
    if (files != null) 'files': files,
    if (added != null) 'added': added,
    if (removed != null) 'removed': removed,
    if (step != null) 'step': step!.toJson(),
  };
}

class TurnStep {
  const TurnStep({this.tool = '', this.summary, this.title, this.at});
  final String tool;
  final String? summary, title;
  final DateTime? at;
  factory TurnStep.fromJson(JsonMap j) => TurnStep(
    tool: j['tool'] as String? ?? '',
    summary: j['summary'] as String?,
    title: j['title'] as String?,
    at: jsonTime(j['at']),
  );
  JsonMap toJson() => {
    'tool': tool,
    if (summary != null) 'summary': summary,
    if (title != null) 'title': title,
    if (at != null) 'at': at!.toUtc().toIso8601String(),
  };
}
