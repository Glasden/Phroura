import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/controls.dart';
import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/prompt.dart';
import '../../state/store.dart';
import '../../theme/glass_style.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';

/// The most a form's text holds (protocol §6.14: each at most 2000
/// characters): the limit its untrusted words are cleaned to.
const formTextMost = 2000;

/// A tab's label, read off the screen.
const tabLabelMost = 64;

/// The panel's measures (DESIGN-mobile §6, canvas D4 and the I row).
abstract final class PanelSize {
  static const radius = 34.0;
  static const side = 18.0;
  static const top = 10.0;
  static const bottom = 18.0;

  /// Between the panel's parts.
  static const gap = 12.0;
  static const grip = Size(36, 5);

  /// The status line's text, and the room its 44-tall "later" takes.
  static const statusLine = 20.0;

  static const optionRadius = 18.0;
  static const optionHeight = 52.0;
  static const optionHeightDetailed = 62.0;
  static const optionGap = 8.0;
  static const indicator = 22.0;
  static const tickRadius = 7.0;

  static const fieldHeight = 48.0;
  static const fieldRadius = 18.0;
  static const buttonHeight = 54.0;
  static const keyHeight = 48.0;
  static const keyRadius = 14.0;

  static const blockRadius = 16.0;
  static const tabHeight = 30.0;

  /// The capsules over the input (§5.4).
  static const chipHeight = 38.0;
}

/// One choice (§6.1, §6.4): a row, a radio or a box at its end. Selected is
/// an Inverse outline and a tick; a box shows a spinner while its tick goes
/// to the terminal.
class OptionRow extends StatelessWidget {
  const OptionRow({
    super.key,
    required this.option,
    required this.selected,
    required this.multi,
    this.syncing = false,
    this.onTap,
  });

  final PromptOption option;
  final bool selected, multi, syncing;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final s = GlassStyle.of(context);
    final detail = option.description == null ? '' : TextSafe.block(option.description!, formTextMost);
    final detailed = detail.isNotEmpty;
    final title = t.body.copyWith(
      fontSize: detailed ? 16 : 15.5,
      fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
      height: 1.4,
    );
    return Semantics(
      checked: selected,
      inMutuallyExclusiveGroup: !multi,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          constraints: BoxConstraints(minHeight: detailed ? PanelSize.optionHeightDetailed : PanelSize.optionHeight),
          padding: EdgeInsets.symmetric(horizontal: 14, vertical: detailed ? 10 : 13),
          decoration: BoxDecoration(
            color: selected ? s.lens : t.chip,
            borderRadius: BorderRadius.circular(PanelSize.optionRadius),
            border: Border.all(color: selected ? t.color.inverse : t.color.border, width: selected ? 1.5 : 1),
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(TextSafe.line(option.label, formTextMost), style: title),
                    if (detailed) ...[
                      const SizedBox(height: 2),
                      Text(detail, style: t.callout.copyWith(fontSize: 13, height: 1.4, color: t.color.textSecondary)),
                    ],
                  ],
                ),
              ),
              const SizedBox(width: 12),
              _indicator(t),
            ],
          ),
        ),
      ),
    );
  }

  Widget _indicator(Tokens t) {
    final shape = multi ? BorderRadius.circular(PanelSize.tickRadius) : BorderRadius.circular(PanelSize.indicator);
    if (syncing) {
      return Container(
        width: PanelSize.indicator,
        height: PanelSize.indicator,
        decoration: BoxDecoration(
          borderRadius: shape,
          border: Border.all(color: t.color.border, width: 1.5),
        ),
        alignment: Alignment.center,
        child: const Spinner(size: 11),
      );
    }
    if (selected) {
      return Container(
        width: PanelSize.indicator,
        height: PanelSize.indicator,
        decoration: BoxDecoration(color: t.color.inverse, borderRadius: shape),
        alignment: Alignment.center,
        child: PhIconView(PhIcon.check, size: 14, color: t.color.onInverse),
      );
    }
    return Container(
      width: PanelSize.indicator,
      height: PanelSize.indicator,
      decoration: BoxDecoration(
        borderRadius: shape,
        border: Border.all(color: t.color.border, width: 1.5),
      ),
    );
  }
}

/// The panel's one button that sends (§6.1). Filled is Inverse; otherwise
/// it shows disabled. [arming] fades a filled button in from the disabled
/// look (DESIGN §3.2 rule 8). Its words wrap, never cut (§11).
class MainButton extends StatelessWidget {
  const MainButton({
    super.key,
    required this.label,
    this.icon,
    this.onTap,
    this.filled = true,
    this.busy = false,
    this.arming = 1,
  });

