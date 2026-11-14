import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';

import '../theme/tokens.dart';

part 'icons.g.dart';

/// An icon of the embedded set, the desktop's (internal/ui/icons): Lucide,
/// stroked 1.5 on its 24 grid, or an agent's monochrome brand. To add one, add
/// it to internal/ui/icons/names.txt, run scripts/icons/build.py, then
/// `dart run tool/gen_icons.dart` here.
class PhIconView extends StatelessWidget {
  const PhIconView(this.icon, {super.key, this.size = 20, this.color, this.semanticLabel});

  final PhIcon icon;
  final double size;

  /// Text by default.
  final Color? color;

  /// What a screen reader says; none for an icon beside its own words.
  final String? semanticLabel;

  @override
  Widget build(BuildContext context) {
    final c = color ?? IconTheme.of(context).color ?? Tokens.of(context).color.text;
    return SvgPicture.string(
      _svgs[icon]!,
      width: size,
      height: size,
      theme: SvgTheme(currentColor: c),
      semanticsLabel: semanticLabel,
      excludeFromSemantics: semanticLabel == null,
    );
  }
}
