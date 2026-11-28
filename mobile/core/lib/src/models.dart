import 'dart:convert';

typedef JsonMap = Map<String, Object?>;
JsonMap jsonMap(Object? value) => Map<String, Object?>.from(value as Map);
JsonMap? optionalMap(Object? value) => value is Map ? jsonMap(value) : null;
DateTime? jsonTime(Object? value) => value is String ? DateTime.tryParse(value) : null;
List<T> jsonList<T>(Object? value, T Function(JsonMap) parse) =>
    value is List ? value.map((e) => parse(jsonMap(e))).toList(growable: false) : <T>[];

class TmuxSnapshot {
  const TmuxSnapshot({this.socket, this.sessions = const []});
  final String? socket;
  final List<TmuxSession> sessions;
  factory TmuxSnapshot.fromJson(JsonMap j) =>
      TmuxSnapshot(socket: j['socket'] as String?, sessions: jsonList(j['sessions'], TmuxSession.fromJson));
  JsonMap toJson() => {if (socket != null) 'socket': socket, 'sessions': sessions.map((e) => e.toJson()).toList()};
}

class TmuxSession {
  const TmuxSession({
    this.name = '',
    this.id = '',
    this.path = '',
    this.created,
    this.attached = 0,
    this.windows = const [],
    this.spawn,
    this.role,
  });
  final String name;
  final String id;
  final String path;
  final DateTime? created;
  final int attached;
  final List<TmuxWindow> windows;
  final JsonMap? spawn;
  final String? role;
  factory TmuxSession.fromJson(JsonMap j) => TmuxSession(
    name: j['name'] as String? ?? '',
    id: j['id'] as String? ?? '',
    path: j['path'] as String? ?? '',
    created: jsonTime(j['created']),
    attached: j['attached'] as int? ?? 0,
    windows: jsonList(j['windows'], TmuxWindow.fromJson),
    spawn: optionalMap(j['spawn']),
    role: j['role'] == 'coordinator' ? 'coordinator' : null,
  );
  JsonMap toJson() => {
    'name': name,
    'id': id,
    'path': path,
    if (created != null) 'created': created?.toUtc().toIso8601String(),
    'attached': attached,
    'windows': windows.map((e) => e.toJson()).toList(),
    if (spawn != null) 'spawn': spawn,
    if (role != null) 'role': role,
  };
}

class TmuxWindow {
  const TmuxWindow({this.id = '', this.name = '', this.active = false, this.panes = const []});
  final String id;
  final String name;
  final bool active;
  final List<TmuxPane> panes;
  factory TmuxWindow.fromJson(JsonMap j) => TmuxWindow(
    id: j['id'] as String? ?? '',
    name: j['name'] as String? ?? '',
    active: j['active'] as bool? ?? false,
    panes: jsonList(j['panes'], TmuxPane.fromJson),
  );
  JsonMap toJson() => {'id': id, 'name': name, 'active': active, 'panes': panes.map((e) => e.toJson()).toList()};
}

class TmuxPane {
  const TmuxPane({this.id = '', this.pid = 0, this.cwd = '', this.command = '', this.agent, this.active = false});
  final String id;
  final int pid;
  final String cwd;
  final String command;
  final PaneAgent? agent;
  final bool active;
  factory TmuxPane.fromJson(JsonMap j) => TmuxPane(
    id: j['id'] as String? ?? '',
    pid: j['pid'] as int? ?? 0,
    cwd: j['cwd'] as String? ?? '',
    command: j['command'] as String? ?? '',
    agent: j['agent'] == null ? null : PaneAgent.fromJson(jsonMap(j['agent'])),
    active: j['active'] as bool? ?? false,
  );
  JsonMap toJson() => {
    'id': id,
    'pid': pid,
    'cwd': cwd,
    'command': command,
    if (agent != null) 'agent': agent?.toJson(),
    'active': active,
  };
}

class PaneAgent {
  const PaneAgent({
    this.kind = '',
    this.pid = 0,
    this.state,
    this.waiting,
    this.sessionId,
    this.transcriptPath,
    this.steer,
  });
  final String kind;
  final int pid;

  /// What the agent itself recorded (protocol §6.5): idle, running, waiting.
  final String? state;

  /// With state waiting: permission, question or dialog (ADR-0050).
  final String? waiting;
  final String? sessionId;
  final String? transcriptPath;

  /// Whether the process takes the submit chords (protocol §6.5).
  final String? steer;
  factory PaneAgent.fromJson(JsonMap j) => PaneAgent(
    kind: j['kind'] as String? ?? '',
    pid: j['pid'] as int? ?? 0,
    state: j['state'] as String?,
    waiting: j['waiting'] as String?,
    sessionId: j['sessionId'] as String?,
    transcriptPath: j['transcriptPath'] as String?,
    steer: switch (j['steer']) {
      'ready' || 'restart' || 'setup' => j['steer'] as String,
      _ => null,
    },
  );
  JsonMap toJson() => {
    'kind': kind,
    'pid': pid,
    if (state != null) 'state': state,
    if (waiting != null) 'waiting': waiting,
    if (sessionId != null) 'sessionId': sessionId,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
    if (steer != null) 'steer': steer,
  };
}

/// A background task's result and usage (protocol §6.13). Text is untrusted.
class ChatTask {
  const ChatTask({
    this.status,
    this.result,
    this.resultTruncated = false,
    this.tokens,
    this.toolUses,
    this.durationMs,
    this.raw = const {},
  });
  final String? status, result;
  final bool resultTruncated;
  final int? tokens, toolUses, durationMs;
  final JsonMap raw;
  factory ChatTask.fromJson(JsonMap j) => ChatTask(
    status: j['status'] as String?,
    result: j['result'] as String?,
    resultTruncated: j['resultTruncated'] == true,
    tokens: j['tokens'] as int?,
    toolUses: j['toolUses'] as int?,
    durationMs: j['durationMs'] as int?,
    raw: Map.unmodifiable(j),
  );
  JsonMap toJson() => {
    ...raw,
    if (status != null) 'status': status,
    if (result != null) 'result': result,
    if (resultTruncated || raw.containsKey('resultTruncated')) 'resultTruncated': resultTruncated,
    if (tokens != null) 'tokens': tokens,
    if (toolUses != null) 'toolUses': toolUses,
    if (durationMs != null) 'durationMs': durationMs,
  };
}

