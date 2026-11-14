import 'dart:async';
import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../state/models.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';

// What the three tab pages share about a session: how it is drawn (avatar,
// status marks, a step with its object), how its times read, and the small
// controls of their solid cards. Track A's; candidates for lib/ui.

// --- Untrusted text (DESIGN §3.2 rule 7) -----------------------------------

bool _hidden(int c) =>
    (c < 0x20 && c != 0x0A && c != 0x09) ||
    (c >= 0x7F && c < 0xA0) ||
    c == 0x061C ||
    c == 0x200E ||
    c == 0x200F ||
    (c >= 0x202A && c <= 0x202E) ||
    (c >= 0x2066 && c <= 0x2069);

/// What the agent or the server said, safe to show as plain text: without
/// control characters and bidirectional controls.
String plain(String s) => String.fromCharCodes(s.runes.where((c) => !_hidden(c)));

/// [plain], for a one-line place: line breaks and tabs fold into spaces.
String oneLine(String s) => plain(s).replaceAll(RegExp(r'\s+'), ' ').trim();

/// A server path under the user's home written as `~/…`.
String homePath(String path, String? home) {
  if (home == null || home.isEmpty || home == '/') return path;
  final h = home.endsWith('/') ? home.substring(0, home.length - 1) : home;
  if (path == h) return '~';
  return path.startsWith('$h/') ? '~${path.substring(h.length)}' : path;
}

// --- Times -----------------------------------------------------------------

String _two(int n) => n.toString().padLeft(2, '0');

/// A timer: `0:12`, `4:31`, `1:05:10`.
String clock(Duration d) {
  final s = d.isNegative ? 0 : d.inSeconds;
  final h = s ~/ 3600, m = (s % 3600) ~/ 60, sec = s % 60;
  return h > 0 ? '$h:${_two(m)}:${_two(sec)}' : '$m:${_two(sec)}';
}

/// `14:05`.
String hhmm(DateTime t) => '${_two(t.hour)}:${_two(t.minute)}';

/// When something happened, as a row writes it: the time today, yesterday,
/// or the day.
String when(L10n l, DateTime at, DateTime now) {
  final day = DateTime(at.year, at.month, at.day);
  final today = DateTime(now.year, now.month, now.day);
  if (!day.isBefore(today)) return hhmm(at);
  if (day == today.subtract(const Duration(days: 1))) return l.messagesYesterday;
  return l.messagesDate('${at.month}', '${at.day}');
}

/// Whether [at] was yesterday.
bool wasYesterday(DateTime at, DateTime now) {
  final today = DateTime(now.year, now.month, now.day);
  final day = DateTime(at.year, at.month, at.day);
  return day == today.subtract(const Duration(days: 1));
}

/// How long a turn took: `6 分 41 秒`.
String took(L10n l, Duration d) {
  final s = d.inSeconds;
  if (s < 60) return l.activityDurationSeconds('$s');
  if (s < 3600) return l.activityDurationMinutes('${s ~/ 60}', '${s % 60}');
  return l.activityDurationHours('${s ~/ 3600}', '${(s % 3600) ~/ 60}');
}

/// How long a card has waited: `等了 2 分钟`.
String waited(L10n l, DateTime? since, DateTime now) {
  final m = since == null ? 0 : now.difference(since).inMinutes;
  if (m < 1) return l.messagesWaitedUnderMinute;
  if (m < 60) return l.messagesWaitedMinutes('$m');
  return l.messagesWaitedHours('${m ~/ 60}');
}

/// The same, short, for a folded card: `5 分`.
String waitedShort(L10n l, DateTime? since, DateTime now) {
  final m = since == null ? 0 : now.difference(since).inMinutes;
  if (m < 60) return l.messagesWaitShortMinutes('${math.max(m, 1)}');
  return l.messagesWaitShortHours('${m ~/ 60}');
}

/// Rebuilds every second while [active] and its tickers run: timers and
/// countdowns. A hidden tab or a covered page stops it (§12).
class Ticking extends StatefulWidget {
  const Ticking({super.key, required this.builder, this.active = true});
  final WidgetBuilder builder;
  final bool active;

  @override
  State<Ticking> createState() => _TickingState();
}

class _TickingState extends State<Ticking> {
  Timer? _timer;