  final String label;
  final PhIcon? icon;
  final VoidCallback? onTap;
  final bool filled, busy;
  final double arming;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final c = t.color;
    final k = filled ? arming.clamp(0.0, 1.0) : 0.0;
    final bg = Color.lerp(t.chip, c.inverse, k)!;
    final fg = Color.lerp(c.textSecondary, c.onInverse, k)!;
    final edge = Color.lerp(c.border, c.border.withValues(alpha: 0), k)!;
    final style = t.body.copyWith(
      fontSize: 16,
      height: 1.3,
      color: fg,
      fontWeight: k > .5 ? FontWeight.w600 : FontWeight.w500,
    );
    return Semantics(
      button: true,
      enabled: onTap != null,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          constraints: const BoxConstraints(minHeight: PanelSize.buttonHeight),
          padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 10),
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(PanelSize.buttonHeight / 2),
            border: Border.all(color: edge),
          ),
          alignment: Alignment.center,
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (busy) ...[
                filled ? Spinner(size: 15, stroke: 2, color: fg) : Spinner(size: 13, color: c.textMuted),
                const SizedBox(width: 8),
              ],
              Flexible(
                child: Text(label, textAlign: TextAlign.center, style: style),
              ),
              if (icon != null && !busy) ...[const SizedBox(width: 8), PhIconView(icon!, size: 18, color: fg)],
            ],
          ),
        ),
      ),
    );
  }
}

/// A plain button on the panel: Esc, a cursor key.
class PlainButton extends StatelessWidget {
  const PlainButton({
    super.key,
    required this.child,
    this.onTap,
    this.height = PanelSize.buttonHeight,
    this.radius = PanelSize.buttonHeight / 2,
    this.semanticLabel,
  });

  final Widget child;
  final VoidCallback? onTap;
  final double height, radius;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      enabled: onTap != null,
      label: semanticLabel,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Opacity(
          opacity: onTap == null ? .5 : 1,
          child: Container(
            constraints: BoxConstraints(minHeight: height),
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            decoration: BoxDecoration(
              color: t.chip,
              borderRadius: BorderRadius.circular(radius),
              border: Border.all(color: t.color.border),
            ),
            alignment: Alignment.center,
            child: DefaultTextStyle.merge(
              textAlign: TextAlign.center,
              style: t.body.copyWith(fontWeight: FontWeight.w500, height: 1.3),
              child: child,
            ),
          ),
        ),
      ),
    );
  }
}