class ChatRow {
  const ChatRow({
    this.offset = 0,
    this.index = 0,
    this.at,
    this.kind = '',
    this.text,
    this.toolId,
    this.tool,
    this.title,
    this.summary,
    this.error = false,
    this.truncated = false,
    this.fromThinking = false,
    this.notice,
    this.images = 0,
    this.added,
    this.removed,
    this.durationMs,
    this.ref,
    this.task,
    this.patch,
    this.command = false,
    this.nested = false,
    this.script = false,
    this.bytes,
    this.raw = const {},
  });
  final int offset;
  final int index;
  final DateTime? at;
  final String kind;
  final String? text;
  final String? toolId;
  final String? tool;
  final String? title;
  final String? summary;
  final bool error;
  final bool truncated;
  final bool fromThinking;
  final String? notice;
  final int images;
  final int? added;
  final int? removed;

  final int? durationMs, bytes;
  final String? ref, patch;
  final ChatTask? task;
  final bool command, nested, script;

  /// Complete original object, including fields unknown to this client.
  final JsonMap raw;
  factory ChatRow.fromJson(JsonMap j) => ChatRow(
    offset: j['offset'] as int? ?? 0,
    index: j['index'] as int? ?? 0,
    at: jsonTime(j['at']),
    kind: j['kind'] as String? ?? '',
    text: j['text'] as String?,
    toolId: j['toolId'] as String?,
    tool: j['tool'] as String?,
    title: j['title'] as String?,
    summary: j['summary'] as String?,
    error: j['error'] as bool? ?? false,
    truncated: j['truncated'] as bool? ?? false,
    fromThinking: j['fromThinking'] as bool? ?? false,
    notice: j['notice'] as String?,
    images: j['images'] as int? ?? 0,
    added: j['added'] as int?,
    removed: j['removed'] as int?,
    // A float in the Go type (proto.ChatRow.DurationMs).
    durationMs: (j['durationMs'] as num?)?.toInt(),
    ref: j['ref'] as String?,
    task: j['task'] is Map ? ChatTask.fromJson(jsonMap(j['task'])) : null,
    patch: j['patch'] as String?,
    command: j['command'] == true,
    nested: j['nested'] == true,
    script: j['script'] == true,
    bytes: j['bytes'] as int?,
    raw: Map.unmodifiable(j),
  );
  JsonMap toJson() => {
    ...raw,
    'offset': offset,
    'index': index,
    if (at != null) 'at': at?.toUtc().toIso8601String(),
    'kind': kind,
    if (text != null) 'text': text,
    if (toolId != null) 'toolId': toolId,
    if (tool != null) 'tool': tool,
    if (title != null) 'title': title,
    if (summary != null) 'summary': summary,
    'error': error,
    'truncated': truncated,
    'fromThinking': fromThinking,
    if (notice != null) 'notice': notice,
    'images': images,
    if (added != null) 'added': added,
    if (removed != null) 'removed': removed,
    if (durationMs != null) 'durationMs': durationMs,
    if (ref != null) 'ref': ref,
    if (task != null) 'task': task!.toJson(),
    if (patch != null) 'patch': patch,
    if (command || raw.containsKey('command')) 'command': command,
    if (nested || raw.containsKey('nested')) 'nested': nested,
    if (script || raw.containsKey('script')) 'script': script,
    if (bytes != null) 'bytes': bytes,
  };
}

/// Messages the TUI has yet to deliver, in delivery order (protocol §6.13).
class ChatQueue {
  const ChatQueue({this.items = const [], this.sendNow = false});
  final List<ChatQueueItem> items;
  final bool sendNow;

  factory ChatQueue.fromJson(JsonMap j) =>
      ChatQueue(items: List.unmodifiable(jsonList(j['items'], ChatQueueItem.fromJson)), sendNow: j['sendNow'] == true);
  JsonMap toJson() => {'items': items.map((item) => item.toJson()).toList(), if (sendNow) 'sendNow': true};
}

class ChatQueueItem {
  const ChatQueueItem({required this.text, required this.when, this.withdrawable = false, this.truncated = false});
  final String text;
  final String when;
  final bool withdrawable;
  final bool truncated;

  factory ChatQueueItem.fromJson(JsonMap j) => ChatQueueItem(
    text: j['text'] as String,
    when: j['when'] == 'turn' ? 'turn' : 'step',
    withdrawable: j['withdrawable'] == true,
    truncated: j['truncated'] == true,
  );
  JsonMap toJson() => {
    'text': text,
    'when': when,
    if (withdrawable) 'withdrawable': true,
    if (truncated) 'truncated': true,
  };
}

final _chatScreenControl = RegExp(r'[\p{Cc}\p{Cs}]', unicode: true);

String _chatScreenText(Object? value, int limit) {
  if (value is! String || value.length > limit || _chatScreenControl.hasMatch(value)) return '';
  return utf8.encode(value).length <= limit ? value : '';
}

/// The prompt Claude offers in its empty input box (protocol §6.13).
class ChatSuggestion {
  const ChatSuggestion({this.text = ''});
  final String text;

  factory ChatSuggestion.fromJson(JsonMap j) => ChatSuggestion(text: _chatScreenText(j['text'], 1024));
  JsonMap toJson() => {if (text.isNotEmpty) 'text': text};
}

/// The catch-up Codex draws in its TUI (protocol §6.13).
class ChatRecap {
  const ChatRecap({this.text = '', this.next = '', this.truncated = false});
  final String text, next;
  final bool truncated;

  factory ChatRecap.fromJson(JsonMap j) {
    final text = _chatScreenText(j['text'], 4096);
    if (text.isEmpty) return const ChatRecap();
    return ChatRecap(text: text, next: _chatScreenText(j['next'], 4096), truncated: j['truncated'] == true);
  }

  JsonMap toJson() {
    if (text.isEmpty) return {};
    return {'text': text, if (next.isNotEmpty) 'next': next, if (truncated) 'truncated': true};
  }
}

class ChatUpdate {
  const ChatUpdate({
    this.subscriptionId = '',
    this.reset = false,
    this.replace = false,
    this.state,
    this.file,
    this.start = 0,
    this.end = 0,
    this.rows = const [],
    this.ended = false,
    this.agents,
    this.delegations,
    this.model,
    this.context,
    this.meta,
    this.queue,
    this.suggestion,
    this.recap,
    this.raw = const {},
  });
  final String subscriptionId;
  final bool reset;
  final bool replace;
  final String? state;
  final String? file;
  final int start;
  final int end;
  final List<ChatRow> rows;
  final bool ended;
  final JsonMap? agents;
  final JsonMap? delegations;
  final JsonMap? model;
  final JsonMap? context;
  final JsonMap? meta;

  /// A complete replacement, or null when the queue is unchanged.
  final ChatQueue? queue;

  /// Complete replacements. Each is null when that value is unchanged.
  final ChatSuggestion? suggestion;
  final ChatRecap? recap;

