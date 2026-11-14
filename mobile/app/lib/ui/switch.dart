import 'package:material_ui/material_ui.dart';

import '../theme/tokens.dart';

/// The phone's switch (DESIGN-mobile §14.2): the desktop's theme.Switch at
/// 50 × 30. Off, a TextMuted outline and a TextSecondary knob; on, an Inverse
/// track and an OnInverse knob. No accent: on is not "needs you".
///
/// Its touch area is 44 tall (§1 principle 5). A row that carries one usually
/// toggles it from anywhere on the row; put both in a MergeSemantics.
class PhSwitch extends StatelessWidget {
  const PhSwitch({super.key, required this.value, required this.onChanged, this.semanticLabel});

  final bool value;

  /// Null: shown, not changeable.
  final ValueChanged<bool>? onChanged;
  final String? semanticLabel;

  static const width = 50.0;
  static const height = 30.0;
  static const _stroke = 1.5;
  static const _offKnob = 18.0, _onKnob = 22.0;

  /// From the track's inside edge: 4 on the left when off, 3 on the right
  /// when on.
  static const _offInset = 4.0, _onInset = 3.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final c = t.color;
    final duration = MediaQuery.disableAnimationsOf(context) ? Duration.zero : const Duration(milliseconds: 200);
    const inner = width - 2 * _stroke;
    final knob = value ? _onKnob : _offKnob;
    final left = value ? inner - _onInset - _onKnob : _offInset;
    return Semantics(
      toggled: value,
      enabled: onChanged != null,
      label: semanticLabel,
      onTap: onChanged == null ? null : () => onChanged!(!value),
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onChanged == null ? null : () => onChanged!(!value),
        child: SizedBox(
          width: width,
          height: Floating.target,
          child: Center(
            child: AnimatedContainer(
              duration: duration,
              curve: Curves.easeOut,
              width: width,
              height: height,
              decoration: BoxDecoration(
                color: value ? c.inverse : c.inverse.withValues(alpha: 0),
                borderRadius: BorderRadius.circular(height / 2),
                border: Border.all(color: value ? c.inverse : c.textMuted, width: _stroke),
              ),
              child: Stack(
                children: [
                  AnimatedPositioned(
                    duration: duration,
                    curve: Curves.easeOut,
                    left: left,
                    top: (height - 2 * _stroke - knob) / 2,
                    width: knob,
                    height: knob,
                    child: AnimatedContainer(
                      duration: duration,
                      curve: Curves.easeOut,
                      decoration: BoxDecoration(color: value ? c.onInverse : c.textSecondary, shape: BoxShape.circle),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
