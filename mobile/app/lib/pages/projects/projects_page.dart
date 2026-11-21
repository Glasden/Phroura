import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/insets.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/prompt.dart';
import '../../state/servers.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/servers.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';
import 'history_page.dart';
import 'new_session.dart';
import 'project_edit.dart';

/// The Projects page's measures (DESIGN-mobile §8, canvas D6).
abstract final class ProjectsSize {
  static const radius = 20.0;
  static const header = 36.0;
  static const row = 58.0;
  static const footer = 44.0;

  /// The agent's mark, and the status mark at the row's end.
  static const lead = 20.0;
  static const mark = 20.0;
}

/// A group on the page: a project, or the sessions in none.
class _Group {
  _Group(this.project, this.sessions);
  final ProjectView? project;
  final List<SessionView> sessions;
}

/// The groups as the desktop's left column has them (ADR-0032, DESIGN
/// §9.13): projects in their order, each session in the deepest project its
/// path is in, ordered by when it was made; last the sessions in none.
List<_Group> _groups(List<ProjectView> projects, List<SessionView> sessions) {
  final ordered = projectsOrder(projects);
  final by = {for (final p in ordered) p: <SessionView>[]};
  final other = <SessionView>[];
  for (final s in sessions) {
    final p = projectOf(s.path, ordered);
    (p == null ? other : by[p]!).add(s);
  }
  int byAge(SessionView a, SessionView b) {
    final c = a.created.compareTo(b.created);
    return c != 0 ? c : a.name.compareTo(b.name);
  }

  return [
    for (final p in ordered) _Group(p, by[p]!..sort(byAge)),
    if (other.isNotEmpty) _Group(null, other..sort(byAge)),
  ];
}

/// The Projects page (§8): projects as solid cards, a row a session, the
/// project's history at its foot. The activity strip floats over it as on
/// Messages.
class ProjectsPage extends StatefulWidget {
  const ProjectsPage({super.key});

  @override
  State<ProjectsPage> createState() => _ProjectsPageState();
}

class _ProjectsPageState extends State<ProjectsPage> {
  /// "Other sessions" is folded until opened (DESIGN §9.13); with no
  /// projects yet it is all there is, and open (§8). By server.
  final _otherOpen = <String, bool>{};

  void _open(SessionView s) {
    StoreScope.of(context).sessions.markSeen(s.id);
    openChat(context, s.id);
  }

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    final insets = FloatingInsets.of(context);
    final l = L10n.of(context);
    final t = Tokens.of(context);
    return ListenableBuilder(
      listenable: store.servers,
      builder: (context, _) {
        final servers = store.servers.all;
        return ListenableBuilder(
          listenable: Listenable.merge([store.sessions, for (final s in servers) s.connection]),
          builder: (context, _) {
            final several = servers.length > 1;
            final link = servers.first.connection.value;
            final summary = switch (several ? LinkState.online : link.state) {
              LinkState.connecting ||
              LinkState.firstRun => l.messagesConnecting(TextSafe.line(link.server, rowTextMost)),
              LinkState.failed => l.messagesFailedElsewhere(TextSafe.line(link.server, rowTextMost)),
              _ =>
                '${l.projectsCount(store.sessions.projects.length)} · ${l.projectsSessionsOpen(store.sessions.sessions.length)}',
            };
            return ListView(
              padding: EdgeInsets.only(top: insets.top, bottom: insets.bottom),
              children: [
                LargeTitle(
                  l.projectsTitle,
                  subtitle: Text(summary, style: t.callout.copyWith(color: t.color.textMuted)),
                ),
                for (final s in servers) ..._section(context, s, several: several),
              ],
            );
          },
        );
      },
    );
  }

  /// A server's projects (§8); with several, under a header of its own, and
  /// shown whether it is connected or not (§16.4).
  List<Widget> _section(BuildContext context, PhoneServer server, {required bool several}) {
    final sessions = server.sessions;
    final link = server.connection.value;
    final projects = sessions.projects;
    final groups = _groups(projects, sessions.sessions);
    final live = link.state == LinkState.online;
    final otherOpen = _otherOpen[server.id] ?? projects.isEmpty;
    final listed = several || (link.state != LinkState.failed && link.state != LinkState.connecting);
    if (!listed) return const [];
    return [
      if (several) _ServerHeader(view: link),
      if (sessions.launching == Launching.oldHelper) const _OldHelperCard(),
      if (projects.isEmpty) _StartCard(server: server, home: link.home),
      for (final g in groups)
        _GroupCard(
          group: g,
          live: live,
          home: link.home,
          open: g.project != null || otherOpen,
          onToggle: g.project == null ? () => setState(() => _otherOpen[server.id] = !otherOpen) : null,
          onMore: g.project == null ? null : () => showProjectActions(context, g.project!),
          onNew: g.project == null || sessions.launching != Launching.ready
              ? null
              : () => showNewSession(context, g.project!),
          onSession: _open,
        ),
      if (projects.isNotEmpty) _AddButton(server: server.id),
    ];
  }
}