  /// Complete original object, including fields unknown to this client.
  final JsonMap raw;
  factory ChatUpdate.fromJson(JsonMap j, {String? agent}) => ChatUpdate(
    subscriptionId: j['subscriptionId'] as String? ?? '',
    reset: j['reset'] as bool? ?? false,
    replace: j['replace'] == true,
    state: switch (j['state']) {
      'idle' || 'running' || 'waiting' => j['state'] as String,
      _ => null,
    },
    file: j['file'] as String?,
    start: j['start'] as int? ?? 0,
    end: j['end'] as int? ?? 0,
    rows: jsonList(j['rows'], ChatRow.fromJson),
    ended: j['ended'] as bool? ?? false,
    agents: optionalMap(j['agents']),
    delegations: optionalMap(j['delegations']),
    model: _validModelUpdate(optionalMap(j['model']), agent),
    context: optionalMap(j['context']),
    meta: optionalMap(j['meta']),
    queue: switch (j['queue']) {
      final Map queue => ChatQueue.fromJson(jsonMap(queue)),
      _ => null,
    },
    suggestion: switch (j['suggestion']) {
      final Map suggestion => ChatSuggestion.fromJson(jsonMap(suggestion)),
      _ => null,
    },
    recap: switch (j['recap']) {
      final Map recap => ChatRecap.fromJson(jsonMap(recap)),
      _ => null,
    },
    raw: Map.unmodifiable(j),
  );
  JsonMap toJson() {
    final json = {
      ...raw,
      'subscriptionId': subscriptionId,
      'reset': reset,
      if (replace || raw.containsKey('replace')) 'replace': replace,
      if (state != null) 'state': state,
      if (file != null) 'file': file,
      'start': start,
      'end': end,
      'rows': rows.map((e) => e.toJson()).toList(),
      'ended': ended,
      if (agents != null) 'agents': agents,
      if (delegations != null) 'delegations': delegations,
      if (model != null) 'model': model,
      if (context != null) 'context': context,
      if (meta != null) 'meta': meta,
      if (queue != null) 'queue': queue!.toJson(),
      if (suggestion != null) 'suggestion': suggestion!.toJson(),
      if (recap != null) 'recap': recap!.toJson(),
    };
    if (state == null) json.remove('state');
    if (model == null) json.remove('model');
    if (queue == null) json.remove('queue');
    if (suggestion == null) json.remove('suggestion');
    if (recap == null) json.remove('recap');
    return json;
  }
}

const _claudeSpeeds = {'fast', 'standard'};
const _codexSpeeds = {'standard', 'priority', 'ultrafast'};

JsonMap? _validModelUpdate(JsonMap? model, String? agent) {
  if (model == null || !model.containsKey('speed')) return model;
  final speed = model['speed'];
  final valid = switch (agent) {
    'claude' => _claudeSpeeds.contains(speed),
    'codex' => _codexSpeeds.contains(speed),
    null => _claudeSpeeds.contains(speed) || _codexSpeeds.contains(speed),
    _ => false,
  };
  if (valid) return model;
  return model.length == 1 ? null : ({...model}..remove('speed'));
}

class ChatHistoryPage {
  const ChatHistoryPage({this.start = 0, this.end, this.rows = const []});
  final int start;
  final int? end;
  final List<ChatRow> rows;
  factory ChatHistoryPage.fromJson(JsonMap j) => ChatHistoryPage(
    start: j['start'] as int? ?? 0,
    end: j['end'] as int?,
    rows: jsonList(j['rows'], ChatRow.fromJson),
  );
  JsonMap toJson() => {'start': start, if (end != null) 'end': end, 'rows': rows.map((e) => e.toJson()).toList()};
}

enum AgentEventKind { needsYou, turnEnded }

class AgentEvent {
  const AgentEvent({
    required this.kind,
    required this.sessionName,
    required this.paneId,
    required this.agent,
    required this.path,
    required this.at,
    this.whileOffline = false,
  });
  final AgentEventKind kind;
  final String sessionName, paneId, agent, path;
  final DateTime at;
  final bool whileOffline;
  factory AgentEvent.fromJson(JsonMap j) => AgentEvent(
    kind: AgentEventKind.values.byName(j['kind'] as String),
    sessionName: j['sessionName'] as String,
    paneId: j['paneId'] as String,
    agent: j['agent'] as String,
    path: j['path'] as String,
    at: DateTime.parse(j['at'] as String),
    whileOffline: j['whileOffline'] == true,
  );
  JsonMap toJson() => {
    'kind': kind.name,
    'sessionName': sessionName,
    'paneId': paneId,
    'agent': agent,
    'path': path,
    'at': at.toUtc().toIso8601String(),
    'whileOffline': whileOffline,
  };
}

/// Compare only consecutive snapshots from the same tmux server. Null previous
/// establishes a baseline; process replacement/removal cannot emit an event.
List<AgentEvent> diffAgentStates(TmuxSnapshot? previous, TmuxSnapshot next, {bool whileOffline = false, DateTime? at}) {
  if (previous == null || previous.socket != next.socket) return [];
  final old = <String, PaneAgent>{};
  for (final s in previous.sessions) {
    for (final w in s.windows) {
      for (final p in w.panes) {
        if (p.agent != null) old[p.id] = p.agent!;
      }
    }
  }
  final events = <AgentEvent>[];
  for (final s in next.sessions) {
    for (final w in s.windows) {
      for (final p in w.panes) {
        final a = p.agent, b = old[p.id];
        if (a == null || b == null || a.pid != b.pid || a.kind != b.kind) continue;
        AgentEventKind? kind;
        if (a.state == 'waiting' && b.state != 'waiting') kind = AgentEventKind.needsYou;
        if (a.state == 'idle' && b.state == 'running') kind = AgentEventKind.turnEnded;
        if (kind != null)
          events.add(
            AgentEvent(
              kind: kind,
              sessionName: s.name,
              paneId: p.id,
              agent: a.kind,
              path: s.path,
              at: at ?? DateTime.now().toUtc(),
              whileOffline: whileOffline,
            ),
          );
      }
    }
  }
  return events;
}

