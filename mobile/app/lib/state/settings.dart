import 'package:flutter/foundation.dart';

import '../glass/glass.dart';

/// The phone's own settings (DESIGN-mobile §14.6): kept on the phone.
enum ThemeChoice { dark, light, system }

class AppSettings extends ChangeNotifier {
  AppSettings({
    ThemeChoice theme = ThemeChoice.dark,
    GlassMaterial material = GlassMaterial.glass,
    bool fullCards = false,
    bool showImages = true,
    bool notifyWaiting = true,
    bool notifyTurnEnded = true,
  }) {
    _notifyWaiting = notifyWaiting;
    _notifyTurnEnded = notifyTurnEnded;
    _theme = theme;
    _material = material;
    _fullCards = fullCards;
    _showImages = showImages;
  }

  late ThemeChoice _theme;
  late GlassMaterial _material;
  late bool _fullCards;
  late bool _showImages;
  late bool _notifyWaiting;
  late bool _notifyTurnEnded;

  /// "在等你时" (§14.1, ADR-0047 §3): a notice when an agent starts to wait
  /// for the user.
  bool get notifyWaiting => _notifyWaiting;
  set notifyWaiting(bool v) {
    if (v == _notifyWaiting) return;
    _notifyWaiting = v;
    notifyListeners();
  }

  /// "一轮结束时": a notice when a turn ends, its body the reply's start.
  bool get notifyTurnEnded => _notifyTurnEnded;
  set notifyTurnEnded(bool v) {
    if (v == _notifyTurnEnded) return;
    _notifyTurnEnded = v;
    notifyListeners();
  }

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

  /// "完整显示卡片" (§5, §14.1): the chat's cards show whole instead of
  /// folded. Off by default.
  bool get fullCards => _fullCards;
  set fullCards(bool v) {
    if (v == _fullCards) return;
    _fullCards = v;
    notifyListeners();
  }

  /// "显示读到的图片" (§5, §14.1): pictures the agent read show under its
  /// turn. On by default.
  bool get showImages => _showImages;
  set showImages(bool v) {
    if (v == _showImages) return;
    _showImages = v;
    notifyListeners();
  }
}
