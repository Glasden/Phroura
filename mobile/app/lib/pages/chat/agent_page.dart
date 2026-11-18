import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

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
  late final ChatHandle _handle = widget.parent.openAgent(widget.agentId) ?? _Unavailable();

  @override
  void dispose() {
    _handle.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      ChatView(handle: _handle, subtitle: widget.subtitle, record: true, live: widget.live);
}

/// A record that cannot be opened: the page says it cannot be read.
class _Unavailable extends ChangeNotifier with Unsearchable implements ChatHandle {
  @override
  final state = ChatState();
  @override
  Object? get error => 'unavailable';
  @override
  bool get opening => false;
  @override
  bool get hasOlder => false;
  @override
  bool get loadingOlder => false;
  @override
  Object? get olderError => null;
  @override
  void loadOlder() {}
  @override
  Future<Uint8List?> image({required int offset, String? toolId, required int index}) async => null;
  @override
  Future<Sent> send(String text, {List<String> attachments = const []}) async => const Sent.not(NotSent.other);
  @override
  final Attachments attachments = NoAttachments();
  @override
  Future<Sent> interrupt() async => const Sent.not(NotSent.other);
  @override
  Future<ModelCatalog> models() async => ModelCatalog.empty;
  @override
  Future<ModelSent> switchModel(ModelChange change) async => const ModelSent(Sent.not(NotSent.other));
  @override
  ModelConflict? get modelConflict => null;
  @override
  ChatHandle? openAgent(String agentId) => null;
  @override
  void close() {}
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