/// Why nothing was pressed (§6.5): a solid block on top of the panel, in
/// the text's own colors, never kiln red.
class PanelNotice extends StatelessWidget {
  const PanelNotice({super.key, required this.icon, required this.title, this.body});
  final PhIcon icon;
  final String title;
  final String? body;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      liveRegion: true,
      container: true,
      child: DecoratedBox(
        decoration: BoxDecoration(color: t.color.base, borderRadius: BorderRadius.circular(PanelSize.blockRadius)),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(padding: const EdgeInsets.only(top: 1), child: PhIconView(icon, size: 18)),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(title, style: t.body.copyWith(fontSize: 14.5, fontWeight: FontWeight.w600, height: 1.45)),
                    if (body != null) ...[
                      const SizedBox(height: 2),
                      Text(body!, style: t.callout.copyWith(fontSize: 13, height: 1.45, color: t.color.textSecondary)),
                    ],
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Several questions: one chip each, ticked when answered, a lens on the
/// current one; Submit last (§6.4). Shown only, not tappable.
class PromptTabsRow extends StatelessWidget {
  const PromptTabsRow(this.tabs, {super.key});
  final List<PromptTab> tabs;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final s = GlassStyle.of(context);
    final style = t.callout.copyWith(fontSize: 13, height: 1.3);
    return Semantics(
      container: true,
      label: L10n.of(context).answerTabsLabel,
      child: Wrap(
        spacing: 6,
        runSpacing: 6,
        children: [
          for (final tab in tabs)
            Container(
              height: PanelSize.tabHeight,
              padding: EdgeInsets.fromLTRB(
                tab.state == TabState.done ? 9 : 12,
                0,
                tab.state == TabState.done ? 11 : 12,
                0,
              ),
              decoration: BoxDecoration(
                color: switch (tab.state) {
                  TabState.done => t.chip,
                  TabState.current => s.lens,
                  TabState.todo => null,
                },
                borderRadius: BorderRadius.circular(PanelSize.tabHeight / 2),
                border: tab.state == TabState.todo ? Border.all(color: t.color.border) : null,
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (tab.state == TabState.done) ...[
                    PhIconView(PhIcon.check, size: 14, color: t.color.textSecondary),
                    const SizedBox(width: 5),
                  ],
                  Text(
                    TextSafe.line(tab.label, tabLabelMost),
                    style: tab.state == TabState.current
                        ? style.copyWith(fontWeight: FontWeight.w600)
                        : style.copyWith(color: t.color.textSecondary),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}

/// A capsule in the row over the chat's input (§5.4), glass, 38 tall and 44
/// to the finger (§1 principle 5).
class PanelCapsule extends StatelessWidget {
  const PanelCapsule({super.key, required this.child, this.warm = false, this.onTap, this.padding});
  final Widget child;
  final bool warm;
  final VoidCallback? onTap;
  final EdgeInsets? padding;

  @override
  Widget build(BuildContext context) {
    Widget pane(ValueListenable<double>? lift) => SizedBox(
      height: Floating.target,
      child: Center(
        child: Glass(
          radius: PanelSize.chipHeight / 2,
          warm: warm,
          lift: lift,
          child: SizedBox(
            height: PanelSize.chipHeight,
            child: Padding(
              padding: padding ?? const EdgeInsets.fromLTRB(12, 0, 13, 0),
              child: Row(mainAxisSize: MainAxisSize.min, children: [child]),
            ),
          ),
        ),
      ),
    );
    if (onTap == null) return pane(null);
    return Pressable(onTap: onTap, builder: (context, lift) => pane(lift));
  }
}

/// The panel folded by "later" (§6.1): a capsule over the input, kiln-lit
/// like the panel; tapping it opens the panel again.
class LaterChip extends StatelessWidget {
  const LaterChip({super.key, required this.kind, required this.onTap});
  final WaitKind kind;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final dialog = kind == WaitKind.dialog;
    final words = switch (kind) {
      WaitKind.question => l.answerStatusQuestion,
      WaitKind.permission => l.answerStatusPermission,
      WaitKind.dialog => l.answerDialogStatus,
    };
    return Semantics(
      button: true,
      label: l.answerReopen,
      child: PanelCapsule(
        warm: !dialog,
        onTap: onTap,
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Dot(dialog ? t.color.textSecondary : t.color.accentDot),
            const SizedBox(width: 7),
            Text(words, style: t.callout.copyWith(fontSize: 13, height: 1.3)),
            const SizedBox(width: 6),
            PhIconView(PhIcon.chevronUp, size: 14, color: t.color.textSecondary),
          ],
        ),
      ),
    );
  }
}

/// "Answered elsewhere" (§6.5): the panel folded away because the box went
/// before it was answered here. The chat page takes it away after a while.
class PromptGoneChip extends StatelessWidget {
  const PromptGoneChip({super.key});

  /// How long it stays.
  static const shown = Duration(seconds: 4);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      liveRegion: true,
      child: PanelCapsule(
        padding: const EdgeInsets.fromLTRB(12, 0, 15, 0),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            const PhIconView(PhIcon.circleCheck, size: 16),
            const SizedBox(width: 8),
            Text(L10n.of(context).answerElsewhere, style: t.callout.copyWith(fontSize: 13, height: 1.3)),
          ],
        ),
      ),
    );
  }
}

/// A question answered, in the conversation (§6.3): to the right, outlined,
/// not filled, so it reads apart from what the user typed. The chat page
/// draws it from the transcript's tool result, wherever it was answered.
class PromptAnsweredBubble extends StatelessWidget {
  const PromptAnsweredBubble({super.key, required this.question, required this.answer});

  /// Untrusted text, both.
  final String question, answer;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final small = t.caption.copyWith(color: t.color.textMuted);
    return Align(
      alignment: Alignment.centerRight,
      child: FractionallySizedBox(
        widthFactor: .8,
        alignment: Alignment.centerRight,
        child: Align(
          alignment: Alignment.centerRight,
          child: Container(
            padding: const EdgeInsets.fromLTRB(14, 9, 14, 10),
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(20),
              border: Border.all(color: t.color.border),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    PhIconView(PhIcon.check, size: 13, color: t.color.textMuted),
                    const SizedBox(width: 6),
                    Flexible(
                      child: Text(
                        L10n.of(context).answerAnsweredBubble(TextSafe.line(question, formTextMost)),
                        style: small,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 2),
                Text(
                  TextSafe.block(answer, formTextMost),
                  style: t.body.copyWith(fontSize: 15.5, fontWeight: FontWeight.w500, height: 1.4),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// The session's prompt kind now, for [LaterChip] callers that hold only
/// the session.
WaitKind? promptKindOf(BuildContext context, String sessionId) =>
    StoreScope.of(context).prompts.current(sessionId)?.kind;
