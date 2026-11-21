import 'package:material_ui/material_ui.dart';

import '../../state/chat.dart';
import 'chat_view.dart';
import 'format.dart';

/// Pushes a subagent's record over the conversation: the same two sides,
/// read-only (ADR-0044, DESIGN-mobile §5.5). How links open goes with it.
Future<void> openAgentRecord(
  BuildContext context, {
  required ChatHandle parent,
  required String agentId,
  required String subtitle,
  bool live = false,
}) {
  final hooks = ChatHooks.of(context);
  return Navigator.of(context).push(
    _RecordRoute(
      builder: (_) => ChatHooks(
        onOpenLink: hooks.onOpenLink,
        child: AgentPage(parent: parent, agentId: agentId, subtitle: subtitle, live: live),
      ),
    ),
  );
}

class AgentPage extends StatefulWidget {
  const AgentPage({super.key, required this.parent, required this.agentId, required this.subtitle, this.live = false});
  final ChatHandle parent;
  final String agentId, subtitle;
  final bool live;

  @override
  State<AgentPage> createState() => _AgentPageState();
}

class _AgentPageState extends State<AgentPage> {
  late final ChatHandle _handle = widget.parent.openAgent(widget.agentId) ?? UnavailableChat();

  @override
  void dispose() {
    _handle.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      ChatView(handle: _handle, subtitle: widget.subtitle, record: true, live: widget.live);
}

/// From the right, as the shell's pushed pages; at once with reduced motion
/// (§12).
class _RecordRoute<T> extends PageRoute<T> {
  _RecordRoute({required this.builder});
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