/// A server's section header (§16.4): its name, its mark as on the capsule,
/// its address in small mono.
class _ServerHeader extends StatelessWidget {
  const _ServerHeader({required this.view});
  final ConnectionView view;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.titleSide, 14, Space.titleSide, 10),
      child: Row(
        children: [
          // The name as long as it is, up to half the row; the address takes the rest.
          ConstrainedBox(
            constraints: BoxConstraints(maxWidth: MediaQuery.sizeOf(context).width / 2),
            child: Text(
              TextSafe.line(view.server, serverNameShown),
              style: t.body.copyWith(fontWeight: FontWeight.w600, color: t.color.text),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
          const SizedBox(width: 8),
          ServerMark(view.state),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              TextSafe.line(view.address, pathTextMost),
              style: t.monoText(12, height: 1.3).copyWith(color: t.color.textMuted),
              maxLines: 1,
              softWrap: false,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }
}

class _GroupCard extends StatelessWidget {
  const _GroupCard({
    required this.group,
    required this.live,
    required this.open,
    required this.onSession,
    this.home,
    this.onToggle,
    this.onMore,
    this.onNew,
  });
  final _Group group;
  final bool live, open;
  final String? home;
  final ValueChanged<SessionView> onSession;

  /// A project's actions (§8).
  final VoidCallback? onMore;

  /// A new session in the project (ADR-0068 §3).
  final VoidCallback? onNew;

  /// Folds and unfolds "other sessions"; projects do not fold here.
  final VoidCallback? onToggle;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final p = group.project;
    final muted = t.color.textMuted;
    final hairline = BoxDecoration(
      border: Border(top: BorderSide(color: t.color.hairline)),
    );
    Widget header = ConstrainedBox(
      constraints: BoxConstraints(minHeight: onToggle == null ? ProjectsSize.header : Floating.target),
      child: Padding(
        padding: EdgeInsets.fromLTRB(16, 4, onMore == null ? 16 : 4, 4),
        child: Row(
          children: [
            Expanded(
              child: Text(
                p == null ? '${l.projectsOther} · ${group.sessions.length}' : TextSafe.line(p.name, rowTextMost),
                style: t.callout.copyWith(fontSize: 13, fontWeight: FontWeight.w600, color: t.color.textSecondary),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
            if (p?.pinned != null) ...[
              const SizedBox(width: 6),
              PhIconView(PhIcon.pin, size: 12, color: muted, semanticLabel: l.projectsPinned),
              const SizedBox(width: 8),
            ],
            if (p?.branch != null) ...[
              PhIconView(PhIcon.gitBranch, size: 13, color: muted),
              const SizedBox(width: 6),
              ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 140),
                child: Text(
                  TextSafe.line(p!.branch!, rowTextMost),
                  style: t.monoText(11.5, height: 1.3).copyWith(color: muted),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
            ],
            if (onToggle != null) ...[
              // Folded, the group still shows its most urgent mark.
              if (!open) ...[_Mark(session: _mostUrgent(group.sessions), live: live), const SizedBox(width: 8)],
              PhIconView(open ? PhIcon.chevronUp : PhIcon.chevronDown, size: 15, color: muted),
            ],
            if (onNew != null)
              Semantics(
                button: true,
                label: l.projectsNewSession,
                child: InkResponse(
                  onTap: onNew,
                  radius: Floating.target / 2,
                  child: SizedBox.square(
                    dimension: Floating.target,
                    child: Center(child: PhIconView(PhIcon.plus, size: 19, color: muted)),
                  ),
                ),
              ),
            if (onMore != null)
              Semantics(
                button: true,
                label: l.projectsMore,
                child: InkResponse(
                  onTap: onMore,
                  radius: Floating.target / 2,
                  child: SizedBox.square(
                    dimension: Floating.target,
                    child: Center(child: PhIconView(PhIcon.ellipsis, size: 18, color: muted)),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
    if (onToggle != null) {
      header = Semantics(
        button: true,
        expanded: open,
        hint: open ? l.projectsCollapse : l.projectsExpand,
        child: InkWell(onTap: onToggle, child: header),
      );
    }
    return Container(
      margin: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, Space.card),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(ProjectsSize.radius)),
      clipBehavior: Clip.antiAlias,
      child: Material(
        type: MaterialType.transparency,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            header,
            if (open)
              for (final s in group.sessions)
                DecoratedBox(
                  decoration: hairline,
                  child: _ProjectRow(session: s, live: live, home: home, onTap: () => onSession(s)),
                ),
            if (p != null && p.history.isNotEmpty)
              DecoratedBox(
                decoration: hairline,
                child: InkWell(
                  onTap: () => openHistory(context, p),
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(minHeight: ProjectsSize.footer),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
                      child: Row(
                        children: [
                          SizedBox(
                            width: ProjectsSize.lead,
                            child: Center(child: PhIconView(PhIcon.history, size: 16, color: muted)),
                          ),
                          const SizedBox(width: 12),
                          Expanded(
                            child: Text(
                              l.projectsHistory('${p.history.length}'),
                              style: t.callout.copyWith(color: t.color.textSecondary),
                            ),
                          ),
                          PhIconView(PhIcon.chevronRight, size: 15, color: muted),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

/// The session whose mark matters most (DESIGN §9.2's order).
SessionView? _mostUrgent(List<SessionView> sessions) {
  int rank(SessionView s) => switch (s.state) {
    SessionState.waiting => 0,
    SessionState.error => 1,
    SessionState.running => 2,
    _ => s.unread ? 3 : 9,
  };
  SessionView? best;
  for (final s in sessions) {
    if (rank(s) < 9 && (best == null || rank(s) < rank(best))) best = s;
  }
  return best;
}

/// A session in a project: the agent's mark, the title and a line of state;
/// at the end only the status mark, no time (§8).
class _ProjectRow extends StatelessWidget {
  const _ProjectRow({required this.session, required this.live, required this.onTap, this.home});
  final SessionView session;
  final bool live;
  final String? home;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final s = session;
    return InkWell(
      onTap: onTap,
      child: ConstrainedBox(
        constraints: const BoxConstraints(minHeight: ProjectsSize.row),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
          child: Row(
            children: [
              SizedBox(
                width: ProjectsSize.lead,
                child: Center(child: AgentMark(s.agent, size: 18, color: t.color.textSecondary)),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      TextSafe.line(s.title, rowTextMost),
                      style: t.body.copyWith(height: 1.35),
                      maxLines: 1,
                      softWrap: false,
                      overflow: TextOverflow.ellipsis,
                    ),
                    const SizedBox(height: 2),
                    _Sub(session: s, live: live, home: home),
                  ],
                ),
              ),
              const SizedBox(width: 12),
              _Mark(session: s, live: live),
            ],
          ),
        ),
      ),
    );
  }
}

class _Sub extends StatelessWidget {
  const _Sub({required this.session, required this.live, this.home});
  final SessionView session;
  final bool live;
  final String? home;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final s = session;
    final style = t.caption.copyWith(color: t.color.textMuted);
    final mono = t.monoText(12, height: 1.4).copyWith(color: t.color.textMuted);
    Widget line(String text, [TextStyle? st]) => Text(
      TextSafe.line(text, rowTextMost),
      style: st ?? style,
      maxLines: 1,
      softWrap: false,
      overflow: TextOverflow.ellipsis,
    );
    switch (s.state) {
      case SessionState.waiting:
        final p = s.prompt;
        if (p == null) return line(l.messagesStateWaiting);
        return line(
          p.kind == WaitKind.question
              ? l.projectsWaitingAnswer(TextSafe.line(p.question, rowTextMost))
              : l.projectsWaitingApproval(TextSafe.line(p.question, rowTextMost)),
        );
      case SessionState.running when live:
        final step = s.step;
        if (step == null) return line(l.activityWorking);
        return StepLine(lead: '${step.verb} · ', object: step.object, style: style, mono: mono);
      case SessionState.running:
        return line(l.messagesWasRunning);
      case SessionState.dialog:
        return line(l.messagesDialogOpen);
      case SessionState.error:
        return line(s.preview ?? l.messagesStateError, style.copyWith(color: t.color.danger));
      case SessionState.noAgent:
        return StepLine(lead: '${l.messagesNoAgent} · ', object: homePath(s.path, home), style: style, mono: mono);
      case SessionState.idle:
        final at = s.lastEventAt;
        final ended = at == null
            ? null
            : wasYesterday(at, now)
            ? l.projectsEndedYesterday
            : l.projectsEndedAt(when(l, at, now));
        return line([?ended, if (s.filesChanged != null) l.projectsChangedFiles(s.filesChanged!)].join(' · '));
    }
  }
}

/// The status mark at a row's end (DESIGN §9.2): waiting, error, working,
/// a reply not yet read; nothing otherwise.
class _Mark extends StatelessWidget {
  const _Mark({required this.session, required this.live});
  final SessionView? session;
  final bool live;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final s = session;
    final Widget? mark = switch (s?.state) {
      null => null,
      SessionState.waiting => Dot(t.color.accentDot, size: 9, semanticLabel: l.messagesStateWaiting),
      SessionState.error => PhIconView(
        PhIcon.circleX,
        size: 16,
        color: t.color.danger,
        semanticLabel: l.messagesStateError,
      ),
      SessionState.running when live => Semantics(label: l.messagesStateRunning, child: const Spinner(size: 14)),
      _ => s!.unread ? const UnreadDot(size: 8) : null,
    };
    return SizedBox.square(
      dimension: ProjectsSize.mark,
      child: Center(child: mark),
    );
  }
}

/// With no projects yet (§8, ADR-0053 §3): what they are, and the first few
/// folders to make into one.
class _StartCard extends StatelessWidget {
  const _StartCard({required this.server, this.home});
  final PhoneServer server;
  final String? home;

  static const _shown = 3;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final sessions = server.sessions;
    final candidates = sessions.candidates.take(_shown).toList();
    final hairline = BoxDecoration(
      border: Border(top: BorderSide(color: t.color.hairline)),
    );
    return Container(
      margin: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, Space.card),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(ProjectsSize.radius)),
      clipBehavior: Clip.antiAlias,
      child: Material(
        type: MaterialType.transparency,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(l.projectsStartTitle, style: t.body.copyWith(fontWeight: FontWeight.w600)),
                  const SizedBox(height: 4),
                  Text(l.projectsStartBody, style: t.callout.copyWith(color: t.color.textSecondary, height: 1.5)),
                ],
              ),
            ),
            for (final c in candidates)
              DecoratedBox(
                decoration: hairline,
                child: CandidateRow(candidate: c, home: home, added: false, onAdd: () => sessions.addProject(c.path)),
              ),
            DecoratedBox(
              decoration: hairline,
              child: InkWell(
                onTap: () => openAddProject(context, server: server.id),
                child: ConstrainedBox(
                  constraints: const BoxConstraints(minHeight: ProjectsSize.footer),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
                    child: Row(
                      children: [
                        SizedBox(
                          width: ProjectsSize.lead,
                          child: Center(child: PhIconView(PhIcon.plus, size: 16, color: t.color.textMuted)),
                        ),
                        const SizedBox(width: 12),
                        Expanded(
                          child: Text(
                            candidates.isEmpty ? l.projectsAdd : l.projectsAddOther,
                            style: t.callout.copyWith(color: t.color.textSecondary),
                          ),
                        ),
                        PhIconView(PhIcon.chevronRight, size: 15, color: t.color.textMuted),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// The server's helper predates launch.* (ADR-0068 §3): the phone cannot
/// start or resume sessions until a desktop connects once.
class _OldHelperCard extends StatelessWidget {
  const _OldHelperCard();

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Container(
      margin: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, Space.card),
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(ProjectsSize.radius)),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: 2),
            child: PhIconView(PhIcon.info, size: 16, color: t.color.textMuted),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Text(l.projectsOldHelper, style: t.callout.copyWith(color: t.color.textSecondary, height: 1.5)),
          ),
        ],
      ),
    );
  }
}

/// Under the groups: a dashed pill, like the "n more" chip (§3.3), for one
/// more project.
class _AddButton extends StatelessWidget {
  const _AddButton({required this.server});

  /// The server the project goes on.
  final String server;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.card, 4, Space.card, Space.card),
      child: Center(
        child: Semantics(
          button: true,
          child: Material(
            type: MaterialType.button,
            color: Colors.transparent,
            shape: DashedBorder(color: t.color.border),
            clipBehavior: Clip.antiAlias,
            child: InkWell(
              onTap: () => openAddProject(context, server: server),
              child: SizedBox(
                height: Floating.target,
                child: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 18),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      PhIconView(PhIcon.plus, size: 15, color: t.color.textSecondary),
                      const SizedBox(width: 8),
                      Text(l.projectsAdd, style: t.callout.copyWith(color: t.color.textSecondary)),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
