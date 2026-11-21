import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/sub_page.dart';
import '../../ui/switch.dart';
import '../messages/session_bits.dart';

// What the settings pages share (DESIGN-mobile §14.1, §14.2, canvas G row):
// solid Surface groups with their names outside, rows, buttons, the
// danger action and its second confirmation, and the page around them.

/// The settings pages' measures.
abstract final class SettingsSize {
  /// A group of rows, and a card of its own (the server, the key).
  static const groupRadius = 20.0;
  static const cardRadius = 22.0;
  static const cardPadding = 14.0;

  /// A row, and a row of "about".
  static const row = 58.0;
  static const aboutRow = 50.0;
  static const rowIcon = 19.0;

  /// A group's name: from the screen's edge, and above it.
  static const labelSide = 32.0;
  static const labelTop = 22.0;

  /// A button in a card, and the small one at a row's end.
  static const button = 40.0;
  static const smallButton = 36.0;

  /// The space under the last group.
  static const bottom = 48.0;
}

/// A settings page: [children] in a list under the top fade with the back
/// button and [title] (§14.1). The home page has no title in the fade: it
/// carries its large title in the list.
class SettingsScaffold extends StatelessWidget {
  const SettingsScaffold({
    super.key,
    required this.children,
    this.title,
    this.contentTop = SubPageTop.contentTop,
    this.fade = SubPageTop.fadeHeight,
    this.solid = .55,
    this.controller,
  });

  final List<Widget> children;
  final String? title;
  final double contentTop, fade, solid;
  final ScrollController? controller;

  @override
  Widget build(BuildContext context) {
    final pad = MediaQuery.paddingOf(context);
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            ListView(
              controller: controller,
              padding: EdgeInsets.only(top: pad.top + contentTop, bottom: pad.bottom + SettingsSize.bottom),
              children: children,
            ),
            Positioned(
              top: 0,
              left: 0,
              right: 0,
              child: SubPageTop(title: title, fade: fade, solid: solid),
            ),
          ],
        ),
      ),
    );
  }
}

/// A group's name, outside its card: a line of small TextMuted.
class GroupLabel extends StatelessWidget {
  const GroupLabel(this.text, {super.key, this.top = SettingsSize.labelTop, this.bottom = 8});
  final String text;
  final double top, bottom;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: EdgeInsets.fromLTRB(SettingsSize.labelSide, top, SettingsSize.labelSide, bottom),
      child: Semantics(
        header: true,
        child: Text(
          text,
          style: t.callout.copyWith(fontSize: 13, fontWeight: FontWeight.w500, color: t.color.textMuted),
        ),
      ),
    );
  }
}

/// Small print under a group.
class GroupNote extends StatelessWidget {
  const GroupNote(this.text, {super.key, this.top = 8});
  final String text;
  final double top;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: EdgeInsets.fromLTRB(SettingsSize.labelSide, top, SettingsSize.labelSide, 0),
      child: Text(text, style: t.caption.copyWith(height: 1.5, color: t.color.textMuted)),
    );
  }
}

/// Rows in one solid Surface card, a hairline between them.
class SettingsGroup extends StatelessWidget {
  const SettingsGroup({super.key, required this.children});
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Container(
      margin: const EdgeInsets.symmetric(horizontal: Space.card),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(SettingsSize.groupRadius)),
      clipBehavior: Clip.antiAlias,
      child: Material(
        type: MaterialType.transparency,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var i = 0; i < children.length; i++)
              i == 0
                  ? children[i]
                  : DecoratedBox(
                      decoration: BoxDecoration(
                        border: Border(top: BorderSide(color: t.color.hairline)),
                      ),
                      child: children[i],
                    ),
          ],
        ),
      ),
    );
  }
}

/// A solid Surface card of its own: paragraphs, a key, a timeline.
class SettingsCard extends StatelessWidget {
  const SettingsCard({
    super.key,
    required this.children,
    this.gap = 10,
    this.padding = const EdgeInsets.all(SettingsSize.cardPadding),
    this.top = 0,
    this.semanticLabel,
  });
  final List<Widget> children;
  final double gap, top;
  final EdgeInsets padding;
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      container: true,
      label: semanticLabel,
      child: Container(
        margin: EdgeInsets.fromLTRB(Space.card, top, Space.card, 0),
        padding: padding,
        decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(SettingsSize.cardRadius)),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var i = 0; i < children.length; i++) ...[if (i > 0) SizedBox(height: gap), children[i]],
          ],
        ),
      ),
    );
  }
}

/// A row of a group: an icon, its name and a line about it, and at its end
/// a control, a state, or the arrow of a sub-page.
class SettingsRow extends StatelessWidget {
  const SettingsRow({
    super.key,
    required this.title,
    this.icon,
    this.leading,
    this.subtitle,
    this.trailing,
    this.onTap,
    this.chevron = false,
    this.minHeight = SettingsSize.row,
    this.stackWhenLarge = false,
  });