  void _sync() {
    final on = widget.active && TickerMode.valuesOf(context).enabled;
    if (on && _timer == null) {
      _timer = Timer.periodic(const Duration(seconds: 1), (_) => setState(() {}));
    } else if (!on) {
      _timer?.cancel();
      _timer = null;
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _sync();
  }

  @override
  void didUpdateWidget(Ticking old) {
    super.didUpdateWidget(old);
    _sync();
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.builder(context);
}

// --- Text ------------------------------------------------------------------

/// [text] as spans, with each of [styled]'s strings in its style: the figures
/// and paths inside a sentence from the ARB.
List<InlineSpan> spansWith(String text, Map<String, TextStyle> styled) {
  final spans = <InlineSpan>[];
  var i = 0;
  while (i < text.length) {
    var at = -1;
    String? hit;
    for (final k in styled.keys) {
      if (k.isEmpty) continue;
      final j = text.indexOf(k, i);
      if (j >= 0 && (at < 0 || j < at)) {
        at = j;
        hit = k;
      }
    }
    if (hit == null) {
      spans.add(TextSpan(text: text.substring(i)));
      break;
    }
    if (at > i) spans.add(TextSpan(text: text.substring(i, at)));
    spans.add(TextSpan(text: hit, style: styled[hit]));
    i = at + hit.length;
  }
  return spans;
}

/// How wide [span] is on one line, at the text scale of [context].
double textWidth(BuildContext context, InlineSpan span) => _width(context, span);

/// Measured as a Text under [context] draws it: over the default text
/// style, whose letter spacing a style without its own inherits.
double _width(BuildContext context, InlineSpan span) {
  final tp = TextPainter(
    text: TextSpan(style: DefaultTextStyle.of(context).style, children: [span]),
    textDirection: TextDirection.ltr,
    maxLines: 1,
    textScaler: MediaQuery.textScalerOf(context),
  )..layout();
  final w = tp.width;
  tp.dispose();
  return w;
}

/// [s] shortened to [keep] characters by an ellipsis in the middle; a path
/// keeps its last segment whole while it can (DESIGN §3.2 rule 7).
String middle(String s, int keep) {
  if (keep >= s.length) return s;
  if (keep <= 0) return '…';
  final slash = s.lastIndexOf('/');
  if (slash > 0 && s.length - slash < keep) {
    final tail = s.substring(slash);
    return '${s.substring(0, keep - tail.length)}…$tail';
  }
  return '${s.substring(0, (keep + 1) ~/ 2)}…${s.substring(s.length - keep ~/ 2)}';
}

/// One line: [lead] in [style], then [object] (a file, a command) in [mono],
/// shortened in its middle when the line is too long. Both untrusted.
class StepLine extends StatelessWidget {
  const StepLine({super.key, required this.lead, this.object, required this.style, required this.mono});
  final String lead;
  final String? object;
  final TextStyle style, mono;

  @override
  Widget build(BuildContext context) {
    // The lead keeps its spaces: it ends where the object begins.
    final lead = plain(this.lead).replaceAll(RegExp(r'\s+'), ' ');
    final object = this.object == null ? null : oneLine(this.object!);
    if (object == null || object.isEmpty) {
      return Text(lead, style: style, maxLines: 1, softWrap: false, overflow: TextOverflow.ellipsis);
    }
    return LayoutBuilder(
      builder: (context, box) {
        InlineSpan line(String o) => TextSpan(
          style: style,
          children: [
            TextSpan(text: lead),
            TextSpan(text: o, style: mono),
          ],
        );
        var shown = object;
        if (_width(context, line(object)) > box.maxWidth) {
          var lo = 0, hi = object.length - 1;
          while (lo < hi) {
            final mid = (lo + hi + 1) ~/ 2;
            if (_width(context, line(middle(object, mid))) <= box.maxWidth) {
              lo = mid;
            } else {
              hi = mid - 1;
            }
          }
          shown = middle(object, lo);
        }
        return Text.rich(line(shown), maxLines: 1, softWrap: false, overflow: TextOverflow.ellipsis);
      },
    );
  }
}

/// A line of a terminal's box that wraps with its continuation indented two
/// characters (DESIGN-mobile §6.2).
class HangingText extends StatelessWidget {
  const HangingText(this.text, {super.key, required this.style});
  final String text;
  final TextStyle style;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      final scaler = MediaQuery.textScalerOf(context);
      final drawn = DefaultTextStyle.of(context).style.merge(style);
      final tp = TextPainter(
        text: TextSpan(text: text, style: drawn),
        textDirection: TextDirection.ltr,
        textScaler: scaler,
      )..layout(maxWidth: box.maxWidth);
      final lines = tp.computeLineMetrics().length;
      final end = tp.getLineBoundary(const TextPosition(offset: 0)).end;
      tp.dispose();
      if (lines <= 1 || end <= 0 || end >= text.length) return Text(text, style: style);
      // Two characters in from where the line's own text begins. Spaces at
      // the end of a line have no width, so measure up to a caret.
      final columns = text.length - text.trimLeft().length + 2;
      final caret = TextPainter(
        text: TextSpan(text: '${' ' * columns}x', style: drawn),
        textDirection: TextDirection.ltr,
        textScaler: scaler,
      )..layout();
      final indent = caret.getOffsetForCaret(TextPosition(offset: columns), Rect.zero).dx;
      caret.dispose();
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(text.substring(0, end).trimRight(), style: style, maxLines: 1, softWrap: false),
          Padding(
            padding: EdgeInsets.only(left: indent),
            child: Text(text.substring(end).trimLeft(), style: style),
          ),
        ],
      );
    },
  );
}

