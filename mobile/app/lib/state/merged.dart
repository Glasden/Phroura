import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:phroura_core/phroura_core.dart' show LinkFailure;

import 'chat.dart';
import 'models.dart' show AgentKind;
import 'prompt.dart';
import 'sessions.dart';

/// One server's sessions as the interface lists them (DESIGN-mobile §16):
/// ids with the server's in front, the server named on the rows when there
/// are several. Asks go to [inner] with tmux's ids again; another server's
/// id finds nothing here.
class ServerSessions extends ChangeNotifier implements SessionsSource {
  ServerSessions(this.server, this.inner, {required this.name}) {
    inner.addListener(_changed);
    name.addListener(_changed);
  }

  final String server;
  final SessionsSource inner;

  /// What the rows call the server; null with one server.
  final ValueListenable<String?> name;

  List<SessionView>? _sessions;
  List<ActivityEvent>? _activity;
  List<ProjectView>? _projects;
  List<HistoryEntry>? _history;

  void _changed() {
    _sessions = _activity = null;
    _projects = null;
    _history = null;
    notifyListeners();
  }

  /// tmux's id of one of this server's sessions; empty, which no session
  /// has, for another server's.
  String _tmux(String id) {
    final parts = sessionKeyParts(id);
    return parts.server == server || parts.server.isEmpty ? parts.id : '';
  }

  @override
  List<SessionView> get sessions =>
      _sessions ??= List.unmodifiable([for (final s in inner.sessions) s.onServer(server, name.value)]);
  @override
  List<ActivityEvent> get activity =>
      _activity ??= List.unmodifiable([for (final e in inner.activity) e.onServer(server)]);
  @override
  List<ProjectView> get projects =>
      _projects ??= List.unmodifiable([for (final p in inner.projects) p.onServer(server)]);
  @override
  List<HistoryEntry> get history => _history ??= List.unmodifiable([for (final h in inner.history) h.onServer(server)]);
  @override
  Future<ContentPage> searchContent(String text, {DateTime? since, DateTime? before, String? cursor}) async =>
      (await inner.searchContent(text, since: since, before: before, cursor: cursor)).onServer(server);
  @override
  void markSeen(String sessionId) {
    final id = _tmux(sessionId);
    if (id.isNotEmpty) inner.markSeen(id);
  }

  @override
  List<ProjectCandidate> get candidates => inner.candidates;
  @override
  void addProject(String path, {String? name}) => inner.addProject(path, name: name);
  @override
  void renameProject(String path, String name) => inner.renameProject(path, name);
  @override
  void pinProject(String path, bool pinned) => inner.pinProject(path, pinned);
  @override
  void removeProject(String path) => inner.removeProject(path);
  @override
  Launching get launching => inner.launching;
  @override
  List<Launcher> get launchers => inner.launchers;
  @override
  Future<Started> start(AgentKind agent, String cwd, {String? resume, bool coordinator = false}) async =>
      (await inner.start(agent, cwd, resume: resume, coordinator: coordinator)).onServer(server);
  @override
  Future<Closed> close(String sessionId) async {
    final id = _tmux(sessionId);
    return id.isEmpty ? Closed.gone : inner.close(id);
  }

  @override
  void dispose() {
    inner.removeListener(_changed);
    name.removeListener(_changed);
    super.dispose();
  }
}

/// All the servers' sessions in one list (DESIGN-mobile §16.2). What belongs
/// to one server (projects, starting a session) is that server's to answer:
/// asked here with several servers, it is refused.
class MergedSessions extends ChangeNotifier implements SessionsSource {
  List<ServerSessions> _parts = const [];
  List<SessionView>? _sessions;
  List<ActivityEvent>? _activity;
  List<ProjectView>? _projects;
  List<HistoryEntry>? _history;

  /// The servers, in their order; what shows changes with them.
  List<ServerSessions> get parts => _parts;
  set parts(List<ServerSessions> next) {
    if (listEquals(next, _parts)) return;
    for (final p in _parts) {
      p.removeListener(_changed);
    }
    _parts = List.unmodifiable(next);
    for (final p in _parts) {
      p.addListener(_changed);
    }
    _changed();
  }

  void _changed() {
    _sessions = _activity = null;
    _projects = null;
    _history = null;
    notifyListeners();
  }

