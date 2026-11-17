import 'dart:async';
import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';

import '../theme/tokens.dart';

/// A line that comes for a moment over whatever is on screen and goes by
/// itself (DESIGN-mobile §2.2): what an action came to when the place that
/// asked for it is gone, such as a dialog that closed. One at a time: a new
/// one replaces the one showing.
void showToast(BuildContext context, String text) {
  final overlay = Overlay.maybeOf(context, rootOverlay: true);
  if (overlay == null) return;
  _shown?.remove();
  final shown = _Shown();
  shown.entry = OverlayEntry(
    builder: (_) => _Toast(text: text, onDone: shown.remove),
  );
  _shown = shown;
  overlay.insert(shown.entry);
}

_Shown? _shown;

class _Shown {
  late final OverlayEntry entry;
  bool _removed = false;

  void remove() {
    if (_removed) return;
    _removed = true;
    if (identical(_shown, this)) _shown = null;
    entry.remove();
  }
}

/// Its measures (§2.2).
abstract final class ToastSize {
  static const radius = 18.0;
  static const above = 88.0;
  static const side = 24.0;
  static const stay = Duration(milliseconds: 2600);
  static const fade = Duration(milliseconds: 180);
}

class _Toast extends StatefulWidget {
  const _Toast({required this.text, required this.onDone});
  final String text;
  final VoidCallback onDone;

  @override
  State<_Toast> createState() => _ToastState();
}

class _ToastState extends State<_Toast> with SingleTickerProviderStateMixin {
  late final _shown = AnimationController(vsync: this, duration: ToastSize.fade)..forward();
  Timer? _stay;

  @override
  void initState() {
    super.initState();
    _stay = Timer(ToastSize.stay, () async {
      if (!mounted) return;
      await _shown.reverse();
      widget.onDone();
    });
  }

  @override
  void dispose() {
    _stay?.cancel();
    _shown.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final bottom = math.max(MediaQuery.viewPaddingOf(context).bottom, MediaQuery.viewInsetsOf(context).bottom);
    return Positioned(
      left: ToastSize.side,
      right: ToastSize.side,
      bottom: bottom + ToastSize.above,
      child: IgnorePointer(
        child: Center(
          child: FadeTransition(
            opacity: _shown,
            child: Semantics(
              liveRegion: true,
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
                decoration: BoxDecoration(
                  color: t.color.inverse,
                  borderRadius: BorderRadius.circular(ToastSize.radius),
                ),
                child: Text(
                  widget.text,
                  textAlign: TextAlign.center,
                  style: t.callout.copyWith(color: t.color.onInverse, height: 1.4),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
