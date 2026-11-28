import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/chat.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import 'chat_view.dart';
import 'format.dart';
import 'search.dart' show SearchTarget;

// DESIGN-mobile §5 (canvas D2, D3, F row). The waiting-for-you panel and its
// folded capsule are lib/pages/prompt/prompt_panel.dart's; this
// page places them (§5.4, §6.1). How a confirmed link opens comes from a
// ChatHooks above the page; the two settings of §5 from AppSettings.

/// A session's conversation, opened while the page is.
class ChatPage extends StatefulWidget {
  const ChatPage({super.key, required this.sessionId, this.preselect, this.spawnPreselect, this.search});
  final String sessionId;

  /// From the home search: to its hit (§2.3).
  final SearchTarget? search;

  /// Hand to PromptPanel: the option tapped on a Messages card.
  final int? preselect;

  /// Hand to SpawnPanel: the choice tapped on a Messages spawn card.
  final bool? spawnPreselect;

  @override
  State<ChatPage> createState() => _ChatPageState();
}

class _ChatPageState extends State<ChatPage> {
  PhoneStore? _store;
  ChatHandle? _handle;

  /// What the page shows of the sessions, as of the last time any of it
  /// changed. The list tells of every step of every agent, several times a
  /// second while one works: the page is built again only for what it shows.
  SessionView? _session;
  List<SessionView> _others = const [];
  Set<String> _names = const {};

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final store = StoreScope.of(context);
    if (store == _store) return;
    _store?.sessions.removeListener(_sessionsChanged);
    _handle?.close();
    _store = store;
    _handle = store.chats.open(widget.sessionId);
    store.sessions.addListener(_sessionsChanged);
    _look();
  }

  @override
  void dispose() {
    _store?.sessions.removeListener(_sessionsChanged);
    _handle?.close();
    super.dispose();
  }

  void _sessionsChanged() {
    if (_look()) setState(() {});
  }

  /// Reads the sessions; whether what the page shows of them changed.
  bool _look() {
    final sessions = _store!.sessions.sessions;
    final session = sessions.where((s) => s.id == widget.sessionId).firstOrNull;
    // In the Messages page's order: the warm capsule opens who waited
    // longest.
    final others = [
      for (final s in messagesOrder(sessions))
        if (s.waiting && s.id != widget.sessionId) s,
    ];
    // A name a record gives is of this session's server (ADR-0087 §10).
    final names = {
      for (final s in sessions)
        if (_mine(s)) s.name,
    };
    if (_same(session, _session) &&
        listEquals([for (final s in others) s.id], [for (final s in _others) s.id]) &&
        setEquals(names, _names)) {
      return false;
    }
    _session = session;
    _others = others;
    _names = names;
    return true;
  }

  /// Who it is and what state it is in: what ChatView reads of a session.
  static bool _same(SessionView? a, SessionView? b) => a == null || b == null
      ? a == b
      : a.id == b.id &&
            a.name == b.name &&
            a.title == b.title &&
            a.project == b.project &&
            a.path == b.path &&
            a.agent == b.agent &&
            a.state == b.state &&
            a.stateKnown == b.stateKnown &&
            a.launching == b.launching &&
            a.stalled == b.stalled &&
            a.coordinator == b.coordinator;

  @override
  Widget build(BuildContext context) {
    final store = _store!;
    final session = _session;
    final live = session?.state == SessionState.running || session?.state == SessionState.waiting;
    return ChatView(
      handle: _handle!,
      subtitle: _subtitle(L10n.of(context), session),
      session: session,
      agent: session?.agent,
      live: live,
      preselect: widget.preselect,
      spawnPreselect: widget.spawnPreselect,
      search: widget.search,
      others: _others,
      sessionNames: _names,
      // Whoever opens a session marks it seen, as the lists do.
      onOpenSession: (name) {
        final s = store.sessions.sessions.where((s) => _mine(s) && s.name == name).firstOrNull;
        if (s != null) _openOther(s.id);
      },
      onOpenOther: _openOther,
    );
  }

  /// On the same server as this one.
  bool _mine(SessionView s) => sessionKeyParts(s.id).server == sessionKeyParts(widget.sessionId).server;

  void _openOther(String id) {
    _store!.sessions.markSeen(id);
    openChat(context, id);
  }

  /// "title · project", after "coordinator" in a coordinator session
  /// (ADR-0130), where the end would give way; a session without an agent
  /// shows its name and folder (§5.1).
  static String _subtitle(L10n l, SessionView? s) {
    if (s == null) return '';
    final server = s.serverName == null ? '' : '${s.serverName} · ';
    if (s.agent == null) return '$server${s.name} · ${homePath(s.path)}';
    return '${s.coordinator ? '${l.chatCoordinator} · ' : ''}${s.title} · $server${s.project}';
  }
}
