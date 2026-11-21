import 'package:flutter_svg/flutter_svg.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/device.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/servers.dart';
import '../messages/session_bits.dart';
import 'parts.dart';

/// Opens "stay connected when locked" (§14.5).
Future<void> openKeepAlive(BuildContext context) => pushPage(context, (_) => const KeepAlivePage());

/// Staying connected while locked (DESIGN-mobile §14.5, canvas G3): why;
/// the last 24 hours of the connection, which shows whether it works; the
/// system's switches, with the ones the system does not tell left to the
/// user; the proxy note; the persistent notification. Checked again each
/// time the page shows and the app comes back.
class KeepAlivePage extends StatefulWidget {
  const KeepAlivePage({super.key});

  @override
  State<KeepAlivePage> createState() => _KeepAlivePageState();
}

class _KeepAlivePageState extends State<KeepAlivePage> {
  late final _store = StoreScope.of(context);
  late final AppLifecycleListener _life;

  void _refresh() {
    if (mounted) _store.device.refresh();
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
    final device = _store.device;
    return ValueListenableBuilder(
      valueListenable: device,
      builder: (context, k, _) => SettingsScaffold(
        title: l.settingsKeepAlive,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(24, 0, 24, 14),
            child: Text(
              l.settingsKeepWhy,
              style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textSecondary),
            ),
          ),
          DayCard(view: k),
          GroupLabel(l.settingsKeepSwitches),
          SettingsGroup(
            children: [for (final s in k.switches) _SwitchLine(view: s, device: device)],
          ),
          SettingsCard(
            top: Space.card,
            gap: 6,
            children: [
              Text(l.settingsProxyTitle, style: t.body.copyWith(fontWeight: FontWeight.w600)),
              Text(
                l.settingsProxyBody,
                style: t.body.copyWith(fontSize: 14, height: 1.5, color: t.color.textSecondary),
              ),
            ],
          ),
          GroupLabel(l.settingsPersistent),
          SettingsCard(
            gap: 12,
            children: [
              const _NoticePreview(),
              Text(l.settingsPersistentNote, style: t.callout.copyWith(height: 1.5, color: t.color.textSecondary)),
              Align(
                alignment: Alignment.centerLeft,
                child: SettingsButton(
                  label: l.settingsPersistentChannel,
                  trailingIcon: PhIcon.externalLink,
                  onTap: device.openChannel,
                ),
              ),
            ],
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(SettingsSize.labelSide, 14, SettingsSize.labelSide, 0),
            child: Text(l.settingsKeepRecheck, style: t.caption.copyWith(color: t.color.textMuted)),
          ),
        ],
      ),
    );
  }
}

/// The last 24 hours (§14.5): a timeline, Success while connected, a gap
/// at least 3 px wide where it dropped; how many drops, the longest, and
/// whether they all came back by themselves; the longest the screen was off.
class DayCard extends StatelessWidget {
  const DayCard({super.key, required this.view, this.server, this.top = 0});
  final KeepAliveView view;

