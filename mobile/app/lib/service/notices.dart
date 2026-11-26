import 'dart:async';
import 'dart:ui' show Locale;

import 'package:phroura_core/phroura_core.dart';

import '../l10n/app_localizations.dart';
import '../state/settings.dart';
import 'reply_text.dart';
import 'session_title.dart';

const waitingChannel = 'needs_you', endedChannel = 'turn_ended', linkChannel = 'connection';
const linkServiceId = 4701;

/// The notices' language: Chinese, or English for everything else.
L10n noticeL10n(String? language) => lookupL10n(Locale(language == 'zh' ? 'zh' : 'en'));

class AgentNotice {
  const AgentNotice({
    required this.id,
    required this.channel,
    required this.title,
    required this.body,
    required this.publicBody,
    required this.server,
    required this.session,
    this.subText,
  });
  final int id;
  final String channel, title, body, publicBody, server, session;
  final String? subText;
  String get tag => '$channel:$server:$session';
  JsonMap toJson() => {
    'id': id,
    'channel': channel,
    'title': title,
    'body': body,
    'publicBody': publicBody,
    'server': server,
    'session': session,
    if (subText != null) 'subText': subText,
  };
}

/// Stable across isolates, restarts and Dart versions. The low bit is the kind;
/// disjoint from the foreground service ID. Android also tags by server,
/// session and kind, so a hash collision cannot replace another notice.
int noticeId(String server, String session, AgentEventKind kind) {
  var hash = 0x811c9dc5;
  for (final unit in '${server.length}:$server$session'.codeUnits) {
    hash = ((hash ^ unit) * 0x01000193) & 0x1fffffff;
  }
  return 0x40000000 | (hash << 1) | kind.index;
}

AgentNotice spawnNotice(
  SpawnsPendingParams card,
  TmuxSnapshot? snapshot,
  L10n l10n, {
  required String server,
  String? subText,
  ConversationTitles? titles,
}) {
  final session = snapshot?.sessions.where((s) => s.name == card.session).firstOrNull;
  final title = TextSafe.line(session == null ? card.session : sessionTitle(session, titles), 120);
  final separator = l10n.localeName.startsWith('zh') ? '、' : ', ';
  final presets = card.children.map((c) => TextSafe.line('${c.kind}/${c.preset}', 120)).join(separator);
  var hash = 0x811c9dc5;
  for (final unit in card.requestId.codeUnits) {
    hash = ((hash ^ unit) * 0x01000193) & 0x1fffffff;
  }
  return AgentNotice(
    id: 0x20000000 | hash,
    channel: waitingChannel,
    title: title.isEmpty ? 'Phroura' : title,
    body: l10n.spawnNoticeBody(presets),
    publicBody: l10n.noticePublic,
    server: server,
    session: card.session,
    subText: subText == null ? null : TextSafe.line(subText, 120),
  );
}

String? turnEndedBody(L10n l10n, [TurnSummary? summary]) => switch (summary?.end) {
  // The user stopped it, or it parked to be woken (ADR-0122, ADR-0127): no news.
  TurnEnding.interrupted || TurnEnding.parked => null,
  TurnEnding.error => l10n.noticeTurnError(TextSafe.line(summary?.error ?? '', 120)),
  _ => replyOpening(summary?.reply ?? '') ?? l10n.noticeReplied,
};

