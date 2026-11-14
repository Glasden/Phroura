import 'package:flutter/foundation.dart';

import '../glass/glass.dart';

/// The phone's own settings (DESIGN-mobile §14.6): kept on the phone.
enum ThemeChoice { dark, light, system }

class AppSettings extends ChangeNotifier {
  AppSettings({ThemeChoice theme = ThemeChoice.dark, GlassMaterial material = GlassMaterial.glass}) {
    _theme = theme;
    _material = material;
  }

  late ThemeChoice _theme;
  late GlassMaterial _material;

  /// Dark by default (ADR-0049 §7).
  ThemeChoice get theme => _theme;
  set theme(ThemeChoice v) {
    if (v == _theme) return;
    _theme = v;
    notifyListeners();
  }

  GlassMaterial get material => _material;
  set material(GlassMaterial v) {
    if (v == _material) return;
    _material = v;
    notifyListeners();
  }
}
