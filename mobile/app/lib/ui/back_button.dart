import 'package:material_ui/material_ui.dart';

import '../glass/controls.dart';
import '../glass/glass.dart';
import '../l10n/app_localizations.dart';
import '../theme/tokens.dart';
import 'grow_page.dart';
import 'icons.dart';

/// The round glass back button of pushed pages (DESIGN-mobile §5.1, §14.1).
/// On a page that grows out of a control it scales in once the page is
/// there ([GrowPageGlass]).
class GlassBackButton extends StatelessWidget {
  const GlassBackButton({super.key, this.onTap});

  /// Pops the page by default.
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) => GrowPageGlass(
    child: Semantics(
      button: true,
      label: L10n.of(context).back,
      child: Pressable(
        onTap: onTap ?? () => Navigator.of(context).maybePop(),
        builder: (context, lift) => Glass(
          radius: Floating.control / 2,
          lift: lift,
          child: const SizedBox.square(
            dimension: Floating.control,
            child: Center(child: PhIconView(PhIcon.chevronLeft, size: 22)),
          ),
        ),
      ),
    ),
  );
}
