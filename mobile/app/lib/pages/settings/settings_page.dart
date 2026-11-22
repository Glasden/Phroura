import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/servers.dart';
import '../../state/settings.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/grow_page.dart';
import '../../ui/icons.dart';
import '../../ui/servers.dart';
import '../../ui/widgets.dart';
import '../messages/connection_cards.dart' show authorizedKeys;
import '../messages/first_run.dart';
import '../messages/session_bits.dart';
import 'appearance_page.dart';
import 'keep_alive_page.dart';
import 'keys_page.dart';
import 'parts.dart';
import 'spawn_settings.dart';
import 'server_page.dart';

/// Settings (DESIGN-mobile §14, canvas G1): only this phone's. The server
/// card, then four groups: connection, notifications, appearance and chat,
/// about. It grows out of the server capsule (§14.1).
class SettingsPage extends StatefulWidget {
  const SettingsPage({super.key});

  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  late final _store = StoreScope.of(context);

  /// The switches' row says what wants the user (§14.5): look again when the
  /// page opens and when the app comes back from the system's settings.
  late final AppLifecycleListener _life;

  /// Covered by one of its sub-pages, the one on top looks (§14.5).
  void _refresh() {
    if (mounted && (ModalRoute.of(context)?.isCurrent ?? true)) _store.device.refresh();
  }

  @override
  void initState() {
    super.initState();
    _life = AppLifecycleListener(onResume: _refresh);
    WidgetsBinding.instance.addPostFrameCallback((_) => _refresh());
  }

  @override
  void dispose() {
    _life.dispose();
    super.dispose();
  }

  /// "添加服务器" is open: the server it adds is no unfinished one (§16.5).
  bool _addOpen = false;

  Future<void> _add() async {
    final source = _store.servers.add();
    setState(() => _addOpen = true);
    await openServerForm(context, source, adding: true);
  }

  /// The one being added under the only server's card (§16.5).
  Future<void> _removeAdding(ConnectionSource adding, ServersSource servers) async {
    if (await confirmRemoveServer(context, adding.value)) servers.removeAdding();
  }

  @override
  Widget build(BuildContext context) {
    final store = _store;
    return ListenableBuilder(
      listenable: store.servers,
      builder: (context, _) {
        final servers = store.servers;
        if (servers.adding == null) _addOpen = false;
        return ListenableBuilder(
          listenable: Listenable.merge([for (final s in servers.all) s.connection, ?servers.adding]),
          builder: (context, _) => _page(context, servers),
        );
      },
    );
  }

  /// The server (§14.3): one's card; with several, a row each that opens
  /// its detail, the unfinished one last; and a way to add one more (§16.5).
  List<Widget> _servers(BuildContext context, ServersSource servers, ConnectionSource first) {
    final l = L10n.of(context);
    final unfinished = _addOpen ? null : servers.adding;
    final room = (servers.adding == null || _addOpen) && servers.all.length < serversMost;
    if (servers.several) {
      return [
        SettingsGroup(
          children: [
            for (final s in servers.all) ServerRow(view: s.connection.value, onTap: () => openServer(context, s)),
            if (unfinished != null)
              ServerRow(
                view: unfinished.value,
                onTap: () =>
                    openServer(context, PhoneServer(id: '', connection: unfinished, sessions: _store.sessions)),
              ),
          ],
        ),
        if (room) AddServerButton(onTap: _add),
      ];
    }
    return [
      ServerCard(view: first.value, source: first),
      // A second one left unfinished: its card under the first (§16.5).
      if (unfinished != null && !identical(unfinished, first)) ...[
        ServerCard(view: unfinished.value, source: unfinished, landing: false, top: Space.card),
        DangerAction(
          label: l.settingsRemoveServer,
          note: l.settingsRemoveServerNote,
          onTap: () => _removeAdding(unfinished, servers),
        ),
      ],
      if (room) AddServerButton(onTap: _add),
    ];
  }

