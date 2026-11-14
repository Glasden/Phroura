import 'package:flutter/widgets.dart';

/// How far a page's content must stay from the screen's top and bottom so
/// that it rests clear of the floating layer (DESIGN-mobile §2.2): content
/// scrolls under the layer, and its last line is still visible when still.
class FloatingInsets extends InheritedWidget {
  const FloatingInsets({super.key, required this.top, required this.bottom, required super.child});

  final double top, bottom;

  static FloatingInsets of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<FloatingInsets>()!;

  @override
  bool updateShouldNotify(FloatingInsets old) => old.top != top || old.bottom != bottom;
}
