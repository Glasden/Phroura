import 'dart:math' as math;

import 'package:markdown/markdown.dart' as md;
import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/prompt.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'session_bits.dart';

/// A waiting card's measures (DESIGN-mobile §3.3, canvas D1, E2, I9).
abstract final class CardSize {
  static const radius = 26.0;
  static const padding = 14.0;
  static const gap = 12.0;

  /// Between cards, and between the last card and the rows.
  static const below = 8.0;

  static const foldedRadius = 22.0;
  static const foldedHeight = 60.0;

  static const chipHeight = 40.0;
  static const chipGap = 8.0;

  /// The question: larger alone, a step smaller under the box's excerpt.
  static const question = 19.0;
  static const questionUnderBlock = 16.0;

  /// The excerpt of the box or of the plan shows this many lines.
  static const excerptLines = 3;
}

/// The lines of a box worth showing (§3.3): no blank lines, no rules, the
/// common indent taken off. Untrusted text.
List<String> boxLines(List<String> frame) {
  bool rule(String s) => s.runes.every((c) => c == 0x20 || (c >= 0x2500 && c <= 0x257F));
  final lines = [
    for (final raw in frame)
      if (raw.trim().isNotEmpty && !rule(raw.trim())) plain(raw).trimRight(),
  ];
  final indent = lines
      .map((s) => s.length - s.trimLeft().length)
      .fold<int?>(null, (a, b) => a == null ? b : math.min(a, b));
  return [for (final s in lines) s.substring(indent ?? 0)];
}

/// The plan's start as blocks (§6.2: Markdown; links are only their words).
List<(String, bool)> planBlocks(String plan, {int max = 6}) {
  final nodes = md.Document().parseLines(plain(plan).split('\n'));
  final out = <(String, bool)>[];
  for (final n in nodes) {
    if (out.length >= max) break;
    if (n is! md.Element) continue;
    final heading = RegExp(r'^h[1-6]$').hasMatch(n.tag);
    if (n.tag == 'ul' || n.tag == 'ol') {
      var i = 1;
      for (final li in n.children ?? const <md.Node>[]) {
        out.add(('${n.tag == 'ol' ? '${i++}.' : '•'} ${oneLine(li.textContent)}', false));
      }
    } else {
      out.add((oneLine(n.textContent), heading));
    }
  }
  return out.where((b) => b.$1.isNotEmpty).toList();
}

/// The plan's title, for a folded card.
String planTitle(String plan) {
  final blocks = planBlocks(plan, max: 1);
  return blocks.isEmpty ? '' : blocks.first.$1;
}

/// A session that waits, as a glass card lit in kiln red (§3.3): its avatar
/// and title, how long it has waited, what it asks, and the options. Tapping
/// the card opens the conversation; an option opens the panel with it
/// chosen, and sends nothing.
class WaitingCard extends StatelessWidget {
  const WaitingCard({super.key, required this.session, required this.onOpen, required this.onOption, this.motion});

  final SessionView session;
  final VoidCallback onOpen;
  final ValueChanged<int> onOption;

