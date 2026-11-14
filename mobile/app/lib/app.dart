import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import 'glass/glass.dart';
import 'l10n/app_localizations.dart';
import 'pages/chat/format.dart' show ChatHooks;
import 'shell/shell.dart';
import 'state/settings.dart';
import 'state/store.dart';
import 'theme/tokens.dart';

/// The app: themes, languages, and the store and glass over every page.
class PhrouraApp extends StatelessWidget {
  const PhrouraApp({
    super.key,
    required this.store,
    this.program,
    this.light,
    this.locale,
    this.fallback,
    this.home,
    this.onOpenLink = openExternal,
    this.navigatorKey,
  });

  final PhoneStore store;

  /// shaders/bevel.frag; solid without it.
  final ui.FragmentProgram? program;

  /// Where the light is, from the phone's tilt.
  final ValueListenable<List<double>>? light;

  /// The phone's language when null.
  final Locale? locale;

  /// Font families after the embedded ones (the tests' CJK font).
  final List<String>? fallback;

  /// The shell when null; tests put a single page here.
  final Widget? home;

  /// Where a link goes once the user confirmed it (ADR-0023).
  final ValueChanged<Uri> onOpenLink;

  /// For what opens pages from outside them (a tapped notice).
  final GlobalKey<NavigatorState>? navigatorKey;

  /// The phone's browser, outside the app.
  static void openExternal(Uri uri) => launchUrl(uri, mode: LaunchMode.externalApplication);

  @override
  Widget build(BuildContext context) {
    final settings = store.settings;
    return ListenableBuilder(
      listenable: settings,
      builder: (context, _) => MaterialApp(
        title: 'Phroura',
        navigatorKey: navigatorKey,
        debugShowCheckedModeBanner: false,
        theme: themeData(Tokens.lightTokens.withFallback(fallback)),
        darkTheme: themeData(Tokens.darkTokens.withFallback(fallback)),
        themeMode: switch (settings.theme) {
          ThemeChoice.dark => ThemeMode.dark,
          ThemeChoice.light => ThemeMode.light,
          ThemeChoice.system => ThemeMode.system,
        },
        locale: locale,
        scrollBehavior: const PhrouraScrollBehavior(),
        // Material's own from material_ui: flutter_localizations' (which the
        // generated L10n lists) are for the framework's old Material.
        localizationsDelegates: const [L10n.delegate, ...GlobalMaterialLocalizations.delegates],
        supportedLocales: L10n.supportedLocales,
        builder: (context, child) => StoreScope(
          store: store,
          child: ChatHooks(
            onOpenLink: onOpenLink,
            child: GlassScope(material: settings.material, program: program, light: light, child: child!),
          ),
        ),
        home: home ?? const Shell(),
      ),
    );
  }
}

/// Lists bounce at their ends (DESIGN-mobile §9.2, §12). Android's stretch
/// draws the whole list into a layer of its own while it stretches: the glass
/// in the list (the waiting cards) sees nothing behind it there, and its color
/// jumps as the stretch starts and ends.
class PhrouraScrollBehavior extends MaterialScrollBehavior {
  const PhrouraScrollBehavior();

  @override
  ScrollPhysics getScrollPhysics(BuildContext context) =>
      const BouncingScrollPhysics(parent: RangeMaintainingScrollPhysics());

  @override
  Widget buildOverscrollIndicator(BuildContext context, Widget child, ScrollableDetails details) => child;
}