  /// An id without its server is the only server's; with several, no one's.
  ServerSessions? _of(String sessionId) {
    final server = sessionKeyParts(sessionId).server;
    if (server.isEmpty) return _parts.length == 1 ? _parts.single : null;
    return _parts.where((p) => p.server == server).firstOrNull;
  }

  /// The only server's, for what belongs to one.
  ServerSessions get _only {
    if (_parts.length != 1) throw StateError('ask the server its sessions are on');
    return _parts.single;
  }

  @override
  List<SessionView> get sessions => _sessions ??= List.unmodifiable([for (final p in _parts) ...p.sessions]);
  @override
  List<ActivityEvent> get activity => _activity ??= List.unmodifiable(
    [for (final p in _parts) ...p.activity]..sort((a, b) {
      var c = b.at.compareTo(a.at);
      if (c == 0) c = a.sessionId.compareTo(b.sessionId);
      return c == 0 ? a.kind.index.compareTo(b.kind.index) : c;
    }),
  );
  @override
  List<ProjectView> get projects => _projects ??= List.unmodifiable([for (final p in _parts) ...p.projects]);
  @override
  List<HistoryEntry> get history =>
      _history ??= List.unmodifiable(mergeSorted([for (final p in _parts) p.history], (a, b) => b.at.compareTo(a.at)));

  /// Asks every server at once (§16.3). [cursor] is each server's own,
  /// together; a server whose span is searched is not asked again. The
  /// conversations come newest first; [ContentPage.reached] is the latest
  /// of the servers still searching (what is older is not searched on all
  /// of them yet). Throws as the server answers when no server could be
  /// searched.
  @override
  Future<ContentPage> searchContent(String text, {DateTime? since, DateTime? before, String? cursor}) async {
    final parts = _parts;
    if (parts.length == 1 && (cursor == null || !cursor.startsWith('{'))) {
      return parts.single.searchContent(text, since: since, before: before, cursor: cursor);
    }
    final Map<String, Object?> cursors = cursor == null
        ? {for (final p in parts) p.server: null}
        : Map.of(jsonDecode(cursor) as Map<String, Object?>);
    final asked = parts.where((p) => cursors.containsKey(p.server)).toList();
    final results = await Future.wait(
      asked.map((p) async {
        try {
          final page = await p.searchContent(text, since: since, before: before, cursor: cursors[p.server] as String?);
          return (part: p, page: page, error: null as Object?);
        } catch (e) {
          return (part: p, page: null as ContentPage?, error: e);
        }
      }),
    );
    if (results.isNotEmpty && results.every((r) => r.page == null)) throw results.first.error!;
    final next = <String, Object?>{};
    final conversations = <ContentConversation>[];
    final skipped = <({String name, bool offline})>[];
    DateTime? reached;
    var reachedKnown = true;
    for (final r in results) {
      final page = r.page;
      if (page == null) {
        skipped.add((name: r.part.name.value ?? '', offline: r.error is LinkFailure));
        continue;
      }
      conversations.addAll(page.conversations);
      if (page.next == null) continue;
      next[r.part.server] = page.next;
      if (page.reached == null) {
        reachedKnown = false;
      } else if (reached == null || page.reached!.isAfter(reached)) {
        reached = page.reached;
      }
    }
    conversations.sort((a, b) => b.entry.at.compareTo(a.entry.at));
    return ContentPage(
      conversations: conversations,
      next: next.isEmpty ? null : jsonEncode(next),
      reached: next.isEmpty || !reachedKnown ? null : reached,
      skipped: skipped,
    );
  }

  @override
  void markSeen(String sessionId) => _of(sessionId)?.markSeen(sessionId);
  @override
  Future<Closed> close(String sessionId) async => await _of(sessionId)?.close(sessionId) ?? Closed.gone;

  @override
  List<ProjectCandidate> get candidates => _parts.length == 1 ? _only.candidates : const [];
  @override
  void addProject(String path, {String? name}) => _only.addProject(path, name: name);
  @override
  void renameProject(String path, String name) => _only.renameProject(path, name);
  @override
  void pinProject(String path, bool pinned) => _only.pinProject(path, pinned);
  @override
  void removeProject(String path) => _only.removeProject(path);
  @override
  Launching get launching => _parts.length == 1 ? _only.launching : Launching.unknown;
  @override
  List<Launcher> get launchers => _parts.length == 1 ? _only.launchers : const [];
  @override
  Future<Started> start(AgentKind agent, String cwd, {String? resume, bool coordinator = false}) =>
      _only.start(agent, cwd, resume: resume, coordinator: coordinator);