  /// The scroll position: the glass is drawn where the card is (Glass.motion).
  final Listenable? motion;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final s = session;
    final p = s.prompt;
    final excerpt = p == null
        ? null
        : p.plan != null
        ? _PlanExcerpt(p.plan!)
        : boxLines(p.frame).isNotEmpty
        ? _BoxExcerpt(boxLines(p.frame))
        : null;
    final sub = [
      oneLine(s.project),
      if (p?.kind == WaitKind.permission) l.messagesNeedsApproval,
      waited(l, s.waitingSince, now),
    ].join(' · ');
    final minutes = RegExp(r'\d+').firstMatch(waited(l, s.waitingSince, now))?.group(0);
    final secondary = t.caption.copyWith(color: t.color.textSecondary);
    return Semantics(
      container: true,
      label: l.messagesCardsLabel,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onOpen,
        child: Glass(
          radius: CardSize.radius,
          warm: true,
          motion: motion,
          padding: const EdgeInsets.all(CardSize.padding),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  SessionAvatar.card(agent: s.agent),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          oneLine(s.title),
                          style: t.body.copyWith(fontWeight: FontWeight.w600, height: 1.35),
                          maxLines: 1,
                          softWrap: false,
                          overflow: TextOverflow.ellipsis,
                        ),
                        const SizedBox(height: 1),
                        Text.rich(
                          TextSpan(
                            style: secondary,
                            children: spansWith(sub, {
                              if (minutes != null)
                                ' $minutes ': secondary
                                    .merge(t.monoText(12.5, height: 1.4))
                                    .copyWith(color: t.color.textSecondary),
                            }),
                          ),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ],
                    ),
                  ),
                ],
              ),
              if (excerpt != null) ...[const SizedBox(height: CardSize.gap), excerpt],
              if (p != null) ...[
                const SizedBox(height: CardSize.gap),
                Text(
                  oneLine(p.question),
                  style: t.body.copyWith(
                    fontSize: excerpt == null ? CardSize.question : CardSize.questionUnderBlock,
                    fontWeight: FontWeight.w500,
                    height: 1.35,
                  ),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
                if (p.options.isNotEmpty) ...[
                  const SizedBox(height: CardSize.gap),
                  OptionsRow(options: p.options, onOption: onOption, onMore: onOpen),
                ],
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// A waiting card folded to one line (§3.5, several waiting): avatar, title,
/// question, how long, and the arrow that unfolds it.
class FoldedCard extends StatelessWidget {
  const FoldedCard({super.key, required this.session, required this.onTap, this.motion});
  final SessionView session;
  final VoidCallback onTap;
  final Listenable? motion;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final s = session;
    final p = s.prompt;
    final lines = p == null ? const <String>[] : boxLines(p.frame);
    final what = p == null
        ? l.messagesStateWaiting
        : p.plan != null
        ? l.messagesPlan(planTitle(p.plan!))
        : lines.isEmpty
        ? oneLine(p.question)
        : '${oneLine(p.question)} · ${oneLine(lines.length > 1 ? lines[1] : lines[0])}';
    return Semantics(
      button: true,
      expanded: false,
      hint: l.messagesExpand,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Glass(
          radius: CardSize.foldedRadius,
          warm: true,
          motion: motion,
          child: ConstrainedBox(
            constraints: const BoxConstraints(minHeight: CardSize.foldedHeight),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(12, 8, 14, 8),
              child: Row(
                children: [
                  SessionAvatar.folded(agent: s.agent),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          oneLine(s.title),
                          style: t.control.copyWith(fontWeight: FontWeight.w600),
                          maxLines: 1,
                          softWrap: false,
                          overflow: TextOverflow.ellipsis,
                        ),
                        const SizedBox(height: 1),
                        Text(
                          what,
                          style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary),
                          maxLines: 1,
                          softWrap: false,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Text(waitedShort(l, s.waitingSince, now), style: t.figures.copyWith(color: t.color.textSecondary)),
                  const SizedBox(width: 12),
                  PhIconView(PhIcon.chevronDown, size: 16, color: t.color.textSecondary),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// The options that fit in one row, in their order; the rest fold into a
/// dashed "n more" (§3.3). An option's words are never cut (§11): one that
/// does not fit whole goes into the fold with the ones after it.
class OptionsRow extends StatelessWidget {
  const OptionsRow({super.key, required this.options, required this.onOption, required this.onMore});
  final List<PromptOption> options;
  final ValueChanged<int> onOption;
  final VoidCallback onMore;

  static const _side = 15.0, _moreRight = 13.0, _moreIcon = 14.0, _moreGap = 4.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final style = t.body.copyWith(fontSize: 14.5, height: 1.35);
    final moreStyle = style.copyWith(color: t.color.textSecondary);
    double width(String s, TextStyle st) => textWidth(context, TextSpan(text: s, style: st));

    String moreLabel(int rest, int shown) =>
        shown == 0 ? l.messagesAllOptions('$rest') : l.messagesMoreOptions('$rest');
    double moreWidth(int rest, int shown) =>
        width(moreLabel(rest, shown), moreStyle) + _side + _moreRight + _moreGap + _moreIcon + 2;

    return LayoutBuilder(
      builder: (context, box) {
        final labels = [for (final o in options) oneLine(o.label)];
        var used = 0.0, shown = 0;
        for (var i = 0; i < labels.length; i++) {
          final w = width(labels[i], style) + 2 * _side + 2;
          final rest = labels.length - i - 1;
          final need =
              used + (i > 0 ? CardSize.chipGap : 0) + w + (rest > 0 ? CardSize.chipGap + moreWidth(rest, i + 1) : 0);
          if (need > box.maxWidth) break;
          used += (i > 0 ? CardSize.chipGap : 0) + w;
          shown++;
        }
        final rest = labels.length - shown;
        return Wrap(
          spacing: CardSize.chipGap,
          runSpacing: CardSize.chipGap,
          children: [
            for (var i = 0; i < shown; i++)
              _Chip(
                onTap: () => onOption(i),
                child: Text(labels[i], style: style),
              ),
            if (rest > 0)
              _Chip(
                dashed: true,
                onTap: onMore,
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Flexible(child: Text(moreLabel(rest, shown), style: moreStyle)),
                    const SizedBox(width: _moreGap),
                    PhIconView(PhIcon.chevronRight, size: _moreIcon, color: t.color.textSecondary),
                  ],
                ),
              ),
          ],
        );
      },
    );
  }
}

class _Chip extends StatelessWidget {
  const _Chip({required this.child, required this.onTap, this.dashed = false});
  final Widget child;
  final VoidCallback onTap;
  final bool dashed;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Material(
      type: MaterialType.button,
      color: dashed ? Colors.transparent : t.chip,
      shape: dashed ? DashedBorder(color: t.color.border) : StadiumBorder(side: BorderSide(color: t.color.border)),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: CardSize.chipHeight),
          child: Padding(
            padding: EdgeInsets.fromLTRB(OptionsRow._side, 8, dashed ? OptionsRow._moreRight : OptionsRow._side, 8),
            child: Align(widthFactor: 1, child: child),
          ),
        ),
      ),
    );
  }
}

