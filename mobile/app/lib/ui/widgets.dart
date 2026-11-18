import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../l10n/app_localizations.dart';
import '../state/models.dart';
import '../theme/tokens.dart';
import 'icons.dart';

/// A filled circle: a status, or the accent's "waits for you" (§10.2).
class Dot extends StatelessWidget {
  const Dot(this.color, {super.key, this.size = 8, this.semanticLabel});
  final Color color;
  final double size;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    final dot = SizedBox.square(
      dimension: size,
      child: DecoratedBox(
        decoration: BoxDecoration(color: color, shape: BoxShape.circle),
      ),
    );
    return semanticLabel == null ? dot : Semantics(label: semanticLabel, child: dot);
  }
}

/// The small spinner of something running (§12): an arc that turns. With
/// reduced motion it stands still, a three-quarter ring (DESIGN §7.4).
class Spinner extends StatefulWidget {
  const Spinner({super.key, this.size = 13, this.stroke = 1.5, this.color});
  final double size, stroke;

  /// TextSecondary by default.
  final Color? color;

  @override
  State<Spinner> createState() => _SpinnerState();
}

class _SpinnerState extends State<Spinner> with SingleTickerProviderStateMixin {
  late final _turn = AnimationController(vsync: this, duration: const Duration(milliseconds: 1100));

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // TickerMode stops it while the app is in the background or the page is
    // covered; reduced motion stops it for good.
    if (MediaQuery.disableAnimationsOf(context)) {
      _turn.stop();
    } else if (!_turn.isAnimating) {
      _turn.repeat();
    }
  }

  @override
  void dispose() {
    _turn.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final color = widget.color ?? Tokens.of(context).color.textSecondary;
    return RotationTransition(
      turns: _turn,
      child: CustomPaint(size: Size.square(widget.size), painter: _Arc(color, widget.stroke)),
    );
  }
}

class _Arc extends CustomPainter {
  _Arc(this.color, this.stroke);
  final Color color;
  final double stroke;

  @override
  void paint(Canvas canvas, Size size) {
    final r = (Offset.zero & size).deflate(stroke / 2);
    canvas.drawArc(
      r,
      -math.pi / 2,
      math.pi * 1.5,
      false,
      Paint()
        ..color = color
        ..style = PaintingStyle.stroke
        ..strokeWidth = stroke
        ..strokeCap = StrokeCap.round,
    );
  }

  @override
  bool shouldRepaint(_Arc old) => old.color != color || old.stroke != stroke;
}

/// Something at work, round a circle: half a circle that turns, in Text
/// unless [color] says otherwise; it fills its box. A working session's avatar
/// has it outside (§3.2), the button back to the latest inside its edge
/// (§5.2). With reduced motion it stands still (§12).
class WorkingRing extends StatefulWidget {
  const WorkingRing({super.key, this.color});
  final Color? color;

  @override
  State<WorkingRing> createState() => _WorkingRingState();
}

class _WorkingRingState extends State<WorkingRing> with SingleTickerProviderStateMixin {
  late final _turn = AnimationController(vsync: this, duration: const Duration(milliseconds: 1400));

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (MediaQuery.disableAnimationsOf(context)) {
      _turn.stop();
    } else if (!_turn.isAnimating) {
      _turn.repeat();
    }
  }

  @override
  void dispose() {
    _turn.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => RotationTransition(
    turns: _turn,
    child: CustomPaint(painter: _HalfRing(widget.color ?? Tokens.of(context).color.text), size: Size.infinite),
  );
}

class _HalfRing extends CustomPainter {
  _HalfRing(this.color);
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    const stroke = 1.5;
    canvas.drawArc(
      (Offset.zero & size).deflate(stroke / 2),
      -math.pi * 3 / 4,
      math.pi,
      false,
      Paint()
        ..color = color
        ..style = PaintingStyle.stroke
        ..strokeWidth = stroke,
    );
  }

  @override
  bool shouldRepaint(_HalfRing old) => old.color != color;
}

/// An agent's name as the screens write it.
String agentName(L10n l, AgentKind? k) => switch (k) {
  AgentKind.claude => l.agentClaude,
  AgentKind.codex => l.agentCodex,
  AgentKind.pi => 'Pi',
  AgentKind.agy => 'Antigravity',
  AgentKind.opencode => 'OpenCode',
  _ => 'agent',
};

/// An agent's monochrome mark, or a terminal for a session without one.
class AgentMark extends StatelessWidget {
  const AgentMark(this.agent, {super.key, this.size = 20, this.color});
  final AgentKind? agent;
  final double size;
  final Color? color;

  @override
  Widget build(BuildContext context) => PhIconView(
    switch (agent) {
      AgentKind.claude => PhIcon.claude,
      AgentKind.codex => PhIcon.openAI,
      AgentKind.pi => PhIcon.piAgent,
      AgentKind.agy => PhIcon.antigravity,
      AgentKind.opencode => PhIcon.openCode,
      AgentKind.other => PhIcon.bot,
      null => PhIcon.squareTerminal,
    },
    size: size,
    color: color,
  );
}

/// A tab page's big title, with an optional line under it (§3.4).
class LargeTitle extends StatelessWidget {
  const LargeTitle(this.title, {super.key, this.subtitle});
  final String title;
  final Widget? subtitle;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.titleSide, Space.titleTop, Space.titleSide, Space.titleBottom),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Semantics(header: true, child: Text(title, style: t.largeTitle)),
          if (subtitle != null) ...[const SizedBox(height: 6), DefaultTextStyle(style: t.callout, child: subtitle!)],
        ],
      ),
    );
  }
}