// --- Avatars and marks -----------------------------------------------------

/// A session's avatar (§3.2): the agent's mark in a Surface circle, its
/// state drawn on it. Running turns a ring around it; waiting puts the kiln
/// dot at its top right; an error puts a Danger cross at its bottom right.
class SessionAvatar extends StatelessWidget {
  const SessionAvatar({
    super.key,
    required this.agent,
    this.running = false,
    this.waiting = false,
    this.error = false,
    this.box = 48,
    this.circle = 44,
    this.icon = 20,
    this.ring = 48,
    this.dot = 11,
    this.dotInset = 2,
    this.dotCutout = true,
    this.badge = 18,
    this.badgeIcon = 16,
    this.badgeInset = -1,
  });

  /// A Messages card's: 40 across.
  const SessionAvatar.card({super.key, required this.agent})
    : running = false,
      waiting = true,
      error = false,
      box = 40,
      circle = 40,
      icon = 18,
      ring = 40,
      dot = 11,
      dotInset = -1,
      dotCutout = false,
      badge = 18,
      badgeIcon = 16,
      badgeInset = -1;

  /// A folded card's: 34 across.
  const SessionAvatar.folded({super.key, required this.agent})
    : running = false,
      waiting = true,
      error = false,
      box = 34,
      circle = 34,
      icon = 16,
      ring = 34,
      dot = 10,
      dotInset = -1,
      dotCutout = false,
      badge = 16,
      badgeIcon = 14,
      badgeInset = -1;

  /// On the Activity page's line: 32 across.
  const SessionAvatar.timeline({
    super.key,
    required this.agent,
    this.running = false,
    this.waiting = false,
    this.error = false,
  }) : box = 32,
       circle = 32,
       icon = 15,
       ring = 38,
       dot = 10,
       dotInset = -2,
       dotCutout = false,
       badge = 16,
       badgeIcon = 14,
       badgeInset = -3;

  final AgentKind? agent;
  final bool running, waiting, error;
  final double box, circle, icon, ring, dot, dotInset, badge, badgeIcon, badgeInset;

