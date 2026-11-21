import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../glass/controls.dart';
import '../glass/glass.dart';
import '../l10n/app_localizations.dart';
import '../pages/activity/activity_page.dart';
import '../pages/messages/first_run.dart';
import '../pages/messages/messages_page.dart';
import '../pages/messages/session_bits.dart';
import '../pages/projects/projects_page.dart';
import '../state/connection.dart';
import '../state/servers.dart';
import '../state/sessions.dart';
import '../state/store.dart';
import '../theme/tokens.dart';
import '../ui/grow_page.dart';
import '../ui/icons.dart';
import '../ui/servers.dart';
import '../ui/widgets.dart';
import 'insets.dart';
import 'routes.dart';
import 'strip.dart';

/// The three tabs under one floating layer (DESIGN-mobile §2): the server
/// capsule and search at the top, the activity strip and the navigation at
/// the bottom. The floating panes are one BackdropGroup, drawn as one shader
/// (§9.2). Before the first run is done, the first-run steps instead, with
/// no navigation (§3.5).
class Shell extends StatefulWidget {
  const Shell({super.key, this.initialTab = 0});
  final int initialTab;

  /// Lets a page switch tabs (the activity strip opens Activity, §4).
  static ShellScope of(BuildContext context) => context.dependOnInheritedWidgetOfExactType<ShellScope>()!;

  @override
  State<Shell> createState() => _ShellState();
}

class _ShellState extends State<Shell> {
  late int _tab = widget.initialTab;
  late final _drive = ValueNotifier(widget.initialTab);

  /// The server capsule, which settings grows out of (§14.1).
  final _capsule = GrowSource();

  void _select(int i) {
    if (i == _tab) return;
    setState(() => _tab = i);
    _drive.value = i;
  }

  @override
  void dispose() {
    _drive.dispose();
    _capsule.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    return ShellScope(
      tab: _tab,
      select: _select,
      child: GlassPage(
        child: BackdropGroup(
          child: ListenableBuilder(
            listenable: store.servers,
            builder: (context, _) {
              final servers = store.servers.all;
              final adding = store.servers.adding;
              if (servers.isEmpty && adding != null) return FirstRunPage(key: ObjectKey(adding), source: adding);
              return ListenableBuilder(
                listenable: Listenable.merge([store.sessions, for (final s in servers) s.connection]),
                builder: (context, _) => _tabs(context, servers, store.sessions.sessions),
              );
            },
          ),
        ),
      ),
    );
  }

  Widget _tabs(BuildContext context, List<PhoneServer> servers, List<SessionView> all) {
    final pad = MediaQuery.paddingOf(context);
    final width = MediaQuery.sizeOf(context).width;
    final links = [for (final s in servers) s.connection.value];
    final online = links.any((v) => v.state == LinkState.online);
    // With several, what a server not connected had is not running now.
    final connected = {
      for (var i = 0; i < servers.length; i++)
        if (links[i].state == LinkState.online) servers[i].id,
    };
    final sessions = servers.length > 1
        ? [
            for (final s in all)
              if (connected.contains(s.server)) s,
          ]
        : all;
    final navTop = pad.bottom + Floating.navBottom + Floating.navHeight;
    const pages = [MessagesPage(), ActivityPage(), ProjectsPage()];
    StripMode mode(int tab) => stripMode(online: online, tab: tab, sessions: sessions);
    // Each page ends above what floats over it: the navigation, and the
    // strip on the pages that show it.
    double bottom(int tab) {
      final strip = StripSize.heightOf(mode(tab));
      return navTop + Floating.gap + (strip > 0 ? strip + Floating.gap : 0);
    }

    return Stack(
      children: [
        Positioned.fill(
          child: IndexedStack(
            index: _tab,
            children: [
              for (var i = 0; i < pages.length; i++)
                // A hidden tab's spinners and timers stop (§12).
                TickerMode(
                  enabled: i == _tab,
                  child: FloatingInsets(
                    top: pad.top + Floating.top + Floating.control + Floating.gap,
                    bottom: bottom(i),
                    child: pages[i],
                  ),
                ),
            ],
          ),
        ),
        Positioned(
          top: pad.top + Floating.top,
          left: Floating.edge,
          right: Floating.edge,
          height: Floating.control,
          child: _TopBar(links: links, tab: _tab, capsule: _capsule),
        ),
        Positioned(
          left: Floating.edge,
          right: Floating.edge,
          bottom: navTop + Floating.gap,
          child: ActivityStrip(mode: mode(_tab), sessions: sessions, onOpenActivity: () => _select(1)),
        ),
        Positioned(
          left: (width - Floating.navWidth) / 2,
          width: Floating.navWidth,
          bottom: pad.bottom + Floating.navBottom,
          height: Floating.navHeight,
          child: _Nav(
            selected: _tab,
            drive: _drive,
            waiting: online && sessions.any((s) => s.waiting),
            onChanged: (i) {
              _drive.value = i;
              setState(() => _tab = i);
            },
          ),
        ),
      ],
    );
  }
}