/// Optional UI accumulator implementing §6.13 reset/identity/metadata rules.
/// ChatFeed.updates always delivers the original individual event.
class ChatState {
  final List<ChatRow> rows = [];
  JsonMap? meta, model, context, agents, delegations;
  String? state;
  bool ended = false;
  int resets = 0;
  void apply(ChatUpdate update) {
    if (update.reset) {
      resets++;
      rows.clear();
      meta = null;
      model = null;
      context = null;
      agents = null;
      delegations = null;
      state = null;
    } else if (update.replace) {
      rows.removeWhere((row) => row.offset >= update.start);
    }
    for (final row in update.rows) {
      final i = rows.indexWhere((r) => r.offset == row.offset && r.index == row.index);
      if (i < 0) {
        rows.add(row);
      } else {
        rows[i] = row;
      }
      if (row.notice == 'compacted') context = null;
    }
    if (update.meta != null) meta = update.meta;
    final incoming = _validModelUpdate(update.model, null);
    if (incoming != null) {
      final merged = <String, Object?>{...?model};
      if (incoming['id'] != null && merged['id'] != null && incoming['id'] != merged['id']) {
        if (!incoming.containsKey('name')) merged.remove('name');
        if (!incoming.containsKey('window')) merged.remove('window');
      }
      if (incoming['id'] == null &&
          incoming['name'] != null &&
          merged['name'] != null &&
          incoming['name'] != merged['name']) {
        merged.remove('id');
        if (!incoming.containsKey('window')) merged.remove('window');
      }
      model = {...merged, ...incoming};
    }
    if (update.context != null) context = {...?context, ...update.context!};
    if (update.agents != null) agents = update.agents;
    if (update.delegations != null) delegations = update.delegations;
    if (update.state != null) state = update.state;
    ended = update.ended;
  }

  /// Rows of chat.history, from before the first row held, go in front. Rows
  /// already held stay as they are.
  void prepend(List<ChatRow> older) {
    final have = {for (final r in rows) (r.offset, r.index)};
    rows.insertAll(0, [
      for (final r in older)
        if (have.add((r.offset, r.index))) r,
    ]);
  }
}

// Chat control models (protocol §6.14–6.15, §6.20–6.21).
class ChatPromptParams {
  const ChatPromptParams({required this.session, required this.agent, this.content = false});
  final String session;
  final String agent;
  final bool content;
  factory ChatPromptParams.fromJson(JsonMap j) => ChatPromptParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    content: j['content'] as bool? ?? false,
  );
  JsonMap toJson() => {'session': session, 'agent': agent, if (content) 'content': content};
}

class ChatPromptResult {
  const ChatPromptResult({
    this.open = false,
    this.id,
    this.first,
    this.last = -1,
    this.cols = 0,
    this.rows = 0,
    this.inMode = false,
    this.agent,
    this.screen,
  });
  final bool open;
  final String? id;
  final int? first;
  final int last;
  final int cols;
  final int rows;
  final bool inMode;
  final PaneAgent? agent;
  final ChatScreen? screen;
  factory ChatPromptResult.fromJson(JsonMap j) => ChatPromptResult(
    open: j['open'] as bool? ?? false,
    id: j['id'] as String?,
    first: j['first'] as int?,
    last: j['last'] as int? ?? -1,
    cols: j['cols'] as int? ?? 0,
    rows: j['rows'] as int? ?? 0,
    inMode: j['inMode'] as bool? ?? false,
    agent: j['agent'] == null ? null : PaneAgent.fromJson(jsonMap(j['agent'])),
    screen: j['screen'] == null ? null : ChatScreen.fromJson(jsonMap(j['screen'])),
  );
  JsonMap toJson() => {
    'open': open,
    if (id != null && id!.isNotEmpty) 'id': id,
    if (first != null) 'first': first,
    'last': last,
    'cols': cols,
    'rows': rows,
    if (inMode) 'inMode': inMode,
    if (agent != null) 'agent': agent?.toJson(),
    if (screen != null) 'screen': screen?.toJson(),
  };
}

class ChatReadyParams {
  const ChatReadyParams({required this.session, required this.agent, this.interrupt = false, this.images = 0});
  final String session;
  final String agent;
  final bool interrupt;
  final int images;
  factory ChatReadyParams.fromJson(JsonMap j) => ChatReadyParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    interrupt: j['interrupt'] as bool? ?? false,
    images: j['images'] as int? ?? 0,
  );
  JsonMap toJson() => {
    'session': session,
    'agent': agent,
    if (interrupt) 'interrupt': interrupt,
    if (images != 0) 'images': images,
  };
}

class ChatReadyResult {
  const ChatReadyResult({this.ready = false, this.reason});
  final bool ready;
  final String? reason;

  /// Unknown or contradictory reasons fail closed; retain the wire fields.
  bool get accepted => ready && reason == null;
  factory ChatReadyResult.fromJson(JsonMap j) =>
      ChatReadyResult(ready: j['ready'] as bool? ?? false, reason: j['reason'] as String?);
  JsonMap toJson() => {'ready': ready, if (reason != null) 'reason': reason};
}

class ChatSendParams {
  const ChatSendParams({
    required this.session,
    required this.agent,
    this.text,
    this.attachments = const [],
    this.transcriptPath,
    this.agentSessionId,
    this.agentPid,
    this.running,
  });
  final String session;
  final String agent;
  final String? text;
  final List<String> attachments;
  final String? transcriptPath;
  final String? agentSessionId;
  final int? agentPid;

  /// Delivery timing while a turn is running: step or turn (protocol §6.20).
  final String? running;
  factory ChatSendParams.fromJson(JsonMap j) => ChatSendParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    text: j['text'] as String?,
    attachments: List<String>.from(j['attachments'] as List? ?? const []),
    transcriptPath: j['transcriptPath'] as String?,
    agentSessionId: j['agentSessionId'] as String?,
    agentPid: j['agentPid'] as int?,
    running: j['running'] as String?,
  );
  JsonMap toJson() => {
    'session': session,
    'agent': agent,
    if (text != null) 'text': text,
    if (attachments.isNotEmpty) 'attachments': attachments,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
    if (agentSessionId != null) 'agentSessionId': agentSessionId,
    if (agentPid != null) 'agentPid': agentPid,
    if (running != null) 'running': running,
  };
}

class ChatSendResult {
  const ChatSendResult({this.sent = false, this.reason, this.pasted = false, this.queued = false});
  final bool sent;
  final String? reason;
  final bool pasted;
  final bool queued;

  /// Unknown or contradictory reasons fail closed; retain the wire fields.
  bool get accepted => sent && reason == null;
  factory ChatSendResult.fromJson(JsonMap j) => ChatSendResult(
    sent: j['sent'] as bool? ?? false,
    reason: j['reason'] as String?,
    pasted: j['pasted'] as bool? ?? false,
    queued: j['queued'] as bool? ?? false,
  );
  JsonMap toJson() => {
    'sent': sent,
    if (reason != null) 'reason': reason,
    if (pasted) 'pasted': true,
    if (queued) 'queued': true,
  };
}

/// Structured model switches; only the server generates slash commands (§6.23).
class ChatModelParams {
  const ChatModelParams({
    required this.session,
    required this.agent,
    this.transcriptPath,
    this.model,
    this.effort,
    this.ultracode,
    this.speed,
    this.fast,
    this.binding,
    this.agentSessionId,
    this.agentPid,
    this.nativeMenu = false,
    this.planner,
    this.executor,
  });
  final String session, agent;
  final String? transcriptPath, model, effort, speed;
  final bool? ultracode, fast;
  final String? binding, agentSessionId;
  final int? agentPid;
  final bool nativeMenu;
  final ChatModelRole? planner, executor;