  final PhIcon? icon;

  /// In the icon's place, as wide: a server's mark (§16.5).
  final Widget? leading;
  final String title;

  /// At large text sizes [trailing] goes under the words instead of
  /// squeezing them into a narrow column (§11): a button or a state, not a
  /// switch.
  final bool stackWhenLarge;

  /// A line of TextMuted under the name: a String, or a widget of its own.
  final Object? subtitle;
  final Widget? trailing;
  final VoidCallback? onTap;

  /// Opens a sub-page.
  final bool chevron;
  final double minHeight;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final gap = icon == null && leading == null ? 12.0 : 14.0;
    final sub = subtitle;
    final below = stackWhenLarge && trailing != null && largeText(context);
    final row = ConstrainedBox(
      constraints: BoxConstraints(minHeight: minHeight),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 9),
        child: Row(
          children: [
            if (icon != null) ...[
              PhIconView(icon!, size: SettingsSize.rowIcon, color: t.color.textSecondary),
              SizedBox(width: gap),
            ] else if (leading != null) ...[
              SizedBox(
                width: SettingsSize.rowIcon,
                child: Center(child: leading),
              ),
              SizedBox(width: gap),
            ],
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(title, style: t.body),
                  if (sub != null) ...[
                    const SizedBox(height: 2),
                    sub is Widget
                        ? sub
                        : Text('$sub', style: t.caption.copyWith(height: 1.45, color: t.color.textMuted)),
                  ],
                  if (below) ...[const SizedBox(height: 6), trailing!],
                ],
              ),
            ),
            if (trailing != null && !below) ...[SizedBox(width: gap), trailing!],
            if (chevron) ...[SizedBox(width: gap), PhIconView(PhIcon.chevronRight, size: 16, color: t.color.textMuted)],
          ],
        ),
      ),
    );
    if (onTap == null) return row;
    return Semantics(
      button: chevron,
      child: InkWell(onTap: onTap, child: row),
    );
  }
}

/// Whether the text is scaled up so far that a row's words and its control
/// no longer share a line comfortably.
bool largeText(BuildContext context) => MediaQuery.textScalerOf(context).scale(10) >= 15;

/// A row with a switch at its end; the whole row toggles it.
class SwitchRow extends StatelessWidget {
  const SwitchRow({
    super.key,
    required this.title,
    required this.value,
    required this.onChanged,
    this.icon,
    this.subtitle,
  });
  final PhIcon? icon;
  final String title;
  final String? subtitle;
  final bool value;
  final ValueChanged<bool> onChanged;

  @override
  Widget build(BuildContext context) => MergeSemantics(
    child: SettingsRow(
      icon: icon,
      title: title,
      subtitle: subtitle,
      onTap: () => onChanged(!value),
      trailing: PhSwitch(value: value, onChanged: onChanged),
    ),
  );
}

enum SettingsButtonKind {
  /// A Border stroke.
  outlined,

  /// Inverse: the one main button ("connect" once stopped).
  filled,

  /// Words only, TextSecondary: the quiet second choice.
  plain,

  /// Words only, in Danger, ending in "…": it gives away access or trust
  /// and asks once more (§14.2).
  danger,
}

/// A button of the settings pages. 40 tall to the eye (36 when [small]),
/// 44 to the finger (§1 principle 5); its words wrap rather than get cut
/// (§11). [trailingIcon] goes after the words: the external-link of a
/// button that leaves for the system's settings (§14.2).
class SettingsButton extends StatelessWidget {
  const SettingsButton({
    super.key,
    required this.label,
    required this.onTap,
    this.kind = SettingsButtonKind.outlined,
    this.icon,
    this.trailingIcon,
    this.small = false,
    this.flush = false,
  });

  final String label;
  final VoidCallback? onTap;
  final SettingsButtonKind kind;
  final PhIcon? icon, trailingIcon;
  final bool small;

