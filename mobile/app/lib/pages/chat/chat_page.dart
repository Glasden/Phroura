import 'package:material_ui/material_ui.dart';

import '../../shell/routes.dart';
import '../../state/chat.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import 'chat_view.dart';
import 'format.dart';

// DESIGN-mobile §5 (canvas D2, D3, F row). The waiting-for-you panel and its
// folded capsule are track C's (lib/pages/prompt/prompt_panel.dart); this
// page places them (§5.4, §6.1). How a confirmed link opens comes from a
// ChatHooks above the page; the two settings of §5 from AppSettings.

/// A session's conversation, opened while the page is.
class ChatPage extends StatefulWidget {
  const ChatPage({super.key, required this.sessionId, this.preselect});
  final String sessionId;

  /// Hand to PromptPanel: the option tapped on a Messages card.
  final int? preselect;

  @override
  State<ChatPage> createState() => _ChatPageState();
}

class _ChatPageState extends State<ChatPage> {
  PhoneStore? _store;
  ChatHandle? _handle;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final store = StoreScope.of(context);
    if (store == _store) return;
    _handle?.close();
    _store = store;
    _handle = store.chats.open(widget.sessionId);
  }

  @override
  void dispose() {
    _handle?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final store = _store!;
    return ListenableBuilder(
      listenable: store.sessions,
      builder: (context, _) {
        final sessions = store.sessions.sessions;
        SessionView? named(String name) => sessions.where((s) => s.name == name).firstOrNull;
        final session = sessions.where((s) => s.id == widget.sessionId).firstOrNull;
        // In the Messages page's order: the warm capsule opens who waited
        // longest.
        final others = [
          for (final s in messagesOrder(sessions))
            if (s.waiting && s.id != widget.sessionId) s,
        ];
        final live = session?.state == SessionState.running || session?.state == SessionState.waiting;
        return ChatView(
          handle: _handle!,
          subtitle: _subtitle(session),
          session: session,
          agent: session?.agent,
          live: live,
          preselect: widget.preselect,
          others: others,
          sessionNamed: named,
          // Whoever opens a session marks it seen, as the lists do.
          onOpenSession: (name) {
            final s = named(name);
            if (s == null) return;
            store.sessions.markSeen(s.id);
            openChat(context, s.id);
          },
        );
      },
    );
  }

  /// "title · project"; a session without an agent shows its name and
  /// folder (§5.1).
  static String _subtitle(SessionView? s) {
    if (s == null) return '';
    if (s.agent == null) return '${s.name} · ${homePath(s.path)}';
    return '${s.title} · ${s.project}';
  }
}