AgentNotice? agentNotice(
  AgentEvent event,
  TmuxSnapshot? snapshot,
  AppSettings settings,
  L10n l10n, {
  required String server,
  String? subText,
  bool stopped = false,
  TurnSummary? summary,
  ConversationTitles? titles,
}) {
  if (stopped) return null;
  final waiting = event.kind == AgentEventKind.needsYou;
  if (waiting ? !settings.notifyWaiting : !settings.notifyTurnEnded) return null;
  final session = snapshot?.sessions.where((s) => s.name == event.sessionName).firstOrNull;
  // A spawned or delegated child's reply goes to its parent, unless asked for (ADR-0084).
  if (!waiting && session?.spawn != null && !settings.notifySubagents) return null;
  final pane = session?.windows.expand((w) => w.panes).where((p) => p.id == event.paneId).firstOrNull;
  final kind = pane?.agent?.waiting;
  if (waiting && kind == 'dialog') return null;
  final body = waiting
      ? (kind == 'question' ? l10n.noticeQuestion : l10n.noticeApproval)
      : turnEndedBody(l10n, summary);
  if (body == null) return null;
  // The session's name alone, as its row calls it (DESIGN §9.6): its conversation's title once it has one.
  final title = TextSafe.line(session == null ? event.sessionName : sessionTitle(session, titles), 120);
  return AgentNotice(
    id: noticeId(server, event.sessionName, event.kind),
    channel: waiting ? waitingChannel : endedChannel,
    title: title.isEmpty ? 'Phroura' : title,
    body: body,
    publicBody: l10n.noticePublic,
    server: server,
    session: event.sessionName,
    subText: subText == null ? null : TextSafe.line(subText, 120),
  );
}

typedef NoticeServer = ({String name, LinkStatus status, TmuxSnapshot? snapshot, bool stopped});

({String title, String body}) ongoingNotice(List<NoticeServer> servers, L10n l10n, {bool configured = true}) {
  if (!configured) return (title: l10n.noticeUnconfigured, body: l10n.noticeSetupBody);
  final active = servers.where((s) => !s.stopped).toList();
  String name(NoticeServer s) => TextSafe.line(s.name, 120);
  // Several set up: their names, even with one of them disconnected (§16.6).
  if (servers.length > 1 && active.isNotEmpty) {
    final online = active.where((s) => s.status.phase == LinkPhase.online).toList();
    String title = l10n.noticeServersConnected(online.length);
    for (final (phase, format) in [
      (LinkPhase.failed, l10n.noticeServerFailed),
      (LinkPhase.connecting, l10n.noticeServerConnecting),
      (LinkPhase.retrying, l10n.noticeServerRetrying),
    ]) {
      final matching = active.where((s) => s.status.phase == phase).toList();
      if (matching.isEmpty) continue;
      final first = name(matching.first);
      title = format(matching.length == 1 ? first : l10n.noticeServersAnd(first, matching.length));
      break;
    }
    final (waiting, working) = _sessionCounts(online);
    final body = online.isEmpty
        ? active.map(name).where((s) => s.isNotEmpty).join(' · ')
        : waiting > 0
        ? l10n.noticeWaitingTotal(waiting)
        : l10n.noticeWorkingTotal(working);
    return (title: title, body: body);
  }

  final single = active.firstOrNull ?? servers.firstOrNull;
  final phase = active.firstOrNull?.status.phase ?? LinkPhase.stopped;
  final title = switch (phase) {
    LinkPhase.online => l10n.noticeConnected,
    LinkPhase.connecting => l10n.noticeConnecting,
    LinkPhase.retrying => l10n.noticeRetrying,
    LinkPhase.failed => l10n.noticeFailed,
    LinkPhase.stopped => l10n.noticeStopped,
  };
  final server = single == null ? '' : name(single);
  final (waiting, working) = _sessionCounts(active);
  return (
    title: title,
    body: phase == LinkPhase.online
        ? (waiting > 0 ? l10n.noticeWaitingCount(server, waiting) : l10n.noticeWorkingCount(server, working))
        : server,
  );
}

(int waiting, int working) _sessionCounts(Iterable<NoticeServer> servers) {
  var waiting = 0, working = 0;
  for (final server in servers) {
    for (final session in server.snapshot?.sessions ?? const <TmuxSession>[]) {
      final agents = session.windows.expand((w) => w.panes).map((p) => p.agent).nonNulls;
      if (agents.any((a) => a.state == 'waiting' && a.waiting != 'dialog')) waiting++;
      if (agents.any((a) => a.state == 'running')) working++;
    }
  }
  return (waiting, working);
}