  /// Ring the dot in Page, where it sits on the page.
  final bool dotCutout;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    const cut = 2.0;
    return SizedBox.square(
      dimension: box,
      child: Stack(
        clipBehavior: Clip.none,
        alignment: Alignment.center,
        children: [
          Container(
            width: circle,
            height: circle,
            decoration: BoxDecoration(color: t.surface, shape: BoxShape.circle),
            alignment: Alignment.center,
            child: AgentMark(agent, size: icon, color: t.color.textSecondary),
          ),
          if (running)
            Positioned(
              left: (box - ring) / 2,
              top: (box - ring) / 2,
              width: ring,
              height: ring,
              child: Semantics(label: l.messagesStateRunning, child: const _Ring()),
            ),
          if (waiting)
            Positioned(
              top: dotInset - (dotCutout ? cut : 0),
              right: dotInset - (dotCutout ? cut : 0),
              child: Container(
                width: dot + (dotCutout ? 2 * cut : 0),
                height: dot + (dotCutout ? 2 * cut : 0),
                decoration: BoxDecoration(
                  color: t.color.accentDot,
                  shape: BoxShape.circle,
                  border: dotCutout ? Border.all(color: t.page, width: cut) : null,
                ),
                child: Semantics(label: l.messagesStateWaiting),
              ),
            ),
          if (error)
            Positioned(
              right: badgeInset,
              bottom: badgeInset,
              child: Container(
                width: badge,
                height: badge,
                decoration: BoxDecoration(color: t.page, shape: BoxShape.circle),
                alignment: Alignment.center,
                child: PhIconView(
                  PhIcon.circleX,
                  size: badgeIcon,
                  color: t.color.danger,
                  semanticLabel: l.messagesStateError,
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// The ring around a working session's avatar: half a circle in Text that
/// turns. With reduced motion it stands still (§12).
class _Ring extends StatefulWidget {
  const _Ring();

  @override
  State<_Ring> createState() => _RingState();
}

class _RingState extends State<_Ring> with SingleTickerProviderStateMixin {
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
    child: CustomPaint(painter: _HalfRing(Tokens.of(context).color.text), size: Size.infinite),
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

/// The unread dot: a turn ended that you have not opened (§3.2).
class UnreadDot extends StatelessWidget {
  const UnreadDot({super.key, this.size = 9});
  final double size;

  @override
  Widget build(BuildContext context) =>
      Dot(Tokens.of(context).color.inverse, size: size, semanticLabel: L10n.of(context).messagesUnread);
}

// --- Controls of solid cards ------------------------------------------------

enum PillKind {
  /// Inverse: the one main button.
  filled,

  /// A Border stroke.
  outlined,

  /// Outlined, its words in Danger: it gives away access or trust.
  danger,

  /// Not yet: Chip's fill, TextSecondary.
  disabled,
}

/// A rounded button of a solid card or a sheet. Its words never get cut:
/// they wrap and the button grows (§11).
class PillButton extends StatelessWidget {
  const PillButton({
    super.key,
    required this.label,
    required this.onTap,
    this.kind = PillKind.outlined,
    this.icon,
    this.height = 48,
    this.fontSize = 15,
    this.weight = FontWeight.w500,
    this.side = 16,
  });

  final String label;
  final VoidCallback? onTap;
  final PillKind kind;
  final PhIcon? icon;
  final double height, fontSize, side;
  final FontWeight weight;

  TextStyle _style(Tokens t) {
    final color = switch (kind) {
      PillKind.filled => t.color.onInverse,
      PillKind.danger => t.color.danger,
      PillKind.disabled => t.color.textSecondary,
      PillKind.outlined => t.color.text,
    };
    return t.body.copyWith(
      fontSize: fontSize,
      fontWeight: kind == PillKind.outlined ? FontWeight.w400 : weight,
      color: color,
      height: 1.3,
    );
  }

  double get _iconSize => fontSize + 1;

  /// How wide it is on one line.
  double naturalWidth(BuildContext context) {
    final t = Tokens.of(context);
    return _width(context, TextSpan(text: label, style: _style(t))) + 2 * side + (icon == null ? 0 : _iconSize + 8) + 2;
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = _style(t);
    final enabled = onTap != null && kind != PillKind.disabled;
    final shape = StadiumBorder(
      side: kind == PillKind.outlined || kind == PillKind.danger ? BorderSide(color: t.color.border) : BorderSide.none,
    );
    return Semantics(
      button: true,
      enabled: enabled,
      child: Material(
        type: MaterialType.button,
        color: switch (kind) {
          PillKind.filled => t.color.inverse,
          PillKind.disabled => t.chip,
          _ => Colors.transparent,
        },
        shape: shape,
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: enabled ? onTap : null,
          child: ConstrainedBox(
            constraints: BoxConstraints(minHeight: height),
            child: Padding(
              padding: EdgeInsets.symmetric(horizontal: side, vertical: 6),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.center,
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (icon != null) ...[
                    PhIconView(icon!, size: _iconSize, color: style.color),
                    const SizedBox(width: 8),
                  ],
                  Flexible(
                    child: Text(label, style: style, textAlign: TextAlign.center),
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

/// Buttons side by side, equally wide; above one another when their words
/// do not fit side by side (§11).
class PillRow extends StatelessWidget {
  const PillRow({super.key, required this.children, this.gap = 8});
  final List<PillButton> children;
  final double gap;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      final widest = children.map((b) => b.naturalWidth(context)).reduce(math.max);
      final side = widest * children.length + gap * (children.length - 1) <= box.maxWidth;
      if (side) {
        return Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (var i = 0; i < children.length; i++) ...[
              if (i > 0) SizedBox(width: gap),
              Expanded(child: children[i]),
            ],
          ],
        );
      }
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < children.length; i++) ...[if (i > 0) SizedBox(height: gap), children[i]],
        ],
      );
    },
  );
}

/// A monospace block in Page on a solid card: a key, a fingerprint, a
/// command.
class WellBlock extends StatelessWidget {
  const WellBlock({super.key, required this.child, this.padding = const EdgeInsets.fromLTRB(12, 10, 12, 10)});
  final Widget child;
  final EdgeInsets padding;

  @override
  Widget build(BuildContext context) => Container(
    width: double.infinity,
    padding: padding,
    decoration: BoxDecoration(color: Tokens.of(context).page, borderRadius: BorderRadius.circular(14)),
    child: child,
  );
}

/// A rounded rectangle's outline in dashes: the "n more" chip (§3.3).
class DashedBorder extends ShapeBorder {
  const DashedBorder({required this.color, this.dash = 4, this.gap = 3});
  final Color color;
  final double dash, gap;

  @override
  EdgeInsetsGeometry get dimensions => const EdgeInsets.all(1);

  @override
  Path getInnerPath(Rect rect, {TextDirection? textDirection}) => getOuterPath(rect.deflate(1));

  @override
  Path getOuterPath(Rect rect, {TextDirection? textDirection}) =>
      Path()..addRRect(RRect.fromRectAndRadius(rect, Radius.circular(rect.height / 2)));

  @override
  void paint(Canvas canvas, Rect rect, {TextDirection? textDirection}) {
    final path = getOuterPath(rect.deflate(.5));
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1;
    for (final metric in path.computeMetrics()) {
      for (var d = 0.0; d < metric.length; d += dash + gap) {
        canvas.drawPath(metric.extractPath(d, math.min(d + dash, metric.length)), paint);
      }
    }
  }

  @override
  ShapeBorder scale(double t) => this;
}

// --- Moving rows (§3.1, §12) ------------------------------------------------

/// Slides its child from where it was laid out last time to where it is now,
/// instead of jumping: the rows of a list that reordered. [area] is the box
/// the rows are laid out in. With reduced motion it jumps (§12).
class Mover extends StatefulWidget {
  const Mover({super.key, required this.area, required this.child});
  final GlobalKey area;
  final Widget child;

  @override
  State<Mover> createState() => _MoverState();
}

class _MoverState extends State<Mover> with SingleTickerProviderStateMixin {
  late final _move = AnimationController(vsync: this, duration: const Duration(milliseconds: 300), value: 1);
  double _from = 0;
  double? _top;

  double get _shift => _from * (1 - Curves.easeOutCubic.transform(_move.value));

  void _measure(Duration _) {
    if (!mounted) return;
    final me = context.findRenderObject();
    final area = widget.area.currentContext?.findRenderObject();
    if (me is! RenderBox || area is! RenderBox || !me.attached || !me.hasSize || !area.attached) return;
    final top = me.localToGlobal(Offset.zero, ancestor: area).dy;
    final was = _top;
    _top = top;
    if (was == null || (was - top).abs() < .5) return;
    if (MediaQuery.disableAnimationsOf(context)) {
      _move.value = 1;
      return;
    }
    _from = was - top + _shift;
    _move.forward(from: 0);
  }

  @override
  void dispose() {
    _move.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    WidgetsBinding.instance.addPostFrameCallback(_measure);
    return AnimatedBuilder(
      animation: _move,
      builder: (context, child) => Transform.translate(offset: Offset(0, _shift), child: child),
      child: widget.child,
    );
  }
}
