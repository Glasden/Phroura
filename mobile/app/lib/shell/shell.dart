import 'package:material_ui/material_ui.dart';

import '../glass/controls.dart';
import '../glass/glass.dart';
import '../l10n/app_localizations.dart';
import '../pages/activity/activity_page.dart';
import '../pages/messages/messages_page.dart';
import '../pages/projects/projects_page.dart';
import '../state/connection.dart';
import '../state/sessions.dart';
import '../state/store.dart';
import '../theme/tokens.dart';
import '../ui/icons.dart';
import '../ui/widgets.dart';
import 'insets.dart';
import 'routes.dart';

/// The three tabs under one floating layer (DESIGN-mobile §2): the server
/// capsule and search at the top, the navigation at the bottom. The floating
/// panes are one BackdropGroup, drawn as one shader (§9.2).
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

  void _select(int i) {
    if (i == _tab) return;
    setState(() => _tab = i);
    _drive.value = i;
  }

  @override
  void dispose() {
    _drive.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final pad = MediaQuery.paddingOf(context);
    final width = MediaQuery.sizeOf(context).width;
    final navTop = pad.bottom + Floating.navBottom + Floating.navHeight;
    final pages = const [MessagesPage(), ActivityPage(), ProjectsPage()];
    return ShellScope(
      tab: _tab,
      select: _select,
      child: GlassPage(
        child: BackdropGroup(
          child: Stack(
            children: [
              Positioned.fill(
                child: FloatingInsets(
                  top: pad.top + Floating.top + Floating.control + Floating.gap,
                  // Room for the activity strip too: pages that show it end
                  // above it, and the others are no worse for the space.
                  bottom: navTop + Floating.gap + Floating.stripHeight + Floating.gap,
                  child: IndexedStack(
                    index: _tab,
                    children: [
                      for (var i = 0; i < pages.length; i++)
                        // A hidden tab's spinners stop (§12).
                        TickerMode(enabled: i == _tab, child: pages[i]),
                    ],
                  ),
                ),
              ),
              Positioned(
                top: pad.top + Floating.top,
                left: Floating.edge,
                right: Floating.edge,
                height: Floating.control,
                child: const _TopBar(),
              ),
              Positioned(
                left: (width - Floating.navWidth) / 2,
                width: Floating.navWidth,
                bottom: pad.bottom + Floating.navBottom,
                height: Floating.navHeight,
                child: _Nav(
                  selected: _tab,
                  drive: _drive,
                  onChanged: (i) {
                    _drive.value = i;
                    setState(() => _tab = i);
                  },
                ),
              ),
            ],
          ),
        ),
      ),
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

/// The server capsule and search (§2.1, §10.3).
class _TopBar extends StatelessWidget {
  const _TopBar();

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    final l = L10n.of(context);
    final t = Tokens.of(context);
    return Row(
      mainAxisAlignment: MainAxisAlignment.spaceBetween,
      children: [
        ValueListenableBuilder(
          valueListenable: store.connection,
          builder: (context, c, _) {
            final suffix = switch (c.state) {
              LinkState.connecting => l.connConnecting,
              LinkState.reconnecting => l.connReconnecting,
              LinkState.failed => l.connFailed,
              _ => null,
            };
            return Semantics(
              button: true,
              label: l.connServerAndSettings,
              child: Pressable(
                onTap: () => openSettings(context),
                builder: (context, lift) => Glass(
                  radius: Floating.control / 2,
                  lift: lift,
                  child: SizedBox(
                    height: Floating.control,
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(13, 0, 14, 0),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          switch (c.state) {
                            LinkState.connecting || LinkState.reconnecting => const Spinner(size: 12),
                            LinkState.failed => Dot(t.color.danger),
                            LinkState.online => Dot(t.color.success),
                            _ => Dot(t.color.textMuted),
                          },
                          const SizedBox(width: 8),
                          Text(suffix == null ? c.server : '${c.server} · $suffix', style: t.control),
                          const SizedBox(width: 8),
                          PhIconView(PhIcon.chevronDown, size: 14, color: t.color.textSecondary),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
            );
          },
        ),
        Semantics(
          button: true,
          label: l.searchSessions,
          child: Pressable(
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
  const _Nav({required this.selected, required this.drive, required this.onChanged});
  final int selected;
  final ValueNotifier<int> drive;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final t = Tokens.of(context);
    final sessions = StoreScope.of(context).sessions;
    const icons = [PhIcon.messageCircle, PhIcon.activity, PhIcon.folder];
    final labels = [l.navMessages, l.navActivity, l.navProjects];
    return ListenableBuilder(
      listenable: sessions,
      builder: (context, _) {
        final waiting = sessions.sessions.any((s) => s.state == SessionState.waiting);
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
      },
    );
  }
}
