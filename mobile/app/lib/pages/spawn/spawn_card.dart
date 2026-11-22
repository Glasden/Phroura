import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../state/models.dart';
import '../../state/prompt.dart';
import '../../state/sessions.dart';
import '../../state/spawns.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';
import '../messages/waiting_card.dart';

/// The children a card lists before "n more" (DESIGN-mobile §17.1).
const _childRows = 3;

/// A session whose agent asks to spawn children, as a waiting card (§17.1):
/// the glass lit in kiln red, the children, and "allow…" and "deny", which
/// open the panel with that choice made and send nothing.
class SpawnWaitingCard extends StatelessWidget {
  const SpawnWaitingCard({
    super.key,
    required this.session,
    required this.card,
    required this.onOpen,
    required this.onChoice,
  });

  final SessionView session;
  final SpawnCard card;
  final VoidCallback onOpen;

  /// true for allow.
  final ValueChanged<bool> onChoice;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final s = session;
    final ago = waited(l, card.came, now);
    final sub = [placeOf(s), if (card.offered) l.spawnCardOffered, ago].join(' · ');
    final minutes = RegExp(r'\d+').firstMatch(ago)?.group(0);
    final secondary = t.caption.copyWith(color: t.color.textSecondary);
    final shown = card.children.take(_childRows).toList();
    final more = card.children.length - shown.length;
    return Semantics(
      container: true,
      label: l.messagesCardsLabel,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onOpen,
        child: Glass(
          radius: CardSize.radius,
          warm: true,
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
                          TextSafe.line(s.title, rowTextMost),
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
              const SizedBox(height: CardSize.gap),
              Text(
                l.spawnCardAsk(card.children.length),
                style: t.body.copyWith(fontSize: CardSize.question, fontWeight: FontWeight.w500, height: 1.35),
              ),
              const SizedBox(height: 8),
              for (final c in shown) _ChildRow(c),
              if (more > 0)
                Padding(
                  padding: const EdgeInsets.only(top: 2),
                  child: Text(l.spawnCardMore(more), style: secondary),
                ),
              const SizedBox(height: CardSize.gap),
              OptionsRow(
                options: [PromptOption(l.spawnCardAllow), PromptOption(l.spawnDeny)],
                onOption: (i) => onChoice(i == 0),
                onMore: onOpen,
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// One child on the card: its agent's mark, `kind/name` and the session's
/// name.
class _ChildRow extends StatelessWidget {
  const _ChildRow(this.child);
  final SpawnChild child;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return SizedBox(
      height: 28,
      child: Row(
        children: [
          AgentMark(AgentKind.of(child.kind), size: 16, color: t.color.text),
          const SizedBox(width: 8),
          Flexible(
            flex: 3,
            child: Text(
              TextSafe.line(child.presetId, 64),
              style: t.monoText(13, weight: FontWeight.w500, height: 1.3).copyWith(color: t.color.text),
              maxLines: 1,
              softWrap: false,
              overflow: TextOverflow.ellipsis,
            ),
          ),
          const SizedBox(width: 10),
          Flexible(
            flex: 2,
            child: Text(
              TextSafe.line(child.name, 64),
              style: t.caption.copyWith(color: t.color.textSecondary),
              maxLines: 1,
              softWrap: false,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }
}

/// A spawn card folded to one line (§3.5, several waiting).
class SpawnFoldedCard extends StatelessWidget {
  const SpawnFoldedCard({super.key, required this.session, required this.card, required this.onTap});
  final SessionView session;
  final SpawnCard card;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final s = session;
    final presets = card.children.map((c) => TextSafe.line(c.presetId, 64)).join('、');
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
                          TextSafe.line(s.title, rowTextMost),
                          style: t.control.copyWith(fontWeight: FontWeight.w600),
                          maxLines: 1,
                          softWrap: false,
                          overflow: TextOverflow.ellipsis,
                        ),
                        const SizedBox(height: 1),
                        Text(
                          '${l.spawnCardAsk(card.children.length)} · $presets',
                          style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary),
                          maxLines: 1,
                          softWrap: false,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Text(waitedShort(l, card.came, now), style: t.figures.copyWith(color: t.color.textSecondary)),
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