  /// agy's structured write target and selection (§6.23).
  bool get validAgy =>
      agent == 'agy' &&
      _AgyModels.validTarget(session, transcriptPath, agentSessionId, agentPid) &&
      _AgyModels.validBinding(binding) &&
      ultracode == null &&
      speed == null &&
      fast == null &&
      !nativeMenu &&
      (model == chatOrchestratorModel
          ? _AgyModels.absent(effort) && planner?._validChoice == true && executor?._validChoice == true
          : _AgyModels.validId(model) && _AgyModels.validEffort(effort) && planner == null && executor == null);

  /// Checks local selection constraints before sending; the server validates the target and selection (§6.23).
  bool get valid {
    if (agent == 'agy') return validAgy;
    if (planner != null || executor != null) return false;
    if (agent == 'claude') {
      return speed == null && [model, effort, ultracode, fast].nonNulls.length == 1;
    }
    if (fast != null) return false;
    if (speed == null) return true;
    final id = model;
    return agent == 'codex' &&
        _codexSpeeds.contains(speed) &&
        id != null &&
        ChatModelOption._validId(id) &&
        ChatModelOption._efforts.contains(effort) &&
        ultracode == null;
  }

  factory ChatModelParams.fromJson(JsonMap j) => ChatModelParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    transcriptPath: j['transcriptPath'] as String?,
    model: j['model'] as String?,
    effort: j['effort'] as String?,
    ultracode: j['ultracode'] as bool?,
    speed: j['speed'] as String?,
    fast: j['fast'] as bool?,
    binding: j['binding'] as String?,
    agentSessionId: j['agentSessionId'] as String?,
    agentPid: j['agentPid'] as int?,
    nativeMenu: j['nativeMenu'] as bool? ?? false,
    planner: j['planner'] == null ? null : ChatModelRole.fromJson(jsonMap(j['planner'])),
    executor: j['executor'] == null ? null : ChatModelRole.fromJson(jsonMap(j['executor'])),
  );
  JsonMap toJson() => {
    'session': session,
    'agent': agent,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
    if (model != null) 'model': model,
    if (effort != null) 'effort': effort,
    if (ultracode != null) 'ultracode': ultracode,
    if (speed != null) 'speed': speed,
    if (fast != null) 'fast': fast,
    if (binding != null) 'binding': binding,
    if (agentSessionId != null) 'agentSessionId': agentSessionId,
    if (agentPid != null) 'agentPid': agentPid,
    if (nativeMenu) 'nativeMenu': true,
    if (planner != null) 'planner': planner!.toJson(),
    if (executor != null) 'executor': executor!.toJson(),
  };
}

class ChatModelResult {
  const ChatModelResult({this.sent = false, this.reason, this.pasted = false, this.command, this.current});
  final bool sent, pasted;
  final String? reason, command;
  final ChatModelSelection? current;
  bool get accepted => sent && reason == null;
  factory ChatModelResult.fromJson(JsonMap j, {String? agent}) => ChatModelResult(
    sent: j['sent'] as bool? ?? false,
    reason: j['reason'] as String?,
    pasted: j['pasted'] as bool? ?? false,
    command: j['command'] as String?,
    current: _parseCurrent(j['current'], agent),
  );

  static ChatModelSelection? _parseCurrent(Object? raw, String? agent) {
    if (agent == 'agy') return ChatModelSelection.parse(raw, agent: agent);
    final codex = ChatModelSelection.parse(raw, live: false, agent: agent);
    if (agent == 'codex' || codex?.speed != null) return codex;
    return ChatModelSelection.parse(raw, live: true, agent: agent) ?? codex;
  }

  JsonMap toJson() => {
    'sent': sent,
    if (reason != null) 'reason': reason,
    if (pasted) 'pasted': pasted,
    if (command != null) 'command': command,
    if (current != null) 'current': current!.toJson(),
  };
}

class ChatModelsParams {
  const ChatModelsParams({
    this.subscriptionId,
    required this.session,
    this.agent,
    this.transcriptPath,
    this.agentPid,
    this.agentSessionId,
    this.currentOnly = false,
  });
  final String session;
  final String? subscriptionId, agent, transcriptPath, agentSessionId;
  final int? agentPid;
  final bool currentOnly;

  /// agy's read target (§6.16).
  bool get validAgy =>
      agent == 'agy' &&
      _AgyModels.absent(subscriptionId) &&
      _AgyModels.validTarget(session, transcriptPath, agentSessionId, agentPid);

  factory ChatModelsParams.fromJson(JsonMap j) => ChatModelsParams(
    subscriptionId: j['subscriptionId'] as String?,
    session: j['session'] as String,
    agent: j['agent'] as String?,
    transcriptPath: j['transcriptPath'] as String?,
    agentPid: j['agentPid'] as int?,
    agentSessionId: j['agentSessionId'] as String?,
    currentOnly: j['currentOnly'] as bool? ?? false,
  );
  JsonMap toJson() => {
    if (subscriptionId != null) 'subscriptionId': subscriptionId,
    'session': session,
    if (agent != null) 'agent': agent,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
    if (agentPid != null) 'agentPid': agentPid,
    if (agentSessionId != null) 'agentSessionId': agentSessionId,
    if (currentOnly) 'currentOnly': true,
  };
}

const chatOrchestratorModel = 'orchestrator';

class ChatModelRole {
  const ChatModelRole({this.id, this.name, this.effort});
  final String? id, name, effort;

  bool get _validId => _AgyModels.validId(id) && id != chatOrchestratorModel;
  bool get _validChoice => _validId && _AgyModels.absent(name) && _AgyModels.validEffort(effort);
  bool get _validCurrent =>
      (_validId || _AgyModels.absent(id) && !_AgyModels.absent(name)) &&
      _AgyModels.validName(name) &&
      _AgyModels.validEffort(effort);

  factory ChatModelRole.fromJson(JsonMap j) =>
      ChatModelRole(id: j['id'] as String?, name: j['name'] as String?, effort: j['effort'] as String?);

  JsonMap toJson() => {'id': ?id, 'name': ?name, 'effort': ?effort};

  @override
  bool operator ==(Object other) =>
      other is ChatModelRole && other.id == id && other.name == name && other.effort == effort;

  @override
  int get hashCode => Object.hash(id, name, effort);
}

class ChatModelRoleOptions {
  const ChatModelRoleOptions({required this.planners, required this.executors});
  final List<ChatModelOption> planners, executors;

  bool get _valid => _AgyModels.validOptions(planners, roles: true) && _AgyModels.validOptions(executors, roles: true);

