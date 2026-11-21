import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../glass/glass.dart';
import '../../l10n/app_localizations.dart';
import '../../shell/insets.dart';
import '../../shell/routes.dart';
import '../../state/connection.dart';
import '../../state/prompt.dart';
import '../../state/sessions.dart';
import '../../state/store.dart';
import '../../theme/tokens.dart';
import '../../ui/widgets.dart';
import '../messages/session_bits.dart';

/// The Activity page's measures (DESIGN-mobile §7, canvas D5).
abstract final class ActivitySize {
  static const filterHeight = 36.0;
  static const avatar = 32.0;

  /// The line the avatars hang on runs through their middle.
  static const line = avatar / 2;
  static const gap = 12.0;

  /// Space around an avatar the line keeps clear of.
  static const lineClear = 4.0;
  static const stepHeight = 34.0;
  static const cardRadius = 22.0;

  /// How far the waiting card reaches past the column, each side.
  static const cardOutset = 6.0;
  static const answer = 36.0;
}

enum ActivityFilter { all, waiting, running, ended, error }

/// One block of the page: a turn-level event, or the turn under way.
enum _Kind { live, ended, waiting, error }

class _Block {
  _Block(this.kind, this.session, this.at, [this.event]);
  final _Kind kind;
  final SessionView session;
  final DateTime at;
  final ActivityEvent? event;
}

/// The blocks to show, newest first (§7): a turn ended, a wait that is still
/// on, an error; and for each session at work one live block where its turn
/// began, updated in place. A turn's start is not a block of its own once
/// the turn is over, nor a wait once answered.
List<_Block> _blocks(List<SessionView> sessions, List<ActivityEvent> events) {
  final byId = {for (final s in sessions) s.id: s};
  final out = <_Block>[];
  final lived = <String>{}, waited = <String>{};
  final sorted = [...events]..sort((a, b) => b.at.compareTo(a.at));
  for (final e in sorted) {
    final s = byId[e.sessionId];
    if (s == null) continue;
    switch (e.kind) {
      case ActivityKind.turnStarted:
        if (s.state == SessionState.running && lived.add(s.id)) out.add(_Block(_Kind.live, s, e.at, e));
      case ActivityKind.waiting:
        if (s.waiting && waited.add(s.id)) out.add(_Block(_Kind.waiting, s, e.at, e));
      case ActivityKind.turnEnded:
        out.add(_Block(_Kind.ended, s, e.at, e));
      case ActivityKind.error:
        out.add(_Block(_Kind.error, s, e.at, e));
    }
  }
  for (final s in sessions) {
    if (s.state == SessionState.running && !lived.contains(s.id)) {
      out.add(_Block(_Kind.live, s, s.turnStartedAt ?? s.lastEventAt ?? s.created));
    }
    if (s.waiting && !waited.contains(s.id)) {
      out.add(_Block(_Kind.waiting, s, s.waitingSince ?? s.lastEventAt ?? s.created));
    }
  }
  out.sort((a, b) => b.at.compareTo(a.at));
  return out;
}

/// The Activity page (§7): every session's turn-level events on one line,
/// newest first, with filters.
class ActivityPage extends StatefulWidget {
  const ActivityPage({super.key});

  @override
  State<ActivityPage> createState() => _ActivityPageState();
}

class _ActivityPageState extends State<ActivityPage> {
  final _scroll = ScrollController();
  ActivityFilter _filter = ActivityFilter.all;

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  void _open(SessionView s) {
    StoreScope.of(context).sessions.markSeen(s.id);
    openChat(context, s.id);
  }

