import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/servers.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';
import '../../ui/toast.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';
import 'new_session.dart';

/// Opens [project]'s history (DESIGN-mobile §8).
Future<void> openHistory(BuildContext context, ProjectView project) =>
    pushPage(context, (_) => HistoryPage(project: project));

/// A project's resumable agent conversations of the last 30 days (§8,
/// DESIGN §9.13). Each row resumes its conversation in a new session, or
/// opens the session it is already in (ADR-0068 §4).
class HistoryPage extends StatefulWidget {
  const HistoryPage({super.key, required this.project});
  final ProjectView project;

  static const rowHeight = 58.0;

  @override
  State<HistoryPage> createState() => _HistoryPageState();
}

class _HistoryPageState extends State<HistoryPage> {
  /// The conversation being resumed: the other buttons wait.
  String? _resuming;

  void _openIn(String sessionId) {
    StoreScope.of(context).sessions.markSeen(sessionId);
    openChat(context, sessionId);
  }

  Future<void> _resume(ProjectView project, HistoryEntry e) async {
    final server = StoreScope.of(context).servers.of(widget.project.server);
    final l = L10n.of(context);
    if (server == null || server.connection.value.state != LinkState.online) {
      showToast(context, l.newSessionOffline);
      return;
    }
    setState(() => _resuming = e.id);
    final started = await server.sessions.start(
      e.agent!,
      e.cwd.isNotEmpty ? e.cwd : project.path,
      resume: e.id,
      coordinator: e.coordinator,
    );
    if (!mounted) return;
    setState(() => _resuming = null);
    if (started.sessionId != null) {
      _openIn(started.sessionId!);
    } else {
      showToast(context, notStartedText(l, started.why!));
    }
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final now = store.now();
    final pad = MediaQuery.paddingOf(context);
    // The project's own server (§16.4); once it is gone, what the page had,
    // and nothing to resume.
    final sessions = store.servers.of(widget.project.server)?.sessions;
    return ListenableBuilder(
      listenable: sessions ?? store.servers,
      builder: (context, _) {
        final project = sessions?.projects.where((p) => p.path == widget.project.path).firstOrNull ?? widget.project;
        final entries = [...project.history]..sort((a, b) => b.at.compareTo(a.at));
        final ready = sessions?.launching == Launching.ready;
        final resumable = {
          for (final x in sessions?.launchers ?? const <Launcher>[])
            if (x.resumable) x.agent,
        };
        Widget? action(HistoryEntry e) {
          if (e.openIn != null) {
            return _RowButton(label: l.historyOpen, onTap: _resuming == null ? () => _openIn(e.openIn!) : null);
          }
          if (!ready || e.id.isEmpty || e.agent == null || !resumable.contains(e.agent)) return null;
          return _RowButton(
            label: l.historyResume,
            busy: _resuming == e.id,
            onTap: _resuming == null ? () => _resume(project, e) : null,
          );
        }

        return GlassPage(
          child: BackdropGroup(
            child: Stack(
              children: [
                ListView(
                  padding: EdgeInsets.fromLTRB(
                    0,
                    pad.top + Floating.top + Floating.control + Floating.gap,
                    0,
                    pad.bottom + 24,
                  ),
                  children: [
                    Padding(
                      padding: const EdgeInsets.fromLTRB(Space.titleSide, 4, Space.titleSide, 14),
                      child: Text(
                        sessions?.launching == Launching.oldHelper ? l.projectsOldHelper : l.projectsHistoryNote,
                        style: t.callout.copyWith(color: t.color.textMuted),
                      ),
                    ),
                    Container(
                      margin: const EdgeInsets.symmetric(horizontal: Space.card),
                      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(20)),
                      clipBehavior: Clip.antiAlias,
                      child: Column(
                        children: [
                          for (var i = 0; i < entries.length; i++)
                            Container(
                              constraints: const BoxConstraints(minHeight: HistoryPage.rowHeight),
                              padding: EdgeInsets.fromLTRB(16, 8, action(entries[i]) == null ? 16 : 10, 8),
                              decoration: i == 0
                                  ? null
                                  : BoxDecoration(
                                      border: Border(top: BorderSide(color: t.color.hairline)),
                                    ),
                              child: Row(
                                children: [
                                  SizedBox(
                                    width: 20,
                                    child: Center(
                                      child: AgentMark(entries[i].agent, size: 18, color: t.color.textSecondary),
                                    ),
                                  ),
                                  const SizedBox(width: 12),
                                  Expanded(
                                    child: Row(
                                      children: [
                                        Flexible(
                                          child: Text(
                                            TextSafe.line(entries[i].title, rowTextMost),
                                            style: t.body.copyWith(height: 1.35),
                                            maxLines: 1,
                                            softWrap: false,
                                            overflow: TextOverflow.ellipsis,
                                          ),
                                        ),
                                        // Resumed, it is a coordinator again (ADR-0130).
                                        if (entries[i].coordinator) ...[
                                          const SizedBox(width: 5),
                                          const CoordinatorMark(),
                                        ],
                                      ],
                                    ),
                                  ),
                                  const SizedBox(width: 12),
                                  Text(
                                    when(l, entries[i].at, now),
                                    style: t.figures.copyWith(color: t.color.textMuted),
                                  ),
                                  if (action(entries[i]) case final a?) ...[const SizedBox(width: 10), a],
                                ],
                              ),
                            ),
                        ],
                      ),
                    ),
                  ],
                ),
                // A sub-page's title sits in a fade from the page's color, so it
                // reads over the rows scrolling under it (§2.2).
                Positioned(
                  top: 0,
                  left: 0,
                  right: 0,
                  height: pad.top + Floating.top + Floating.control + Floating.gap * 2,
                  child: IgnorePointer(
                    child: DecoratedBox(
                      decoration: BoxDecoration(
                        gradient: LinearGradient(
                          begin: Alignment.topCenter,
                          end: Alignment.bottomCenter,
                          colors: [t.page, t.page, t.page.withValues(alpha: 0)],
                          stops: const [0, .6, 1],
                        ),
                      ),
                    ),
                  ),
                ),
                Positioned(
                  top: pad.top + Floating.top,
                  left: Floating.gap,
                  right: Floating.gap,
                  height: Floating.control,
                  child: Stack(
                    alignment: Alignment.center,
                    children: [
                      const Align(alignment: Alignment.centerLeft, child: GlassBackButton()),
                      Padding(
                        padding: const EdgeInsets.symmetric(horizontal: Floating.control + Floating.gap),
                        child: Text(
                          l.projectsHistoryTitle(TextSafe.line(project.name, rowTextMost)),
                          style: t.title,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}

/// "恢复" or "打开" at a row's end: a small outlined pill; a spinner in its
/// place while the session starts.
class _RowButton extends StatelessWidget {
  const _RowButton({required this.label, required this.onTap, this.busy = false});
  final String label;
  final VoidCallback? onTap;
  final bool busy;

  static const height = 32.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Semantics(
      button: true,
      enabled: onTap != null,
      label: busy ? l.newSessionStarting : null,
      child: Material(
        type: MaterialType.button,
        color: Colors.transparent,
        shape: StadiumBorder(side: BorderSide(color: t.color.border)),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: busy ? null : onTap,
          child: SizedBox(
            height: height,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 14),
              child: Center(
                widthFactor: 1,
                child: busy
                    ? const Spinner(size: 14)
                    : Text(
                        label,
                        style: t.callout.copyWith(
                          fontSize: 13.5,
                          color: onTap == null ? t.color.textMuted : t.color.text,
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