  factory ChatModelRoleOptions.fromJson(JsonMap j) => ChatModelRoleOptions(
    planners: _AgyModels.parseOptions(j['planners'], roles: true),
    executors: _AgyModels.parseOptions(j['executors'], roles: true),
  );

  JsonMap toJson() => {
    'planners': planners.map((m) => m.toJson()).toList(),
    'executors': executors.map((m) => m.toJson()).toList(),
  };
}

class ChatModelSelection {
  const ChatModelSelection(this.id, {this.name, this.effort, this.speed, this.planner, this.executor});
  final String id;
  final String? name, effort, speed;
  final ChatModelRole? planner, executor;
  static final _forbidden = RegExp(r'[\s\p{Cc}\p{Cf}\p{Cs}]', unicode: true);
  // As Go's hasControl: control and format characters, and the replacement character.
  static final _control = RegExp(r'[\p{Cc}\p{Cf}\p{Cs}\uFFFD]', unicode: true);
  static bool validToken(String s, int limit) =>
      s.isNotEmpty && utf8.encode(s).length <= limit && !_forbidden.hasMatch(s);
  static bool validId(String id) => validToken(id, 256) && id.indexOf('/') > 0 && id.indexOf('/') < id.length - 1;
  bool get validAgy =>
      _AgyModels.validName(name) &&
      (id == chatOrchestratorModel
          ? _AgyModels.absent(effort) && planner?._validCurrent == true && executor?._validCurrent == true
          : _AgyModels.validId(id) && _AgyModels.validEffort(effort) && planner == null && executor == null);

  /// Parses state.model's live selection, or an explicitly requested wire variant.
  static ChatModelSelection? parse(Object? raw, {bool? live, String? agent}) {
    if (raw is! Map) return null;
    final id = raw['id'], name = raw['name'], effort = raw['effort'];
    if (id is! String ||
        (name != null && (name is! String || utf8.encode(name).length > 64)) ||
        (effort != null && effort is! String)) {
      return null;
    }
    if (agent == 'agy') {
      try {
        final selection = ChatModelSelection(
          id,
          name: name as String?,
          effort: effort as String?,
          planner: raw['planner'] == null ? null : ChatModelRole.fromJson(jsonMap(raw['planner'])),
          executor: raw['executor'] == null ? null : ChatModelRole.fromJson(jsonMap(raw['executor'])),
        );
        return selection.validAgy ? selection : null;
      } on TypeError {
        return null;
      }
    }
    if (raw['planner'] != null || raw['executor'] != null) return null;
    if (live != false) {
      if (!validId(id) || (effort is String && !validToken(effort, 64))) return null;
    } else if (!ChatModelOption._validId(id) ||
        !ChatModelOption._efforts.contains(effort) ||
        (name is String && _control.hasMatch(name))) {
      return null;
    }
    final speed = raw['speed'];
    return ChatModelSelection(
      id,
      name: name as String?,
      effort: effort as String?,
      speed: live == false && (agent == null || agent == 'codex') && _codexSpeeds.contains(speed)
          ? speed as String
          : null,
    );
  }

  JsonMap toJson() => {
    'id': id,
    'name': ?name,
    'effort': ?effort,
    'speed': ?speed,
    if (planner != null) 'planner': planner!.toJson(),
    if (executor != null) 'executor': executor!.toJson(),
  };
}

/// A model catalog entry (§6.16). Display names still need TextSafe at the UI.
class ChatModelOption {
  const ChatModelOption({
    required this.id,
    this.name,
    required this.efforts,
    this.defaultEffort,
    this.tiers = const [],
  });
  final String id;
  final String? name, defaultEffort;
  final List<String> efforts;
  final List<String> tiers;
  static final _id = RegExp(r'^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$');
  static final _tier = RegExp(r'^[a-z_]{1,32}$');
  static const _efforts = {'none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'};
  static bool _validId(String id) => _id.stringMatch(id) == id;
  bool get valid => _validId(id) && efforts.isNotEmpty;
  factory ChatModelOption.fromJson(JsonMap j, {bool live = false, String? agent}) {
    final efforts = <String>[
      for (final value in j['efforts'] is List ? j['efforts'] as List : const [])
        if (value is String && (live ? ChatModelSelection.validToken(value, 64) : _efforts.contains(value))) value,
    ].toSet().toList();
    final rawTiers = j['tiers'];
    final tiers = !live && (agent == null || agent == 'codex') && rawTiers is List
        ? List<String>.unmodifiable(
            {
              for (final value in rawTiers)
                if (value is String && _tier.stringMatch(value) == value) value,
            }.take(8),
          )
        : const <String>[];
    return ChatModelOption(
      id: j['id'] is String ? j['id'] as String : '',
      name: j['name'] is String ? j['name'] as String : null,
      efforts: List.unmodifiable(efforts.take(live ? 32 : _efforts.length)),
      defaultEffort: efforts.contains(j['defaultEffort']) ? j['defaultEffort'] as String : null,
      tiers: tiers,
    );
  }
  JsonMap toJson() => {
    'id': id,
    if (name != null) 'name': name,
    'efforts': efforts,
    if (defaultEffort != null) 'defaultEffort': defaultEffort,
    if (tiers.isNotEmpty) 'tiers': tiers,
  };
}

class ChatModelsResult {
  const ChatModelsResult({
    this.models = const [],
    this.binding,
    this.current,
    this.reason,
    this.mode,
    this.orchestrator,
  });
  final List<ChatModelOption> models;
  final String? binding, reason, mode;
  final ChatModelSelection? current;
  final ChatModelRoleOptions? orchestrator;

  /// Validates the full live catalog for the requesting agent (§6.16).
  bool validLiveFor(String agent) {
    final current = this.current, roles = orchestrator, mode = this.mode;
    if (_AgyModels.absent(reason) && (current == null || !_AgyModels.validBinding(binding))) return false;
    if (agent == 'agy') {
      return (current == null || current.validAgy) &&
          (_AgyModels.absent(binding) || _AgyModels.validBinding(binding)) &&
          (_AgyModels.absent(mode) || ChatModelSelection.validToken(mode!, 32)) &&
          _AgyModels.validOptions(models) &&
          (roles == null || models.any((m) => m.id == chatOrchestratorModel) && roles._valid);
    }
    return roles == null &&
        _AgyModels.absent(mode) &&
        models.length <= 512 &&
        (current == null ||
            current.planner == null &&
                current.executor == null &&
                ChatModelSelection.validId(current.id) &&
                _AgyModels.validName(current.name) &&
                (_AgyModels.absent(current.effort) || ChatModelSelection.validToken(current.effort!, 64))) &&
        models.map((m) => m.id).toSet().length == models.length &&
        models.every(
          (m) =>
              ChatModelSelection.validId(m.id) &&
              _AgyModels.validName(m.name) &&
              m.efforts.length <= 32 &&
              m.efforts.toSet().length == m.efforts.length &&
              m.efforts.every((e) => ChatModelSelection.validToken(e, 64)) &&
              (_AgyModels.absent(m.defaultEffort) || m.efforts.contains(m.defaultEffort)),
        );
  }

