import 'package:material_ui/material_ui.dart';

import '../../l10n/app_localizations.dart';
import '../../shell/insets.dart';
import '../../theme/tokens.dart';
import '../../ui/widgets.dart';

// Track A replaces this placeholder with DESIGN-mobile §7 (canvas D5).

class ActivityPage extends StatelessWidget {
  const ActivityPage({super.key});

  @override
  Widget build(BuildContext context) {
    final insets = FloatingInsets.of(context);
    final l = L10n.of(context);
    return ListView(
      padding: EdgeInsets.only(top: insets.top, bottom: insets.bottom),
      children: [
        LargeTitle(l.activityTitle),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.titleSide),
          child: Text(l.notBuilt, style: Tokens.of(context).callout.copyWith(color: Tokens.of(context).color.textMuted)),
        ),
      ],
    );
  }
}
