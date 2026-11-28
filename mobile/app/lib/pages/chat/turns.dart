import 'package:phroura_core/phroura_core.dart';

// The conversation's rows read as turns (DESIGN §9.20 "按回合排",
// DESIGN-mobile §5.2, §5.3). Pure Dart: what the chat page draws comes from
// here, and the tests check it without a screen.

/// What a tool call is, for its verb and its result (§5.3).
enum ToolKind { read, search, edit, write, run, web, agent, workflow, todo, image, skill, other }

ToolKind toolKind(String? tool) => switch (tool) {
  'Read' || 'NotebookRead' || 'read_file' || 'view_file' => ToolKind.read,
  'Grep' || 'Glob' || 'LS' => ToolKind.search,
  'Edit' ||
  'MultiEdit' ||
  'NotebookEdit' ||
  'apply_patch' ||
  'edit_file' ||
  'replace_file_content' ||
  'multi_replace_file_content' => ToolKind.edit,
  'Write' || 'write_file' || 'write_to_file' => ToolKind.write,
  'Bash' || 'BashOutput' || 'exec_command' || 'shell' || 'local_shell' || 'run_command' => ToolKind.run,
  'WebFetch' || 'WebSearch' || 'web_search' => ToolKind.web,
  'Agent' || 'Task' => ToolKind.agent,
  'Workflow' => ToolKind.workflow,
  'TodoWrite' || 'update_plan' => ToolKind.todo,
  'view_image' => ToolKind.image,
  'Skill' => ToolKind.skill,
  _ => ToolKind.other,
};

/// The calls that change files: the change summary counts their results
/// (ADR-0039). Commands that change files are not in it.
const _changeTools = {
  'Edit',
  'MultiEdit',
  'Write',
  'NotebookEdit',
  'apply_patch',
  'write_file',
  'write_to_file',
  'edit_file',
  'replace_file_content',
  'multi_replace_file_content',
};

/// Calls that ask the user and wait: the panel shows what they ask.
const _askTools = {'AskUserQuestion', 'ExitPlanMode'};

/// A handoff between agy Orchestrator's two models (ADR-0112): part of the
/// work, as a call is, never of the reply.
bool isHandoff(ChatRow r) => r.kind == 'notice' && (r.notice == 'toPlanner' || r.notice == 'toExecutor');

/// How a turn ended, as the transcript says (DESIGN §9.20): never from hooks.
enum TurnEnd { open, done, interrupted, failed }

/// What an open turn does now (DESIGN-mobile §5.2): a call runs, it asks the
/// user and waits, or, with neither in the record, it works. That is not
/// called thinking: a thought is recorded only once written, and Claude Code
/// can record a call after it has run (ADR-0057).
enum LiveKind { tool, asking, working }

class LiveStep {
  const LiveStep(this.kind, {this.use, this.since});
  final LiveKind kind;

  /// The call that says what runs: for Code Mode's Poll, the code it waits
  /// for (protocol §6.22 step).
  final ChatRow? use;

  /// When it began: the call's time, or the turn's last row's while it
  /// thinks.
  final DateTime? since;
}

/// A file the turn changed, merged by path in the order first seen.
class FileChange {
  FileChange(this.path, this.added, this.removed);
  final String path;
  int? added, removed;
}

/// A picture a tool result carried (protocol §6.17), fetched with
/// ChatHandle.image.
class ImageRef {
  const ImageRef({required this.offset, required this.toolId, required this.index, this.label});
  final int offset;
  final String? toolId;
  final int index;

  /// What the call read (a path), for the viewer's header. Untrusted text.
  final String? label;

  @override
  bool operator ==(Object other) =>
      other is ImageRef && other.offset == offset && other.toolId == toolId && other.index == index;

  @override
  int get hashCode => Object.hash(offset, toolId, index);
}

/// A subagent the agent dispatched (protocol §6.13 agents.subagents).
class SubagentInfo {
  const SubagentInfo({
    required this.id,
    this.toolId,
    this.parent,
    this.type,
    this.label,
    this.model,
    required this.state,
  });
  final String id;
  final String? toolId, parent, type, label, model;

  /// running, done, failed, stopped, interrupted.
  final String state;