  factory ChatModelsResult.fromJson(JsonMap j, {String? agent}) {
    final binding = j['binding'];
    // agy's catalog has its own shape (§6.16): only the request tells it.
    if (agent == 'agy') return _parseAgy(j);
    final current = ChatModelSelection.parse(j['current'], live: binding != null, agent: agent);
    final live =
        current != null && binding is String && binding.length == 64 && RegExp(r'^[0-9a-f]+$').hasMatch(binding);
    return ChatModelsResult(
      binding: live ? binding : null,
      current: current,
      reason: j['reason'] as String?,
      models: List.unmodifiable(
        [
          for (final value in j['models'] is List ? j['models'] as List : const [])
            if (value is Map) ChatModelOption.fromJson(jsonMap(value), live: live, agent: agent),
        ].where((model) => live ? ChatModelSelection.validId(model.id) : model.valid).take(live ? 512 : 64),
      ),
    );
  }

  static ChatModelsResult _parseAgy(JsonMap j) {
    const invalid = ChatModelsResult(reason: 'unknown');
    try {
      final current = ChatModelSelection.parse(j['current'], agent: 'agy');
      if (current == null && j['current'] != null) return invalid;
      final result = ChatModelsResult(
        models: _AgyModels.parseOptions(j['models']),
        current: current,
        binding: j['binding'] as String?,
        reason: j['reason'] as String?,
        mode: j['mode'] as String?,
        orchestrator: j['orchestrator'] == null ? null : ChatModelRoleOptions.fromJson(jsonMap(j['orchestrator'])),
      );
      return result.validLiveFor('agy') ? result : invalid;
    } on TypeError {
      return invalid;
    } on FormatException {
      return invalid;
    }
  }

  JsonMap toJson() => {
    'models': models.map((m) => m.toJson()).toList(),
    if (binding != null) 'binding': binding,
    if (current != null) 'current': current!.toJson(),
    if (reason != null) 'reason': reason,
    if (mode != null) 'mode': mode,
    if (orchestrator != null) 'orchestrator': orchestrator!.toJson(),
  };
}

abstract final class _AgyModels {
  static final _id = RegExp(r'^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$');
  static final _binding = RegExp(r'^[0-9a-f]{64}$');
  static const _efforts = {'low', 'medium', 'high', 'xhigh', 'max'};

  static bool absent(String? s) => s == null || s.isEmpty;
  static bool validId(String? s) => s != null && s.isNotEmpty && _id.stringMatch(s) == s;
  static bool validBinding(String? s) => s != null && s.isNotEmpty && _binding.stringMatch(s) == s;
  static bool validEffort(String? s) => absent(s) || _efforts.contains(s);
  static bool validName(String? s) =>
      s == null || (utf8.encode(s).length <= 64 && !ChatModelSelection._control.hasMatch(s));

  static bool validTarget(String session, String? path, String? sessionId, int? pid) {
    if (session.isEmpty ||
        session.runes.length > 256 ||
        session.contains(RegExp(r'[.:]')) ||
        ChatModelSelection._control.hasMatch(session) ||
        !absent(sessionId)) {
      return false;
    }
    if (path == null || path.isEmpty) return pid != null && pid > 0;
    return (pid == null || pid == 0) &&
        path.startsWith('/') &&
        utf8.encode(path).length <= 16384 &&
        !path.contains(RegExp(r'[\x00\p{Cs}]', unicode: true)) &&
        (path == '/' || path.substring(1).split('/').every((part) => part.isNotEmpty && part != '.' && part != '..'));
  }

  static bool validOptions(List<ChatModelOption> options, {bool roles = false}) =>
      options.length <= (roles ? 16 : 512) &&
      options.map((m) => m.id).toSet().length == options.length &&
      options.every(
        (m) =>
            validId(m.id) &&
            validName(m.name) &&
            absent(m.defaultEffort) &&
            (m.id != chatOrchestratorModel || !roles && m.efforts.isEmpty) &&
            m.efforts.toSet().length == m.efforts.length &&
            m.efforts.every(_efforts.contains),
      );

  static List<ChatModelOption> parseOptions(Object? raw, {bool roles = false}) {
    if (raw is! List || raw.length > (roles ? 16 : 512)) throw const FormatException('Invalid live model list');
    return List.unmodifiable(
      raw.map((item) {
        final j = jsonMap(item);
        return ChatModelOption(
          id: j['id'] as String,
          name: j['name'] as String?,
          efforts: List<String>.unmodifiable(j['efforts'] as List),
          defaultEffort: j['defaultEffort'] as String?,
        );
      }),
    );
  }
}

class ChatInterruptParams {
  const ChatInterruptParams({required this.session, required this.agent, this.agentSessionId});
  final String session;
  final String agent;
  final String? agentSessionId;
  factory ChatInterruptParams.fromJson(JsonMap j) => ChatInterruptParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    agentSessionId: j['agentSessionId'] as String?,
  );
  JsonMap toJson() => {
    'session': session,
    'agent': agent,
    if (agentSessionId != null) 'agentSessionId': agentSessionId,
  };
}

class ChatActionResult {
  const ChatActionResult({this.sent = false, this.reason});
  final bool sent;
  final String? reason;

  /// Unknown or contradictory reasons fail closed; retain the wire fields.
  bool get accepted => sent && reason == null;
  factory ChatActionResult.fromJson(JsonMap j) =>
      ChatActionResult(sent: j['sent'] as bool? ?? false, reason: j['reason'] as String?);
  JsonMap toJson() => {'sent': sent, if (reason != null) 'reason': reason};
}

/// Targets the TUI's send queue (protocol §6.34).
class ChatQueueParams {
  const ChatQueueParams({required this.session, required this.agent, this.transcriptPath});
  final String session;
  final String agent;
  final String? transcriptPath;

  factory ChatQueueParams.fromJson(JsonMap j) => ChatQueueParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    transcriptPath: j['transcriptPath'] as String?,
  );
  JsonMap toJson() => {
    'session': session,
    'agent': agent,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
  };
}

typedef ChatSendNowParams = ChatQueueParams;
typedef ChatWithdrawParams = ChatQueueParams;

class ChatWithdrawResult {
  const ChatWithdrawResult({this.withdrawn = const [], this.left = false, this.reason});
  final List<String> withdrawn;

  /// Text remains in the TUI input (protocol §6.34).
  final bool left;
  final String? reason;

