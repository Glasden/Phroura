import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';

// Track B replaces this placeholder with DESIGN-mobile §5 (canvas D2, D3, F row).
// The waiting-for-you panel and its folded capsule are track C's
// (lib/pages/prompt/prompt_panel.dart); this page places them (§5.4, §6.1).

class ChatPage extends StatelessWidget {
  const ChatPage({super.key, required this.sessionId, this.preselect});
  final String sessionId;

  /// Hand to PromptPanel: the option tapped on a Messages card.
  final int? preselect;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final pad = MediaQuery.paddingOf(context);
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            Center(
              child: Text(L10n.of(context).notBuilt, style: t.callout.copyWith(color: t.color.textMuted)),
            ),
            Positioned(top: pad.top + Floating.top, left: Floating.gap, child: const GlassBackButton()),
          ],
        ),
      ),
    );
  }
}