  /// Words only, starting where the text above starts ("take back").
  final bool flush;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final c = t.color;
    final color = switch (kind) {
      SettingsButtonKind.filled => c.onInverse,
      SettingsButtonKind.plain => c.textSecondary,
      SettingsButtonKind.danger => c.danger,
      SettingsButtonKind.outlined => c.text,
    };
    final style = t.body.copyWith(
      fontSize: small ? 13.5 : 14,
      height: 1.3,
      color: color,
      fontWeight: kind == SettingsButtonKind.filled ? FontWeight.w500 : FontWeight.w400,
    );
    final side = switch (kind) {
      _ when flush => 0.0,
      SettingsButtonKind.filled => 18.0,
      SettingsButtonKind.danger => 4.0,
      SettingsButtonKind.plain => 12.0,
      SettingsButtonKind.outlined => small ? 12.0 : (icon != null || trailingIcon != null ? 14.0 : 16.0),
    };
    final pill = Material(
      type: MaterialType.button,
      color: kind == SettingsButtonKind.filled ? c.inverse : Colors.transparent,
      shape: StadiumBorder(side: kind == SettingsButtonKind.outlined ? BorderSide(color: c.border) : BorderSide.none),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        onTap: onTap,
        child: ConstrainedBox(
          constraints: BoxConstraints(minHeight: small ? SettingsSize.smallButton : SettingsSize.button),
          child: Padding(
            padding: EdgeInsets.symmetric(horizontal: side, vertical: 6),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (icon != null) ...[PhIconView(icon!, size: 15, color: color), const SizedBox(width: 6)],
                Flexible(
                  child: Text(label, style: style, textAlign: TextAlign.center),
                ),
                if (trailingIcon != null) ...[
                  const SizedBox(width: 6),
                  PhIconView(trailingIcon!, size: 14, color: c.textSecondary),
                ],
              ],
            ),
          ),
        ),
      ),
    );
    return Semantics(
      button: true,
      enabled: onTap != null,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        excludeFromSemantics: true,
        onTap: onTap,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: Floating.target, minWidth: Floating.target),
          child: Align(alignment: flush ? Alignment.centerLeft : Alignment.center, widthFactor: 1, child: pill),
        ),
      ),
    );
  }
}

/// A Danger action under a card, with what it costs on the line below
/// (§14.2). [onTap] asks for the second confirmation.
class DangerAction extends StatelessWidget {
  const DangerAction({super.key, required this.label, required this.note, required this.onTap});
  final String label, note;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.card + 4, 4, Space.card + 4, 0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SettingsButton(label: label, kind: SettingsButtonKind.danger, onTap: onTap),
          Transform.translate(
            offset: const Offset(0, -4),
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 4),
              child: Text(note, style: t.caption.copyWith(height: 1.5, color: t.color.textMuted)),
            ),
          ),
        ],
      ),
    );
  }
}

/// A block in Page on a card: a key, a fingerprint.
class SettingsWell extends StatelessWidget {
  const SettingsWell({super.key, required this.child});
  final Widget child;

  @override
  Widget build(BuildContext context) => Container(
    width: double.infinity,
    padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
    decoration: BoxDecoration(color: Tokens.of(context).page, borderRadius: BorderRadius.circular(14)),
    child: child,
  );
}

/// A state at a row's end: a mark and a word (§14.5).
class StateMark extends StatelessWidget {
  const StateMark({super.key, required this.icon, required this.color, required this.label});
  final PhIcon icon;
  final Color color;
  final String label;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        PhIconView(icon, size: 15, color: color),
        const SizedBox(width: 5),
        Text(label, style: t.callout.copyWith(color: t.color.textSecondary)),
      ],
    );
  }
}

/// Asks once more before an action that gives away access or trust
/// (§14.2): the consequence, then Cancel and the action in Danger. True when
/// the user confirmed.
Future<bool> confirmDanger(
  BuildContext context, {
  required String title,
  required String body,
  required String confirm,
  Widget? detail,
}) async {
  final l = L10n.of(context);
  final ok = await showDialog<bool>(
    context: context,
    barrierColor: Tokens.of(context).color.scrim,
    builder: (context) {
      final t = Tokens.of(context);
      return Dialog(
        backgroundColor: t.color.overlay,
        surfaceTintColor: Colors.transparent,
        insetPadding: const EdgeInsets.symmetric(horizontal: 24),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(24)),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(20, 20, 20, 16),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Semantics(header: true, child: Text(title, style: t.title)),
              const SizedBox(height: 8),
              Text(body, style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textSecondary)),
              if (detail != null) ...[const SizedBox(height: 10), detail],
              const SizedBox(height: 16),
              PillRow(
                children: [
                  PillButton(label: l.messagesCancel, height: 44, onTap: () => Navigator.of(context).pop(false)),
                  PillButton(
                    label: confirm,
                    kind: PillKind.danger,
                    height: 44,
                    onTap: () => Navigator.of(context).pop(true),
                  ),
                ],
              ),
            ],
          ),
        ),
      );
    },
  );
  return ok == true;
}

/// A fingerprint shortened in its middle, for a line that has no room for
/// it: `SHA256:4kPqZ…9wLm`.
String shortFingerprint(String fp, {int head = 5, int tail = 4}) {
  final colon = fp.indexOf(':');
  final kind = colon < 0 ? '' : fp.substring(0, colon + 1);
  final body = fp.substring(kind.length);
  if (body.length <= head + tail + 1) return fp;
  return '$kind${body.substring(0, head)}…${body.substring(body.length - tail)}';
}

/// [s] with a break allowed between any two of its characters, the way a
/// key wraps in a narrow well (CSS's break-all): a base64 blob would
/// otherwise leave the line before it half empty.
String breakAnywhere(String s) => s.runes.map(String.fromCharCode).join('\u200B');
