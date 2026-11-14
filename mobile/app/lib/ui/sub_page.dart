import 'package:material_ui/material_ui.dart';

import '../theme/tokens.dart';
import 'back_button.dart';

/// The top of a pushed page (DESIGN-mobile §2.2, §14.1): a fade from the
/// page's color, and in it the glass back button and the page's title,
/// centered. It goes last in the page's Stack, over the content and inside
/// the page's BackdropGroup; only the back button takes touches.
class SubPageTop extends StatelessWidget {
  const SubPageTop({super.key, this.title, this.fade = fadeHeight, this.solid = .55});

  /// None: the page carries its own large title (settings, §14.1).
  final String? title;

  /// How far the fade reaches below the status bar, and the share of it
  /// that is still solid.
  final double fade, solid;

  static const fadeHeight = 92.0;

  /// Where a titled page's content starts below the status bar.
  static const contentTop = Floating.top + Floating.control + 20;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final pad = MediaQuery.paddingOf(context);
    final height = pad.top + fade;
    final edge = t.page.withValues(alpha: .97);
    return SizedBox(
      height: height,
      child: Stack(
        children: [
          Positioned.fill(
            child: IgnorePointer(
              child: DecoratedBox(
                decoration: BoxDecoration(
                  gradient: LinearGradient(
                    begin: Alignment.topCenter,
                    end: Alignment.bottomCenter,
                    colors: [edge, edge, t.page.withValues(alpha: 0)],
                    stops: [0, (pad.top + fade * solid) / height, 1],
                  ),
                ),
              ),
            ),
          ),
          Positioned(
            top: pad.top + Floating.top,
            left: Floating.gap,
            right: Floating.gap,
            height: Floating.control,
            child: Stack(
              alignment: Alignment.center,
              children: [
                const Align(alignment: Alignment.centerLeft, child: GlassBackButton()),
                if (title != null)
                  IgnorePointer(
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: Floating.control + Floating.gap),
                      child: Semantics(
                        header: true,
                        child: Text(
                          title!,
                          style: t.title.copyWith(fontSize: 16),
                          textAlign: TextAlign.center,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                    ),
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}
