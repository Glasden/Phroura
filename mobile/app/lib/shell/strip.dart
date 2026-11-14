import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/rendering.dart' show OverflowBoxFit;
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
///
/// It is one pane whatever it shows (DESIGN-mobile §12): between working and
/// peeking out the pane changes height and corners and its light turns kiln
/// red or back, what it shows fading across inside. It grows out of the
/// bottom middle, over Activity, and shrinks back into it. Never two panes
/// faded over each other, nor a pane faded at all: a pane under an opacity
/// layer has nothing behind it to show.
class ActivityStrip extends StatefulWidget {
  const ActivityStrip({super.key, required this.mode, required this.sessions, required this.onOpenActivity});
  final StripMode mode;
  final List<SessionView> sessions;
  final VoidCallback onOpenActivity;

  @override
  State<ActivityStrip> createState() => _ActivityStripState();
}

class _ActivityStripState extends State<ActivityStrip> with TickerProviderStateMixin {
  static const _morph = Duration(milliseconds: 320);
  static const _leave = Duration(milliseconds: 240);
  static const _curve = Curves.easeOutCubic;

  late final _warmth = AnimationController(vsync: this, duration: _morph, value: _warmOf(widget.mode) ?? 0);

  /// How far the pane has grown out, 0 to 1.
  late final _shown = AnimationController(
    vsync: this,
    duration: _morph,
    value: widget.mode == StripMode.hidden ? 0 : 1,
  );

  /// What it shows fades out before the pane is small, and in once it is not.
  late final _fade = CurvedAnimation(parent: _shown, curve: const Interval(.5, 1));

  /// What the pane showed last, kept while it shrinks away.
  Widget? _face;

  /// Which face that is, and how many faces it has shown: a face that comes
  /// back while it is still fading out is a new one, or the two would have
  /// one key.
  String? _faceIs;
  int _shownFaces = 0;

  static double? _warmOf(StripMode m) => switch (m) {
    StripMode.hidden => null,
    StripMode.working => 0,
    StripMode.peek => 1,
  };

  @override
  void didUpdateWidget(ActivityStrip old) {
    super.didUpdateWidget(old);
    if (old.mode == widget.mode) return;
    // Reduced motion: no growing and no changing shape (§12).
    final still = MediaQuery.disableAnimationsOf(context);
    final to = _warmOf(widget.mode);
    if (to == null) {
      if (still) {
        _shown.value = 0;
      } else {
        _shown.animateBack(0, duration: _leave, curve: Curves.easeInCubic);
      }
      return;
    }
    // Growing out of nothing, it is lit as it will be from the start.
    if (_shown.isDismissed || still) {
      _warmth.value = to;
    } else {
      _warmth.animateTo(to, curve: _curve);
    }
    if (still) {
      _shown.value = 1;
    } else {
      _shown.animateTo(1, duration: _morph, curve: _curve);
    }
  }

  @override
  void dispose() {
    _fade.dispose();
    _warmth.dispose();
    _shown.dispose();
    super.dispose();
  }

  Widget _faceFor(StripMode mode) {
    final waiting = [
      for (final s in widget.sessions)
        if (s.waiting) s,
    ]..sort((a, b) => (a.waitingSince ?? a.created).compareTo(b.waitingSince ?? b.created));
    // A new first one arms the card again: what "answer" opens changed.
    final face = switch (mode) {
      StripMode.hidden => throw StateError('no face when hidden'),
      StripMode.working => 'working',
      StripMode.peek => 'peek ${waiting.first.id}',
    };
    if (face != _faceIs) {
      _faceIs = face;
      _shownFaces++;
    }
    final key = ValueKey('$face #$_shownFaces');
    return switch (mode) {
      StripMode.hidden => throw StateError('no face when hidden'),
      StripMode.working => _Working(key: key, sessions: widget.sessions, onTap: widget.onOpenActivity),
      StripMode.peek => _Peek(key: key, waiting: waiting, onTap: widget.onOpenActivity),
    };
  }

  @override
  Widget build(BuildContext context) {
    final still = MediaQuery.disableAnimationsOf(context);
    final leaving = widget.mode == StripMode.hidden;
    if (!leaving) _face = _faceFor(widget.mode);
    final face = _face;
    return AnimatedBuilder(
      animation: _shown,
      builder: (context, pane) => _shown.isDismissed || pane == null
          // Gone: nothing to draw. Shown again, the pane starts afresh.
          ? const SizedBox(width: double.infinity, height: 0)
          : Transform.scale(scale: _shown.value, alignment: Alignment.bottomCenter, child: pane),
      child: face == null
          ? null
          : IgnorePointer(
              ignoring: leaving,
              child: ExcludeSemantics(
                excluding: leaving,
                child: Stack(
                  fit: StackFit.passthrough,
                  children: [
                    Positioned.fill(
                      child: LayoutBuilder(
                        builder: (context, box) => AnimatedBuilder(
                          animation: _warmth,
                          builder: (context, _) => Glass(
                            radius: _stripRadius(box.maxHeight),
                            warmth: _warmth.value,
                            moving: _shown,
                            child: const SizedBox.expand(),
                          ),
                        ),
                      ),
                    ),
                    FadeTransition(
                      opacity: _fade,
                      child: ClipRRect(
                        clipper: const _StripClip(),
                        child: AnimatedSize(
                          duration: still ? Duration.zero : _morph,
                          curve: _curve,
                          clipBehavior: Clip.none,
                          child: AnimatedSwitcher(
                            duration: _morph,
                            // What it showed is gone halfway; what it shows
                            // comes in from a third of the way, so the two
                            // hardly overlap.
                            switchInCurve: const Interval(.3, 1, curve: Curves.easeOut),
                            switchOutCurve: const Interval(.5, 1),
                            layoutBuilder: _faces,
                            child: face,
                          ),
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
    );
  }

  /// What is coming sizes the pane. What is going keeps its own height,
  /// centered in the pane as it changes, and is neither touched nor read.
  /// Each face is wrapped the same either way, so it keeps its state from
  /// coming to going.
  static Widget _faces(Widget? current, List<Widget> previous) => Stack(
    alignment: Alignment.center,
    fit: StackFit.passthrough,
    children: [
      for (final p in previous) _faceSlot(p, going: true),
      ?(current == null ? null : _faceSlot(current, going: false)),
    ],
  );

  static Widget _faceSlot(Widget face, {required bool going}) => Positioned(
    key: face.key,
    left: going ? 0 : null,
    top: going ? 0 : null,
    right: going ? 0 : null,
    bottom: going ? 0 : null,
    child: IgnorePointer(
      ignoring: going,
      child: ExcludeSemantics(
        excluding: going,
        child: OverflowBox(minHeight: 0, maxHeight: double.infinity, fit: OverflowBoxFit.deferToChild, child: face),
      ),
    ),
  );
}

/// The strip's corners at [height]: a capsule while working, the card's
/// corners peeking out, and in between as it changes.
double _stripRadius(double height) => math.min(StripSize.peekRadius, height / 2);

/// What the strip shows is cut to its pane as the pane changes.
class _StripClip extends CustomClipper<RRect> {
  const _StripClip();

  @override
  RRect getClip(Size size) => RRect.fromRectAndRadius(Offset.zero & size, Radius.circular(_stripRadius(size.height)));

  @override
  bool shouldReclip(_StripClip old) => false;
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
                              style: t.control.copyWith(color: Color.lerp(t.color.textSecondary, t.color.onInverse, k)),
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
        );
      },
    );
  }
}
