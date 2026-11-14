import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/back_button.dart';
import '../../ui/widgets.dart';

// A later track replaces this placeholder with DESIGN-mobile §14 (canvas G row).

class SettingsPage extends StatelessWidget {
  const SettingsPage({super.key});

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final pad = MediaQuery.paddingOf(context);
    return GlassPage(
      child: BackdropGroup(
        child: Stack(
          children: [
            ListView(
              padding: EdgeInsets.only(top: pad.top + Floating.top + Floating.control + Floating.gap),
              children: [
                LargeTitle(l.settingsTitle),
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: Space.titleSide),
                  child: Text(l.notBuilt, style: t.callout.copyWith(color: t.color.textMuted)),
                ),
              ],
            ),
            Positioned(top: pad.top + Floating.top, left: Floating.gap, child: const GlassBackButton()),
          ],
        ),
      ),
    );
  }
}
