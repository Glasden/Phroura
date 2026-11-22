import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/spawns.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import 'parts.dart';

// DESIGN-mobile §17.4: what this phone keeps for spawn cards on one server.

/// The "子 agent" group of a server: the switch and its state, and the two
/// lists the cards fill.
class SpawnGroup extends StatelessWidget {
  const SpawnGroup({super.key, required this.serverId});
  final String serverId;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final spawns = StoreScope.of(context).spawns;
    return ListenableBuilder(
      listenable: spawns,
      builder: (context, _) {
        final trusted = spawns.trusted(serverId), places = spawns.places(serverId);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            GroupLabel(l.spawnSettingsGroup),
            SettingsGroup(
              children: [
                SwitchRow(
                  icon: PhIcon.workflow,
                  title: l.spawnSettingsSwitch,
                  subtitle: _stateLine(l, spawns.state(serverId)),
                  value: spawns.enabled(serverId),
                  onChanged: (on) => spawns.setEnabled(serverId, on),
                ),
                SettingsRow(
                  icon: PhIcon.shieldCheck,
                  title: l.spawnSettingsTrusted,
                  trailing: _Count(trusted.length),
                  chevron: true,
                  onTap: () => pushPage(context, (_) => SpawnTrustPage(serverId: serverId)),
                ),
                SettingsRow(
                  icon: PhIcon.folder,
                  title: l.spawnSettingsPlaces,
                  trailing: _Count(places.length),
                  chevron: true,
                  onTap: () => pushPage(context, (_) => SpawnPlacesPage(serverId: serverId)),
                ),
              ],
            ),
          ],
        );
      },
    );
  }

  static String _stateLine(L10n l, StandinState s) => switch (s) {
    StandinState.listening => l.spawnSettingsListening,
    StandinState.idle => l.spawnSettingsIdle,
    StandinState.replaced => l.spawnSettingsReplaced,
    StandinState.failed => l.spawnSettingsFailed,
    StandinState.unsupported => l.spawnSettingsUnsupported,
    StandinState.off => l.spawnSettingsOff,
  };
}

class _Count extends StatelessWidget {
  const _Count(this.n);
  final int n;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Text('$n', style: t.figures.copyWith(color: t.color.textSecondary));
  }
}

/// "11 月 22 日起": when the phone took it.
String _since(L10n l, DateTime at) {
  final d = at.toLocal();
  return l.spawnSettingsSince('${d.month}', '${d.day}');
}

/// The presets this phone lets run without asking on one server (§17.4).
class SpawnTrustPage extends StatelessWidget {
  const SpawnTrustPage({super.key, required this.serverId});
  final String serverId;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final spawns = StoreScope.of(context).spawns;
    return ListenableBuilder(
      listenable: spawns,
      builder: (context, _) {
        final list = spawns.trusted(serverId);
        return SettingsScaffold(
          title: l.spawnSettingsTrusted,
          children: [
            if (list.isEmpty)
              GroupNote(l.spawnSettingsTrustedEmpty)
            else
              SettingsGroup(
                children: [
                  for (final trust in list)
                    SettingsRow(
                      title: TextSafe.line(trust.presetId, 64),
                      subtitle: _since(l, trust.at),
                      stackWhenLarge: true,
                      trailing: SettingsButton(
                        label: l.spawnSettingsRevoke,
                        small: true,
                        onTap: () => spawns.revokeTrust(serverId, trust),
                      ),
                    ),
                ],
              ),
          ],
        );
      },
    );
  }
}

/// The repositories and directories this phone allowed children to run in
/// on one server (§17.4).
class SpawnPlacesPage extends StatelessWidget {
  const SpawnPlacesPage({super.key, required this.serverId});
  final String serverId;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final spawns = StoreScope.of(context).spawns;
    return ListenableBuilder(
      listenable: spawns,
      builder: (context, _) {
        final list = spawns.places(serverId);
        return SettingsScaffold(
          title: l.spawnSettingsPlaces,
          children: [
            if (list.isEmpty)
              GroupNote(l.spawnSettingsPlacesEmpty)
            else
              SettingsGroup(
                children: [
                  for (final place in list)
                    SettingsRow(
                      title: TextSafe.middlePath(place.path, 44),
                      subtitle: _since(l, place.at),
                      stackWhenLarge: true,
                      trailing: SettingsButton(
                        label: l.spawnSettingsRevoke,
                        small: true,
                        onTap: () => spawns.revokePlace(serverId, place),
                      ),
                    ),
                ],
              ),
          ],
        );
      },
    );
  }
}
