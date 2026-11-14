import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';

import '../../state/chat.dart';
import '../../state/sessions.dart';
import 'format.dart';
import 'turns.dart';

/// What the conversation's pieces share: the handle, the transcript as
/// turns, the session, and what the page does when they are tapped. The
/// clock is ChatClock's.
class ChatScope extends InheritedWidget {
  const ChatScope({
    super.key,
    required super.child,
    required this.handle,
    required this.transcript,
    required this.folds,
    required this.image,
    this.session,
    this.cwd,
    this.live = true,
    this.waiting = false,
    this.fullCards = false,
    this.showImages = true,
    this.onShowSteps,
    this.onShowTurn,
    this.onOpenAgent,
    this.onOpenSession,
    this.sessionNamed,
  });

  final ChatHandle handle;
  final Transcript transcript;
  final SessionView? session;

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

  /// A picture's bytes, cached by the page.
  final Future<Uint8List?> Function(ImageRef ref) image;

  /// The process line of [turn] was tapped: show its steps.
  final ValueChanged<int>? onShowSteps;

  /// A reply in the steps was tapped: show [turn] in the conversation.
  final ValueChanged<int>? onShowTurn;
  final void Function(String agentId, String title)? onOpenAgent;

  /// Opens a session by its tmux name, when it still exists.
  final ValueChanged<String>? onOpenSession;
  final SessionView? Function(String name)? sessionNamed;

  static ChatScope of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<ChatScope>()!;

  @override
  bool updateShouldNotify(ChatScope old) =>
      old.transcript != transcript ||
      old.session != session ||
      old.live != live ||
      old.waiting != waiting ||
      old.fullCards != fullCards ||
      old.showImages != showImages;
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

  void clear() {
    if (_open.isEmpty) return;
    _open.clear();
    notifyListeners();
  }
}