/// A solid block that shows the start of something long and fades out at
/// its foot when there is more (§3.3).
class _Excerpt extends StatelessWidget {
  const _Excerpt({required this.children, required this.lineHeight, required this.truncated, required this.radius});
  final List<Widget> children;
  final double lineHeight;
  final bool truncated;
  final double radius;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final max = MediaQuery.textScalerOf(context).scale(lineHeight) * CardSize.excerptLines;
    Widget block = Container(
      width: double.infinity,
      padding: const EdgeInsets.fromLTRB(12, 9, 12, 9),
      decoration: BoxDecoration(color: t.color.base, borderRadius: BorderRadius.circular(radius)),
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: max),
        child: SingleChildScrollView(
          physics: const NeverScrollableScrollPhysics(),
          child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: children),
        ),
      ),
    );
    if (truncated) {
      block = ShaderMask(
        blendMode: BlendMode.dstIn,
        shaderCallback: (r) => LinearGradient(
          begin: Alignment.topCenter,
          end: Alignment.bottomCenter,
          stops: const [.5, 1],
          colors: [t.color.text, t.color.text.withValues(alpha: 0)],
        ).createShader(r),
        child: block,
      );
    }
    return block;
  }
}

/// How many lines [texts] take at [width], roughly (no hanging indent).
int _visualLines(BuildContext context, List<String> texts, TextStyle style, double width) {
  var n = 0;
  for (final s in texts) {
    final tp = TextPainter(
      text: TextSpan(text: s, style: DefaultTextStyle.of(context).style.merge(style)),
      textDirection: TextDirection.ltr,
      textScaler: MediaQuery.textScalerOf(context),
    )..layout(maxWidth: math.max(1, width));
    n += tp.computeLineMetrics().length;
    tp.dispose();
  }
  return n;
}

/// The box's upper part on a permission card: the first lines, in the
/// terminal's monospace, wrapping with a hanging indent (§3.3, §6.2).
class _BoxExcerpt extends StatelessWidget {
  const _BoxExcerpt(this.lines);
  final List<String> lines;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = t.monoText(12, height: 1.55);
    final shown = lines.take(CardSize.excerptLines).toList();
    return LayoutBuilder(
      builder: (context, box) {
        final truncated =
            lines.length > shown.length ||
            _visualLines(context, shown, style, box.maxWidth - 24) > CardSize.excerptLines;
        return _Excerpt(
          radius: 16,
          lineHeight: 12 * 1.55,
          truncated: truncated,
          children: [for (final s in shown) HangingText(s, style: style)],
        );
      },
    );
  }
}

/// The plan's start on a card that asks to approve it (§3.3, §6.2).
class _PlanExcerpt extends StatelessWidget {
  const _PlanExcerpt(this.plan);
  final String plan;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final body = t.callout.copyWith(height: 1.5, color: t.color.textSecondary);
    final head = body.copyWith(fontWeight: FontWeight.w600, color: t.color.text);
    final blocks = planBlocks(plan);
    return LayoutBuilder(
      builder: (context, box) {
        final truncated =
            _visualLines(context, [for (final b in blocks) b.$1], body, box.maxWidth - 24) > CardSize.excerptLines;
        return _Excerpt(
          radius: 14,
          lineHeight: 13.5 * 1.5,
          truncated: truncated,
          children: [for (final (text, heading) in blocks) Text(text, style: heading ? head : body)],
        );
      },
    );
  }
}