  static SubagentInfo? fromJson(Object? j) {
    if (j is! Map) return null;
    final id = j['id'], state = j['state'];
    if (id is! String || state is! String) return null;
    return SubagentInfo(
      id: id,
      toolId: _str(j['toolId']),
      parent: _str(j['parent']),
      type: _str(j['type']),
      label: _str(j['label']),
      model: _str(j['model']),
      state: state,
    );
  }
}

/// An agent of a workflow.
class WorkflowAgent {
  const WorkflowAgent({required this.id, this.label, this.phase, this.model, required this.state});
  final String id;
  final String? label, phase, model;
  final String state;
}

/// A workflow (protocol §6.13 agents.workflows).
class WorkflowInfo {
  const WorkflowInfo({
    required this.run,
    this.name,
    this.summary,
    required this.state,
    this.error,
    this.phases = const [],
    this.agents = const [],
    this.tokens,
    this.toolCalls,
    this.durationMs,
  });
  final String run;
  final String? name, summary, error;
  final String state;
  final List<String> phases;
  final List<WorkflowAgent> agents;
  final int? tokens, toolCalls, durationMs;

  static WorkflowInfo? fromJson(Object? j) {
    if (j is! Map) return null;
    final run = j['run'], state = j['state'];
    if (run is! String || state is! String) return null;
    final agents = <WorkflowAgent>[];
    for (final a in (j['agents'] is List ? j['agents'] as List : const [])) {
      if (a is! Map || a['id'] is! String || a['state'] is! String) continue;
      agents.add(
        WorkflowAgent(
          id: a['id'] as String,
          label: _str(a['label']),
          phase: _str(a['phase']),
          model: _str(a['model']),
          state: a['state'] as String,
        ),
      );
    }
    return WorkflowInfo(
      run: run,
      name: _str(j['name']),
      summary: _str(j['summary']),
      state: state,
      error: _str(j['error']),
      phases: [for (final p in (j['phases'] is List ? j['phases'] as List : const [])) ?_str(p)],
      agents: agents,
      tokens: _int(j['tokens']),
      toolCalls: _int(j['toolCalls']),
      durationMs: _int(j['durationMs']),
    );
  }

  /// The agents of [phase], or those with none when it is null.
  List<WorkflowAgent> agentsOf(String? phase) => [
    for (final a in agents)
      if (a.phase == phase) a,
  ];
}

/// A check's result (protocol §6.13 delegations checkResults).
class CheckResult {
  const CheckResult({required this.cmd, this.exit, this.seconds, this.timedOut = false, this.tail});
  final String cmd;
  final int? exit;
  final double? seconds;
  final bool timedOut;
  final String? tail;
  bool get passed => exit == 0 && !timedOut;
}

/// A file a delegated round changed.
class RoundFile {
  const RoundFile({required this.path, this.added, this.deleted, this.outside = false});
  final String path;
  final int? added, deleted;
  final bool outside;
}

/// The synthesized result of a review round (protocol §6.13, ADR-0129).
class ReviewSummary {
  const ReviewSummary({
    required this.verdict,
    this.blocks = const [],
    this.cross = 0,
    this.integration,
    this.gates = const [],
  });

  final String verdict;
  final List<ReviewBlock> blocks;
  final int cross;
  final ReviewIntegration? integration;
  final List<ReviewGate> gates;

  static ReviewSummary? fromJson(Object? j) {
    if (j is! Map) return null;
    final verdict = j['verdict'];
    if (verdict is! String || !const {'pass', 'fix', 'escalate'}.contains(verdict)) return null;
    final cross = j['cross'];
    final integration = j['integration'];
    return ReviewSummary(
      verdict: verdict,
      blocks: [for (final b in _list(j['blocks'])) ?ReviewBlock.fromJson(b)],
      cross: cross is int && cross >= 0 ? cross : 0,
      integration: integration is Map
          ? ReviewIntegration(applied: _strings(integration['applied']), error: _str(integration['error']))
          : null,
      gates: [
        for (final g in _list(j['gates']))
          if (g case {'name': String name, 'ok': bool ok} when name.isNotEmpty) ReviewGate(name: name, ok: ok),
      ],
    );
  }
}