  /// One server's track alone, without the screen's line: its detail
  /// (§16.5). Nothing while the record has no track of it.
  final String? server;
  final double top;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final k = view;
    final List<Widget> tracks;
    if (server != null) {
      final s = k.servers.where((s) => s.id == server).firstOrNull;
      if (s == null) return const SizedBox.shrink();
      tracks = [_track(context, null, s.since, k.until, s.online, s.drops, s.longestDrop, s.allRecovered)];
    } else {
      // With several servers, a track each under its name (§16.5).
      tracks = k.servers.isEmpty
          ? [_track(context, null, k.since, k.until, k.online, k.drops, k.longestDrop, k.allRecovered)]
          : [
              for (final s in k.servers)
                _track(context, s.name, s.since, k.until, s.online, s.drops, s.longestDrop, s.allRecovered),
            ];
    }
    final screenOff = server == null ? k.longestScreenOff : null;
    return SettingsCard(
      semanticLabel: l.settingsKeepDay,
      top: top,
      children: [
        // The longest screen-off goes to its own line when the two do not
        // fit on one (large text, §11).
        Wrap(
          alignment: WrapAlignment.spaceBetween,
          crossAxisAlignment: WrapCrossAlignment.end,
          spacing: 8,
          runSpacing: 2,
          children: [
            Text(l.settingsKeepDay, style: t.body.copyWith(fontWeight: FontWeight.w600)),
            if (screenOff != null)
              Text(l.settingsKeepScreenOff(took(l, screenOff)), style: t.caption.copyWith(color: t.color.textMuted)),
          ],
        ),
        for (final (i, track) in tracks.indexed) ...[if (i > 0) const SizedBox(height: 6), track],
      ],
    );
  }

  /// One timeline, its ends, and its drops; under [name] when there are
  /// several.
  Widget _track(
    BuildContext context,
    String? name,
    DateTime since,
    DateTime now,
    List<Span> online,
    int drops,
    Duration? longestDrop,
    bool allRecovered,
  ) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final edge = t.monoText(11.5, height: 1.3).copyWith(color: t.color.textMuted);
    final from = DateTime(since.year, since.month, since.day) == DateTime(now.year, now.month, now.day)
        ? hhmm(since)
        : l.settingsKeepYesterdayAt(hhmm(since));
    final summary = drops == 0
        ? l.settingsKeepNoDrops
        : (allRecovered ? l.settingsKeepDrops : l.settingsKeepDropsManual)(
            drops,
            took(l, longestDrop ?? Duration.zero),
          );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (name != null) ...[
          Text(
            TextSafe.line(name, serverNameShown),
            style: t.callout.copyWith(fontWeight: FontWeight.w500, color: t.color.text),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
          const SizedBox(height: 8),
        ],
        Semantics(
          label: l.settingsKeepTimeline(drops),
          image: true,
          child: SizedBox(
            height: 10,
            width: double.infinity,
            child: CustomPaint(
              painter: _Timeline(since: since, until: now, online: online, on: t.color.success, gap: t.surface),
            ),
          ),
        ),
        const SizedBox(height: 10),
        Row(
          children: [
            Expanded(child: Text(from, style: edge)),
            Text(l.settingsKeepNow, style: edge),
          ],
        ),
        const SizedBox(height: 10),
        Text(summary, style: t.callout.copyWith(height: 1.5, color: t.color.textSecondary)),
      ],
    );
  }
}

/// The timeline's bar: a rounded strip, [on] where the connection was up;
/// each drop cut out in the card's color, at least [least] px wide however
/// short it was, so a six-second drop still shows.
class _Timeline extends CustomPainter {
  _Timeline({required this.since, required this.until, required this.online, required this.on, required this.gap});
  final DateTime since, until;
  final List<Span> online;
  final Color on, gap;
  static const least = 3.0;

  @override
  void paint(Canvas canvas, Size size) {
    final total = until.difference(since).inMilliseconds;
    if (total <= 0) return;
    final w = size.width, h = size.height;
    double x(DateTime at) => (at.difference(since).inMilliseconds / total).clamp(0.0, 1.0) * w;
    canvas.save();
    canvas.clipRRect(RRect.fromRectAndRadius(Offset.zero & size, Radius.circular(h / 2)));
    final up = Paint()..color = on;
    for (final s in online) {
      canvas.drawRect(Rect.fromLTRB(x(s.from), 0, x(s.to), h), up);
    }
    final cut = Paint()..color = gap;
    void drop(double a, double b) {
      if (b - a < least) {
        final c = (a + b) / 2;
        a = (c - least / 2).clamp(0.0, w - least);
        b = a + least;
      }
      canvas.drawRect(Rect.fromLTRB(a, 0, b, h), cut);
    }

    var prev = since;
    for (final s in online) {
      if (s.from.isAfter(prev)) drop(x(prev), x(s.from));
      if (s.to.isAfter(prev)) prev = s.to;
    }
    if (online.isNotEmpty && until.isAfter(prev)) drop(x(prev), w);
    canvas.restore();
  }

  @override
  bool shouldRepaint(_Timeline old) =>
      old.since != since || old.until != until || old.online != online || old.on != on || old.gap != gap;
}

