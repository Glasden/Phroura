import 'package:material_ui/material_ui.dart';

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/settings.dart';
import '../../state/store.dart';
import '../../theme/glass_style.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'parts.dart';
import 'settings_page.dart' show materialName, themeName;

/// Opens "appearance" (§14.6).
Future<void> openAppearance(BuildContext context) => pushPage(context, (_) => const AppearancePage());

/// Appearance (DESIGN-mobile §14.6, canvas G4): the theme, three small
/// previews; the material, a segmented control over a live preview; text
/// size and motion follow the system, each with a way to its page.
class AppearancePage extends StatelessWidget {
  const AppearancePage({super.key});

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final s = store.settings;
    return ListenableBuilder(
      listenable: s,
      builder: (context, _) => SettingsScaffold(
        title: l.settingsAppearance,
        children: [
          GroupLabel(l.settingsTheme, top: 0, bottom: 10),
          Semantics(
            container: true,
            label: l.settingsTheme,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  for (final (i, c) in ThemeChoice.values.indexed) ...[
                    if (i > 0) const SizedBox(width: 12),
                    Expanded(
                      child: _ThemePick(choice: c, selected: s.theme == c, onTap: () => s.theme = c),
                    ),
                  ],
                ],
              ),
            ),
          ),
          GroupLabel(l.settingsMaterial, top: 26, bottom: 10),
          SettingsCard(
            padding: const EdgeInsets.all(12),
            gap: 12,
            children: [
              _Segments(
                label: l.settingsMaterial,
                values: GlassMaterial.values,
                selected: s.material,
                name: (m) => materialName(l, m),
                onChanged: (m) => s.material = m,
              ),
              const _MaterialPreview(),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                child: Text(l.settingsMaterialNote, style: t.caption.copyWith(height: 1.5, color: t.color.textMuted)),
              ),
            ],
          ),
          GroupLabel(l.settingsTextAndMotion, top: 26),
          SettingsGroup(
            children: [
              SettingsRow(
                title: l.settingsTextSize,
                subtitle: l.settingsTextSizeNote,
                stackWhenLarge: true,
                trailing: SettingsButton(
                  label: l.settingsSystemSettings,
                  small: true,
                  trailingIcon: PhIcon.externalLink,
                  onTap: store.device.openTextSize,
                ),
              ),
              SettingsRow(
                title: l.settingsMotion,
                subtitle: l.settingsMotionNote,
                stackWhenLarge: true,
                trailing: SettingsButton(
                  label: l.settingsSystemSettings,
                  small: true,
                  trailingIcon: PhIcon.externalLink,
                  onTap: store.device.openAnimations,
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

/// A theme as a small phone: its page, a title, two cards and a floating
/// bar, in that theme's own colors. "System" is half of each. The selected
/// one has an Inverse outline (§14.6).
class _ThemePick extends StatelessWidget {
  const _ThemePick({required this.choice, required this.selected, required this.onTap});
  final ThemeChoice choice;
  final bool selected;
  final VoidCallback onTap;

  static const height = 132.0;
  static const radius = 16.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final preview = switch (choice) {
      ThemeChoice.dark => const _MiniPhone(Tokens.darkTokens),
      ThemeChoice.light => const _MiniPhone(Tokens.lightTokens),
      ThemeChoice.system => Stack(
        fit: StackFit.expand,
        children: [
          const _MiniPhone(Tokens.darkTokens),
          ClipRect(clipper: _RightHalf(), child: const _MiniPhone(Tokens.lightTokens)),
        ],
      ),
    };
    return Semantics(
      button: true,
      inMutuallyExclusiveGroup: true,
      checked: selected,
      label: themeName(l, choice),
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Column(
          children: [
            SizedBox(
              height: height,
              child: Stack(
                clipBehavior: Clip.none,
                fit: StackFit.expand,
                children: [
                  preview,
                  if (selected)
                    Positioned(
                      left: -3.5,
                      top: -3.5,
                      right: -3.5,
                      bottom: -3.5,
                      child: IgnorePointer(
                        child: DecoratedBox(
                          decoration: BoxDecoration(
                            borderRadius: BorderRadius.circular(radius + 3.5),
                            border: Border.all(color: t.color.inverse, width: 1.5),
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
            const SizedBox(height: 8),
            Text(themeName(l, choice), style: t.body.copyWith(fontSize: 14, fontWeight: FontWeight.w500)),
          ],
        ),
      ),
    );
  }
}

class _RightHalf extends CustomClipper<Rect> {
  @override
  Rect getClip(Size size) => Rect.fromLTRB(size.width / 2, 0, size.width, size.height);

  @override
  bool shouldReclip(_RightHalf old) => false;
}

class _MiniPhone extends StatelessWidget {
  const _MiniPhone(this.tokens);
  final Tokens tokens;

  @override
  Widget build(BuildContext context) {
    final c = tokens.color;
    return Container(
      decoration: BoxDecoration(
        color: tokens.page,
        borderRadius: BorderRadius.circular(_ThemePick.radius),
        border: Border.all(color: c.border),
      ),
      clipBehavior: Clip.antiAlias,
      child: Stack(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(9, 12, 9, 12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                FractionallySizedBox(
                  alignment: Alignment.centerLeft,
                  widthFactor: .46,
                  child: Container(
                    height: 8,
                    decoration: BoxDecoration(color: c.text, borderRadius: BorderRadius.circular(4)),
                  ),
                ),
                for (var i = 0; i < 2; i++) ...[
                  const SizedBox(height: 6),
                  Container(
                    height: 22,
                    decoration: BoxDecoration(color: tokens.surface, borderRadius: BorderRadius.circular(7)),
                  ),
                ],
              ],
            ),
          ),
          Positioned(
            left: 14,
            right: 14,
            bottom: 9,
            height: 16,
            child: DecoratedBox(
              decoration: BoxDecoration(
                color: c.overlay,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: c.border),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// A segmented control (§14.2): Page underneath, the selected segment in
/// Overlay with a light shadow.
class _Segments<T> extends StatelessWidget {
  const _Segments({
    required this.label,
    required this.values,
    required this.selected,
    required this.name,
    required this.onChanged,
  });
  final String label;
  final List<T> values;
  final T selected;
  final String Function(T) name;
  final ValueChanged<T> onChanged;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final shadow = GlassStyle.of(context).patchShadow;
    return Semantics(
      container: true,
      label: label,
      child: Container(
        constraints: const BoxConstraints(minHeight: Floating.target),
        padding: const EdgeInsets.all(4),
        decoration: BoxDecoration(color: t.page, borderRadius: BorderRadius.circular(14)),
        child: IntrinsicHeight(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (i, v) in values.indexed) ...[
                if (i > 0) const SizedBox(width: 4),
                Expanded(
                  child: Semantics(
                    button: true,
                    inMutuallyExclusiveGroup: true,
                    checked: v == selected,
                    child: GestureDetector(
                      behavior: HitTestBehavior.opaque,
                      onTap: () => onChanged(v),
                      child: Container(
                        constraints: const BoxConstraints(minHeight: 36),
                        alignment: Alignment.center,
                        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                        decoration: v == selected
                            ? BoxDecoration(
                                color: t.color.overlay,
                                borderRadius: BorderRadius.circular(11),
                                boxShadow: [shadow],
                              )
                            : null,
                        child: Text(
                          name(v),
                          textAlign: TextAlign.center,
                          style: t.body.copyWith(
                            fontSize: 14,
                            height: 1.3,
                            fontWeight: v == selected ? FontWeight.w600 : FontWeight.w400,
                            color: v == selected ? t.color.text : t.color.textSecondary,
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

/// A piece of a conversation with the input floating over it, drawn in the
/// material chosen: it changes the moment the material does (§14.6). Its
/// glass is in the scrolling list, so it is a group of its own (§9.2).
class _MaterialPreview extends StatelessWidget {
  const _MaterialPreview();

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final text = t.body.copyWith(fontSize: 13, height: 1.5);
    const path = 'internal/export/';
    final more = l.settingsMaterialPreviewMore(path);
    final at = more.indexOf(path);
    return Semantics(
      label: l.settingsMaterialPreview,
      excludeSemantics: true,
      child: ClipRRect(
        borderRadius: BorderRadius.circular(16),
        child: SizedBox(
          height: 176,
          child: GlassPage(
            child: BackdropGroup(
              child: Stack(
                children: [
                  // A sample: at large text sizes it runs on under the input
                  // and is cut at the block's edge.
                  Padding(
                    padding: const EdgeInsets.fromLTRB(14, 14, 14, 0),
                    child: OverflowBox(
                      alignment: Alignment.topCenter,
                      maxHeight: double.infinity,
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          Align(
                            alignment: Alignment.centerRight,
                            child: FractionallySizedBox(
                              widthFactor: .78,
                              alignment: Alignment.centerRight,
                              child: Align(
                                alignment: Alignment.centerRight,
                                child: Container(
                                  padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                                  decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(16)),
                                  child: Text(l.settingsMaterialPreviewAsk, style: text),
                                ),
                              ),
                            ),
                          ),
                          const SizedBox(height: 8),
                          Text(l.settingsMaterialPreviewReply, style: text),
                          const SizedBox(height: 8),
                          Text.rich(
                            TextSpan(
                              style: text,
                              children: [
                                if (at > 0) TextSpan(text: more.substring(0, at)),
                                WidgetSpan(
                                  alignment: PlaceholderAlignment.middle,
                                  child: Container(
                                    padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
                                    decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(5)),
                                    child: Text(path, style: t.monoText(12, height: 1.4)),
                                  ),
                                ),
                                TextSpan(text: at < 0 ? more : more.substring(at + path.length)),
                              ],
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                  Positioned(
                    left: 12,
                    right: 12,
                    bottom: 12,
                    height: 46,
                    child: Glass(
                      radius: 23,
                      padding: const EdgeInsets.fromLTRB(16, 0, 6, 0),
                      child: Row(
                        children: [
                          Expanded(
                            child: Text(
                              l.settingsMaterialPreviewInput,
                              style: t.body.copyWith(fontSize: 14, color: t.color.textSecondary),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                          const SizedBox(width: 8),
                          Container(
                            width: 34,
                            height: 34,
                            decoration: BoxDecoration(color: t.chip, shape: BoxShape.circle),
                            alignment: Alignment.center,
                            child: PhIconView(PhIcon.arrowUp, size: 16, color: t.color.textSecondary),
                          ),
                        ],
                      ),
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
