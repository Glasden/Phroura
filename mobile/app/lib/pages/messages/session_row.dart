import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../state/prompt.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../search/matched.dart';
import 'session_bits.dart';

/// A row's measures (DESIGN-mobile §3.2, canvas D1).
abstract final class RowSize {
  static const height = 72.0;
  static const avatarBox = 48.0;
  static const gap = 12.0;

  /// Where the hairline under a row starts: under the words, not the avatar.
  static const rule = Space.row + avatarBox + gap;
}

/// One session on the Messages page (§3.2): avatar with its state, title,
/// preview, and at the end the time and the unread dot. [live] is false
/// while the connection is down: nothing turns, no timer runs, and what was
/// going on says it was (§3.5).
class SessionRow extends StatelessWidget {
  const SessionRow({
    super.key,
    required this.session,
    required this.live,
    this.home,
    required this.onTap,
    this.mark,
    this.rule = true,
  });
  final SessionView session;
  final bool live;
  final String? home;
  final VoidCallback onTap;

  /// The home search's words, marked where the title and the preview hold
  /// them (§2.3).
  final String? mark;

  /// The hairline under it; a card's last row has none.
  final bool rule;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final s = session;
    final running = live && s.state == SessionState.running;
    return InkWell(
      onTap: onTap,
      child: Stack(
        children: [
          ConstrainedBox(
            constraints: const BoxConstraints(minHeight: RowSize.height),
            child: Padding(
              padding: const EdgeInsets.only(left: Space.row),
              child: Row(
                children: [
                  SessionAvatar(
                    agent: s.agent,
                    running: running,
                    waiting: s.waiting,
                    error: s.state == SessionState.error,
                  ),
                  const SizedBox(width: RowSize.gap),
                  Expanded(
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(0, 10, Space.row, 10),
                      child: Row(
                        children: [
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Row(
                                  children: [
                                    Flexible(
                                      child: Text.rich(
                                        TextSpan(
                                          children: searchMatched(TextSafe.line(s.title, rowTextMost), mark ?? '', t),
                                        ),
                                        style: t.rowTitle,
                                        maxLines: 1,
                                        softWrap: false,
                                        overflow: TextOverflow.ellipsis,
                                      ),
                                    ),
                                    // A coordinator session says so after its title (ADR-0130).
                                    if (s.coordinator) ...[const SizedBox(width: 5), const CoordinatorMark()],
                                  ],
                                ),
                                const SizedBox(height: 3),
                                _Preview(session: s, live: live, home: home, mark: mark),
                              ],
                            ),
                          ),
                          const SizedBox(width: 10),
                          _Trailing(session: s, live: live),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
          if (rule)
            Positioned(
              left: RowSize.rule,
              right: 0,
              bottom: 0,
              height: 1,
              child: ColoredBox(color: t.color.hairline),
            ),
        ],
      ),
    );
  }
}

/// The preview (§3.2): the project, then what the state calls for.
class _Preview extends StatelessWidget {
  const _Preview({required this.session, required this.live, this.home, this.mark});
  final SessionView session;
  final bool live;
  final String? home;
  final String? mark;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final s = session;
    final muted = t.callout.copyWith(color: t.color.textMuted);
    final mono = t.monoText(12.5).copyWith(color: t.color.textMuted, height: 1.35);
    final lead = '${placeOf(s)} · ';
    Widget line(String text, [TextStyle? style]) => Text.rich(
      TextSpan(children: searchMatched(lead + TextSafe.line(text, rowTextMost), mark ?? '', t)),
      style: style ?? muted,
      maxLines: 1,
      softWrap: false,
      overflow: TextOverflow.ellipsis,
    );
    switch (s.state) {
      case SessionState.running when live:
        final step = s.step;
        if (step == null) return line(l.activityWorking);
        return StepLine(lead: '$lead${step.verb} ', object: step.object, style: muted, mono: mono);
      case SessionState.running:
        return line(l.messagesWasRunning);
      case SessionState.waiting:
        final p = s.prompt;
        if (live) return line(p?.question ?? l.messagesStateWaiting);
        if (p == null) return line(l.messagesWasWaiting);
        return line(
          p.kind == WaitKind.question
              ? l.messagesWasWaitingAnswer(TextSafe.line(p.question, rowTextMost))
              : l.messagesWasWaitingApproval(TextSafe.line(p.question, rowTextMost)),
        );
      case SessionState.dialog:
        return line(l.messagesDialogOpen);
      case SessionState.error:
        return line(s.preview ?? l.messagesStateError, muted.copyWith(color: t.color.danger));
      case SessionState.noAgent:
        return StepLine(lead: '$lead${l.messagesNoAgent} · ', object: homePath(s.path, home), style: muted, mono: mono);
      case SessionState.idle:
        return line(s.preview ?? l.messagesReplied);
    }
  }
}

/// The row's end: the turn's timer while it runs, else when it last moved;
/// under it the unread dot.
class _Trailing extends StatelessWidget {
  const _Trailing({required this.session, required this.live});
  final SessionView session;
  final bool live;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final s = session;
    final figures = t.figures;
    Widget? time;
    if (s.state == SessionState.running && live && s.turnStartedAt != null) {
      time = Ticking(
        builder: (context) => Text(
          clock(store.now().difference(s.turnStartedAt!)),
          style: figures.copyWith(color: t.color.textSecondary),
        ),
      );
    } else if (s.lastEventAt != null &&
        (s.state == SessionState.idle || s.state == SessionState.error || s.state == SessionState.dialog)) {
      time = Text(when(l, s.lastEventAt!, store.now()), style: figures.copyWith(color: t.color.textMuted));
    }
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        ?time,
        if (time != null) const SizedBox(height: 8),
        SizedBox(height: 9, child: s.unread ? const UnreadDot() : null),
      ],
    );
  }
}