class ReviewBlock {
  const ReviewBlock({required this.name, this.verdict, required this.findings});

  final String name;
  final String? verdict;
  final int findings;

  static ReviewBlock? fromJson(Object? j) {
    if (j is! Map) return null;
    final name = _str(j['name']);
    final verdict = j['verdict'];
    final findings = j['findings'];
    if (name == null || (verdict != null && verdict is! String) || findings is! int || findings < 0) return null;
    return ReviewBlock(name: name, verdict: _str(verdict), findings: findings);
  }
}

class ReviewIntegration {
  const ReviewIntegration({this.applied = const [], this.error});

  final List<String> applied;
  final String? error;
}

class ReviewGate {
  const ReviewGate({required this.name, required this.ok});

  final String name;
  final bool ok;
}

/// One round of a delegation (protocol §6.13 delegations.rounds, ADR-0045).
class RoundInfo {
  const RoundInfo({
    required this.id,
    required this.name,
    required this.round,
    required this.verdict,
    this.task,
    this.reported,
    this.kind,
    this.preset,
    this.model,
    this.effort,
    this.session,
    this.writes = const [],
    this.checks = const [],
    this.brief,
    this.startedAt,
    this.settledAt,
    this.seconds,
    this.claimStatus,
    this.claimSummary,
    this.checkResults = const [],
    this.files = const [],
    this.more = 0,
    this.outside = 0,
    this.commits = 0,
    this.shared = false,
    this.dirtyAtStart = 0,
    this.reviews = const [],
    this.reviewedBy,
    this.review,
  });

  final String id, name, verdict;
  final int round;
  final String? task, reported, kind, preset, model, effort, session, brief;
  final List<String> writes, checks;
  final DateTime? startedAt, settledAt;
  final int? seconds;
  final String? claimStatus, claimSummary;
  final List<CheckResult> checkResults;
  final List<RoundFile> files;
  final int more, outside, commits, dirtyAtStart;
  final bool shared;
  final List<String> reviews;
  final String? reviewedBy;
  final ReviewSummary? review;

  /// Still going: the round has not settled.
  bool get working => verdict == 'working' || verdict == 'needs_user';

  bool get changed => files.isNotEmpty || more > 0;

  static RoundInfo? fromJson(Object? j) {
    if (j is! Map) return null;
    final id = j['id'], name = j['name'], round = j['round'], verdict = j['verdict'];
    if (id is! String || name is! String || round is! int || verdict is! String) return null;
    final claim = j['claim'] is Map ? j['claim'] as Map : const {};
    final changes = j['changes'] is Map ? j['changes'] as Map : const {};
    final outsideList = changes['outside'] is List ? changes['outside'] as List : const [];
    final outsidePaths = <String>{
      for (final o in outsideList)
        if (o is String) o else if (o is Map && o['path'] is String) o['path'] as String,
    };
    final files = <RoundFile>[];
    for (final f in (changes['files'] is List ? changes['files'] as List : const [])) {
      if (f is! Map || f['path'] is! String) continue;
      final path = f['path'] as String;
      files.add(
        RoundFile(
          path: path,
          added: _int(f['added']),
          deleted: _int(f['deleted']),
          outside: outsidePaths.contains(path),
        ),
      );
    }
    // Files outside what it may write come first: they are never folded away.
    files.sort((a, b) => (b.outside ? 1 : 0) - (a.outside ? 1 : 0));
    return RoundInfo(
      id: id,
      name: name,
      round: round,
      verdict: verdict,
      task: _str(j['task']),
      reported: _str(j['reported']),
      kind: _str(j['kind']),
      preset: _str(j['preset']),
      model: _str(j['model']),
      effort: _str(j['effort']),
      session: _str(j['session']),
      reviews: _strings(j['reviews']),
      reviewedBy: _str(j['reviewedBy']),
      review: ReviewSummary.fromJson(j['review']),
      writes: [for (final w in (j['writes'] is List ? j['writes'] as List : const [])) ?_str(w)],
      checks: [for (final c in (j['checks'] is List ? j['checks'] as List : const [])) ?_str(c)],
      brief: _str(j['brief']),
      startedAt: j['startedAt'] is String ? DateTime.tryParse(j['startedAt'] as String) : null,
      settledAt: j['settledAt'] is String ? DateTime.tryParse(j['settledAt'] as String) : null,
      seconds: _int(j['seconds']),
      claimStatus: _str(claim['status']),
      claimSummary: _str(claim['summary']),
      checkResults: [
        for (final c in (j['checkResults'] is List ? j['checkResults'] as List : const []))
          if (c is Map && c['cmd'] is String)
            CheckResult(
              cmd: c['cmd'] as String,
              exit: _int(c['exit']),
              seconds: c['seconds'] is num ? (c['seconds'] as num).toDouble() : null,
              timedOut: c['timedOut'] == true,
              tail: _str(c['tail']),
            ),
      ],
      files: files,
      more: _int(changes['more']) ?? 0,
      outside: outsidePaths.length,
      commits: _int(changes['commits']) ?? 0,
      shared: changes['shared'] == true,
      dirtyAtStart: _int(changes['dirtyAtStart']) ?? 0,
    );
  }
}

