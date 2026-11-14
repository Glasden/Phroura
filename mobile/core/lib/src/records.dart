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
  });
  final String agent, id, cwd, title;
  final DateTime? startedAt, updatedAt;
  final String? root, transcriptPath;
  factory SessionRecord.fromJson(JsonMap j) => SessionRecord(
    agent: j['agent'] as String? ?? '',
    id: j['id'] as String? ?? '',
    cwd: j['cwd'] as String? ?? '',
    title: j['title'] as String? ?? '',
    startedAt: jsonTime(j['startedAt']),
    updatedAt: jsonTime(j['updatedAt']),
    root: j['root'] as String?,
    transcriptPath: j['transcriptPath'] as String?,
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