  Widget _page(BuildContext context, ServersSource servers) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = _store;
    // The only one back to being set up (its fingerprint forgotten, its
    // address changed): it stands in until it connects again, as before.
    final links = servers.all.isEmpty ? [?servers.adding] : [for (final s in servers.all) s.connection];
    if (links.isEmpty) return const SizedBox.shrink();
    final v = links.first.value;
    final several = servers.all.length > 1;
    return SettingsScaffold(
      contentTop: Floating.top + Floating.control + Floating.gap,
      fade: 84,
      solid: .5,
      children: [
        Padding(
          padding: const EdgeInsets.only(bottom: 2),
          child: LargeTitle(
            l.settingsTitle,
            subtitle: Text(l.settingsIntro, style: t.callout.copyWith(color: t.color.textMuted)),
          ),
        ),
        ..._servers(context, servers, links.first),
        // One server: its spawn settings under it (§17.4); several, in each
        // one's detail.
        if (!servers.several && servers.all.isNotEmpty) SpawnGroup(serverId: servers.all.first.id),
        GroupLabel(l.settingsGroupConnection),
        SettingsGroup(
          children: [
            SettingsRow(
              icon: PhIcon.keyRound,
              title: l.settingsKey,
              subtitle: _keyLine(context, v),
              chevron: true,
              onTap: () => openKeys(context),
            ),
            // With several, each fingerprint is in its server's detail (§16.5).
            if (!several)
              SettingsRow(
                icon: PhIcon.shieldCheck,
                title: l.settingsHostKey,
                subtitle: v.trustedHostKey == null
                    ? l.settingsHostKeyNone
                    : v.hostKeyTrustedAt == null
                    ? l.settingsHostKeyChecked
                    : l.settingsHostKeyCheckedOn('${v.hostKeyTrustedAt!.month}', '${v.hostKeyTrustedAt!.day}'),
                chevron: true,
                onTap: () => openKeys(context),
              ),
          ],
        ),
        GroupLabel(l.settingsGroupNotify),
        ListenableBuilder(
          listenable: Listenable.merge([store.settings, store.device]),
          builder: (context, _) {
            final s = store.settings;
            final wanting = store.device.value.wanting;
            return SettingsGroup(
              children: [
                SwitchRow(
                  icon: PhIcon.bell,
                  title: l.settingsNotifyWaiting,
                  subtitle: l.settingsNotifyWaitingNote,
                  value: s.notifyWaiting,
                  onChanged: (on) => s.notifyWaiting = on,
                ),
                SwitchRow(
                  icon: PhIcon.checkCheck,
                  title: l.settingsNotifyTurn,
                  subtitle: l.settingsNotifyTurnNote,
                  value: s.notifyTurnEnded,
                  onChanged: (on) => s.notifyTurnEnded = on,
                ),
                SwitchRow(
                  icon: PhIcon.bot,
                  title: l.settingsNotifySubagents,
                  subtitle: l.settingsNotifySubagentsNote,
                  value: s.notifySubagents,
                  onChanged: (on) => s.notifySubagents = on,
                ),
                SettingsRow(
                  icon: PhIcon.smartphone,
                  title: l.settingsKeepAlive,
                  subtitle: wanting == 0
                      ? l.settingsKeepAliveFine
                      : Row(
                          children: [
                            PhIconView(PhIcon.triangleAlert, size: 13, color: t.color.warning),
                            const SizedBox(width: 5),
                            Expanded(
                              child: Text(
                                l.settingsKeepAliveWanting(wanting),
                                style: t.caption.copyWith(height: 1.45, color: t.color.textSecondary),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ),
                          ],
                        ),
                  chevron: true,
                  onTap: () => openKeepAlive(context),
                ),
              ],
            );
          },
        ),
        GroupNote(l.settingsNotifyFootnote),
        GroupLabel(l.settingsGroupLook),
        ListenableBuilder(
          listenable: store.settings,
          builder: (context, _) {
            final s = store.settings;
            return SettingsGroup(
              children: [
                SettingsRow(
                  icon: PhIcon.palette,
                  title: l.settingsAppearance,
                  subtitle: '${themeName(l, s.theme)} · ${materialName(l, s.material)}',
                  chevron: true,
                  onTap: () => openAppearance(context),
                ),
                SwitchRow(
                  icon: PhIcon.layers,
                  title: l.settingsFullCards,
                  subtitle: l.settingsFullCardsNote,
                  value: s.fullCards,
                  onChanged: (on) => s.fullCards = on,
                ),
                SwitchRow(
                  icon: PhIcon.image,
                  title: l.settingsShowImages,
                  subtitle: l.settingsShowImagesNote,
                  value: s.showImages,
                  onChanged: (on) => s.showImages = on,
                ),
              ],
            );
          },
        ),
        GroupLabel(l.settingsGroupAbout),
        // With several, each helper is in its server's detail (§16.5).
        _About(app: v.appVersion, helpers: several ? const [] : [v]),
      ],
    );
  }