/// A background task's notice (protocol §6.13 notice "task").
class TaskNotice {
  const TaskNotice(this.row);
  final ChatRow row;
  String? get ref => _str(row.raw['ref']);
  Map get _task => row.raw['task'] is Map ? row.raw['task'] as Map : const {};
  String? get status => _str(_task['status']);
  String? get result => _str(_task['result']);
  bool get resultTruncated => _task['resultTruncated'] == true;
  int? get tokens => _int(_task['tokens']);
  int? get toolUses => _int(_task['toolUses']);
  int? get durationMs => _int(_task['durationMs']);
}

/// What heads a turn that a background task's notice began: result cards, or
/// for a plain background command, a line of small print.
sealed class TurnHead {
  const TurnHead();
}

class DelegationResultHead extends TurnHead {
  const DelegationResultHead(this.round);
  final RoundInfo round;
}

class SubagentResultHead extends TurnHead {
  const SubagentResultHead(this.notice, this.agent);
  final TaskNotice notice;
  final SubagentInfo? agent;
}

class WorkflowResultHead extends TurnHead {
  const WorkflowResultHead(this.notice, this.workflow);
  final TaskNotice notice;
  final WorkflowInfo workflow;
}

class NoticeHead extends TurnHead {
  const NoticeHead(this.notice);
  final TaskNotice notice;
}

/// One turn: the user's words (or a task's notice), the work between, and
/// the final reply (DESIGN §9.20, ADR-0026).
///
/// A turn is replaced by a new object when anything its views show changes,
/// and kept as it is otherwise (see [Transcript]): the lists build a turn
/// again only when it is a different object.
class Turn {
  Turn(this.index);

  /// Its place among the turns; it moves when earlier rows are loaded.
  int index;

  /// It shows something of the snapshot beside the rows (subagents,
  /// workflows, delegated rounds) or of a task's notice in another turn.
  bool _beside = false;

  /// The user's row, or null for a turn a task's notice began, or the part of
  /// a turn before the history loaded so far.
  ChatRow? user;
  ChatRow? notice;
  final process = <ChatRow>[];
  final reply = <ChatRow>[];
  TurnEnd end = TurnEnd.open;
  Duration? took;
  int steps = 0;
  final changes = <FileChange>[];
  final images = <ImageRef>[];
  final subagents = <SubagentInfo>[];
  final workflows = <WorkflowInfo>[];

  /// Delegated rounds this turn started, and the results of those no notice
  /// in the conversation brought back.
  final tasks = <RoundInfo>[];
  final unreported = <RoundInfo>[];
  final heads = <TurnHead>[];

  /// What the agent said last among its steps, while the turn is open and
  /// nothing it said stands at its end: shown where the reply will be, until
  /// it says something else (§5.2, ADR-0057). Before a question it waits on
  /// (AskUserQuestion, ExitPlanMode), these are the words that lead to it.
  final interim = <ChatRow>[];

  /// What it does now, while it is open.
  LiveStep? live;

