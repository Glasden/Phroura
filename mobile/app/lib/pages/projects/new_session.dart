import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/models.dart';
import '../../state/servers.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';

// Starting a session from the phone (ADR-0068 §3–4, DESIGN-mobile §8).

/// What a start that did not happen says.
String notStartedText(L10n l, NotStarted why) => switch (why) {
  NotStarted.offline => l.newSessionOffline,
  NotStarted.oldHelper => l.newSessionOldHelper,
  NotStarted.noFolder => l.newSessionNoFolder,
  NotStarted.failed => l.newSessionFailed,
};

/// The "+" of a project's header (§8), or "New session…" in a session's
/// menu (§5.1): a solid sheet of the agents the server would start there, in
/// the desktop's quick order, each with its command. A tap starts it, with no
/// confirming, as on the desktop; then the new session's conversation opens,
/// [replace]ing the one the menu was in.
Future<void> showNewSession(BuildContext context, ProjectView project, {bool replace = false}) async {
  final store = StoreScope.of(context);
  final id = await showModalBottomSheet<String>(
    context: context,
    backgroundColor: Colors.transparent,
    barrierColor: Tokens.of(context).color.scrim,
    elevation: 0,
    isScrollControlled: true,
    builder: (_) => NewSessionSheet(project: project),
  );
  if (id == null || !context.mounted) return;
  store.sessions.markSeen(id);
  await (replace ? replaceChat(context, id) : openChat(context, id));
}

/// The sheet itself; public for the tests.
class NewSessionSheet extends StatefulWidget {
  const NewSessionSheet({super.key, required this.project});
  final ProjectView project;

  /// An agent's row.
  static const row = 64.0;

  @override
  State<NewSessionSheet> createState() => _NewSessionSheetState();
}

class _NewSessionSheetState extends State<NewSessionSheet> {
  /// The row being started, its agent and whether as a coordinator: the
  /// others wait.
  (AgentKind, bool)? _starting;
  NotStarted? _problem;

  Future<void> _start(AgentKind agent, {bool coordinator = false}) async {
    final server = StoreScope.of(context).servers.of(widget.project.server);
    if (server == null || server.connection.value.state != LinkState.online) {
      setState(() => _problem = NotStarted.offline);
      return;
    }
    setState(() {
      _starting = (agent, coordinator);
      _problem = null;
    });
    final started = await server.sessions.start(agent, widget.project.path, coordinator: coordinator);
    if (!mounted) return;
    if (started.sessionId != null) {
      Navigator.of(context).pop(started.sessionId);
      return;
    }
    setState(() {
      _starting = null;
      _problem = started.why;
    });
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    // The project's own server (§16.4).
    final server = store.servers.of(widget.project.server);
    final home = server?.connection.value.home;
    final hairline = BoxDecoration(
      border: Border(top: BorderSide(color: t.color.hairline)),
    );
    return ListenableBuilder(
      listenable: server?.sessions ?? store.servers,
      builder: (context, _) {
        // Gone, it has nothing to start.
        final launchers = server?.sessions.launchers ?? const <Launcher>[];
        final defaults = launchers.any((x) => !x.fromDesktop);
        return SafeArea(
          child: Container(
            margin: const EdgeInsets.fromLTRB(8, 0, 8, 8),
            decoration: BoxDecoration(color: t.color.overlay, borderRadius: BorderRadius.circular(24)),
            clipBehavior: Clip.antiAlias,
            child: Material(
              type: MaterialType.transparency,
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(18, 18, 18, 12),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          TextSafe.line(widget.project.name, rowTextMost),
                          style: t.title,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                        const SizedBox(height: 2),
                        Text(
                          TextSafe.line(homePath(widget.project.path, home), pathTextMost),
                          style: t.monoText(12, height: 1.4).copyWith(color: t.color.textMuted),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                        ),
                        if (defaults) ...[
                          const SizedBox(height: 10),
                          Text(l.newSessionDefaults, style: t.caption.copyWith(color: t.color.textMuted, height: 1.5)),
                        ],
                      ],
                    ),
                  ),
                  for (final x in launchers) ...[
                    DecoratedBox(
                      decoration: hairline,
                      child: _LauncherRow(
                        launcher: x,
                        starting: _starting == (x.agent, false),
                        onTap: _starting == null ? () => _start(x.agent) : null,
                      ),
                    ),
                    // Its coordinator session right after it (ADR-0130).
                    if (x.canCoordinate)
                      DecoratedBox(
                        decoration: hairline,
                        child: _LauncherRow(
                          launcher: x,
                          coordinator: true,
                          starting: _starting == (x.agent, true),
                          onTap: _starting == null ? () => _start(x.agent, coordinator: true) : null,
                        ),
                      ),
                  ],
                  if (_problem != null)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(18, 10, 18, 0),
                      child: Text(
                        notStartedText(l, _problem!),
                        style: t.caption.copyWith(color: t.color.danger, height: 1.5),
                      ),
                    ),
                  Padding(
                    padding: const EdgeInsets.fromLTRB(12, 10, 12, 12),
                    child: PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop()),
                  ),
                ],
              ),
            ),
          ),
        );
      },
    );
  }
}

/// An agent to start: its mark in a round chip, its name, and the command
/// the server will type, in mono (ADR-0068 §3). Its [coordinator] session
/// has Network for a mark and says what the role does instead (ADR-0130):
/// its command is the agent's with the coordinator's instructions.
class _LauncherRow extends StatelessWidget {
  const _LauncherRow({required this.launcher, required this.starting, required this.onTap, this.coordinator = false});
  final Launcher launcher;
  final bool starting;
  final VoidCallback? onTap;
  final bool coordinator;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final waits = onTap == null && !starting;
    return Semantics(
      button: true,
      enabled: onTap != null,
      label: starting ? l.newSessionStarting : null,
      child: InkWell(
        onTap: onTap,
        child: Opacity(
          opacity: waits ? .45 : 1,
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: NewSessionSheet.row),
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 10),
              child: Row(
                children: [
                  Container(
                    width: 40,
                    height: 40,
                    decoration: BoxDecoration(color: t.chip, shape: BoxShape.circle),
                    alignment: Alignment.center,
                    child: coordinator
                        ? PhIconView(PhIcon.network, size: 20, color: t.color.text)
                        : AgentMark(launcher.agent, size: 20, color: t.color.text),
                  ),
                  const SizedBox(width: 14),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          coordinator
                              ? l.newSessionCoordinator(agentName(l, launcher.agent))
                              : agentName(l, launcher.agent),
                          style: t.body.copyWith(fontWeight: FontWeight.w500),
                        ),
                        const SizedBox(height: 2),
                        if (coordinator)
                          Text(
                            l.newSessionCoordinatorNote,
                            style: t.caption.copyWith(color: t.color.textMuted, height: 1.4),
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                          )
                        else
                          Text(
                            TextSafe.line(launcher.command, pathTextMost),
                            style: t.monoText(12, height: 1.4).copyWith(color: t.color.textMuted),
                            maxLines: 1,
                            softWrap: false,
                            overflow: TextOverflow.ellipsis,
                          ),
                      ],
                    ),
                  ),
                  SizedBox.square(dimension: 20, child: starting ? const Center(child: Spinner(size: 16)) : null),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
