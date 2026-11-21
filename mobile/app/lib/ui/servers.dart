import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../l10n/app_localizations.dart';
import '../state/connection.dart';
import '../theme/tokens.dart';
import 'widgets.dart';

/// The longest a server's name is shown.
const serverNameShown = 60;

/// A server's mark with several (DESIGN-mobile §16.1): Success connected; a
/// TextMuted ring connecting or reconnecting, still (several turning at once
/// is too busy); Danger can't connect; TextMuted disconnected.
class ServerMark extends StatelessWidget {
  const ServerMark(this.state, {super.key, this.size = 6});
  final LinkState state;
  final double size;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return switch (state) {
      LinkState.online => Dot(t.color.success, size: size),
      LinkState.failed => Dot(t.color.danger, size: size),
      LinkState.connecting || LinkState.reconnecting => Container(
        width: size,
        height: size,
        decoration: BoxDecoration(
          shape: BoxShape.circle,
          border: Border.all(color: t.color.textMuted, width: size >= 8 ? 1.5 : 1.2),
        ),
      ),
      _ => Dot(t.color.textMuted, size: size),
    };
  }
}

/// The servers' marks side by side, in their order (§16.1).
class ServerMarks extends StatelessWidget {
  const ServerMarks(this.states, {super.key});
  final List<LinkState> states;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      for (var i = 0; i < states.length; i++) ...[if (i > 0) const SizedBox(width: 3), ServerMark(states[i])],
    ],
  );
}

/// What the capsule says with several servers (§16.1): the one to know
/// about and how it is, or how many there are when all is well.
({String name, String? suffix}) serversLine(L10n l, List<ConnectionView> views) {
  String named(List<ConnectionView> of) {
    final first = TextSafe.line(of.first.server, serverNameShown);
    return of.length == 1 ? first : l.serversAnd(first, of.length);
  }

  final failed = views.where((v) => v.state == LinkState.failed).toList();
  if (failed.isNotEmpty) return (name: named(failed), suffix: l.connFailed);
  final coming = views.where((v) => v.state == LinkState.connecting || v.state == LinkState.reconnecting).toList();
  if (coming.isNotEmpty) {
    return (
      name: named(coming),
      suffix: coming.first.state == LinkState.connecting ? l.connConnecting : l.connReconnecting,
    );
  }
  return (name: l.serversCount(views.length), suffix: null);
}

/// A failed server's reason in a few words (§16.2); null when there are none.
String? problemWords(L10n l, LinkProblem? problem) => switch (problem) {
  LinkProblem.authRejected => l.serverProblemAuth,
  LinkProblem.hostKeyChanged => l.serverProblemHostKey,
  LinkProblem.helperMissing => l.serverProblemHelper,
  _ => null,
};