  @override
  void dispose() {
    for (final p in _parts) {
      p.removeListener(_changed);
    }
    super.dispose();
  }
}

/// Lists each already in [compare]'s order, as one in that order; ties keep
/// the lists' order.
List<T> mergeSorted<T>(List<List<T>> lists, int Function(T a, T b) compare) {
  if (lists.length == 1) return lists.single;
  final out = <T>[];
  final at = List.filled(lists.length, 0);
  while (true) {
    var best = -1;
    for (var i = 0; i < lists.length; i++) {
      if (at[i] >= lists[i].length) continue;
      if (best < 0 || compare(lists[i][at[i]], lists[best][at[best]]) < 0) best = i;
    }
    if (best < 0) return out;
    out.add(lists[best][at[best]++]);
  }
}

/// The conversations of all the servers' sessions, each asked of its own
/// server by the session's id ([sessionKey]).
class MergedChats implements ChatSource {
  MergedChats(this.parts);

  /// The servers' own, by server id, in their order.
  final Map<String, ChatSource> Function() parts;

  @override
  ChatHandle open(String sessionId) {
    final all = parts();
    final key = sessionKeyParts(sessionId);
    final source = key.server.isEmpty ? (all.length == 1 ? all.values.single : null) : all[key.server];
    // Its server is gone (or an id without one, with several): nothing is
    // asked of any server.
    return source?.open(key.id) ?? UnavailableChat();
  }

  @override
  ChatHandle openRecord({required AgentKind agent, required String path, String server = ''}) {
    final all = parts();
    final source = server.isEmpty ? all.values.firstOrNull : all[server];
    return source?.openRecord(agent: agent, path: path) ?? UnavailableChat();
  }
}

/// The prompts of all the servers' sessions, by the session's id.
class MergedPrompts implements PromptSource {
  MergedPrompts(this.parts);
  final Map<String, PromptSource> Function() parts;

  /// The source and tmux's id; for a server no longer kept, or an id
  /// without its server with several, one that has no prompt and presses
  /// nothing.
  (PromptSource, String) _route(String sessionId) {
    final all = parts();
    final key = sessionKeyParts(sessionId);
    final source = key.server.isEmpty ? (all.length == 1 ? all.values.single : null) : all[key.server];
    return source == null ? (const _NoPrompts(), '') : (source, key.id);
  }

  @override
  PromptView? current(String sessionId) {
    final (source, id) = _route(sessionId);
    return source.current(id);
  }

  @override
  PromptWatch watch(String sessionId) {
    final (source, id) = _route(sessionId);
    return source.watch(id);
  }

  @override
  Future<Sent> sendKeys(String sessionId, {required String token, required List<String> keys}) {
    final (source, id) = _route(sessionId);
    return source.sendKeys(id, token: token, keys: keys);
  }

  @override
  Future<Sent> fill(String sessionId, {required String token, required String text}) {
    final (source, id) = _route(sessionId);
    return source.fill(id, token: token, text: text);
  }

  @override
  Future<WordsSent> answerInWords(
    String sessionId, {
    required String token,
    required List<String> cancel,
    required String text,
  }) {
    final (source, id) = _route(sessionId);
    return source.answerInWords(id, token: token, cancel: cancel, text: text);
  }
}

/// The prompts of a session no server has.
class _NoPrompts implements PromptSource {
  const _NoPrompts();

  @override
  PromptView? current(String sessionId) => null;
  @override
  PromptWatch watch(String sessionId) => _NoWatch();
  @override
  Future<Sent> sendKeys(String sessionId, {required String token, required List<String> keys}) async =>
      const Sent.not(NotSent.other);
  @override
  Future<Sent> fill(String sessionId, {required String token, required String text}) async =>
      const Sent.not(NotSent.other);
  @override
  Future<WordsSent> answerInWords(
    String sessionId, {
    required String token,
    required List<String> cancel,
    required String text,
  }) async => const WordsSent(closing: NotSent.other);
}

class _NoWatch extends ChangeNotifier implements PromptWatch {
  @override
  PromptView? get value => null;
  @override
  Future<PromptView?> reread({String? after}) async => null;
  @override
  void close() {}
}
