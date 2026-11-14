import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_localizations/flutter_localizations.dart';
import 'package:intl/intl.dart' as intl;

import 'app_localizations_en.dart';
import 'app_localizations_zh.dart';

// ignore_for_file: type=lint

/// Callers can lookup localized strings with an instance of L10n
/// returned by `L10n.of(context)`.
///
/// Applications need to include `L10n.delegate()` in their app's
/// `localizationDelegates` list, and the locales they support in the app's
/// `supportedLocales` list. For example:
///
/// ```dart
/// import 'l10n/app_localizations.dart';
///
/// return MaterialApp(
///   localizationsDelegates: L10n.localizationsDelegates,
///   supportedLocales: L10n.supportedLocales,
///   home: MyApplicationHome(),
/// );
/// ```
///
/// ## Update pubspec.yaml
///
/// Please make sure to update your pubspec.yaml to include the following
/// packages:
///
/// ```yaml
/// dependencies:
///   # Internationalization support.
///   flutter_localizations:
///     sdk: flutter
///   intl: any # Use the pinned version from flutter_localizations
///
///   # Rest of dependencies
/// ```
///
/// ## iOS Applications
///
/// iOS applications define key application metadata, including supported
/// locales, in an Info.plist file that is built into the application bundle.
/// To configure the locales supported by your app, you’ll need to edit this
/// file.
///
/// First, open your project’s ios/Runner.xcworkspace Xcode workspace file.
/// Then, in the Project Navigator, open the Info.plist file under the Runner
/// project’s Runner folder.
///
/// Next, select the Information Property List item, select Add Item from the
/// Editor menu, then select Localizations from the pop-up menu.
///
/// Select and expand the newly-created Localizations item then, for each
/// locale your application supports, add a new item and select the locale
/// you wish to add from the pop-up menu in the Value field. This list should
/// be consistent with the languages listed in the L10n.supportedLocales
/// property.
abstract class L10n {
  L10n(String locale) : localeName = intl.Intl.canonicalizedLocale(locale.toString());

  final String localeName;

  static L10n of(BuildContext context) {
    return Localizations.of<L10n>(context, L10n)!;
  }

  static const LocalizationsDelegate<L10n> delegate = _L10nDelegate();

  /// A list of this localizations delegate along with the default localizations
  /// delegates.
  ///
  /// Returns a list of localizations delegates containing this delegate along with
  /// GlobalMaterialLocalizations.delegate, GlobalCupertinoLocalizations.delegate,
  /// and GlobalWidgetsLocalizations.delegate.
  ///
  /// Additional delegates can be added by appending to this list in
  /// MaterialApp. This list does not have to be used at all if a custom list
  /// of delegates is preferred or required.
  static const List<LocalizationsDelegate<dynamic>> localizationsDelegates = <LocalizationsDelegate<dynamic>>[
    delegate,
    GlobalMaterialLocalizations.delegate,
    GlobalCupertinoLocalizations.delegate,
    GlobalWidgetsLocalizations.delegate,
  ];

  /// A list of this localizations delegate's supported locales.
  static const List<Locale> supportedLocales = <Locale>[Locale('en'), Locale('zh')];

  /// Title of the Activity tab page (DESIGN-mobile §7). Track A adds activity* keys after this one.
  ///
  /// In en, this message translates to:
  /// **'Activity'**
  String get activityTitle;

  /// The agent's name, as people call it.
  ///
  /// In en, this message translates to:
  /// **'Claude Code'**
  String get agentClaude;

  /// The agent's name, as people call it.
  ///
  /// In en, this message translates to:
  /// **'Codex'**
  String get agentCodex;

  /// Folds the waiting-for-you panel into a capsule (DESIGN-mobile §6.1). Track C adds answer* keys after this one.
  ///
  /// In en, this message translates to:
  /// **'Later'**
  String get answerLater;

  /// The app's name; not translated.
  ///
  /// In en, this message translates to:
  /// **'Phroura'**
  String get appName;

  /// Screen-reader label of the back button.
  ///
  /// In en, this message translates to:
  /// **'Back'**
  String get back;

  /// The conversation side of the chat page's switch (DESIGN-mobile §5.1). Track B adds chat* keys after this one.
  ///
  /// In en, this message translates to:
  /// **'Chat'**
  String get chatToggleChat;

  /// After the server's name in the server capsule while connecting (DESIGN-mobile §10.3).
  ///
  /// In en, this message translates to:
  /// **'connecting'**
  String get connConnecting;

  /// After the server's name in the server capsule when a failure is not retried.
  ///
  /// In en, this message translates to:
  /// **'can\'t connect'**
  String get connFailed;

  /// After the server's name in the server capsule while reconnecting.
  ///
  /// In en, this message translates to:
  /// **'reconnecting'**
  String get connReconnecting;

  /// Screen-reader label of the server capsule, which opens settings.
  ///
  /// In en, this message translates to:
  /// **'Server and settings'**
  String get connServerAndSettings;

  /// Title of the Messages tab page (DESIGN-mobile §3). Track A adds messages* keys after this one.
  ///
  /// In en, this message translates to:
  /// **'Messages'**
  String get messagesTitle;

  /// Navigation tab.
  ///
  /// In en, this message translates to:
  /// **'Activity'**
  String get navActivity;

  /// Navigation tab.
  ///
  /// In en, this message translates to:
  /// **'Messages'**
  String get navMessages;

  /// Navigation tab.
  ///
  /// In en, this message translates to:
  /// **'Projects'**
  String get navProjects;

  /// Screen-reader text of the dot on the Messages tab.
  ///
  /// In en, this message translates to:
  /// **'A session is waiting for you'**
  String get navWaiting;

  /// Placeholder of a page still being built; goes away when it is.
  ///
  /// In en, this message translates to:
  /// **'Not built yet'**
  String get notBuilt;

  /// Title of the Projects tab page (DESIGN-mobile §8). Track A adds projects* keys after this one.
  ///
  /// In en, this message translates to:
  /// **'Projects'**
  String get projectsTitle;

  /// Screen-reader label of the search button.
  ///
  /// In en, this message translates to:
  /// **'Search sessions'**
  String get searchSessions;

  /// Title of the settings page (DESIGN-mobile §14). settings* keys go after this one.
  ///
  /// In en, this message translates to:
  /// **'Settings'**
  String get settingsTitle;
}

class _L10nDelegate extends LocalizationsDelegate<L10n> {
  const _L10nDelegate();

  @override
  Future<L10n> load(Locale locale) {
    return SynchronousFuture<L10n>(lookupL10n(locale));
  }

  @override
  bool isSupported(Locale locale) => <String>['en', 'zh'].contains(locale.languageCode);

  @override
  bool shouldReload(_L10nDelegate old) => false;
}

L10n lookupL10n(Locale locale) {
  // Lookup logic when only language code is specified.
  switch (locale.languageCode) {
    case 'en':
      return L10nEn();
    case 'zh':
      return L10nZh();
  }

  throw FlutterError(
    'L10n.delegate failed to load unsupported locale "$locale". This is likely '
    'an issue with the localizations generation tool. Please file an issue '
    'on GitHub with a reproducible sample app and the gen-l10n configuration '
    'that was used.',
  );
}