  /// Recaps the agent wrote of where the work stands, after it (ADR-0119):
  /// under the turn, not part of its reply, its end or how long it took.
  final recaps = <ChatRow>[];

  /// Stable while the turn's first row is: for keys and folds.
  String get id {
    final first = rows.firstOrNull ?? recaps.firstOrNull;
    return first == null ? 'turn:$index' : 'turn:${first.offset}:${first.index}';
  }

  /// The text rows of the final reply.
  Iterable<ChatRow> get replyText => reply.where((r) => r.kind == 'text');

  /// Its first and last rows, its recaps among them.
  ChatRow get first {
    final r = user ?? notice ?? (process.isNotEmpty ? process.first : reply.firstOrNull);
    final c = recaps.firstOrNull;
    return r == null || c != null && _before(c, r) ? c! : r;
  }

  ChatRow get last {
    final r = reply.isNotEmpty ? reply.last : (process.isNotEmpty ? process.last : (notice ?? user));
    final c = recaps.lastOrNull;
    return r == null || c != null && _before(r, c) ? c! : r;
  }

  static bool _before(ChatRow a, ChatRow b) => a.offset != b.offset ? a.offset < b.offset : a.index < b.index;

  /// Every row of the turn, in order, but its recaps.
  Iterable<ChatRow> get rows sync* {
    if (user != null) yield user!;
    if (notice != null) yield notice!;
    yield* process;
    yield* reply;
  }

  DateTime? get startedAt => (user ?? notice)?.at ?? (process.isEmpty ? null : process.first.at);
  bool get ended => end != TurnEnd.open;
}

/// The conversation as turns, with tool calls paired to their results and
/// the snapshot's subagents, workflows and delegated rounds placed (protocol
/// §6.13).
///
/// Built again from all the rows each time they change. Given the transcript
/// it replaces, a turn that shows the same as before is the same object as
/// before, and so are the subagents, workflows and rounds of a snapshot that
/// did not change: a long conversation is then drawn again only where it
/// changed. What a turn shows comes from its own rows, the results of its
/// calls, how it ended and, for a turn with cards, the snapshot and the
/// tasks' notices; a view of a turn must read nothing else.
class Transcript {
  Transcript(
    Iterable<ChatRow> rows, {
    Map<String, Object?>? agents,
    Map<String, Object?>? delegations,
    Set<String> interrupted = const {},
    Transcript? previous,
  }) : _agents = agents,
       _delegations = delegations {
    this.rows = rows.toList()
      ..sort((a, b) => a.offset != b.offset ? a.offset.compareTo(b.offset) : a.index.compareTo(b.index));
    for (final r in this.rows) {
      if (r.kind == 'toolUse' && r.toolId != null) uses[r.toolId!] = r;
      if (r.kind == 'toolResult' && r.toolId != null) results[r.toolId!] = r;
      if (r.kind == 'notice' && r.notice == 'task') _taskRows.add(r);
    }
    final sameAgents = previous != null && identical(agents, previous._agents);
    if (sameAgents) {
      subagents = previous.subagents;
      workflows = previous.workflows;
    } else {
      subagents = [
        for (final s in (agents?['subagents'] is List ? agents!['subagents'] as List : const []))
          ?SubagentInfo.fromJson(s),
      ];
      workflows = [
        for (final w in (agents?['workflows'] is List ? agents!['workflows'] as List : const []))
          ?WorkflowInfo.fromJson(w),
      ];
    }
    final sameRounds = previous != null && identical(delegations, previous._delegations);
    rounds = sameRounds
        ? previous.rounds
        : [
            for (final r in (delegations?['rounds'] is List ? delegations!['rounds'] as List : const []))
              ?RoundInfo.fromJson(r),
          ];
    _beside = sameAgents && sameRounds && _same(_taskRows, previous._taskRows) ? previous._beside : Object();
    _group(interrupted);
    if (previous != null) _keep(previous);
  }

  final Map<String, Object?>? _agents, _delegations;
  late final List<ChatRow> rows;
  final uses = <String, ChatRow>{};
  final results = <String, ChatRow>{};
  late final List<SubagentInfo> subagents;
  late final List<WorkflowInfo> workflows;
  late final List<RoundInfo> rounds;
  final turns = <Turn>[];