class ShellScope extends InheritedWidget {
  const ShellScope({super.key, required this.tab, required this.select, required super.child});

  /// 0 Messages, 1 Activity, 2 Projects.
  final int tab;
  final ValueChanged<int> select;

  @override
  bool updateShouldNotify(ShellScope old) => old.tab != tab;
}

/// The server capsule and search (§2.1, §10.3). The capsule's dot is the
/// connection: Success when connected; a spinner and "· connecting" or
/// "· reconnecting"; Danger and "· can't connect". Settings grows out of the
/// capsule, and the dot flies over to the server card (§14.1).
///
/// With several servers (§16.1) a still mark for each, and the server to know
/// about; the marks do not fly.
class _TopBar extends StatelessWidget {
  const _TopBar({required this.links, required this.tab, required this.capsule});
  final List<ConnectionView> links;
  final int tab;
  final GrowSource capsule;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final t = Tokens.of(context);
    final link = links.first;
    final several = links.length > 1;
    final line = several ? serversLine(l, links) : null;
    final suffix =
        line?.suffix ??
        (several
            ? null
            : switch (link.state) {
                LinkState.connecting => l.connConnecting,
                LinkState.reconnecting => l.connReconnecting,
                LinkState.failed => l.connFailed,
                _ => null,
              });
    final server = line?.name ?? TextSafe.line(link.server, rowTextMost);
    return Row(
      mainAxisAlignment: MainAxisAlignment.spaceBetween,
      children: [
        Flexible(
          child: Semantics(
            button: true,
            label: l.connServerAndSettings,
            value: suffix == null ? server : '$server · $suffix',
            excludeSemantics: true,
            child: Pressable(
              onTap: () => openSettings(context, from: capsule),
              builder: (context, lift) => Glass(
                key: capsule.pane,
                radius: Floating.control / 2,
                lift: lift,
                child: SizedBox(
                  height: Floating.control,
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(13, 0, 14, 0),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        if (several)
                          ServerMarks([for (final v in links) v.state])
                        else
                          GrowSourceMark(
                            source: capsule,
                            child: switch (link.state) {
                              LinkState.connecting || LinkState.reconnecting => const Spinner(size: 12),
                              LinkState.failed => Dot(t.color.danger),
                              LinkState.online => Dot(t.color.success),
                              _ => Dot(t.color.idle),
                            },
                          ),
                        const SizedBox(width: 8),
                        Flexible(
                          child: Text.rich(
                            TextSpan(
                              style: t.control,
                              children: [
                                TextSpan(text: server),
                                if (suffix != null)
                                  TextSpan(
                                    text: ' · $suffix',
                                    style: t.control.copyWith(
                                      fontWeight: FontWeight.w400,
                                      color: t.color.textSecondary,
                                    ),
                                  ),
                              ],
                            ),
                            maxLines: 1,
                            softWrap: false,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        const SizedBox(width: 8),
                        PhIconView(PhIcon.chevronDown, size: 14, color: t.color.textSecondary),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
        const SizedBox(width: Floating.gap),
        Semantics(
          button: true,
          label: l.search,
          child: Pressable(
            onTap: () => openSearch(context),
            builder: (context, lift) => Glass(
              radius: Floating.control / 2,
              lift: lift,
              child: const SizedBox.square(
                dimension: Floating.control,
                child: Center(child: PhIconView(PhIcon.search, size: 20)),
              ),
            ),
          ),
        ),
      ],
    );
  }
}

/// The floating navigation: Messages, Activity, Projects (§2.1). Messages
/// carries a kiln dot while a session waits for you, never a number.
class _Nav extends StatelessWidget {
  const _Nav({required this.selected, required this.drive, required this.waiting, required this.onChanged});
  final int selected;
  final ValueNotifier<int> drive;
  final bool waiting;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final t = Tokens.of(context);
    const icons = [PhIcon.messageCircle, PhIcon.activity, PhIcon.folder];
    final labels = [l.navMessages, l.navActivity, l.navProjects];
    return GlassTabs(
      count: 3,
      height: Floating.navHeight,
      padding: Floating.navPadding,
      initial: selected,
      drive: drive,
      onChanged: onChanged,
      semanticLabels: [waiting ? '${labels[0]}, ${l.navWaiting}' : labels[0], labels[1], labels[2]],
      itemBuilder: (context, i, on) {
        final color = on ? t.color.text : t.color.textSecondary;
        return Column(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Stack(
              clipBehavior: Clip.none,
              children: [
                PhIconView(icons[i], size: 22, color: color),
                if (i == 0 && waiting) Positioned(top: -1, right: -3, child: Dot(t.color.accentDot)),
              ],
            ),
            const SizedBox(height: 2),
            Text(
              labels[i],
              style: t.label.copyWith(color: color, fontWeight: on ? FontWeight.w600 : FontWeight.w400),
            ),
          ],
        );
      },
    );
  }
}
