import 'dart:typed_data';

import 'models.dart';

// sessions.list (protocol §6.7) and chat.image (§6.17).

class SessionsListParams {
  const SessionsListParams({this.agents, this.since, this.limit, this.roots});
  final List<String>? agents;
  final DateTime? since;
  final int? limit;

  /// Each agent's config directories; the server's defaults when null.
  final Map<String, List<String>>? roots;
  JsonMap toJson() => {
    if (agents != null) 'agents': agents,
    if (since != null) 'since': since!.toUtc().toIso8601String(),
    if (limit != null) 'limit': limit,
    if (roots != null) 'roots': roots,
  };
}

/// One resumable agent conversation. Text is untrusted.
class SessionRecord {
  const SessionRecord({
    this.agent = '',
    this.id = '',
    this.cwd = '',
    this.title = '',
    this.startedAt,
    this.updatedAt,
    this.root,
    this.transcriptPath,
    this.role,
  });
  final String agent, id, cwd, title;
  final DateTime? startedAt, updatedAt;
  final String? root, transcriptPath, role;
  factory SessionRecord.fromJson(JsonMap j) => SessionRecord(
    agent: j['agent'] as String? ?? '',
    id: j['id'] as String? ?? '',
    cwd: j['cwd'] as String? ?? '',
    title: j['title'] as String? ?? '',
    startedAt: jsonTime(j['startedAt']),
    updatedAt: jsonTime(j['updatedAt']),
    root: j['root'] as String?,
    transcriptPath: j['transcriptPath'] as String?,
    role: j['role'] == 'coordinator' ? 'coordinator' : null,
  );
  JsonMap toJson() => {
    'agent': agent,
    'id': id,
    'cwd': cwd,
    'title': title,
    if (startedAt != null) 'startedAt': startedAt!.toUtc().toIso8601String(),
    if (updatedAt != null) 'updatedAt': updatedAt!.toUtc().toIso8601String(),
    if (root != null) 'root': root,
    if (transcriptPath != null) 'transcriptPath': transcriptPath,
    if (role != null) 'role': role,
  };
}

enum SearchScope { conversation, all }

/// One matching transcript row (§6.28). The snippet is untrusted text.
class ChatSearchHit {
  const ChatSearchHit({
    required this.offset,
    required this.index,
    required this.kind,
    this.at,
    this.tool,
    this.before = '',
    this.match = '',
    this.after = '',
  });
  final int offset, index;
  final DateTime? at;
  final String kind;
  final String? tool;
  final String before, match, after;

  factory ChatSearchHit.fromJson(JsonMap j) => ChatSearchHit(
    offset: j['offset'] as int,
    index: j['index'] as int,
    at: jsonTime(j['at']),
    kind: j['kind'] as String,
    tool: j['tool'] as String?,
    before: j['before'] as String? ?? '',
    match: j['match'] as String? ?? '',
    after: j['after'] as String? ?? '',
  );
  JsonMap toJson() => {
    'offset': offset,
    'index': index,
    if (at != null) 'at': at!.toUtc().toIso8601String(),
    'kind': kind,
    if (tool != null) 'tool': tool,
    'before': before,
    'match': match,
    'after': after,
  };
}

class ChatSearchResult {
  const ChatSearchResult({this.hits = const [], this.start = 0, this.end = 0});
  final List<ChatSearchHit> hits;
  final int start, end;

  factory ChatSearchResult.fromJson(JsonMap j) => ChatSearchResult(
    hits: jsonList(j['hits'], ChatSearchHit.fromJson),
    start: j['start'] as int,
    end: j['end'] as int,
  );
  JsonMap toJson() => {'hits': hits.map((h) => h.toJson()).toList(), 'start': start, 'end': end};
}

class SessionsSearchParams {
  const SessionsSearchParams({
    required this.text,
    this.scope = SearchScope.conversation,
    this.agents,
    this.roots,
    this.since,
    this.before,
    this.limit,
    this.cursor,
  });
  final String text;
  final SearchScope scope;
  final List<String>? agents;
  final Map<String, List<String>>? roots;
  final DateTime? since, before;
  final int? limit;
  final String? cursor;

  factory SessionsSearchParams.fromJson(JsonMap j) => SessionsSearchParams(
    text: j['text'] as String,
    scope: SearchScope.values.byName(j['scope'] as String? ?? SearchScope.conversation.name),
    agents: (j['agents'] as List?)?.cast<String>(),
    roots: optionalMap(j['roots'])?.map((k, v) => MapEntry(k, (v as List).cast<String>())),
    since: jsonTime(j['since']),
    before: jsonTime(j['before']),
    limit: j['limit'] as int?,
    cursor: j['cursor'] as String?,
  );
  JsonMap toJson() => {
    'text': text.trim(),
    'scope': scope.name,
    if (agents != null) 'agents': agents,
    if (roots != null) 'roots': roots,
    if (since != null) 'since': since!.toUtc().toIso8601String(),
    if (before != null) 'before': before!.toUtc().toIso8601String(),
    if (limit != null) 'limit': limit,
    if (cursor != null) 'cursor': cursor,
  };
}

class SearchConversation {
  const SearchConversation({required this.record, this.hits = const [], this.more = false});
  final SessionRecord record;
  final List<ChatSearchHit> hits;
  final bool more;

  factory SearchConversation.fromJson(JsonMap j) => SearchConversation(
    record: SessionRecord.fromJson(j),
    hits: jsonList(j['hits'], ChatSearchHit.fromJson),
    more: j['more'] as bool? ?? false,
  );
  JsonMap toJson() => {...record.toJson(), 'hits': hits.map((h) => h.toJson()).toList(), 'more': more};
}

class SessionsSearchResult {
  const SessionsSearchResult({this.conversations = const [], this.next, this.reached});
  final List<SearchConversation> conversations;
  final String? next;

  /// With [next]: the modification time of the last record the page searched;
  /// everything newer in the span is searched. Older helpers leave it out.
  final DateTime? reached;

  factory SessionsSearchResult.fromJson(JsonMap j) => SessionsSearchResult(
    conversations: jsonList(j['conversations'], SearchConversation.fromJson),
    next: j['next'] as String?,
    reached: jsonTime(j['reached']),
  );
  JsonMap toJson() => {
    'conversations': conversations.map((c) => c.toJson()).toList(),
    if (next != null) 'next': next,
    if (reached != null) 'reached': reached!.toUtc().toIso8601String(),
  };
}

/// Which picture: a tool result's when [toolId] is set, else the user row's
/// at [offset].
class ChatImageParams {
  const ChatImageParams({required this.subscriptionId, required this.offset, this.toolId, this.image = 0});
  final String subscriptionId;
  final int offset;
  final String? toolId;
  final int image;
  JsonMap toJson({int from = 0}) => {
    'subscriptionId': subscriptionId,
    'offset': offset,
    if (toolId != null && toolId!.isNotEmpty) 'toolId': toolId,
    'image': image,
    if (from > 0) 'from': from,
  };
}

/// A whole picture, its chunks put together. Untrusted bytes.
class ChatImage {
  const ChatImage({required this.mediaType, required this.bytes});
  final String mediaType;
  final Uint8List bytes;
}
