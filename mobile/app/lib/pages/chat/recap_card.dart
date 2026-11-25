import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'cards.dart';
import 'format.dart';

/// A recap the agent wrote of where the work stands (ADR-0119, DESIGN-mobile
/// §5.2): a hairline card, as the turn's cards, for it is nobody's message.
/// Its mark, the word and when it came, the words, and what comes next on a
/// line of its own. Untrusted text, shown as plain words.
///
/// From the record (Claude), or what the agent's screen shows now (Codex,
/// as the conversation's last item, with when the phone first saw it).
class RecapCard extends StatelessWidget {
  const RecapCard({super.key, required this.text, this.next, this.at});
  final String text;
  final String? next;
  final DateTime? at;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final body = t.body.copyWith(fontSize: 15.5, height: 1.5, color: t.color.text);
    final label = t.caption.copyWith(fontSize: 13, color: t.color.textSecondary, fontWeight: FontWeight.w500);
    final when = at;
    final then = next;
    return Semantics(
      container: true,
      child: CardFrame(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(14, 12, 14, 14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  IconBox(size: 26, child: PhIconView(PhIcon.history, size: 14, color: t.color.textSecondary)),
                  const SizedBox(width: 10),
                  Text(l.chatRecap, style: label),
                  if (when != null) ...[
                    const SizedBox(width: 8),
                    Text(hhmm(when), style: t.caption.copyWith(color: t.color.textMuted)),
                  ],
                ],
              ),
              const SizedBox(height: 10),
              SelectableText(text, style: body),
              if (then != null && then.isNotEmpty) ...[
                const SizedBox(height: 10),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.baseline,
                  textBaseline: TextBaseline.alphabetic,
                  children: [
                    Text(l.chatRecapNext, style: label.copyWith(color: t.color.textMuted)),
                    const SizedBox(width: 10),
                    Expanded(child: SelectableText(then, style: body)),
                  ],
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
