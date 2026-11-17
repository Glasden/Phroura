import 'package:flutter/foundation.dart';
import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../shell/insets.dart';
import '../../shell/routes.dart';
import '../../shell/shell.dart';
import '../../state/connection.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import 'connection_cards.dart';
import 'session_bits.dart';
import 'session_row.dart';
import 'waiting_card.dart';

/// The Messages page (DESIGN-mobile §3): who waits, as glass cards; then
/// every session by its last turn-level event. While connecting, a still
/// placeholder; while the link is down, the list from before it went down
/// under a banner; when it failed for good, what to do about it.
class MessagesPage extends StatefulWidget {
  const MessagesPage({super.key});

  @override
  State<MessagesPage> createState() => _MessagesPageState();
}

class _MessagesPageState extends State<MessagesPage> {
  final _scroll = ScrollController();
  final _area = GlobalKey();

  /// The ids in the order on screen. It changes only while nobody holds or
  /// scrolls the list (§3.1).
  List<String> _order = const [];
  bool _pending = false;
  int _pointers = 0;
  bool _scrolling = false;

  /// The waiting card unfolded by the user; the earliest by default (§3.5).
  String? _open;

  bool get _held => _pointers > 0 || _scrolling;

  void _release() {
    if (!_held && _pending) setState(() {});
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  /// The sessions in the order to show: [messagesOrder], except that while
  /// the list is held the rows keep their places and new ones go last.
  List<SessionView> _arrange(List<SessionView> sessions) {
    final desired = messagesOrder(sessions);
    final ids = [for (final s in desired) s.id];
    if (!_held) {
      _order = ids;
      _pending = false;
    } else {
      final present = ids.toSet();
      final kept = [
        for (final id in _order)
          if (present.contains(id)) id,
      ];
      final keptSet = kept.toSet();
      _order = [
        ...kept,
        for (final id in ids)
          if (!keptSet.contains(id)) id,
      ];
      _pending = !listEquals(_order, ids);
    }
    final byId = {for (final s in sessions) s.id: s};
    return [for (final id in _order) byId[id]!];
  }

  void _openChat(SessionView s, {int? preselect}) {
    StoreScope.of(context).sessions.markSeen(s.id);
    openChat(context, s.id, preselect: preselect);
  }

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    final insets = FloatingInsets.of(context);
    final l = L10n.of(context);
    return ValueListenableBuilder(
      valueListenable: store.connection,
      builder: (context, link, _) => ListenableBuilder(
        listenable: store.sessions,
        builder: (context, _) {
          final sessions = store.sessions.sessions;
          final kept = link.state == LinkState.reconnecting || link.state == LinkState.stopped;
          final live = link.state == LinkState.online;
          final slivers = <Widget>[
            SliverToBoxAdapter(child: LargeTitle(l.messagesTitle, subtitle: _count(context, link, sessions))),
          ];
          if (link.state == LinkState.failed) {
            slivers.add(
              SliverToBoxAdapter(
                child: FailureCard(view: link, source: store.connection),
              ),
            );
          } else if (link.state == LinkState.connecting || link.state == LinkState.firstRun) {
            slivers.add(const SliverToBoxAdapter(child: _Placeholder()));
          } else if (live && sessions.isEmpty) {
            slivers.add(const SliverFillRemaining(hasScrollBody: false, child: _Empty()));
          } else {
            if (kept) {
              slivers.add(
                SliverToBoxAdapter(
                  child: LinkBanner(view: link, source: store.connection),
                ),
              );
            }
            slivers.add(SliverToBoxAdapter(child: _list(context, _arrange(sessions), live, link.home)));
          }
          return Listener(
            onPointerDown: (_) => _pointers++,
            onPointerUp: (_) {
              _pointers--;
              _release();
            },
            onPointerCancel: (_) {
              _pointers--;
              _release();
            },
            child: NotificationListener<ScrollNotification>(
              onNotification: (n) {
                if (n is ScrollStartNotification) {
                  _scrolling = true;
                } else if (n is ScrollEndNotification) {
                  _scrolling = false;
                  _release();
                }
                return false;
              },
              child: CustomScrollView(
                controller: _scroll,
                slivers: [
                  SliverPadding(
                    padding: EdgeInsets.only(top: insets.top, bottom: insets.bottom),
                    sliver: SliverMainAxisGroup(slivers: slivers),
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }

  Widget _list(BuildContext context, List<SessionView> sessions, bool live, String? home) {
    final waiting = [
      for (final s in sessions)
        if (s.waiting && live) s.id,
    ];
    if (_open != null && !waiting.contains(_open)) _open = null;
    final open = _open ?? (waiting.isEmpty ? null : waiting.first);
    return BackdropGroup(
      child: Column(
        key: _area,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (final s in sessions)
            Mover(
              key: ValueKey(s.id),
              area: _area,
              child: !(live && s.waiting)
                  ? SessionRow(session: s, live: live, home: home, onTap: () => _openChat(s))
                  : Padding(
                      padding: const EdgeInsets.fromLTRB(Space.card, 0, Space.card, CardSize.below),
                      child: s.id == open
                          ? WaitingCard(
                              session: s,
                              onOpen: () => _openChat(s),
                              onOption: (i) => _openChat(s, preselect: i),
                            )
                          : FoldedCard(session: s, onTap: () => setState(() => _open = s.id)),
                    ),
            ),
        ],
      ),
    );
  }

  /// The line under the title (§3.4, §3.5).
  Widget? _count(BuildContext context, ConnectionView link, List<SessionView> sessions) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final muted = t.callout.copyWith(color: t.color.textMuted);
    switch (link.state) {
      case LinkState.connecting || LinkState.firstRun:
        return Text(l.messagesConnecting(TextSafe.line(link.server, rowTextMost)), style: muted);
      case LinkState.online:
        if (sessions.isEmpty) return Text(l.messagesNoSessions, style: muted);
        final waiting = sessions.where((s) => s.waiting).length;
        final running = sessions.where((s) => s.state == SessionState.running).length;
        final errors = sessions.where((s) => s.state == SessionState.error).length;
        final rest = [if (running > 0) l.messagesCountRunning(running), if (errors > 0) l.messagesCountError(errors)];
        return Row(
          children: [
            if (waiting > 0) ...[Dot(t.color.accentDot), const SizedBox(width: 7)],
            Flexible(
              child: Text.rich(
                TextSpan(
                  children: [
                    TextSpan(
                      text: waiting > 0 ? l.messagesCountWaiting(waiting) : l.messagesNoneWaiting,
                      style: t.callout.copyWith(fontWeight: FontWeight.w500),
                    ),
                    if (rest.isNotEmpty) TextSpan(text: ' · ${rest.join(' · ')}', style: muted),
                  ],
                ),
              ),
            ),
          ],
        );
      case LinkState.reconnecting || LinkState.stopped || LinkState.failed:
        return null;
    }
  }
}

/// Where the list will be, before the first snapshot: still grey bars, no
/// shimmer (§3.5).
class _Placeholder extends StatelessWidget {
  const _Placeholder();

  static const _widths = [(.62, .80), (.46, .66), (.70, .52), (.40, .72), (.56, .60)];

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    Widget bar(double height, double widthFactor, double alpha) => FractionallySizedBox(
      alignment: Alignment.centerLeft,
      widthFactor: widthFactor,
      child: Container(
        height: height,
        decoration: BoxDecoration(
          color: t.surface.withValues(alpha: alpha),
          borderRadius: BorderRadius.circular(height / 2),
        ),
      ),
    );
    return ExcludeSemantics(
      child: Column(
        children: [
          for (final (a, b) in _widths)
            SizedBox(
              height: RowSize.height,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(18, 0, Space.row, 0),
                child: Row(
                  children: [
                    Container(
                      width: 44,
                      height: 44,
                      decoration: BoxDecoration(color: t.surface, shape: BoxShape.circle),
                    ),
                    const SizedBox(width: 14),
                    Expanded(
                      child: Column(
                        mainAxisAlignment: MainAxisAlignment.center,
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [bar(11, a, 1), const SizedBox(height: 9), bar(9, b, .6)],
                      ),
                    ),
                  ],
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// No sessions on the server (§3.5): start one from Projects (ADR-0068 §3).
class _Empty extends StatelessWidget {
  const _Empty();

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(40, 0, 40, 40),
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Container(
            width: 64,
            height: 64,
            decoration: BoxDecoration(color: t.surface, shape: BoxShape.circle),
            alignment: Alignment.center,
            child: PhIconView(PhIcon.squareTerminal, size: 28, color: t.color.textSecondary),
          ),
          const SizedBox(height: 14),
          Text(
            l.messagesEmptyTitle,
            style: t.title.copyWith(fontSize: 18, fontWeight: FontWeight.w500),
            textAlign: TextAlign.center,
          ),
          const SizedBox(height: 14),
          Text(
            l.messagesEmptyBody,
            style: t.body.copyWith(fontSize: 14, height: 1.55, color: t.color.textMuted),
            textAlign: TextAlign.center,
          ),
          const SizedBox(height: 18),
          PillButton(
            label: l.messagesEmptyAction,
            height: 44,
            side: 22,
            onTap: () => context.getInheritedWidgetOfExactType<ShellScope>()?.select(2),
          ),
        ],
      ),
    );
  }
}
