import 'models.dart';

/// File completion under the agent's working directory (§6.40).
class ChatFilesParams {
  const ChatFilesParams({required this.session, required this.agent, required this.query, this.limit});
  final String session, agent;

  /// The query without a leading @.
  final String query;

  /// Null uses the server default.
  final int? limit;

  factory ChatFilesParams.fromJson(JsonMap j) => ChatFilesParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    query: j['query'] as String,
    limit: j['limit'] as int?,
  );
  JsonMap toJson() => {'session': session, 'agent': agent, 'query': query, if (limit != null) 'limit': limit};
}

class ChatFileCandidate {
  const ChatFileCandidate({required this.path, this.dir = false, this.match = const []});

  /// Untrusted path relative to [ChatFilesResult.root], with / separators and a
  /// trailing / for a directory.
  final String path;
  final bool dir;

  /// Zero-based Unicode code point positions in [path].
  final List<int> match;

  /// Half-open UTF-16 ranges in the original [path], usable with substring.
  List<({int start, int end})> get matchUtf16 => _matchUtf16(path, match);

  factory ChatFileCandidate.fromJson(JsonMap j) => ChatFileCandidate(
    path: j['path'] as String,
    dir: j['dir'] as bool? ?? false,
    match: List<int>.from(j['match'] as List? ?? const []),
  );
  JsonMap toJson() => {'path': path, if (dir) 'dir': dir, if (match.isNotEmpty) 'match': match};
}

class ChatFilesResult {
  const ChatFilesResult({this.root, this.files = const [], this.complete = false, this.reason});
  final String? root, reason;
  final List<ChatFileCandidate> files;

  /// Whether the server finished listing the root within its scan limits.
  final bool complete;
  bool get accepted => reason == null && root != null;

  factory ChatFilesResult.fromJson(JsonMap j) => ChatFilesResult(
    root: j['root'] as String?,
    reason: j['reason'] as String?,
    files: jsonList(j['files'], ChatFileCandidate.fromJson),
    complete: j['complete'] as bool? ?? false,
  );
  JsonMap toJson() => reason != null
      ? {'reason': reason}
      : {'root': root, 'files': files.map((f) => f.toJson()).toList(), 'complete': complete};
}

/// History and PATH command completion (§6.41).
class ShellCompleteParams {
  const ShellCompleteParams({required this.session, required this.agent, required this.text, this.limit});
  final String session, agent, text;

  /// Null uses the server default. The limit applies to each list separately.
  final int? limit;

  factory ShellCompleteParams.fromJson(JsonMap j) => ShellCompleteParams(
    session: j['session'] as String,
    agent: j['agent'] as String,
    text: j['text'] as String,
    limit: j['limit'] as int?,
  );
  JsonMap toJson() => {'session': session, 'agent': agent, 'text': text, if (limit != null) 'limit': limit};
}

class ShellHistoryItem {
  const ShellHistoryItem({required this.command, this.match = const []});

  /// Untrusted command history text.
  final String command;

  /// Zero-based Unicode code point positions in [command].
  final List<int> match;

  /// Half-open UTF-16 ranges in the original [command], usable with substring.
  List<({int start, int end})> get matchUtf16 => _matchUtf16(command, match);

  factory ShellHistoryItem.fromJson(JsonMap j) =>
      ShellHistoryItem(command: j['command'] as String, match: List<int>.from(j['match'] as List? ?? const []));
  JsonMap toJson() => {'command': command, if (match.isNotEmpty) 'match': match};
}

class ShellCompleteResult {
  const ShellCompleteResult({this.cwd, this.env, this.history = const [], this.commands = const [], this.reason});
  final String? cwd, env, reason;
  final List<ShellHistoryItem> history;
  final List<String> commands;
  bool get accepted => reason == null && cwd != null;

  factory ShellCompleteResult.fromJson(JsonMap j) => ShellCompleteResult(
    cwd: j['cwd'] as String?,
    env: j['env'] as String?,
    reason: j['reason'] as String?,
    history: jsonList(j['history'], ShellHistoryItem.fromJson),
    commands: List<String>.from(j['commands'] as List? ?? const []),
  );
  JsonMap toJson() => reason != null
      ? {'reason': reason}
      : {'cwd': cwd, 'env': env, 'history': history.map((h) => h.toJson()).toList(), 'commands': commands};
}

List<({int start, int end})> _matchUtf16(String text, List<int> match) {
  if (match.isEmpty) return const [];
  final positions = match.toSet();
  final ranges = <({int start, int end})>[];
  var codePoint = 0, start = 0;
  for (final rune in text.runes) {
    final end = start + (rune > 0xFFFF ? 2 : 1);
    if (positions.contains(codePoint)) ranges.add((start: start, end: end));
    start = end;
    codePoint++;
  }
  return ranges;
}
