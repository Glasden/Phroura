import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/chat.dart';
import '../../state/connection.dart';
import '../../state/models.dart';
import '../../state/servers.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../ui/icons.dart';
import '../../ui/toast.dart';
import '../projects/new_session.dart' show notStartedText;
import 'chat_view.dart';
import 'search.dart' show SearchTarget;

/// A conversation no session has open, read from its record (DESIGN-mobile
/// §5.8, ADR-0074): no input; its menu searches it, and resumes it in a new
/// session, or opens the one it is in by now.
class RecordPage extends StatefulWidget {
  const RecordPage({super.key, required this.entry, this.search});
  final HistoryEntry entry;

  /// From the home search: to its hit (§2.3).
  final SearchTarget? search;

  @override
  State<RecordPage> createState() => _RecordPageState();
}

class _RecordPageState extends State<RecordPage> {
  PhoneStore? _store;
  ChatHandle? _handle;
  bool _resuming = false;

  /// What the menu and the title read of the sessions, as of the last time
  /// any of it changed.
  late HistoryEntry _entry = widget.entry;
  bool _resumable = false;
  String _project = '';

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final store = StoreScope.of(context);
    if (store == _store) return;
    _store?.sessions.removeListener(_sessionsChanged);
    _handle?.close();
    _store = store;
    _handle = store.chats.openRecord(
      agent: widget.entry.agent ?? AgentKind.other,
      path: widget.entry.path,
      server: widget.entry.server,
    );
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

  /// The server the record is on, and its own sessions (§16.4).
  PhoneServer? get _server => _store!.servers.of(widget.entry.server);

  /// Reads the sessions; whether what the page shows of them changed. Its
  /// server gone, the page keeps what it showed.
  bool _look() {
    final sessions = _server?.sessions;
    if (sessions == null) return false;
    final e = sessions.history.where(widget.entry.same).firstOrNull ?? widget.entry;
    final resumable =
        sessions.launching == Launching.ready &&
        e.agent != null &&
        e.id.isNotEmpty &&
        e.cwd.isNotEmpty &&
        sessions.launchers.any((x) => x.resumable && x.agent == e.agent);
    final project = projectOf(e.cwd, sessions.projects)?.name ?? _folder(e.cwd);
    if (e.openIn == _entry.openIn &&
        resumable == _resumable &&
        project == _project &&
        e.title == _entry.title &&
        e.coordinator == _entry.coordinator) {
      return false;
    }
    _entry = e;
    _resumable = resumable;
    _project = project;
    return true;
  }

  static String _folder(String path) => path.split('/').where((s) => s.isNotEmpty).lastOrNull ?? path;

  /// The session it is in, in this page's place: back goes where this one
  /// would have.
  void _open(String sessionId) {
    _store!.sessions.markSeen(sessionId);
    replaceChat(context, sessionId);
  }

  Future<void> _resume() async {
    final l = L10n.of(context);
    final e = _entry;
    if (_resuming) return;
    final server = _server;
    if (server == null || server.connection.value.state != LinkState.online) {
      showToast(context, l.newSessionOffline);
      return;
    }
    _resuming = true;
    final started = await server.sessions.start(e.agent!, e.cwd, resume: e.id, coordinator: e.coordinator);
    _resuming = false;
    if (!mounted) return;
    if (started.sessionId != null) {
      _open(started.sessionId!);
    } else {
      showToast(context, notStartedText(l, started.why!));
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final e = _entry;
    final open = e.openIn;
    return ChatView(
      handle: _handle!,
      subtitle: _project.isEmpty ? TextSafe.line(e.title, 0) : '${TextSafe.line(e.title, 0)} · $_project',
      agent: e.agent,
      live: false,
      record: true,
      search: widget.search,
      recordActions: [
        if (open != null)
          RecordAction(icon: PhIcon.arrowUpRight, label: l.historyOpen, onTap: () => _open(open))
        else if (_resumable)
          RecordAction(icon: PhIcon.rotateCcw, label: l.historyResume, onTap: _resume),
      ],
    );
  }
}