  /// The tasks' notices, in order.
  final _taskRows = <ChatRow>[];

  /// Stands for the snapshot and the tasks' notices: the same object as the
  /// previous transcript's while none of them changed.
  late final Object _beside;

  static bool _same(List<ChatRow> a, List<ChatRow> b) {
    if (a.length != b.length) return false;
    for (var i = 0; i < a.length; i++) {
      if (!identical(a[i], b[i])) return false;
    }
    return true;
  }

  /// Puts the previous transcript's turn in the place of each turn that
  /// shows the same.
  void _keep(Transcript previous) {
    if (previous.turns.isEmpty) return;
    final had = {for (final t in previous.turns) t.id: t};
    for (var i = 0; i < turns.length; i++) {
      final now = turns[i], was = had[now.id];
      if (was == null || !_shows(now, was, previous)) continue;
      was.index = i;
      turns[i] = was;
    }
  }

  bool _shows(Turn now, Turn was, Transcript previous) {
    if (!identical(now.user, was.user) || !identical(now.notice, was.notice) || now.end != was.end) return false;
    if (!_same(now.process, was.process) || !_same(now.reply, was.reply) || !_same(now.recaps, was.recaps)) {
      return false;
    }
    if ((now._beside || was._beside) && !identical(_beside, previous._beside)) return false;
    // A call and its result are one turn's rows, but nothing says so.
    for (final r in now.process) {
      if (r.toolId == null) continue;
      if (r.kind == 'toolUse' && !identical(results[r.toolId], previous.results[r.toolId])) return false;
      if (r.kind == 'toolResult' && !identical(uses[r.toolId], previous.uses[r.toolId])) return false;
    }
    return true;
  }

  /// The turn each row is in, by identity.
  final _turnOf = <(int, int), int>{};
  Turn? turnOf(ChatRow r) {
    final i = _turnOf[(r.offset, r.index)];
    return i == null ? null : turns[i];
  }

  bool get isEmpty => turns.isEmpty;

  /// The task notice that brought back [ref], if the conversation has it.
  TaskNotice? noticeFor(String ref) {
    for (final r in _taskRows) {
      if (r.raw['ref'] == ref) return TaskNotice(r);
    }
    return null;
  }

  /// The subagents [parent] dispatched.
  List<SubagentInfo> childrenOf(String parent) => [
    for (final s in subagents)
      if (s.parent == parent) s,
  ];

  static bool _says(ChatRow r) => r.kind == 'text' && (r.text ?? '').trim().isNotEmpty;

  /// What an open turn does now: the last call still without a result since
  /// the agent last thought or spoke. A call that never got one stops
  /// counting once the agent went on.
  LiveStep _live(Turn t) {
    final rows = [...t.process, ...t.reply];
    ChatRow? pending;
    for (var i = rows.length - 1; i >= 0; i--) {
      final r = rows[i];
      if (r.kind == 'thinking' || _says(r)) break;
      if (r.kind == 'toolUse' && results[r.toolId] == null) {
        pending = r;
        break;
      }
    }
    if (pending == null) {
      DateTime? since;
      for (final r in t.rows) {
        if (r.at != null) since = r.at;
      }
      return LiveStep(LiveKind.working, since: since);
    }
    if (_askTools.contains(pending.tool)) return LiveStep(LiveKind.asking, use: pending, since: pending.at);
    var use = pending;
    if (pending.script && pending.tool == 'Poll') {
      for (final r in t.process) {
        if (identical(r, pending)) break;
        if (r.kind == 'toolUse' && r.script && r.tool == 'REPL' && (r.title ?? '').isNotEmpty) use = r;
      }
    }
    return LiveStep(LiveKind.tool, use: use, since: pending.at);
  }

  /// Hidden from the steps and their count: waits unless they failed, and
  /// completed scripts with calls shown later in the same segment. A script
  /// still being waited on stays visible until those calls reach the record.
  bool isWrapper(ChatRow use, Turn turn) {
    if (!use.script) return false;
    final result = results[use.toolId];
    if (_waitScript(use)) return result == null || !result.error;
    if (_waitedOn(use, turn) || !_completedScript(use)) return false;
    final at = turn.process.indexOf(use);
    if (at < 0) return false;
    for (var i = at + 1; i < turn.process.length; i++) {
      final r = turn.process[i];
      if (_says(r)) break;
      if (r.kind == 'toolUse' && (r.nested || r.command)) return true;
    }
    return false;
  }

