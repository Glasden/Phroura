import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/settings.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/grow_page.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import '../messages/first_run.dart';
import '../messages/session_bits.dart';
import 'appearance_page.dart';
import 'keep_alive_page.dart';
import 'keys_page.dart';
import 'parts.dart';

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

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = _store;
    return ValueListenableBuilder(
      valueListenable: store.connection,
      builder: (context, v, _) => SettingsScaffold(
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
          ServerCard(view: v, source: store.connection),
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
          _About(view: v),
        ],
      ),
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

/// Opens the first run's server form to change the server (§14.3, §3.5).
Future<void> openServerForm(BuildContext context) =>
    pushPage(context, (_) => GlassPage(child: BackdropGroup(child: const FirstRunPage(editing: true))));

/// The server (§14.3): its name, `user@host:port`, how the connection is,
/// "disconnect" or, once stopped, "connect", and "change server…".
class ServerCard extends StatelessWidget {
  const ServerCard({super.key, required this.view, required this.source});
  final ConnectionView view;
  final ConnectionSource source;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final v = view;
    final name = TextSafe.line(v.server, rowTextMost);
    final address = TextSafe.line(v.address, rowTextMost);
    return SettingsCard(
      semanticLabel: l.settingsServer,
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
        _LinkLine(view: v),
        Transform.translate(
          offset: const Offset(0, -2),
          child: Wrap(
            spacing: 8,
            children: [
              switch (v.state) {
                LinkState.stopped || LinkState.firstRun => SettingsButton(
                  label: l.messagesConnect,
                  kind: SettingsButtonKind.filled,
                  onTap: source.connect,
                ),
                LinkState.failed => SettingsButton(label: l.messagesRetry, onTap: source.retryNow),
                _ => SettingsButton(label: l.messagesDisconnect, onTap: source.disconnect),
              },
              SettingsButton(label: l.settingsEditServer, onTap: () => openServerForm(context)),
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
  const _LinkLine({required this.view});
  final ConnectionView view;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    final v = view;
    final style = t.callout.copyWith(color: t.color.textSecondary);
    final figure = t.monoText(12.5, height: 1.35).copyWith(color: t.color.textSecondary);
    final hollow = Container(
      width: 8,
      height: 8,
      decoration: BoxDecoration(
        shape: BoxShape.circle,
        border: Border.all(color: t.color.textMuted, width: 1.5),
      ),
    );
    final (Widget mark, Widget words) = switch (v.state) {
      LinkState.online => (
        Dot(t.color.success),
        v.onlineSince == null
            ? Text(l.settingsConnectedNow, style: style)
            : Ticking(
                builder: (context) {
                  final time = clock(store.now().difference(v.onlineSince!));
                  return Text.rich(
                    TextSpan(style: style, children: spansWith(l.settingsConnectedFor(time), {time: figure})),
                  );
                },
              ),
      ),
      LinkState.connecting => (const Spinner(size: 12), Text(l.settingsConnecting, style: style)),
      LinkState.reconnecting => (
        const Spinner(size: 12),
        Text.rich(
          TextSpan(
            style: style,
            children: spansWith(l.settingsReconnecting('${v.attempt}'), {' ${v.attempt} ': figure}),
          ),
        ),
      ),
      LinkState.failed => (Dot(t.color.danger), Text(l.settingsFailed, style: style)),
      LinkState.stopped => (hollow, Text(l.settingsStopped, style: style)),
      LinkState.firstRun => (hollow, Text(l.settingsNotSetUp, style: style)),
    };
    return Row(
      children: [
        GrowLanding(child: mark),
        const SizedBox(width: 8),
        Expanded(child: words),
      ],
    );
  }
}

/// The app's version, and the helper's with its protocol (§14.1).
class _About extends StatelessWidget {
  const _About({required this.view});
  final ConnectionView view;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final v = view;
    final value = t.callout.copyWith(fontSize: 13, color: t.color.textSecondary);
    final mono = t.monoText(13, height: 1.35).copyWith(color: t.color.textSecondary);
    final app = TextSafe.line(v.appVersion ?? '', rowTextMost);
    final helper = v.helperVersion == null ? null : TextSafe.line(v.helperVersion!, rowTextMost);
    // Connected means the helper speaks this app's protocol: a helper of
    // another one fails the connection (§3.5).
    final protocol = v.helperProtocol ?? v.appProtocol;
    return SettingsGroup(
      children: [
        SettingsRow(
          title: l.settingsAboutApp,
          minHeight: SettingsSize.aboutRow,
          trailing: Text(app, style: mono),
        ),
        SettingsRow(
          title: l.settingsAboutHelper,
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
        ),
      ],
    );
  }
}