/// A system switch (§14.5). What the system tells shows as a state with a
/// Success check; what it does not ("background running" on ColorOS) asks
/// the user, with a Warning triangle, a way to the system's page and "it's
/// on"; once the user said so, a TextMuted check that can be taken back.
class _SwitchLine extends StatelessWidget {
  const _SwitchLine({required this.view, required this.device});
  final SwitchView view;
  final DeviceSource device;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final s = view;
    final (title, note) = switch (s.kind) {
      SystemSwitch.notifications => (l.settingsSwitchNotifications, l.settingsSwitchNotificationsNote),
      SystemSwitch.battery => (l.settingsSwitchBattery, l.settingsSwitchBatteryNote),
      SystemSwitch.background => (
        l.settingsSwitchBackground,
        s.state == SwitchState.unknown || s.state == SwitchState.confirmed
            ? l.settingsSwitchBackgroundUnknown
            : l.settingsSwitchBackgroundNote,
      ),
      SystemSwitch.lockScreen => (l.settingsSwitchLockScreen, l.settingsSwitchLockScreenNote),
    };
    final ok = t.color.success;
    final warn = t.color.warning;
    final mark = switch (s.state) {
      SwitchState.on => StateMark(icon: PhIcon.check, color: ok, label: _onWord(l)),
      SwitchState.off => StateMark(icon: PhIcon.triangleAlert, color: warn, label: _offWord(l)),
      SwitchState.unknown => StateMark(icon: PhIcon.triangleAlert, color: warn, label: l.settingsStateAsk),
      SwitchState.confirmed => StateMark(icon: PhIcon.check, color: t.color.textMuted, label: l.settingsStateConfirmed),
    };
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(title, style: t.body),
        const SizedBox(height: 2),
        Text(note, style: t.caption.copyWith(height: 1.45, color: t.color.textMuted)),
      ],
    );
    if (s.state == SwitchState.on) {
      return SettingsRow(title: title, subtitle: note, trailing: mark, stackWhenLarge: true);
    }
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (largeText(context)) ...[
            words,
            const SizedBox(height: 6),
            mark,
          ] else
            Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(child: words),
                const SizedBox(width: 12),
                Padding(padding: const EdgeInsets.only(top: 1), child: mark),
              ],
            ),
          const SizedBox(height: 4),
          if (s.state == SwitchState.confirmed)
            SettingsButton(
              label: l.settingsTakeBack,
              kind: SettingsButtonKind.plain,
              small: true,
              flush: true,
              onTap: () => device.confirm(s.kind, false),
            )
          else
            Wrap(
              spacing: 8,
              children: [
                SettingsButton(
                  label: l.settingsOpenSystem,
                  trailingIcon: PhIcon.externalLink,
                  onTap: () => device.open(s.kind),
                ),
                if (s.state == SwitchState.unknown)
                  SettingsButton(
                    label: l.settingsAlreadyOn,
                    kind: SettingsButtonKind.plain,
                    onTap: () => device.confirm(s.kind, true),
                  ),
              ],
            ),
        ],
      ),
    );
  }

  String _onWord(L10n l) => switch (view.kind) {
    SystemSwitch.battery => l.settingsStateUnrestricted,
    SystemSwitch.lockScreen =>
      view.lockScreen == LockScreenNotices.hideContent ? l.settingsStateHideContent : l.settingsStateShowAll,
    _ => l.settingsStateAllowed,
  };

  String _offWord(L10n l) => switch (view.kind) {
    SystemSwitch.battery => l.settingsStateOptimized,
    SystemSwitch.lockScreen => l.settingsStateHidden,
    _ => l.settingsStateNotAllowed,
  };
}

