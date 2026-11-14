import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../glass/glass.dart';
import '../l10n/app_localizations.dart';
import '../pages/messages/session_bits.dart';
import '../state/sessions.dart';
import '../state/store.dart';
import '../theme/tokens.dart';
import '../ui/widgets.dart';
import 'routes.dart';

/// What the activity strip shows (DESIGN-mobile §4).
enum StripMode {
  hidden,

  /// Who is working and their latest step.
  working,

  /// Peeking out: someone waits for you and you are not on Messages.
  peek,
}

/// The strip's measures (canvas D1, D6).
abstract final class StripSize {
  static const working = Floating.stripHeight;
  static const peek = 62.0;
  static const peekRadius = 24.0;
  static const answer = 42.0;

  /// The least of the session's name the working strip keeps: about four
  /// characters of it.
  static const minName = 60.0;

  /// How long something the agent made appear ignores the finger (§1
  /// principle 4, DESIGN §3.2 rule 8).
  static const arm = Duration(milliseconds: 500);

  static double heightOf(StripMode m) => switch (m) {
    StripMode.hidden => 0,
    StripMode.working => working,
    StripMode.peek => peek,
  };
}

/// Which mode the strip is in on [tab] (0 Messages, 1 Activity, 2 Projects):
/// only while connected, never on Activity; it peeks out on Projects when
/// someone waits (§3.5, §4, §8).
StripMode stripMode({required bool online, required int tab, required List<SessionView> sessions}) {
  if (!online || tab == 1) return StripMode.hidden;
  if (tab != 0 && sessions.any((s) => s.waiting)) return StripMode.peek;
  if (sessions.any((s) => s.state == SessionState.running)) return StripMode.working;
  return StripMode.hidden;
}

/// The strip over the navigation (§4): a glass bar with who is working and
/// the step that changed last; tapping it opens Activity. Peeking out, a
/// card lit in kiln red with who waits and "answer". The agent can only make
/// it peek out; opening anything is the user's (DESIGN §3.2 rule 1).
class ActivityStrip extends StatelessWidget {
  const ActivityStrip({super.key, required this.mode, required this.sessions, required this.onOpenActivity});
  final StripMode mode;
  final List<SessionView> sessions;
  final VoidCallback onOpenActivity;

  @override
  Widget build(BuildContext context) {
    final waiting = [
      for (final s in sessions)
        if (s.waiting) s,
    ]..sort((a, b) => (a.waitingSince ?? a.created).compareTo(b.waitingSince ?? b.created));
    final Widget child = switch (mode) {
      StripMode.hidden => const SizedBox.shrink(key: ValueKey('hidden')),
      StripMode.working => _Working(key: const ValueKey('working'), sessions: sessions, onTap: onOpenActivity),
      // A new first one arms the card again: what "answer" opens changed.
      StripMode.peek => _Peek(key: ValueKey('peek ${waiting.first.id}'), waiting: waiting, onTap: onOpenActivity),
    };
    return AnimatedSwitcher(
      duration: const Duration(milliseconds: 220),
      layoutBuilder: (current, previous) =>
          Stack(alignment: Alignment.bottomCenter, clipBehavior: Clip.none, children: [...previous, ?current]),
      child: child,
    );
  }
}