  /// A dispatched script can have a result while its code still runs: a
  /// pending wait keeps its step running until the calls reach the record.
  bool scriptRuns(ChatRow use, Turn turn) =>
      !turn.ended && use.script && !_waitScript(use) && (results[use.toolId] == null || _waitedOn(use, turn));

  static bool _waitScript(ChatRow use) => use.script && (use.tool == 'Poll' || use.tool == 'wait');

  bool _completedScript(ChatRow use) {
    final result = results[use.toolId];
    if (result == null || result.error) return false;
    return use.tool == 'REPL' || use.tool == 'Poll' || (result.text ?? '').split('\n').first == 'Script completed';
  }

  bool _waitedOn(ChatRow use, Turn turn) {
    if (turn.ended) return false;
    ChatRow? script;
    for (final r in turn.process) {
      if (r.kind != 'toolUse' || !r.script) continue;
      if (_waitScript(r)) {
        if (results[r.toolId] == null && identical(script, use)) return true;
      } else {
        script = r;
      }
    }
    return false;
  }

  void _group(Set<String> interrupted) {
    Turn? cur;
    void start(Turn t) {
      turns.add(t);
      cur = t;
    }

    for (final r in rows) {
      final isNoticeStart = r.kind == 'notice' && (r.notice == 'task' || r.notice == 'wake');
      if (r.kind == 'notice' && r.notice == 'recap') {
        if (cur == null) start(Turn(0));
        cur!.recaps.add(r);
      } else if (r.kind == 'user' || isNoticeStart) {
        final t = Turn(turns.length);
        if (isNoticeStart) {
          t.notice = r;
        } else {
          t.user = r;
        }
        start(t);
      } else {
        if (cur == null) start(Turn(0));
        cur!.process.add(r);
      }
      _turnOf[(r.offset, r.index)] = cur!.index;
    }
    for (final t in turns) {
      _finish(t, last: identical(t, turns.last), interrupted: interrupted);
    }
  }

