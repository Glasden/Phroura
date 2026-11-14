typedef JsonMap = Map<String, Object?>;
JsonMap jsonMap(Object? value) => Map<String, Object?>.from(value as Map);
JsonMap? optionalMap(Object? value) => value is Map ? jsonMap(value) : null;
DateTime? jsonTime(Object? value) =>
    value is String ? DateTime.tryParse(value) : null;
List<T> jsonList<T>(Object? value, T Function(JsonMap) parse) => value is List
    ? value.map((e) => parse(jsonMap(e))).toList(growable: false)
    : <T>[];

class TmuxSnapshot {
  const TmuxSnapshot({this.socket, this.sessions = const []});
  final String? socket;
  final List<TmuxSession> sessions;
  factory TmuxSnapshot.fromJson(JsonMap j) => TmuxSnapshot(
    socket: j['socket'] as String?,
    sessions: jsonList(j['sessions'], TmuxSession.fromJson),
  );
  JsonMap toJson() => {
    if (socket != null) 'socket': socket,
    'sessions': sessions.map((e) => e.toJson()).toList(),
  };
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
  });
  final String name;
  final String id;
  final String path;
  final DateTime? created;
  final int attached;
  final List<TmuxWindow> windows;
  final JsonMap? spawn;
  factory TmuxSession.fromJson(JsonMap j) => TmuxSession(
    name: j['name'] as String? ?? '',
    id: j['id'] as String? ?? '',
    path: j['path'] as String? ?? '',
    created: jsonTime(j['created']),
    attached: j['attached'] as int? ?? 0,
    windows: jsonList(j['windows'], TmuxWindow.fromJson),
    spawn: optionalMap(j['spawn']),
  );
  JsonMap toJson() => {
    'name': name,
    'id': id,
    'path': path,
    if (created != null) 'created': created?.toUtc().toIso8601String(),
    'attached': attached,
    'windows': windows.map((e) => e.toJson()).toList(),
    if (spawn != null) 'spawn': spawn,
  };
}

class TmuxWindow {
  const TmuxWindow({
    this.id = '',
    this.name = '',
    this.active = false,
    this.panes = const [],
  });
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
  JsonMap toJson() => {
    'id': id,
    'name': name,
    'active': active,
    'panes': panes.map((e) => e.toJson()).toList(),
  };
}

class TmuxPane {
  const TmuxPane({
    this.id = '',
    this.pid = 0,
    this.cwd = '',
    this.command = '',
    this.agent,
    this.active = false,
  });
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
  });
  final String kind;
  final int pid;

  /// What the agent itself recorded (protocol §6.5): idle, running, waiting.
  final String? state;

  /// With state waiting: permission, question or dialog (ADR-0050).
  final String? waiting;
  final String? sessionId;
  final String? transcriptPath;
  factory PaneAgent.fromJson(JsonMap j) => PaneAgent(
    kind: j['kind'] as String? ?? '',
    pid: j['pid'] as int? ?? 0,
    state: j['state'] as String?,
    waiting: j['waiting'] as String?,
    sessionId: j['sessionId'] as String?,
    transcriptPath: j['transcriptPath'] as String?,
  );
  JsonMap toJson() => {
    'kind': kind,
    'pid': pid,
    if (state != null) 'state': state,
    if (waiting != null) 'waiting': waiting,
    if (sessionId != null) 'sessionId': sessionId,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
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
  };
}

class ChatUpdate {
  const ChatUpdate({
    this.subscriptionId = '',
    this.reset = false,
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
    this.raw = const {},
  });
  final String subscriptionId;
  final bool reset;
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

  /// Complete original object, including fields unknown to this client.
  final JsonMap raw;
  factory ChatUpdate.fromJson(JsonMap j) => ChatUpdate(
    subscriptionId: j['subscriptionId'] as String? ?? '',
    reset: j['reset'] as bool? ?? false,
    file: j['file'] as String?,
    start: j['start'] as int? ?? 0,
    end: j['end'] as int? ?? 0,
    rows: jsonList(j['rows'], ChatRow.fromJson),
    ended: j['ended'] as bool? ?? false,
    agents: optionalMap(j['agents']),
    delegations: optionalMap(j['delegations']),
    model: optionalMap(j['model']),
    context: optionalMap(j['context']),
    meta: optionalMap(j['meta']),
    raw: Map.unmodifiable(j),
  );
  JsonMap toJson() => {
    ...raw,
    'subscriptionId': subscriptionId,
    'reset': reset,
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
  };
}

class ChatHistoryPage {
  const ChatHistoryPage({this.start = 0, this.rows = const []});
  final int start;
  final List<ChatRow> rows;
  factory ChatHistoryPage.fromJson(JsonMap j) => ChatHistoryPage(
    start: j['start'] as int? ?? 0,
    rows: jsonList(j['rows'], ChatRow.fromJson),
  );
  JsonMap toJson() => {
    'start': start,
    'rows': rows.map((e) => e.toJson()).toList(),
  };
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
List<AgentEvent> diffAgentStates(
  TmuxSnapshot? previous,
  TmuxSnapshot next, {
  bool whileOffline = false,
  DateTime? at,
}) {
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
        if (a == null || b == null || a.pid != b.pid || a.kind != b.kind)
          continue;
        AgentEventKind? kind;
        if (a.state == 'waiting' && b.state != 'waiting')
          kind = AgentEventKind.needsYou;
        if (a.state == 'idle' && b.state == 'running')
          kind = AgentEventKind.turnEnded;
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
  bool ended = false;
  void apply(ChatUpdate update) {
    if (update.reset) {
      rows.clear();
      meta = null;
      model = null;
      context = null;
      agents = null;
      delegations = null;
    }
    for (final row in update.rows) {
      final i = rows.indexWhere(
        (r) => r.offset == row.offset && r.index == row.index,
      );
      if (i < 0) {
        rows.add(row);
      } else {
        rows[i] = row;
      }
      if (row.notice == 'compacted') context = null;
    }
    if (update.meta != null) meta = update.meta;
    if (update.model != null) {
      final incoming = update.model!;
      final merged = <String, Object?>{...?model};
      if (incoming['id'] != null &&
          merged['id'] != null &&
          incoming['id'] != merged['id']) {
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
    ended = update.ended;
  }
}