  factory ChatWithdrawResult.fromJson(JsonMap j) => ChatWithdrawResult(
    withdrawn: List.unmodifiable(j['withdrawn'] as List? ?? const []),
    left: j['left'] == true,
    reason: j['reason'] as String?,
  );
  JsonMap toJson() => {'withdrawn': withdrawn, if (left) 'left': true, if (reason != null) 'reason': reason};
}

class ChatKeysParams {
  const ChatKeysParams({required this.session, required this.agent, required this.token, required this.keys});
  final String session;
  final String agent;
  final String token;
  final List<String> keys;
  factory ChatKeysParams.fromJson(JsonMap j) => ChatKeysParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    token: j['token'] as String,
    keys: List<String>.from(j['keys'] as List? ?? const []),
  );
  JsonMap toJson() => {'session': session, 'agent': agent, 'token': token, 'keys': keys};
}

class ChatFillParams {
  const ChatFillParams({required this.session, required this.agent, required this.token, required this.text});
  final String session;
  final String agent;
  final String token;
  final String text;
  factory ChatFillParams.fromJson(JsonMap j) => ChatFillParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    token: j['token'] as String,
    text: j['text'] as String,
  );
  JsonMap toJson() => {'session': session, 'agent': agent, 'token': token, 'text': text};
}

class ChatScreen {
  const ChatScreen({required this.token, this.lines = const [], this.cut = 0, this.form});
  final String token;
  final List<List<ChatSpan>> lines;
  final int cut;
  final ChatForm? form;
  factory ChatScreen.fromJson(JsonMap j) => ChatScreen(
    token: j['token'] as String,
    lines: (j['lines'] as List? ?? const []).map((line) => jsonList(line, ChatSpan.fromJson)).toList(),
    cut: j['cut'] as int? ?? 0,
    form: j['form'] == null ? null : ChatForm.fromJson(jsonMap(j['form'])),
  );
  JsonMap toJson() => {
    'token': token,
    'lines': lines.map((line) => line.map((span) => span.toJson()).toList()).toList(),
    if (cut != 0) 'cut': cut,
    if (form != null) 'form': form?.toJson(),
  };
}

class ChatSpan {
  const ChatSpan({
    required this.text,
    this.fg,
    this.bg,
    this.bold = false,
    this.dim = false,
    this.italic = false,
    this.underline = false,
    this.reverse = false,
  });
  final String text;
  final ChatColor? fg;
  final ChatColor? bg;
  final bool bold;
  final bool dim;
  final bool italic;
  final bool underline;
  final bool reverse;
  factory ChatSpan.fromJson(JsonMap j) => ChatSpan(
    text: j['text'] as String,
    fg: j['fg'] == null ? null : ChatColor.fromJson(j['fg']!),
    bg: j['bg'] == null ? null : ChatColor.fromJson(j['bg']!),
    bold: j['bold'] as bool? ?? false,
    dim: j['dim'] as bool? ?? false,
    italic: j['italic'] as bool? ?? false,
    underline: j['underline'] as bool? ?? false,
    reverse: j['reverse'] as bool? ?? false,
  );
  JsonMap toJson() => {
    'text': text,
    if (fg != null) 'fg': fg?.toJson(),
    if (bg != null) 'bg': bg?.toJson(),
    if (bold) 'bold': bold,
    if (dim) 'dim': dim,
    if (italic) 'italic': italic,
    if (underline) 'underline': underline,
    if (reverse) 'reverse': reverse,
  };
}

class ChatForm {
  const ChatForm({
    this.question,
    this.options = const [],
    this.multi = false,
    this.input,
    this.next = const [],
    this.cancel = const [],
  });
  final String? question;
  final List<ChatFormOption> options;
  final bool multi;
  final ChatFormInput? input;
  final List<String> next;
  final List<String> cancel;
  factory ChatForm.fromJson(JsonMap j) => ChatForm(
    question: j['question'] as String?,
    options: jsonList(j['options'], ChatFormOption.fromJson),
    multi: j['multi'] as bool? ?? false,
    // A malformed input costs only the input, not the box's form.
    input: j['input'] is Map ? ChatFormInput.fromJson(jsonMap(j['input'])) : null,
    next: List<String>.from(j['next'] as List? ?? const []),
    cancel: List<String>.from(j['cancel'] as List? ?? const []),
  );
  JsonMap toJson() => {
    if (question != null) 'question': question,
    'options': options.map((option) => option.toJson()).toList(),
    if (multi) 'multi': multi,
    if (input != null) 'input': input?.toJson(),
    if (next.isNotEmpty) 'next': next,
    if (cancel.isNotEmpty) 'cancel': cancel,
  };
}

class ChatFormInput {
  const ChatFormInput({required this.kind, required this.submit, this.text, this.checked});
  final String kind;
  final bool submit;

  /// The input's existing draft. Untrusted text.
  final String? text;

  /// Multiple choice only: whether the input's item is ticked.
  final bool? checked;
  // Lenient: a malformed input must not cost the whole box its form; an
  // empty kind is one the app does not know.
  factory ChatFormInput.fromJson(JsonMap j) => ChatFormInput(
    kind: j['kind'] is String ? j['kind'] as String : '',
    submit: j['submit'] is bool ? j['submit'] as bool : true,
    text: j['text'] is String ? j['text'] as String : null,
    checked: j['checked'] is bool ? j['checked'] as bool : null,
  );
  JsonMap toJson() => {
    'kind': kind,
    'submit': submit,
    if (text != null) 'text': text,
    if (checked != null) 'checked': checked,
  };
}

class ChatFormOption {
  const ChatFormOption({required this.label, this.detail, this.current = false, this.checked, required this.keys});
  final String label;
  final String? detail;
  final bool current;
  final bool? checked;
  final List<String> keys;
  factory ChatFormOption.fromJson(JsonMap j) => ChatFormOption(
    label: j['label'] as String,
    detail: j['detail'] as String?,
    current: j['current'] as bool? ?? false,
    checked: j['checked'] as bool?,
    keys: List<String>.from(j['keys'] as List? ?? const []),
  );
  JsonMap toJson() => {
    'label': label,
    if (detail != null) 'detail': detail,
    if (current) 'current': current,
    if (checked != null) 'checked': checked,
    'keys': keys,
  };
}

/// An SGR palette index (0–255) or a true-color #rrggbb value.
class ChatColor {
  const ChatColor.index(int value) : index = value, rgb = null;
  const ChatColor.rgb(String value) : rgb = value, index = null;
  final int? index;
  final String? rgb;
  factory ChatColor.fromJson(Object value) => value is int ? ChatColor.index(value) : ChatColor.rgb(value as String);
  Object toJson() => index ?? rgb!;
}
