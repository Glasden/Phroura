import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/servers.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/servers.dart';
import '../messages/connection_cards.dart' show FailureCard;
import 'keep_alive_page.dart' show DayCard;
import 'keys_page.dart' show HostKeyCard, confirmForgetHostKey;
import 'parts.dart';
import 'spawn_settings.dart';
import 'settings_page.dart' show HelperRow, ServerCard, confirmRemoveServer;

/// Opens one server's detail (DESIGN-mobile §16.5).
Future<void> openServer(BuildContext context, PhoneServer server) =>
    pushPage(context, (_) => ServerPage(server: server));

/// One server of several (§16.5): its card, and under it the failure card
/// when it can't connect; its own last 24 hours; its fingerprint; its
/// helper; removing it. It stays while the phone keeps the server, set up
/// or being set up again (its fingerprint forgotten, its address changed),
/// and goes once the server is removed.
class ServerPage extends StatefulWidget {
  const ServerPage({super.key, required this.server});
  final PhoneServer server;

  @override
  State<ServerPage> createState() => _ServerPageState();
}

class _ServerPageState extends State<ServerPage> {
  late final _store = StoreScope.of(context);
  bool _leaving = false;

  ConnectionSource get _link => widget.server.connection;

  @override
  void initState() {
    super.initState();
    // Its track as the record has it now (§14.5).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _store.device.refresh();
    });
  }

  bool _adding(ServersSource servers) => identical(servers.adding, _link);
  bool _kept(ServersSource servers) => _adding(servers) || servers.all.any((s) => identical(s.connection, _link));

  /// Removed: this page goes, and a page over it stays.
  void _leave() {
    if (_leaving) return;
    _leaving = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final route = ModalRoute.of(context);
      if (route == null) return;
      if (route.isCurrent) {
        Navigator.of(context).pop();
      } else {
        Navigator.of(context).removeRoute(route);
      }
    });
  }

  Future<void> _remove(ServersSource servers) async {
    if (!await confirmRemoveServer(context, _link.value) || !mounted) return;
    final adding = _adding(servers);
    _leaving = true;
    Navigator.of(context).pop();
    if (adding) {
      servers.removeAdding();
    } else {
      servers.remove(widget.server.id);
    }
  }

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final servers = _store.servers;
    return ListenableBuilder(
      listenable: Listenable.merge([servers, _link, _store.device]),
      builder: (context, _) {
        if (!_kept(servers)) _leave();
        final v = _link.value;
        final adding = _adding(servers);
        // As the store allows: never the last one set up (§16.5).
        final removable = adding ? servers.all.isNotEmpty : servers.all.length > 1;
        return SettingsScaffold(
          title: TextSafe.line(v.server, serverNameShown),
          children: [
            ServerCard(view: v, source: _link, landing: false, failureBelow: true),
            if (v.state == LinkState.failed) ...[
              const SizedBox(height: Space.card),
              FailureCard(view: v, source: _link),
            ],
            if (!adding) ...[
              DayCard(view: _store.device.value, server: widget.server.id, top: Space.card),
              SpawnGroup(serverId: widget.server.id),
              GroupLabel(l.settingsHostKey),
              HostKeyCard(view: v, named: false),
              if (v.trustedHostKey != null)
                DangerAction(
                  label: l.settingsForget,
                  note: l.settingsForgetNote,
                  onTap: () => confirmForgetHostKey(context, v, _link),
                ),
              GroupLabel(l.settingsGroupAbout),
              SettingsGroup(
                children: [HelperRow(view: v, title: l.settingsAboutHelper)],
              ),
            ],
            if (removable)
              DangerAction(
                label: l.settingsRemoveServer,
                note: l.settingsRemoveServerNote,
                onTap: () => _remove(servers),
              ),
          ],
        );
      },
    );
  }
}
