import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import '../../state/chat.dart';
import 'format.dart';
import 'turns.dart';

/// What the conversation's pieces share: the handle, the transcript as
/// turns, and what the page does when they are tapped. The clock is
/// ChatClock's.
///
/// A new transcript does not rebuild those who read it here: a turn that
/// shows something else is a new [Turn], and the list builds that one again
/// (see [Transcript]). The session's step changes several times a second
/// while the agent works, and is not here at all.
class ChatScope extends InheritedWidget {
  const ChatScope({
    super.key,
    required super.child,
    required this.handle,
    required this.transcript,
    required this.folds,
    required this.image,
    required this.heldImage,
    this.cwd,
    this.live = true,
    this.waiting = false,
    this.fullCards = false,
    this.showImages = true,
    this.onShowSteps,
    this.onShowTurn,
    this.onOpenAgent,
    this.onOpenSession,
    this.sessions = const {},
  });

  final ChatHandle handle;
  final Transcript transcript;

  /// The session's directory, for paths written from it.
  final String? cwd;

  /// Whether the agent can still move: spinners turn and timers run only
  /// then (DESIGN §9.20: a stale subscription does not spin).
  final bool live;

  /// The agent waits for the user: an open turn's line says so.
  final bool waiting;

  /// The settings of §5 (AppSettings): cards whole instead of folded, and
  /// the pictures the agent read.
  final bool fullCards, showImages;

  /// Cards unfolded in this conversation, in memory only (§5.5).
  final Folds folds;

  /// A picture's bytes, cached by the page: asking is what fetches them,
  /// at once, or with [spaced] in turn after the others asked for so.
  final Future<Uint8List?> Function(ImageRef ref, {bool spaced}) image;

  /// The same when the page has asked for them before, null otherwise.
  final Future<Uint8List?>? Function(ImageRef ref) heldImage;

  /// The process line of a turn was tapped: show its steps. Given the
  /// turn's id.
  final ValueChanged<String>? onShowSteps;

  /// A reply in the steps was tapped: show its turn in the conversation.
  final ValueChanged<String>? onShowTurn;
  final void Function(String agentId, String title)? onOpenAgent;

  /// Opens a session by its tmux name, when it still exists: [sessions] has
  /// the names of those that do.
  final ValueChanged<String>? onOpenSession;
  final Set<String> sessions;

  static ChatScope of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<ChatScope>()!;

  @override
  bool updateShouldNotify(ChatScope old) =>
      old.cwd != cwd ||
      old.live != live ||
      old.waiting != waiting ||
      old.fullCards != fullCards ||
      old.showImages != showImages ||
      !setEquals(old.sessions, sessions);
}

/// The time running things' timers count to, in whole seconds. Apart from
/// ChatScope: it changes every second while the agent moves, and only the
/// timers need to hear it, not every turn on the screen.
class ChatClock extends InheritedWidget {
  const ChatClock({super.key, required this.now, required super.child});
  final DateTime now;

  static DateTime of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<ChatClock>()!.now;

  @override
  bool updateShouldNotify(ChatClock old) => old.now != now;
}

/// How long since [since], as a timer shows it: the one piece of its row
/// that a tick rebuilds.
class Elapsed extends StatelessWidget {
  const Elapsed({super.key, required this.since, required this.style});
  final DateTime since;
  final TextStyle style;

  @override
  Widget build(BuildContext context) => Text(clock(ChatClock.of(context).difference(since)), style: style);
}

/// Which cards the user unfolded.
class Folds extends ChangeNotifier {
  final _open = <String>{};
  bool isOpen(String id) => _open.contains(id);
  void toggle(String id) {
    if (!_open.remove(id)) _open.add(id);
    notifyListeners();
  }

  /// Unfolds it, as the search does to show a hit inside (DESIGN-mobile
  /// §5.7).
  void open(String id) {
    if (_open.add(id)) notifyListeners();
  }

  void clear() {
    if (_open.isEmpty) return;
    _open.clear();
    notifyListeners();
  }
}