  /// "ED25519 · SHA256:4kPqZ…9wLm": the key's kind and, shortened, its
  /// fingerprint.
  Object _keyLine(BuildContext context, ConnectionView v) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final fp = v.keyFingerprint;
    if (fp == null && v.publicKeyLine == null) return l.settingsKeyNone;
    final kind = keyKind(v.publicKeyLine);
    final style = t.caption.copyWith(height: 1.45, color: t.color.textMuted);
    return Text.rich(
      TextSpan(
        style: style,
        children: [
          if (kind != null) TextSpan(text: fp == null ? kind : '$kind · '),
          if (fp != null)
            TextSpan(
              text: shortFingerprint(TextSafe.line(fp, pathTextMost)),
              style: t.monoText(12, height: 1.45).copyWith(color: t.color.textMuted),
            ),
        ],
      ),
      maxLines: 1,
      softWrap: false,
      overflow: TextOverflow.ellipsis,
    );
  }
}

/// The kind of key a line of authorized_keys holds, as ssh-keygen writes it:
/// `ED25519`, `RSA`, `ECDSA`. Null when the line has none of them.
String? keyKind(String? line) {
  if (line == null) return null;
  for (final word in line.split(' ')) {
    final w = word.trim();
    if (w == 'ssh-ed25519' || w == 'sk-ssh-ed25519@openssh.com') return 'ED25519';
    if (w == 'ssh-rsa') return 'RSA';
    if (w.startsWith('ecdsa-sha2-') || w.startsWith('sk-ecdsa-sha2-')) return 'ECDSA';
  }
  return null;
}

String themeName(L10n l, ThemeChoice c) => switch (c) {
  ThemeChoice.dark => l.settingsThemeDark,
  ThemeChoice.light => l.settingsThemeLight,
  ThemeChoice.system => l.settingsThemeSystem,
};

String materialName(L10n l, GlassMaterial m) => switch (m) {
  GlassMaterial.glass => l.settingsMaterialGlass,
  GlassMaterial.solid => l.settingsMaterialSolid,
};

/// Opens the first run's server form to change the server (§14.3, §3.5);
/// [adding] one (§16.5), or going on with one not finished ([keep]).
Future<void> openServerForm(BuildContext context, ConnectionSource source, {bool adding = false, bool keep = false}) =>
    pushPage(
      context,
      (_) => GlassPage(
        child: BackdropGroup(
          child: FirstRunPage(source: source, editing: !adding, adding: adding, keep: keep),
        ),
      ),
    );