/// Holds a turnEnded until its turn's summary is there, at most [wait]: the
/// snapshot that says idle and the summary that says how the turn ended come
/// separately (protocol §6.22), either first. Turns are matched without
/// clocks (the phone's and the server's can differ): per pane, the newest
/// ended turn not yet accounted for. Only the formatter and emitter ever see
/// agent prose; there is no logging.
class NoticeCoordinator {
  NoticeCoordinator({
    required this.server,
    required this.snapshot,
    required this.turns,
    required this.settings,
    required this.l10n,
    required this.emit,
    this.wait = const Duration(seconds: 2),
    this.titles,
    this.subText,
  });
  final String server;
  final String? Function()? subText;
  final TmuxSnapshot? Function() snapshot;
  final Map<String, PaneTurns> Function() turns;
  final AppSettings Function() settings;
  final L10n Function() l10n;
  final void Function(AgentNotice) emit;
  final Duration wait;

  /// What names the sessions in notices, as the interface's listings left it.
  final ConversationTitles? titles;
  final _pending = <String, ({AgentEvent event, Timer timer})>{};
  final _seen = <String>{};

  /// Per pane: the newest ended turn already accounted for, notified or there
  /// before the pane's first turnEnded, so an old reply is never sent again.
  final _known = <String, String?>{};
  bool _closed = false;

  static String _key(TurnSummary t) => '${t.startedAt?.toIso8601String()}|${t.endedAt?.toIso8601String()}';

  void event(AgentEvent event) {
    if (_closed) return;
    final key = '${event.sessionName}:${event.paneId}:${event.kind.name}:${event.at.toIso8601String()}';
    if (!_seen.add(key)) return;
    if (_seen.length > 512) _seen.remove(_seen.first);
    if (event.kind != AgentEventKind.turnEnded) {
      _post(event, null);
      return;
    }
    final summary = _fresh(event.paneId);
    if (summary != null) {
      _post(event, summary);
      return;
    }
    _pending[key] = (
      event: event,
      timer: Timer(wait, () {
        final pending = _pending.remove(key);
        if (pending != null) _post(pending.event, _fresh(pending.event.paneId));
      }),
    );
  }

  /// The pane's summary, while it is of the pane's transcript now. (An
  /// AgentEvent's path is the session's directory, not the transcript.)
  PaneTurns? _turnsOf(String paneId) {
    final pane = snapshot()?.sessions
        .expand((s) => s.windows)
        .expand((w) => w.panes)
        .where((p) => p.id == paneId)
        .firstOrNull;
    final path = pane?.agent?.transcriptPath;
    final summary = turns()[paneId];
    return path != null && summary?.path == path ? summary : null;
  }

  /// The pane's last turn, when it has ended and was not accounted for.
  TurnSummary? _fresh(String paneId) {
    final last = _turnsOf(paneId)?.turns.lastOrNull;
    if (last == null || !last.ended) return null;
    if (_known.containsKey(paneId) && _known[paneId] == _key(last)) return null;
    return last;
  }

  /// Panes seen for the first time: what they ended before is not news.
  void _learn() {
    for (final id in turns().keys) {
      if (_known.containsKey(id) || _pending.values.any((p) => p.event.paneId == id)) continue;
      final summary = _turnsOf(id);
      if (summary == null) continue;
      final last = summary.turns.lastOrNull;
      _known[id] = last != null && last.ended ? _key(last) : null;
    }
  }

  void changed() {
    for (final key in _pending.keys.toList()) {
      final pending = _pending[key]!;
      final summary = _fresh(pending.event.paneId);
      if (summary == null) continue;
      _pending.remove(key);
      pending.timer.cancel();
      _post(pending.event, summary);
    }
    _learn();
  }

  void _post(AgentEvent event, TurnSummary? summary) {
    if (_closed) return;
    if (summary != null) _known[event.paneId] = _key(summary);
    final notice = agentNotice(
      event,
      snapshot(),
      settings(),
      l10n(),
      server: server,
      subText: subText?.call(),
      summary: summary,
      titles: titles,
    );
    if (notice != null) emit(notice);
  }

  void dispose() {
    _closed = true;
    for (final pending in _pending.values) {
      pending.timer.cancel();
    }
    _pending.clear();
  }
}