class _Working extends StatelessWidget {
  const _Working({super.key, required this.sessions, required this.onTap});
  final List<SessionView> sessions;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final running = [
      for (final s in sessions)
        if (s.state == SessionState.running) s,
    ];
    if (running.isEmpty) return const SizedBox.shrink();
    DateTime moved(SessionView s) => s.stepAt ?? s.turnStartedAt ?? s.created;
    final latest = running.reduce((a, b) => moved(b).isAfter(moved(a)) ? b : a);
    final count = l.messagesCountRunning(running.length);
    final secondary = t.callout.copyWith(fontSize: 13, color: t.color.textSecondary, height: 1.3);
    final mono = t.figures.copyWith(color: t.color.textSecondary);
    final step = latest.step;
    return Semantics(
      button: true,
      label: count,
      hint: l.activityStripHint,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Glass(
          radius: StripSize.working / 2,
          child: SizedBox(
            height: StripSize.working,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              child: Row(
                children: [
                  const Spinner(size: 13),
                  const SizedBox(width: 10),
                  Text(count, style: t.callout.copyWith(fontSize: 13, fontWeight: FontWeight.w500, height: 1.3)),
                  const SizedBox(width: 10),
                  Expanded(
                    child: LayoutBuilder(
                      builder: (context, line) {
                        final name = TextSafe.line(latest.title, rowTextMost);
                        final object = step?.object == null ? '' : TextSafe.line(step!.object!, pathTextMost);
                        String lead(String verb) => step == null ? '' : ' · ${TextSafe.line(verb, rowTextMost)} ';
                        double width(String lead) => textWidth(
                          context,
                          TextSpan(
                            style: secondary,
                            children: [
                              TextSpan(text: lead),
                              TextSpan(text: object, style: mono),
                            ],
                          ),
                        );
                        // The session's name gives way first, down to a few
                        // characters, so the step stays (§4); then the verb
                        // shortens to its brief form ("编辑").
                        final nameWidth = textWidth(context, TextSpan(text: name, style: secondary));
                        final minName = nameWidth.clamp(
                          0.0,
                          StripSize.minName * MediaQuery.textScalerOf(context).scale(1),
                        );
                        var shown = lead(step?.verb ?? '');
                        var stepWidth = width(shown);
                        final brief = step?.brief;
                        if (minName + stepWidth > line.maxWidth && brief != null && brief != step!.verb) {
                          shown = lead(brief);
                          stepWidth = width(shown);
                        }
                        final stepRoom = (line.maxWidth - minName).clamp(0.0, stepWidth + 1);
                        return Row(
                          children: [
                            Flexible(
                              child: Text(
                                name,
                                style: secondary,
                                maxLines: 1,
                                softWrap: false,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ),
                            if (step != null)
                              SizedBox(
                                width: stepRoom,
                                child: StepLine(lead: shown, object: step.object, style: secondary, mono: mono),
                              ),
                          ],
                        );
                      },
                    ),
                  ),
                  const SizedBox(width: 10),
                  if (latest.turnStartedAt != null)
                    Ticking(
                      builder: (context) => Text(clock(store.now().difference(latest.turnStartedAt!)), style: mono),
                    ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Peeking out (§4): ignores the finger for half a second after it
/// appears, its button drawn disabled and then fading in. A tap in that
/// time stops at the card, not on the page under it.
class _Peek extends StatefulWidget {
  const _Peek({super.key, required this.waiting, required this.onTap});
  final List<SessionView> waiting;
  final VoidCallback onTap;

  @override
  State<_Peek> createState() => _PeekState();
}

class _PeekState extends State<_Peek> with SingleTickerProviderStateMixin {
  late final _ready = AnimationController(vsync: this, duration: const Duration(milliseconds: 160));
  Timer? _arm;

  @override
  void initState() {
    super.initState();
    _arm = Timer(StripSize.arm, () {
      if (mounted) _ready.forward();
    });
  }

  @override
  void dispose() {
    _arm?.cancel();
    _ready.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final first = widget.waiting.first;
    final count = l.messagesCountWaiting(widget.waiting.length);
    final what = [
      TextSafe.line(first.title, rowTextMost),
      if (first.prompt != null) TextSafe.line(first.prompt!.question, rowTextMost),
    ].join(' · ');
    return AnimatedBuilder(
      animation: _ready,
      builder: (context, _) {
        final armed = _ready.value > 0;
        final k = Curves.easeOut.transform(_ready.value);
        return AbsorbPointer(
          absorbing: !armed,
          child: Semantics(
            container: true,
            label: count,
            hint: l.activityStripHint,
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: widget.onTap,
              child: Glass(
                radius: StripSize.peekRadius,
                warm: true,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(minHeight: StripSize.peek),
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(16, 6, 10, 6),
                    child: Row(
                      children: [
                        Dot(t.color.accentDot, size: 9),
                        const SizedBox(width: 12),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Text(
                                count,
                                style: t.caption.copyWith(
                                  fontWeight: FontWeight.w600,
                                  color: t.color.accentInk,
                                  height: 1.3,
                                ),
                              ),
                              const SizedBox(height: 1),
                              Text(
                                what,
                                style: t.control.copyWith(fontWeight: FontWeight.w400),
                                maxLines: 1,
                                softWrap: false,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        const SizedBox(width: 12),
                        Semantics(
                          button: true,
                          enabled: armed,
                          child: GestureDetector(
                            onTap: () {
                              StoreScope.of(context).sessions.markSeen(first.id);
                              openChat(context, first.id);
                            },
                            child: Container(
                              constraints: const BoxConstraints(minHeight: StripSize.answer, minWidth: Floating.target),
                              padding: const EdgeInsets.symmetric(horizontal: 16),
                              alignment: Alignment.center,
                              decoration: BoxDecoration(
                                color: Color.lerp(t.chip, t.color.inverse, k),
                                borderRadius: BorderRadius.circular(StripSize.answer / 2),
                              ),
                              child: Text(
                                l.activityAnswer,
                                style: t.control.copyWith(
                                  color: Color.lerp(t.color.textSecondary, t.color.onInverse, k),
                                ),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}