/// What the persistent notification looks like (§14.5, §15's draft): the
/// app's mark, "Phroura · connected", and the server with how many sessions
/// work.
class _NoticePreview extends StatelessWidget {
  const _NoticePreview();

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final store = StoreScope.of(context);
    return Semantics(
      container: true,
      label: l.settingsPersistentPreview,
      child: Container(
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(color: t.page, borderRadius: BorderRadius.circular(16)),
        child: ListenableBuilder(
          listenable: Listenable.merge([
            store.servers,
            store.sessions,
            for (final s in store.servers.all) s.connection,
          ]),
          builder: (context, _) {
            final views = store.servers.all.isEmpty
                ? [?store.servers.adding?.value]
                : [for (final s in store.servers.all) s.connection.value];
            if (views.isEmpty) return const SizedBox.shrink();
            final v = views.first;
            final server = TextSafe.line(v.server, rowTextMost);
            final working = store.sessions.sessions.where((s) => s.state == SessionState.running).length;
            final state = switch (v.state) {
              LinkState.online => l.settingsPersistentConnected,
              LinkState.connecting || LinkState.firstRun => l.connConnecting,
              LinkState.reconnecting => l.connReconnecting,
              LinkState.failed => l.connFailed,
              LinkState.stopped => l.settingsPersistentStopped,
            };
            // Several: as the notice says them (§16.6).
            final several = views.length > 1 && views.any((v) => v.state != LinkState.stopped)
                ? _several(l, views, store.sessions.sessions)
                : null;
            return Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Padding(padding: EdgeInsets.only(top: 1), child: AppMark(size: 20)),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        several?.title ?? '${l.settingsAboutApp} · $state',
                        style: t.caption.copyWith(fontSize: 12, color: t.color.textMuted),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        several?.body ??
                            (working == 0
                                ? l.settingsPersistentIdle(server)
                                : l.settingsPersistentWorking(server, working)),
                        style: t.body.copyWith(fontSize: 14),
                        maxLines: 1,
                        softWrap: false,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ],
                  ),
                ),
              ],
            );
          },
        ),
      ),
    );
  }

  /// The persistent notice's words with several servers (§16.6): the server
  /// that most wants knowing, and what the connected ones' sessions do.
  static ({String title, String body}) _several(L10n l, List<ConnectionView> views, List<SessionView> sessions) {
    final active = views.where((v) => v.state != LinkState.stopped).toList();
    final online = active.where((v) => v.state == LinkState.online).toList();
    String name(ConnectionView v) => TextSafe.line(v.server, rowTextMost);
    var title = l.noticeServersConnected(online.length);
    for (final (states, format) in [
      ({LinkState.failed}, l.noticeServerFailed),
      ({LinkState.connecting, LinkState.firstRun}, l.noticeServerConnecting),
      ({LinkState.reconnecting}, l.noticeServerRetrying),
    ]) {
      final matching = active.where((v) => states.contains(v.state)).toList();
      if (matching.isEmpty) continue;
      final first = name(matching.first);
      title = format(matching.length == 1 ? first : l.noticeServersAnd(first, matching.length));
      break;
    }
    final names = {for (final v in online) v.server};
    final shown = sessions.where((s) => names.contains(s.serverName));
    final waiting = shown.where((s) => s.waiting).length;
    final working = shown.where((s) => s.state == SessionState.running).length;
    final body = online.isEmpty
        ? active.map(name).where((s) => s.isNotEmpty).join(' · ')
        : waiting > 0
        ? l.noticeWaitingTotal(waiting)
        : l.noticeWorkingTotal(working);
    return (title: title, body: body);
  }
}

/// The app icon as it stands when nothing waits (internal/ui/appicon,
/// idle-24.svg): its own colors, which do not follow the theme, are these
/// palette values.
class AppMark extends StatelessWidget {
  const AppMark({super.key, this.size = 20});
  final double size;

  static String _hex(Color c) => '#${(c.toARGB32() & 0xFFFFFF).toRadixString(16).padLeft(6, '0')}';

  @override
  Widget build(BuildContext context) {
    final body = _hex(Palette.dark.stage);
    final rim = _hex(Palette.light.textSecondary);
    final prompt = _hex(Palette.light.raised);
    final flame = _hex(Palette.dark.textSecondary);
    return SvgPicture.string(
      '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">'
      '<rect x="1.5" y="1.5" width="21" height="21" rx="4.5" fill="$body"/>'
      '<rect x="2" y="2" width="20" height="20" rx="4" fill="none" stroke="$rim" stroke-width="1"/>'
      '<polyline points="6.5,9.5 10,13 6.5,16.5" fill="none" stroke="$prompt" stroke-width="3" '
      'stroke-linecap="round" stroke-linejoin="round"/>'
      '<path d="M15.2 18Q13 18 13 15.8V12.6C13 11.8 13.3 11.2 13.8 10.4C14.1 11.4 14.7 12 15.4 12.2C15.4 10.4 '
      '16.2 9.4 16.9 8.4C17.5 7.5 17.8 6.6 18 5.2C18.8 6.8 19 8.4 19 10V15.8Q19 18 16.8 18Z" fill="$flame"/>'
      '</svg>',
      width: size,
      height: size,
      excludeFromSemantics: true,
    );
  }
}