/// Under the server cards: a dashed pill, as "添加项目" (§16.5).
class AddServerButton extends StatelessWidget {
  const AddServerButton({super.key, required this.onTap});
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.card, Space.card, Space.card, 0),
      child: Center(
        child: Semantics(
          button: true,
          child: Material(
            type: MaterialType.button,
            color: Colors.transparent,
            shape: DashedBorder(color: t.color.border),
            clipBehavior: Clip.antiAlias,
            child: InkWell(
              onTap: onTap,
              child: SizedBox(
                height: Floating.target,
                child: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 18),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      PhIconView(PhIcon.plus, size: 15, color: t.color.textSecondary),
                      const SizedBox(width: 8),
                      Text(l.settingsAddServer, style: t.callout.copyWith(color: t.color.textSecondary)),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// The server (§14.3): its name, `user@host:port`, how the connection is,
/// "disconnect" or, once stopped, "connect", and "change server…".
class ServerCard extends StatelessWidget {
  const ServerCard({
    super.key,
    required this.view,
    required this.source,
    this.landing = true,
    this.top = 0,
    this.failureBelow = false,
  });
  final ConnectionView view;
  final ConnectionSource source;

  /// In a server's detail, over the failure card (§16.5): the line gives
  /// the reason, and retrying is the failure card's, so this offers
  /// "disconnect".
  final bool failureBelow;

  /// The capsule's dot lands on its mark (§14.1): with one server only
  /// (§16.1).
  final bool landing;
  final double top;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final v = view;
    final name = TextSafe.line(v.server, rowTextMost);
    final address = TextSafe.line(v.address, rowTextMost);
    return SettingsCard(
      semanticLabel: l.settingsServer,
      top: top,
      padding: const EdgeInsets.fromLTRB(14, 14, 14, 12),
      gap: 12,
      children: [
        Row(
          children: [
            Container(
              width: 44,
              height: 44,
              decoration: BoxDecoration(color: t.page, borderRadius: BorderRadius.circular(14)),
              alignment: Alignment.center,
              child: PhIconView(PhIcon.server, size: 20, color: t.color.textSecondary),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(name, style: t.title, maxLines: 1, softWrap: false, overflow: TextOverflow.ellipsis),
                  const SizedBox(height: 2),
                  Text(
                    address,
                    style: t.monoText(12.5, height: 1.4).copyWith(color: t.color.textMuted),
                    maxLines: 1,
                    softWrap: false,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
              ),
            ),
          ],
        ),
        _LinkLine(view: v, landing: landing, reason: failureBelow),
        Transform.translate(
          offset: const Offset(0, -2),
          child: Wrap(
            spacing: 8,
            children: [
              switch (v.state) {
                // One left unfinished (§16.5): its setup goes on where it was.
                LinkState.firstRun => SettingsButton(
                  label: l.settingsContinueSetup,
                  kind: SettingsButtonKind.filled,
                  onTap: () => openServerForm(context, source, adding: true, keep: true),
                ),
                LinkState.stopped => SettingsButton(
                  label: l.messagesConnect,
                  kind: SettingsButtonKind.filled,
                  onTap: source.connect,
                ),
                LinkState.failed when !failureBelow => SettingsButton(label: l.messagesRetry, onTap: source.retryNow),
                _ => SettingsButton(label: l.messagesDisconnect, onTap: source.disconnect),
              },
              if (v.state != LinkState.firstRun)
                SettingsButton(label: l.settingsEditServer, onTap: () => openServerForm(context, source)),
            ],
          ),
        ),
      ],
    );
  }
}

/// How the connection is, with the capsule's mark (§10.3): connected and for
/// how long; connecting or reconnecting; can't connect; stopped by the user,
/// who is told it will not come back by itself (§14.3). The capsule's dot
/// flies to the mark as settings grows out of the capsule, and back (§14.1).
class _LinkLine extends StatelessWidget {
  const _LinkLine({required this.view, required this.landing, this.reason = false});
  final ConnectionView view;
  final bool landing;

  /// Can't connect says why (§16.5).
  final bool reason;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final v = view;
    final hollow = Container(
      width: 8,
      height: 8,
      decoration: BoxDecoration(
        shape: BoxShape.circle,
        border: Border.all(color: t.color.textMuted, width: 1.5),
      ),
    );
    final Widget mark = switch (v.state) {
      LinkState.online => Dot(t.color.success),
      LinkState.connecting || LinkState.reconnecting => const Spinner(size: 12),
      LinkState.failed => Dot(t.color.danger),
      LinkState.stopped || LinkState.firstRun => hollow,
    };
    final words = linkWords(
      context,
      v,
      t.callout.copyWith(color: t.color.textSecondary),
      t.monoText(12.5, height: 1.35).copyWith(color: t.color.textSecondary),
      reason: reason,
    );
    return Row(
      children: [
        if (landing) GrowLanding(child: mark) else mark,
        const SizedBox(width: 8),
        Expanded(child: words),
      ],
    );
  }
}

/// How a server's connection is, in words: connected and for how long,
/// connecting, reconnecting and which time, can't connect, stopped, not set
/// up. [short], a row's (§16.5): stopped without what it means, can't
/// connect with its reason; [reason]: can't connect with its reason.
Widget linkWords(
  BuildContext context,
  ConnectionView v,
  TextStyle style,
  TextStyle figure, {
  bool short = false,
  bool reason = false,
}) {
  final l = L10n.of(context);
  final store = StoreScope.of(context);
  Text line(String s) =>
      Text(s, style: style, maxLines: short ? 1 : null, overflow: short ? TextOverflow.ellipsis : null);
  return switch (v.state) {
    LinkState.online =>
      v.onlineSince == null
          ? line(l.settingsConnectedNow)
          : Ticking(
              builder: (context) {
                final time = clock(store.now().difference(v.onlineSince!));
                return Text.rich(
                  TextSpan(style: style, children: spansWith(l.settingsConnectedFor(time), {time: figure})),
                );
              },
            ),
    LinkState.connecting => line(l.settingsConnecting),
    LinkState.reconnecting => Text.rich(
      TextSpan(style: style, children: spansWith(l.settingsReconnecting('${v.attempt}'), {' ${v.attempt} ': figure})),
    ),
    LinkState.failed when short || reason => line(switch (problemWords(l, v.problem)) {
      null => l.connFailed,
      final words => '${l.connFailed} · $words',
    }),
    LinkState.failed => line(l.settingsFailed),
    LinkState.stopped => line(short ? l.serverStopped : l.settingsStopped),
    LinkState.firstRun => line(l.settingsServerUnfinished),
  };
}

/// A server's row with several (§16.5): its mark, its name, how it is, and
/// the arrow into its detail.
class ServerRow extends StatelessWidget {
  const ServerRow({super.key, required this.view, required this.onTap});
  final ConnectionView view;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return SettingsRow(
      leading: ServerMark(view.state, size: 8),
      title: TextSafe.line(view.server, serverNameShown),
      subtitle: linkWords(
        context,
        view,
        t.caption.copyWith(height: 1.45, color: t.color.textMuted),
        t.monoText(12, height: 1.45).copyWith(color: t.color.textMuted),
        short: true,
      ),
      chevron: true,
      onTap: onTap,
    );
  }
}

/// "移除这台服务器…", asked once more: what goes from the phone, and that
/// the server's authorized_keys keeps its line (§16.5).
Future<bool> confirmRemoveServer(BuildContext context, ConnectionView v) {
  final l = L10n.of(context);
  final name = v.server.isEmpty ? v.address : v.server;
  return confirmDanger(
    context,
    title: l.settingsRemoveServerTitle(TextSafe.line(name, serverNameShown)),
    body: l.settingsRemoveServerBody(authorizedKeys),
    confirm: l.settingsRemoveServerConfirm,
  );
}

/// The app's version, and the helper's with its protocol (§14.1).
class _About extends StatelessWidget {
  const _About({required this.app, required this.helpers});
  final String? app;

  /// The one server's; with several none, each in its detail (§16.5).
  final List<ConnectionView> helpers;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final mono = t.monoText(13, height: 1.35).copyWith(color: t.color.textSecondary);
    return SettingsGroup(
      children: [
        SettingsRow(
          title: l.settingsAboutApp,
          minHeight: SettingsSize.aboutRow,
          trailing: Text(TextSafe.line(app ?? '', rowTextMost), style: mono),
        ),
        for (final v in helpers) HelperRow(view: v, title: l.settingsAboutHelper),
      ],
    );
  }
}

/// The helper on a server, and the protocol it speaks (§14.1).
class HelperRow extends StatelessWidget {
  const HelperRow({super.key, required this.view, required this.title});
  final ConnectionView view;
  final String title;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final v = view;
    final value = t.callout.copyWith(fontSize: 13, color: t.color.textSecondary);
    final mono = t.monoText(13, height: 1.35).copyWith(color: t.color.textSecondary);
    final helper = v.helperVersion == null ? null : TextSafe.line(v.helperVersion!, rowTextMost);
    // Connected means the helper speaks this app's protocol: a helper of
    // another one fails the connection (§3.5).
    final protocol = v.helperProtocol ?? v.appProtocol;
    return SettingsRow(
      title: title,
      minHeight: SettingsSize.aboutRow,
      trailing: helper == null
          ? Text(l.settingsAboutHelperUnknown, style: value.copyWith(color: t.color.textMuted))
          : Text.rich(
              TextSpan(
                style: value,
                children: spansWith(l.settingsAboutHelperValue(helper, protocol == null ? '–' : '$protocol'), {
                  helper: mono,
                  if (protocol != null) ' $protocol': mono,
                }),
              ),
            ),
    );
  }
}