  @override
  Widget build(BuildContext context) {
    final store = StoreScope.of(context);
    final insets = FloatingInsets.of(context);
    final l = L10n.of(context);
    final t = Tokens.of(context);
    return ListenableBuilder(
      listenable: store.servers,
      builder: (context, _) => ListenableBuilder(
        listenable: Listenable.merge([store.sessions, for (final s in store.servers.all) s.connection]),
        builder: (context, _) {
          final servers = store.servers.all;
          final views = {for (final s in servers) s.id: s.connection.value};
          final link = servers.first.connection.value;
          // With several servers, each session is live as its own server is (§16.3).
          bool liveOf(SessionView s) => (servers.length > 1 ? views[s.server]?.state : link.state) == LinkState.online;
          final sessions = store.sessions.sessions;
          final all = _blocks(sessions, store.sessions.activity);
          final shown = [
            for (final b in all)
              if (switch (_filter) {
                ActivityFilter.all => true,
                ActivityFilter.waiting => b.kind == _Kind.waiting,
                ActivityFilter.running => b.kind == _Kind.live,
                ActivityFilter.ended => b.kind == _Kind.ended,
                ActivityFilter.error => b.kind == _Kind.error,
              })
                b,
          ];
          final latestEnded = <String, _Block>{};
          for (final b in all) {
            if (b.kind == _Kind.ended) latestEnded.putIfAbsent(b.session.id, () => b);
          }
          // Several: what the first one that can't connect says, while none is connected.
          final noted = servers.length == 1
              ? link
              : views.values.any((v) => v.state == LinkState.online)
              ? null
              : views.values.where((v) => v.state == LinkState.failed).firstOrNull ?? link;
          final note = switch (noted?.state) {
            LinkState.connecting ||
            LinkState.firstRun => l.messagesConnecting(TextSafe.line(noted!.server, rowTextMost)),
            LinkState.failed => l.messagesFailedElsewhere(TextSafe.line(noted!.server, rowTextMost)),
            _ => l.activitySubtitle,
          };
          return CustomScrollView(
            controller: _scroll,
            slivers: [
              SliverPadding(
                padding: EdgeInsets.only(top: insets.top, bottom: insets.bottom),
                sliver: SliverMainAxisGroup(
                  slivers: [
                    SliverToBoxAdapter(
                      child: LargeTitle(
                        l.activityTitle,
                        subtitle: Text(note, style: t.callout.copyWith(color: t.color.textMuted)),
                      ),
                    ),
                    SliverToBoxAdapter(
                      child: _Filters(
                        selected: _filter,
                        waiting: sessions.where((s) => liveOf(s) && s.waiting).length,
                        running: sessions.where((s) => liveOf(s) && s.state == SessionState.running).length,
                        onSelect: (f) => setState(() => _filter = f),
                      ),
                    ),
                    if (shown.isEmpty)
                      SliverFillRemaining(
                        hasScrollBody: false,
                        child: Center(
                          child: Padding(
                            padding: const EdgeInsets.only(bottom: 40),
                            child: Text(
                              all.isEmpty ? l.activityEmpty : l.activityEmptyFilter,
                              style: t.callout.copyWith(color: t.color.textMuted),
                            ),
                          ),
                        ),
                      )
                    else
                      SliverToBoxAdapter(
                        child: BackdropGroup(
                          child: Padding(
                            padding: const EdgeInsets.symmetric(horizontal: Space.row - ActivitySize.cardOutset),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                for (var i = 0; i < shown.length; i++)
                                  _BlockView(
                                    key: ValueKey('${shown[i].kind} ${shown[i].session.id} ${shown[i].at}'),
                                    block: shown[i],
                                    live: liveOf(shown[i].session),
                                    first: i == 0,
                                    last: i == shown.length - 1,
                                    unread:
                                        shown[i].session.unread &&
                                        identical(latestEnded[shown[i].session.id], shown[i]),
                                    onOpen: () => _open(shown[i].session),
                                  ),
                              ],
                            ),
                          ),
                        ),
                      ),
                  ],
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

/// The row of filters (§7): the selected one in Inverse; "waiting" with a
/// kiln dot. Counts are of sessions now waiting and working.
class _Filters extends StatelessWidget {
  const _Filters({required this.selected, required this.waiting, required this.running, required this.onSelect});
  final ActivityFilter selected;
  final int waiting, running;
  final ValueChanged<ActivityFilter> onSelect;

  @override
  Widget build(BuildContext context) {
    final l = L10n.of(context);
    final labels = {
      ActivityFilter.all: l.activityFilterAll,
      ActivityFilter.waiting: l.activityFilterWaiting,
      ActivityFilter.running: l.activityFilterRunning,
      ActivityFilter.ended: l.activityFilterEnded,
      ActivityFilter.error: l.activityFilterError,
    };
    return Semantics(
      container: true,
      label: l.activityFilters,
      child: SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.fromLTRB(Space.row, 0, Space.row, 10),
        child: Row(
          children: [
            for (final f in ActivityFilter.values) ...[
              if (f != ActivityFilter.all) const SizedBox(width: 8),
              _FilterChip(
                label: labels[f]!,
                on: f == selected,
                dot: f == ActivityFilter.waiting,
                count: switch (f) {
                  ActivityFilter.waiting when waiting > 0 => waiting,
                  ActivityFilter.running when running > 0 => running,
                  _ => null,
                },
                onTap: () => onSelect(f),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

class _FilterChip extends StatelessWidget {
  const _FilterChip({required this.label, required this.on, required this.onTap, this.dot = false, this.count});
  final String label;
  final bool on, dot;
  final int? count;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = t.callout.copyWith(
      color: on ? t.color.onInverse : t.color.text,
      fontWeight: on ? FontWeight.w500 : FontWeight.w400,
      height: 1.3,
    );
    return Semantics(
      button: true,
      selected: on,
      child: Material(
        type: MaterialType.button,
        color: on ? t.color.inverse : Colors.transparent,
        shape: StadiumBorder(side: on ? BorderSide.none : BorderSide(color: t.color.border)),
        clipBehavior: Clip.antiAlias,
        child: InkWell(
          onTap: onTap,
          child: Container(
            constraints: const BoxConstraints(minHeight: Floating.target),
            padding: EdgeInsets.symmetric(horizontal: on ? 15 : 13),
            alignment: Alignment.center,
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (dot) ...[Dot(t.color.accentDot, size: 7), const SizedBox(width: 7)],
                Text(label, style: style),
                if (count != null) ...[
                  const SizedBox(width: 5),
                  Text(
                    '$count',
                    style: t.monoText(13.5, height: 1.3).copyWith(color: on ? t.color.onInverse : t.color.textMuted),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// One block on the line: avatar, title and time, then what happened.
class _BlockView extends StatelessWidget {
  const _BlockView({
    super.key,
    required this.block,
    required this.live,
    required this.first,
    required this.last,
    required this.unread,
    required this.onOpen,
  });
  final _Block block;
  final bool live, first, last, unread;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final now = StoreScope.of(context).now();
    final b = block;
    final s = b.session;
    final e = b.event;
    final project = placeOf(s);
    final muted = t.caption.copyWith(color: t.color.textMuted);
    final title = Text(
      TextSafe.line(s.title, rowTextMost),
      style: t.body.copyWith(fontSize: 14.5, fontWeight: FontWeight.w500, height: 1.35),
      maxLines: 1,
      softWrap: false,
      overflow: TextOverflow.ellipsis,
    );
    final time = t.figures;

    // Offline nobody can answer: the wait is a plain block saying what it
    // was before the link went down, as on Messages (§3.5).
    if (b.kind == _Kind.waiting && live) {
      final p = s.prompt;
      return Padding(
        padding: EdgeInsets.only(top: first ? 0 : 4, bottom: last ? 0 : 4),
        child: Stack(
          clipBehavior: Clip.none,
          children: [
            if (!first) _line(context, top: -4, height: 4),
            if (!last) _line(context, bottom: -4, height: 4),
            GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: onOpen,
              child: Glass(
                radius: ActivitySize.cardRadius,
                warm: true,
                padding: const EdgeInsets.all(12),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SessionAvatar.timeline(agent: s.agent, waiting: true),
                    const SizedBox(width: ActivitySize.gap),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Expanded(child: title),
                              const SizedBox(width: 8),
                              Text(when(l, b.at, now), style: time.copyWith(color: t.color.textSecondary)),
                            ],
                          ),
                          const SizedBox(height: 4),
                          Text(
                            '$project · ${p?.kind == WaitKind.question ? l.activityWaitingAnswer : l.activityWaitingApproval}',
                            style: t.caption.copyWith(color: t.color.textSecondary),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                          const SizedBox(height: 2),
                          Row(
                            children: [
                              Expanded(
                                child: Text(
                                  TextSafe.line(p?.question ?? e?.text ?? '', rowTextMost),
                                  style: t.body.copyWith(fontSize: 16, fontWeight: FontWeight.w500, height: 1.35),
                                  maxLines: 2,
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                              const SizedBox(width: 10),
                              _AnswerButton(onTap: onOpen),
                            ],
                          ),
                        ],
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

    final running = b.kind == _Kind.live && live;
    final Widget head;
    final List<Widget> body;
    switch (b.kind) {
      case _Kind.live:
        final store = StoreScope.of(context);
        head = Row(
          children: [
            Expanded(child: title),
            const SizedBox(width: 8),
            if (running && s.turnStartedAt != null)
              Ticking(
                builder: (context) => Text.rich(
                  TextSpan(
                    style: t.caption.copyWith(fontSize: 12, color: t.color.textSecondary),
                    children: [
                      TextSpan(text: '${l.activityWorking} '),
                      TextSpan(
                        text: clock(store.now().difference(s.turnStartedAt!)),
                        style: time.copyWith(color: t.color.textSecondary),
                      ),
                    ],
                  ),
                ),
              )
            else
              Text(when(l, b.at, now), style: time.copyWith(color: t.color.textMuted)),
          ],
        );
        final said = e?.text;
        body = [
          if (!live)
            Text('$project · ${l.messagesWasRunning}', style: muted, maxLines: 1, overflow: TextOverflow.ellipsis)
          else if (said != null && said.trim().isNotEmpty)
            Text(
              '$project · ${l.activityYou(TextSafe.line(said, rowTextMost))}',
              style: t.callout.copyWith(fontSize: 13, color: t.color.textMuted),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            )
          else
            Text(
              '$project · ${l.activityStartedAt(hhmm(b.at))}',
              style: muted,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          if (s.step != null) _StepBox(session: s, running: running),
        ];
      case _Kind.ended:
        head = Row(
          children: [
            if (unread) ...[const UnreadDot(size: 8), const SizedBox(width: 8)],
            Expanded(child: title),
            const SizedBox(width: 8),
            Text(when(l, b.at, now), style: time.copyWith(color: t.color.textMuted)),
          ],
        );
        final reply = e?.text;
        body = [
          Text(
            [project, if (e?.took != null) l.activityTurnEnded(took(l, e!.took!))].join(' · '),
            style: muted,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
          if (reply != null && reply.trim().isNotEmpty)
            Text(
              TextSafe.line(reply, rowTextMost),
              style: t.callout.copyWith(color: t.color.textSecondary),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          if (e?.added != null || e?.removed != null || e?.files != null) _Diff(event: e!),
        ];
      case _Kind.error:
        head = Row(
          children: [
            Expanded(child: title),
            const SizedBox(width: 8),
            Text(when(l, b.at, now), style: time.copyWith(color: t.color.textMuted)),
          ],
        );
        body = [
          Text(
            '$project · ${TextSafe.line(e?.text ?? s.preview ?? l.messagesStateError, rowTextMost)}',
            style: t.callout.copyWith(color: t.color.danger),
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
        ];
      case _Kind.waiting:
        final p = s.prompt;
        head = Row(
          children: [
            Expanded(child: title),
            const SizedBox(width: 8),
            Text(when(l, b.at, now), style: time.copyWith(color: t.color.textMuted)),
          ],
        );
        body = [
          Text(
            '$project · ${p == null
                ? l.messagesWasWaiting
                : p.kind == WaitKind.question
                ? l.messagesWasWaitingAnswer(TextSafe.line(p.question, rowTextMost))
                : l.messagesWasWaitingApproval(TextSafe.line(p.question, rowTextMost))}',
            style: muted,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
        ];
    }

    return InkWell(
      onTap: onOpen,
      child: Stack(
        children: [
          Positioned(
            left: ActivitySize.cardOutset,
            width: ActivitySize.avatar,
            top: 0,
            bottom: 0,
            child: _Rail(first: first, last: last),
          ),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: ActivitySize.cardOutset, vertical: 10),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SessionAvatar.timeline(agent: s.agent, running: running, error: b.kind == _Kind.error),
                const SizedBox(width: ActivitySize.gap),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      head,
                      for (final w in body) ...[const SizedBox(height: 4), w],
                    ],
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _line(BuildContext context, {double? top, double? bottom, required double height}) => Positioned(
    left: ActivitySize.cardOutset + ActivitySize.line - .5,
    width: 1,
    top: top,
    bottom: bottom,
    height: height,
    child: ColoredBox(color: Tokens.of(context).color.hairline),
  );
}

/// The line through a block, broken around its avatar.
class _Rail extends StatelessWidget {
  const _Rail({required this.first, required this.last});
  final bool first, last;

  @override
  Widget build(BuildContext context) {
    final color = Tokens.of(context).color.hairline;
    const avatarTop = 10.0, avatarBottom = avatarTop + ActivitySize.avatar;
    return Stack(
      children: [
        if (!first)
          Positioned(
            left: ActivitySize.line - .5,
            width: 1,
            top: 0,
            height: avatarTop - ActivitySize.lineClear,
            child: ColoredBox(color: color),
          ),
        if (!last)
          Positioned(
            left: ActivitySize.line - .5,
            width: 1,
            top: avatarBottom + ActivitySize.lineClear,
            bottom: 0,
            child: ColoredBox(color: color),
          ),
      ],
    );
  }
}

/// The live block's step (§7): what it does now and how many steps so far.
class _StepBox extends StatelessWidget {
  const _StepBox({required this.session, required this.running});
  final SessionView session;
  final bool running;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final step = session.step!;
    final mono = t.monoText(12, height: 1.3);
    final muted = mono.copyWith(color: t.color.textMuted);
    return Container(
      constraints: const BoxConstraints(minHeight: ActivitySize.stepHeight),
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
      decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(12)),
      child: Row(
        children: [
          if (running) ...[const Spinner(size: 11), const SizedBox(width: 8)],
          Text(TextSafe.line(step.brief ?? step.verb, rowTextMost), style: muted),
          const SizedBox(width: 8),
          Expanded(
            child: StepLine(lead: '', object: step.object ?? '', style: mono, mono: mono),
          ),
          if (session.steps > 0) ...[const SizedBox(width: 8), Text(l.activityStep('${session.steps}'), style: muted)],
        ],
      ),
    );
  }
}

/// Lines added and removed, and files: `+212 −148 · 9 files`.
class _Diff extends StatelessWidget {
  const _Diff({required this.event});
  final ActivityEvent event;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final mono = t.monoText(11.5, height: 1.4).copyWith(color: t.color.textMuted);
    final e = event;
    final parts = <InlineSpan>[
      if (e.added != null)
        TextSpan(
          text: '+${e.added}',
          style: mono.copyWith(color: t.color.success),
        ),
      if (e.added != null && e.removed != null) const TextSpan(text: ' '),
      if (e.removed != null)
        TextSpan(
          text: '−${e.removed}',
          style: mono.copyWith(color: t.color.danger),
        ),
      if (e.files != null)
        TextSpan(text: '${e.added != null || e.removed != null ? ' · ' : ''}${l.activityFiles(e.files!)}'),
    ];
    return Text.rich(TextSpan(style: mono, children: parts));
  }
}

/// "Answer" on a waiting block: opens the conversation, where the panel rises.
class _AnswerButton extends StatelessWidget {
  const _AnswerButton({required this.onTap});
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      child: GestureDetector(
        onTap: onTap,
        child: Container(
          constraints: const BoxConstraints(minHeight: Floating.target, minWidth: Floating.target),
          alignment: Alignment.center,
          child: Container(
            constraints: const BoxConstraints(minHeight: ActivitySize.answer),
            padding: const EdgeInsets.symmetric(horizontal: 14),
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: t.color.inverse,
              borderRadius: BorderRadius.circular(ActivitySize.answer / 2),
            ),
            child: Text(
              L10n.of(context).activityAnswer,
              style: t.callout.copyWith(fontWeight: FontWeight.w500, color: t.color.onInverse, height: 1.3),
            ),
          ),
        ),
      ),
    );
  }
}