  void _finish(Turn t, {required bool last, required Set<String> interrupted}) {
    // The final reply: the text and notices after the last thinking, tool or
    // handoff.
    var i = t.process.length;
    while (i > 0 &&
        (t.process[i - 1].kind == 'text' || t.process[i - 1].kind == 'notice' && !isHandoff(t.process[i - 1]))) {
      i--;
    }
    t.reply.addAll(t.process.sublist(i));
    t.process.removeRange(i, t.process.length);

    final all = t.rows.toList();
    ChatRow? marker;
    for (final r in all) {
      if (r.kind == 'notice' && (r.notice == 'turnEnd' || r.notice == 'interrupted')) marker = r;
    }
    final tail = all.isEmpty ? null : all.last;
    if (tail != null && tail.kind == 'notice' && tail.notice == 'apiError') {
      t.end = TurnEnd.failed;
    } else if (marker?.notice == 'interrupted') {
      t.end = TurnEnd.interrupted;
    } else if (marker?.notice == 'turnEnd') {
      t.end = TurnEnd.done;
    } else if (interrupted.contains(t.id) && !t.reply.any(_says)) {
      t.end = TurnEnd.interrupted;
    } else if (!last) {
      t.end = TurnEnd.done;
    }
    final ms = marker == null ? null : _int(marker.raw['durationMs']);
    if (ms != null) {
      t.took = Duration(milliseconds: ms);
    } else if (t.ended) {
      final from = t.startedAt;
      DateTime? to;
      for (final r in all.reversed) {
        if (r.at != null) {
          to = r.at;
          break;
        }
      }
      if (from != null && to != null && to.isAfter(from)) t.took = to.difference(from);
    }

    final changes = <String, FileChange>{};
    for (final r in t.process) {
      if (r.kind == 'toolUse') {
        if (!isWrapper(r, t)) t.steps++;
        final result = results[r.toolId];
        if (_changeTools.contains(r.tool) && result != null && !result.error) {
          final path = r.summary ?? (r.text ?? '').split('\n').first;
          if (path.isNotEmpty) {
            final c = changes.putIfAbsent(path, () => FileChange(path, null, null));
            if (result.added != null) c.added = (c.added ?? 0) + result.added!;
            if (result.removed != null) c.removed = (c.removed ?? 0) + result.removed!;
          }
        }
        if (toolKind(r.tool) == ToolKind.agent && r.toolId != null) {
          for (final s in subagents) {
            if (s.toolId == r.toolId && s.parent == null) t.subagents.add(s);
          }
        }
      }
      if (r.kind == 'toolResult') {
        final use = uses[r.toolId];
        for (var k = 0; k < r.images; k++) {
          t.images.add(ImageRef(offset: r.offset, toolId: r.toolId, index: k, label: use?.summary));
        }
        final ref = _str(r.raw['ref']);
        if (ref != null) {
          for (final w in workflows) {
            if (w.run == ref) t.workflows.add(w);
          }
          for (final d in rounds) {
            if (d.task == ref) {
              t.tasks.add(d);
              final back = d.reported == null ? null : noticeFor(d.reported!);
              if (!d.working && back == null) t.unreported.add(d);
            }
          }
        }
      }
    }
    t.changes.addAll(changes.values);

    if (!t.ended) {
      if (!t.reply.any(_says)) {
        final to = t.process.lastIndexWhere(_says);
        var from = to;
        while (from > 0 && t.process[from - 1].kind == 'text') {
          from--;
        }
        if (to >= 0) t.interim.addAll(t.process.sublist(from, to + 1));
      }
      t.live = _live(t);
    }

    final n = t.notice;
    if (n != null) {
      final notice = TaskNotice(n);
      final ref = notice.ref;
      final backs = [
        for (final d in rounds)
          if (ref != null && d.reported == ref) d,
      ];
      final wf = ref == null ? null : workflows.where((w) => w.run == ref).firstOrNull;
      final sub = ref == null ? null : subagents.where((s) => s.id == ref).firstOrNull;
      if (backs.isNotEmpty) {
        t.heads.addAll(backs.map(DelegationResultHead.new));
      } else if (wf != null) {
        t.heads.add(WorkflowResultHead(notice, wf));
      } else if (sub != null || notice.result != null) {
        t.heads.add(SubagentResultHead(notice, sub));
      } else {
        t.heads.add(NoticeHead(notice));
      }
    }
    t._beside =
        t.subagents.isNotEmpty ||
        t.workflows.isNotEmpty ||
        t.tasks.isNotEmpty ||
        t.unreported.isNotEmpty ||
        t.heads.isNotEmpty;
  }
}

/// The output's lines, for a Read's count and the steps' expanded block.
int lineCount(String? text) {
  if (text == null || text.isEmpty) return 0;
  final t = text.endsWith('\n') ? text.substring(0, text.length - 1) : text;
  return '\n'.allMatches(t).length + 1;
}

/// "14 passed" in a test run's output, for the steps' result (§5.3).
int? passedCount(String? text) {
  if (text == null) return null;
  final m = RegExp(r'(\d+) passed').allMatches(text).lastOrNull;
  return m == null ? null : int.tryParse(m.group(1)!);
}

/// The delegation a parent agent waits on with `phroura await <name>`: the
/// turn's last line says so without the command (§5.2).
String? awaitedDelegation(ChatRow use) {
  if (toolKind(use.tool) != ToolKind.run) return null;
  final cmd = (use.text ?? use.summary ?? '').trim();
  final m = RegExp(r'^(?:\S*/)?phroura\s+await(?:\s+([A-Za-z0-9._-]+))?').firstMatch(cmd);
  if (m == null) return null;
  return m.group(1) ?? '';
}

String? _str(Object? v) => v is String && v.isNotEmpty ? v : null;
int? _int(Object? v) => v is int ? v : (v is num ? v.toInt() : null);
List<Object?> _list(Object? v) => v is List ? v : const [];
List<String> _strings(Object? v) => [for (final item in _list(v)) ?_str(item)];
