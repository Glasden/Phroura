import 'package:material_ui/material_ui.dart';

import '../pages/chat/chat_page.dart';
import '../pages/chat/record_page.dart';
import '../pages/chat/search.dart' show SearchTarget;
import '../pages/search/search_page.dart';
import '../pages/settings/settings_page.dart';
import '../state/sessions.dart' show HistoryEntry;
import '../ui/grow_page.dart';

/// Opens a session's conversation: it pushes in from the right and covers the
/// navigation (DESIGN-mobile §2.1). [preselect]: an option tapped on a
/// Messages card, preselected in the waiting-for-you panel (§3.3).
/// [search]: from the home search, to its hit (§2.3).
Future<void> openChat(
  BuildContext context,
  String sessionId, {
  int? preselect,
  bool? spawnPreselect,
  SearchTarget? search,
}) => Navigator.of(context).push(
  _PushRoute(
    builder: (_) =>
        ChatPage(sessionId: sessionId, preselect: preselect, spawnPreselect: spawnPreselect, search: search),
  ),
);

/// Opens a conversation no session has open, read only (§5.8).
Future<void> openRecord(BuildContext context, HistoryEntry entry, {SearchTarget? search}) => Navigator.of(context).push(
  _PushRoute(
    builder: (_) => RecordPage(entry: entry, search: search),
  ),
);

/// Opens the home search (§2.3): it fades in, its field growing out of the
/// search button.
Future<void> openSearch(BuildContext context) =>
    Navigator.of(context).push(_FadeRoute(builder: (_) => const SearchPage()));

/// Opens a session's conversation in place of the one showing (§5.1): back
/// goes where that one would have.
Future<void> replaceChat(BuildContext context, String sessionId) =>
    Navigator.of(context).pushReplacement(_PushRoute<void>(builder: (_) => ChatPage(sessionId: sessionId)));

/// Opens settings (§14.1): it grows out of the server capsule [from], and
/// shrinks back into it; pushed from the right without one.
Future<void> openSettings(BuildContext context, {GrowSource? from}) => Navigator.of(context).push(
  from == null
      ? _PushRoute(builder: (_) => const SettingsPage())
      : GrowPageRoute(
          source: from,
          still: MediaQuery.disableAnimationsOf(context),
          builder: (_) => const SettingsPage(),
        ),
);

/// Pushes a page of the tabs' (a project's history) the way the others are.
Future<void> pushPage(BuildContext context, WidgetBuilder builder) =>
    Navigator.of(context).push(_PushRoute(builder: builder));

/// Fading in over the page it leaves; with reduced motion, there at once.
class _FadeRoute<T> extends PageRoute<T> {
  _FadeRoute({required this.builder});
  final WidgetBuilder builder;

  @override
  Color? get barrierColor => null;
  @override
  String? get barrierLabel => null;
  @override
  bool get maintainState => true;
  @override
  bool get opaque => true;
  @override
  Duration get transitionDuration => const Duration(milliseconds: 220);
  @override
  Duration get reverseTransitionDuration => const Duration(milliseconds: 180);

  @override
  Widget buildPage(BuildContext context, Animation<double> animation, Animation<double> secondaryAnimation) =>
      builder(context);

  @override
  Widget buildTransitions(
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) {
    if (MediaQuery.disableAnimationsOf(context)) return child;
    return FadeTransition(
      opacity: CurvedAnimation(parent: animation, curve: Curves.easeOut),
      child: child,
    );
  }
}

/// From the right, over the page it leaves, which moves a little left. With
/// reduced motion it is there at once (§12).
class _PushRoute<T> extends PageRoute<T> {
  _PushRoute({required this.builder});
  final WidgetBuilder builder;

  @override
  Color? get barrierColor => null;
  @override
  String? get barrierLabel => null;
  @override
  bool get maintainState => true;
  @override
  bool get opaque => true;
  @override
  Duration get transitionDuration => const Duration(milliseconds: 320);
  @override
  Duration get reverseTransitionDuration => const Duration(milliseconds: 260);

  @override
  Widget buildPage(BuildContext context, Animation<double> animation, Animation<double> secondaryAnimation) =>
      builder(context);

  @override
  Widget buildTransitions(
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) {
    if (MediaQuery.disableAnimationsOf(context)) return child;
    final curve = CurvedAnimation(parent: animation, curve: Curves.easeOutCubic, reverseCurve: Curves.easeInCubic);
    return SlideTransition(
      position: Tween(begin: const Offset(1, 0), end: Offset.zero).animate(curve),
      child: child,
    );
  }
}
