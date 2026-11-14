import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';

// Track C replaces these placeholders with DESIGN-mobile §6 (canvas D4, H3,
// I1–I8). The chat page (track B) places them: the panel over its bottom
// while a prompt is open (§6.1), the capsule in the row above the input once
// the user picked "later". Keep the constructors; add to them if needed.

/// The waiting-for-you panel of [sessionId], risen from the chat's bottom.
/// [preselect] is the option the user tapped on a Messages card (§3.3).
class PromptPanel extends StatelessWidget {
  const PromptPanel({super.key, required this.sessionId, this.preselect, required this.onLater});

  final String sessionId;
  final int? preselect;

  /// "Later": the chat page folds the panel into [PromptLaterChip].
  final VoidCallback onLater;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Glass(
      radius: 28,
      strong: true,
      warm: true,
      child: SizedBox(
        height: 240,
        child: Center(child: Text(L10n.of(context).notBuilt, style: t.callout)),
      ),
    );
  }
}

/// The panel folded by "later": a capsule above the input; tapping it opens
/// the panel again.
class PromptLaterChip extends StatelessWidget {
  const PromptLaterChip({super.key, required this.sessionId, required this.onTap});

  final String sessionId;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return GestureDetector(
      onTap: onTap,
      child: Glass(
        radius: 19,
        warm: true,
        child: SizedBox(
          height: 38,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 14),
            child: Center(child: Text(L10n.of(context).answerLater, style: t.control)),
          ),
        ),
      ),
    );
  }
}
