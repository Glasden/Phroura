import 'dart:async';
import 'dart:math' as math;
import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import 'attach.dart';
import 'cards.dart';
import 'follow_list.dart';
import 'format.dart';
import 'markdown.dart';
import 'marks.dart';
import 'picture_flight.dart';
import 'recap_card.dart';
import 'scope.dart';
import 'turns.dart';
import 'viewer.dart';

/// A row's words as Markdown, the same widget each time: a turn built again
/// for a new row of its process leaves the words it had as they are, laid
/// out. A search's hit in them is marked (DESIGN-mobile §5.7).
Widget _markdown(ChatRow row) =>
    RowMark(rows: [(row.offset, row.index)], child: _words[row] ??= ChatMarkdown(row.text!));
final _words = Expando<ChatMarkdown>();

/// A turn as the conversation's item: built again when it is another turn
/// (see [Transcript]), or becomes or stops being the last one.
FollowItem turnItem(Turn turn, {required bool last}) {
  final from = turn.first, to = turn.last;
  return FollowItem(
    id: turn.id,
    token: (turn, last),
    from: (from.offset, from.index),
    to: (to.offset, to.index),
    build: () => Padding(
      padding: const EdgeInsets.only(bottom: ChatSize.turnGap),
      child: TurnView(turn: turn, last: last),
    ),
  );
}

/// What the agent's screen shows of a recap now (Codex, ADR-0119), under the
/// last turn [after] ends with: built again when it changes, folding away
/// when the screen no longer shows it.
FollowItem screenRecapItem((String, String, DateTime?) recap, {required ChatRow after}) {
  final at = (after.offset, after.index);
  return FollowItem(
    id: 'screenRecap',
    token: recap,
    from: at,
    to: at,
    build: () => Padding(
      padding: const EdgeInsets.only(bottom: ChatSize.turnGap),
      child: RecapCard(text: recap.$1, next: recap.$2, at: recap.$3),
    ),
  );
}

/// One turn of the conversation side (DESIGN-mobile §5.2): the user's words,
/// one line for the work between, the cards of what it dispatched, the final
/// reply, the files it changed, the pictures it read, and copy.
///
/// While the agent works at it (ADR-0057) there is no line above: what it
/// said last stands where the reply will be, and under everything a line
/// says what it does now. What it says next takes the place of what it said.
class TurnView extends StatefulWidget {
  const TurnView({super.key, required this.turn, required this.last});
  final Turn turn;
  final bool last;

  @override
  State<TurnView> createState() => _TurnViewState();

  /// The first of the words it shows: other words came when this changes.
  static String? _said(Turn t) {
    for (final r in t.interim) {
      if ((r.text ?? '').trim().isNotEmpty) return _at(r);
    }
    for (final r in t.reply) {
      if (r.kind == 'text' && (r.text ?? '').trim().isNotEmpty) return _at(r);
    }
    return null;
  }

  static String _at(ChatRow r) => 'row:${r.offset}:${r.index}';

  static bool _compacted(ChatRow r) => r.kind == 'notice' && r.notice == 'compacted';

  static bool _showProcess(Turn t) =>
      !t.ended ||
      t.end == TurnEnd.interrupted ||
      t.process.any((r) => !(r.kind == 'notice' && r.notice == 'compacted'));

  static String _replyText(Turn t) => t.replyText.map((r) => r.text ?? '').join('\n\n').trim();

  static Widget _head(TurnHead h) => switch (h) {
    DelegationResultHead(:final round) => DelegationResultCard(round: round),
    SubagentResultHead() || WorkflowResultHead() => NativeResultCard(head: h),
    NoticeHead(:final notice) => SmallNotice(row: notice.row, icon: PhIcon.squareTerminal),
  };

  static Widget? _replyRow(BuildContext context, Turn t, ChatRow r) {
    if (r.kind == 'text') {
      final text = r.text ?? '';
      return text.trim().isEmpty ? null : _markdown(r);
    }
    if (r.kind != 'notice') return null;
    return switch (r.notice) {
      'apiError' => ApiErrorLine(row: r, hint: t.end == TurnEnd.failed && identical(r, t.reply.last)),
      'compacted' => CompactedLine(row: r),
      'turnEnd' || 'interrupted' || 'task' || 'toPlanner' || 'toExecutor' => null,
      _ => (r.text ?? r.summary) == null ? null : SmallNotice(row: r),
    };
  }
}

class _TurnViewState extends State<TurnView> with SingleTickerProviderStateMixin {
  /// New words fade in over the ones they replace; a turn that comes on
  /// screen with its words shows them at once.
  late final _arrive = AnimationController(vsync: this, duration: ChatSize.saidFade, value: 1);

  @override
  void didUpdateWidget(TurnView old) {
    super.didUpdateWidget(old);
    final said = TurnView._said(widget.turn);
    if (said != null && said != TurnView._said(old.turn) && !widget.turn.ended) {
      if (MediaQuery.disableAnimationsOf(context)) {
        _arrive.value = 1;
      } else {
        _arrive.forward(from: 0);
      }
    }
  }

  @override
  void dispose() {
    _arrive.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scope = ChatScope.of(context);
    final tr = scope.transcript;
    final t = widget.turn;
    final last = widget.last;
    final reply = TurnView._replyText(t);
    const at = TurnView._at;
    // The agent works at it now: a stale subscription, or a session that
    // went idle with no end written, shows the line above as before.
    final working = !t.ended && scope.live && t.live != null;
    // A compaction after the reply closes the turn: under everything else.
    var bodyEnd = t.reply.length;
    while (bodyEnd > 0 && TurnView._compacted(t.reply[bodyEnd - 1])) {
      bodyEnd--;
    }
    // Each under a name of its own: when the turn is built again with a
    // block more or less (earlier rows joined it, a card came), the others
    // stay the elements they were, and keep their layout.
    // Rows 44 high that look 32 give the space back to the gaps around them.
    final said = <(String, Widget, double)>[
      for (final r in t.interim)
        if ((r.text ?? '').trim().isNotEmpty) (at(r), FadeTransition(opacity: _arrive, child: _markdown(r)), 0),
      for (final r in t.reply.take(bodyEnd))
        if (TurnView._replyRow(context, t, r) case final w?)
          (at(r), r.kind == 'text' ? FadeTransition(opacity: _arrive, child: w) : w, 0),
    ];
    final cards = <(String, Widget, double)>[
      for (final s in t.subagents) ...[
        ('agent:${s.id}', SubagentRow(agent: s), 0.0),
        for (final c in tr.childrenOf(s.id)) ('agent:${c.id}', SubagentRow(agent: c, indent: 1), 0.0),
      ],
      for (final w in t.workflows) ('workflow:${w.run}', WorkflowCard(workflow: w), 0),
      for (final d in t.tasks) ('task:${d.id}', DelegationTaskCard(round: d), 0),
      for (final d in t.unreported) ('result:${d.id}', DelegationResultCard(round: d), 0),
    ];
    final blocks = <(String, Widget, double)>[
      for (final (i, h) in t.heads.indexed) ('head:$i', TurnView._head(h), 0),
      if (t.user != null)
        (
          'user',
          RowMark(
            rows: [(t.user!.offset, t.user!.index)],
            child: UserBubble(row: t.user!),
          ),
          0,
        ),
      for (final r in t.process)
        if (r.kind == 'notice' && r.notice == 'compacted') (at(r), CompactedLine(row: r), 0),
      if (!working && TurnView._showProcess(t)) ('process', ProcessLine(turn: t, last: last), ProcessLine.inset),
      // Working: its words, then what it dispatched, then what it does now,
      // the newest lowest. Ended: the cards are part of the work, over the
      // reply.
      if (working) ...said,
      ...cards,
      if (!working) ...said,
      if (t.ended && t.changes.isNotEmpty) ('changes', ChangesCard(turn: t), 0),
      if (scope.showImages && t.images.isNotEmpty) ('shots', ShotStrip(images: t.images), 0),
      if (t.ended && reply.isNotEmpty) ('copy', CopyRow(text: reply), CopyRow.inset),
      for (final r in t.reply.skip(bodyEnd)) (at(r), CompactedLine(row: r), 0),
      for (final r in t.recaps)
        if ((r.text ?? '').isNotEmpty)
          (
            at(r),
            RowMark(
              rows: [(r.offset, r.index)],
              child: RecapCard(text: r.text!, at: r.at),
            ),
            0,
          ),
      if (working) ('live', LiveLine(turn: t), LiveLine.inset),
    ];
    final children = <Widget>[];
    final names = <String>{};
    for (var i = 0; i < blocks.length; i++) {
      final (name, block, _) = blocks[i];
      if (i > 0) children.add(SizedBox(height: ChatSize.gap - blocks[i - 1].$3 - blocks[i].$3));
      // A name twice (two agents under one id) has no key the second time.
      children.add(names.add(name) ? KeyedSubtree(key: ValueKey(name), child: block) : block);
    }
    return Column(crossAxisAlignment: CrossAxisAlignment.stretch, children: children);
  }
}

/// The user's words: right-aligned in a Surface bubble, plain text; the
/// pictures they sent in one row under the words (§5.2, ADR-0055 §5).
class UserBubble extends StatelessWidget {
  const UserBubble({super.key, required this.row});
  final ChatRow row;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final text = row.text ?? '';
    final pictures = row.images;
    return LayoutBuilder(
      builder: (context, box) {
        final width = box.maxWidth * ChatSize.bubbleShare;
        if (pictures == 0) {
          return Align(
            alignment: Alignment.centerRight,
            child: ConstrainedBox(
              constraints: BoxConstraints(maxWidth: width),
              child: DecoratedBox(
                decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(ChatSize.bubbleRadius)),
                child: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
                  child: MarkedText(text, style: t.chat),
                ),
              ),
            ),
          );
        }
        // Pictures: the bubble frames them with a narrow margin, the words
        // keep their own padding inside it.
        const frame = 6.0;
        return Align(
          alignment: Alignment.centerRight,
          child: ConstrainedBox(
            constraints: BoxConstraints(maxWidth: width),
            child: DecoratedBox(
              decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(ChatSize.bubbleRadius)),
              child: Padding(
                padding: const EdgeInsets.all(frame),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (text.isNotEmpty)
                      Padding(
                        padding: const EdgeInsets.fromLTRB(16 - frame, 10 - frame, 16 - frame, 8),
                        child: MarkedText(text, style: t.chat),
                      ),
                    _SentPictures(row: row, width: width - frame * 2),
                  ],
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}

/// The pictures of a user's message, one row: as many as fit in [width],
/// the rest folded into "+n" on the last (ADR-0041, ADR-0055 §5). Their
/// bytes come from the transcript; not under the setting for what the agent
/// read.
class _SentPictures extends StatefulWidget {
  const _SentPictures({required this.row, required this.width});
  final ChatRow row;
  final double width;

  @override
  State<_SentPictures> createState() => _SentPicturesState();
}

class _SentPicturesState extends State<_SentPictures> {
  final _spots = <PictureSpot>[];

  @override
  void dispose() {
    for (final s in _spots) {
      s.dispose();
    }
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final row = widget.row, width = widget.width;
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final refs = [
      for (var k = 0; k < row.images; k++) ImageRef(offset: row.offset, toolId: null, index: k, label: l.chatUserImage),
    ];
    const cell = AttachSize.sent, gap = AttachSize.sentGap;
    final fits = math.max(1, ((width + gap) / (cell + gap)).floor());
    final shown = math.min(fits, refs.length);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 0; i < shown; i++) ...[
          if (i > 0) const SizedBox(width: gap),
          Thumb(
            image: refs[i],
            width: cell,
            height: cell,
            radius: ChatSize.bubbleRadius - 6,
            more: i == shown - 1 && refs.length > shown ? refs.length - shown + 1 : 0,
            spot: spotAt(_spots, i),
            onTap: () => openViewer(
              context,
              images: refs,
              initial: i,
              load: scope.image,
              spots: [for (var k = 0; k < shown; k++) spotAt(_spots, k)],
            ),
          ),
        ],
      ],
    );
  }
}

/// The work between the user's words and the reply, folded into a line:
/// how it ended, how long it took, how many steps; tapped, the steps
/// (§5.2, DESIGN §9.20).
class ProcessLine extends StatelessWidget {
  const ProcessLine({super.key, required this.turn, required this.last});
  final Turn turn;
  final bool last;

  /// Drawn 32 high, tapped 44 high.
  static const inset = (Floating.target - ChatSize.processLine) / 2;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final muted = t.color.textMuted;
    final took = turn.took;
    final waiting = !turn.ended && last && scope.waiting;
    final (Widget icon, String word) = switch (turn.end) {
      TurnEnd.done => (
        PhIconView(PhIcon.check, size: 15, color: muted),
        took == null ? l.chatProcessDoneShort : l.chatProcessDone(spoken(l, took)),
      ),
      TurnEnd.interrupted => (
        PhIconView(PhIcon.square, size: 12, color: muted),
        took == null ? l.chatProcessInterruptedShort : l.chatProcessInterrupted(spoken(l, took)),
      ),
      TurnEnd.failed => (PhIconView(PhIcon.circleX, size: 15, color: muted), l.chatProcessFailed),
      TurnEnd.open when waiting => (Dot(t.color.accentDot, size: 7), l.chatProcessWaiting),
      TurnEnd.open => (
        scope.live ? Spinner(size: 13, color: muted) : PhIconView(PhIcon.circle, size: 13, color: muted),
        l.chatProcessWorking,
      ),
    };
    final words = [word, if (turn.steps > 0) l.chatStepSteps(turn.steps)].join(' · ');
    return Semantics(
      button: true,
      label: words,
      hint: l.chatToggleSteps,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onShowSteps?.call(turn.id),
        child: SizedBox(
          height: Floating.target,
          child: Row(
            children: [
              SizedBox(width: 16, child: Center(child: icon)),
              const SizedBox(width: 8),
              Flexible(
                child: Text(
                  words,
                  style: t.callout.copyWith(color: muted),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: 4),
              PhIconView(PhIcon.chevronRight, size: 14, color: muted),
            ],
          ),
        ),
      ),
    );
  }
}

/// What the agent does now, the last line of the turn it works at (§5.2,
/// ADR-0057): a call's verb and object with how long it has run, that it
/// thinks, or that it waits for the user; tapped, the steps. Read from the
/// turn's own rows, so it is built when a row comes and not otherwise; its
/// timer counts on its own.
class LiveLine extends StatelessWidget {
  const LiveLine({super.key, required this.turn});
  final Turn turn;

  /// Drawn 32 high, tapped 44 high, as the process line.
  static const inset = ProcessLine.inset;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final live = turn.live!;
    final muted = t.color.textMuted, second = t.color.textSecondary;
    final words = t.callout.copyWith(color: second);
    final Widget icon;
    final String label;
    final List<Widget> said;
    Widget one(String s, TextStyle style) => Flexible(
      child: Text(s, style: style, maxLines: 1, overflow: TextOverflow.ellipsis),
    );
    if (scope.waiting || live.kind == LiveKind.asking) {
      icon = Dot(t.color.accentDot, size: 7);
      label = [l.chatProcessWaiting, if (turn.steps > 0) l.chatStepSteps(turn.steps)].join(' · ');
      said = [one(label, words.copyWith(color: muted))];
    } else {
      icon = Spinner(size: 13, color: second);
      final (verb, object) = _does(l, live, scope.cwd);
      label = [verb, ?object].join(' ');
      said = [
        if (verb.isNotEmpty) object == null ? one(verb, words) : Text(verb, style: words, maxLines: 1),
        if (object != null) ...[
          if (verb.isNotEmpty) const SizedBox(width: 8),
          Flexible(
            child: MiddleEllipsis(object, style: t.monoText(12.5, height: 1.35).copyWith(color: second)),
          ),
        ],
        if (live.since != null) ...[
          const SizedBox(width: 8),
          Elapsed(
            since: live.since!,
            style: t.monoText(12, height: 1.35).copyWith(color: muted),
          ),
        ],
      ];
    }
    return Semantics(
      button: true,
      label: label,
      hint: l.chatToggleSteps,
      excludeSemantics: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onShowSteps?.call(turn.id),
        child: SizedBox(
          height: Floating.target,
          child: Row(
            children: [
              SizedBox(width: 16, child: Center(child: icon)),
              const SizedBox(width: 8),
              ...said,
              const SizedBox(width: 4),
              PhIconView(PhIcon.chevronRight, size: 14, color: muted),
            ],
          ),
        ),
      ),
    );
  }

  /// The words of what it does: a verb, and its object in monospace.
  static (String, String?) _does(L10n l, LiveStep live, String? cwd) {
    final use = live.use;
    if (live.kind != LiveKind.tool || use == null) return (l.chatLiveWorking, null);
    final waitedOn = awaitedDelegation(use);
    if (waitedOn != null) return (l.chatAwaitingDelegation, waitedOn.isEmpty ? null : waitedOn);
    // Code Mode's code says in its own words what it does (protocol §6.22).
    final title = use.title;
    if (use.tool == 'REPL' && title != null && title.isNotEmpty) return (TextSafe.line(title, 0), null);
    if (use.script || use.tool == 'REPL') {
      final line = TextSafe.line((use.text ?? '').trim().split('\n').first, 0);
      return (l.chatVerbCode, line.isEmpty ? null : line);
    }
    final kind = toolKind(use.tool);
    final verb = toolVerb(l, kind, use.tool);
    final object = TextSafe.line(toolObject(use, cwd), 0);
    if (object.isNotEmpty) return (verb, object);
    return (verb.isEmpty ? TextSafe.line(use.tool ?? '', 0) : verb, null);
  }
}

/// Where the context was compacted: a hairline with the time on it.
class CompactedLine extends StatelessWidget {
  const CompactedLine({super.key, required this.row});
  final ChatRow row;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final at = row.at;
    final line = Expanded(child: Container(height: 1, color: t.color.hairline));
    return SizedBox(
      height: 32,
      child: Row(
        children: [
          line,
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 10),
            child: Text(
              at == null ? L10n.of(context).chatCompactedPlain : L10n.of(context).chatCompacted(hhmm(at)),
              style: t.caption.copyWith(color: t.color.textMuted),
            ),
          ),
          line,
        ],
      ),
    );
  }
}

/// An API error that stopped the turn, in Danger; under the last turn's, how
/// to go on.
class ApiErrorLine extends StatelessWidget {
  const ApiErrorLine({super.key, required this.row, this.hint = false});
  final ChatRow row;
  final bool hint;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: PhIconView(PhIcon.triangleAlert, size: 15, color: t.color.danger),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Text(row.text ?? row.summary ?? '', style: t.callout.copyWith(color: t.color.danger)),
            ),
          ],
        ),
        if (hint) ...[
          const SizedBox(height: 4),
          Padding(
            padding: const EdgeInsets.only(left: 23),
            child: Text(L10n.of(context).chatApiErrorHint, style: t.callout.copyWith(color: t.color.textMuted)),
          ),
        ],
      ],
    );
  }
}

/// A notice in small print: a command's output, a background command that
/// ended.
class SmallNotice extends StatelessWidget {
  const SmallNotice({super.key, required this.row, this.icon});
  final ChatRow row;
  final PhIcon? icon;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final style = t.caption.copyWith(color: t.color.textMuted);
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (icon != null) ...[
          Padding(
            padding: const EdgeInsets.only(top: 2),
            child: PhIconView(icon!, size: 14, color: t.color.textMuted),
          ),
          const SizedBox(width: 8),
        ],
        Expanded(
          child: Text(row.text ?? row.summary ?? '', style: style, maxLines: 4, overflow: TextOverflow.ellipsis),
        ),
      ],
    );
  }
}

/// The files the turn changed (ADR-0039): five, then "show n more".
class ChangesCard extends StatelessWidget {
  const ChangesCard({super.key, required this.turn});
  final Turn turn;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final changes = turn.changes;
    int? sum(int? Function(FileChange c) of) {
      int? s;
      for (final c in changes) {
        final n = of(c);
        if (n != null) s = (s ?? 0) + n;
      }
      return s;
    }

    final id = 'changes:${turn.id}';
    return ListenableBuilder(
      listenable: scope.folds,
      builder: (context, _) {
        final all = scope.folds.isOpen(id) || changes.length <= ChatSize.changeFiles;
        final shown = all ? changes : changes.take(ChatSize.changeFiles);
        return CardFrame(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(12, 12, 14, 10),
                child: Row(
                  children: [
                    IconBox(size: 34, child: PhIconView(PhIcon.gitCompare, size: 17, color: t.color.textSecondary)),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Text(
                        l.chatChangesTitle(changes.length),
                        style: t.body.copyWith(fontSize: 14.5, fontWeight: FontWeight.w500),
                      ),
                    ),
                    Text.rich(TextSpan(children: plusMinus(t, sum((c) => c.added), sum((c) => c.removed)))),
                  ],
                ),
              ),
              Container(
                padding: const EdgeInsets.fromLTRB(14, 4, 14, 6),
                decoration: BoxDecoration(
                  border: Border(top: BorderSide(color: t.color.hairline)),
                ),
                child: Column(
                  children: [
                    for (final c in shown)
                      SizedBox(
                        height: 30,
                        child: Row(
                          children: [
                            Expanded(child: FilePath(relPath(c.path, scope.cwd))),
                            const SizedBox(width: 10),
                            Text.rich(TextSpan(children: plusMinus(t, c.added, c.removed))),
                          ],
                        ),
                      ),
                  ],
                ),
              ),
              if (!all)
                Semantics(
                  button: true,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: () => scope.folds.toggle(id),
                    child: Container(
                      height: Floating.target,
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        border: Border(top: BorderSide(color: t.color.hairline)),
                      ),
                      child: Text(
                        l.chatChangesMore(changes.length - ChatSize.changeFiles),
                        style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary),
                      ),
                    ),
                  ),
                ),
            ],
          ),
        );
      },
    );
  }
}

/// The pictures the agent read this turn, small; tapped, whole (§5.2).
class ShotStrip extends StatefulWidget {
  const ShotStrip({super.key, required this.images});
  final List<ImageRef> images;

  @override
  State<ShotStrip> createState() => _ShotStripState();
}

class _ShotStripState extends State<ShotStrip> {
  final _spots = <PictureSpot>[];

  @override
  void dispose() {
    for (final s in _spots) {
      s.dispose();
    }
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final images = widget.images;
    final scope = ChatScope.of(context);
    final shown = images.length > ChatSize.shotsShown ? ChatSize.shotsShown : images.length;
    return SizedBox(
      height: ChatSize.shotHeight,
      child: ListView.separated(
        scrollDirection: Axis.horizontal,
        clipBehavior: Clip.none,
        itemCount: shown,
        separatorBuilder: (_, _) => const SizedBox(width: 8),
        itemBuilder: (context, i) {
          final more = i == shown - 1 && images.length > shown ? images.length - shown + 1 : 0;
          return Thumb(
            image: images[i],
            more: more,
            spot: spotAt(_spots, i),
            onTap: () => openViewer(
              context,
              images: images,
              initial: i,
              load: scope.image,
              spots: [for (var k = 0; k < shown; k++) spotAt(_spots, k)],
            ),
          );
        },
      ),
    );
  }
}

/// The [i]th of [spots], made when first asked for.
PictureSpot spotAt(List<PictureSpot> spots, int i) {
  while (spots.length <= i) {
    spots.add(PictureSpot());
  }
  return spots[i];
}

/// One picture, cut to the thumbnail's shape; with [more], "+n" over it.
/// [spot]: the viewer grows the picture out of it and puts it back (§12).
class Thumb extends StatelessWidget {
  const Thumb({
    super.key,
    required this.image,
    this.more = 0,
    this.onTap,
    this.width = ChatSize.shotWidth,
    this.height = ChatSize.shotHeight,
    this.radius = ChatSize.shotRadius,
    this.spot,
  });
  final ImageRef image;
  final int more;
  final VoidCallback? onTap;
  final double width, height, radius;
  final PictureSpot? spot;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final veil = more > 0
        ? ColoredBox(
            color: t.veil,
            child: Center(
              child: Text(l.chatMoreImages(more), style: t.control.copyWith(color: t.onVeil)),
            ),
          )
        : null;
    spot
      ?..radius = radius
      ..cover = veil;
    return Semantics(
      button: true,
      image: true,
      label: image.toolId == null ? l.chatUserImage : l.chatImage(image.label ?? l.chatImageLabel),
      excludeSemantics: true,
      child: GestureDetector(
        onTap: onTap,
        child: PictureSpotBox(
          spot: spot,
          child: Container(
            width: width,
            height: height,
            decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(radius)),
            foregroundDecoration: BoxDecoration(
              borderRadius: BorderRadius.circular(radius),
              border: Border.all(color: t.color.hairline),
            ),
            clipBehavior: Clip.antiAlias,
            child: Stack(
              fit: StackFit.expand,
              children: [
                // Covering its cell, a picture up to 3:1 stays sharp.
                _SettledShot(image: image, bound: math.max(width, height) * 3, spot: spot),
                ?veil,
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// A thumbnail's picture, asked for once the thumbnail has stayed where it
/// is for [ChatSize.shotSettle], and not while earlier rows are on their way.
///
/// A picture comes whole (chat.image), some hundreds of KiB read on the
/// thread that draws. A turn shows its first few, and those change with
/// every page of earlier rows that joins the turn; a fling takes turns past
/// the screen faster than their pictures arrive. Asked for at once, each of
/// those was fetched to be thrown away, and the list stalled while they came.
class _SettledShot extends StatefulWidget {
  const _SettledShot({required this.image, required this.bound, this.spot});
  final ImageRef image;
  final double bound;
  final PictureSpot? spot;

  @override
  State<_SettledShot> createState() => _SettledShotState();
}

class _SettledShotState extends State<_SettledShot> {
  Future<Uint8List?>? _future;
  Timer? _wait;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_future == null && _wait == null) _begin();
  }

  @override
  void didUpdateWidget(_SettledShot old) {
    super.didUpdateWidget(old);
    if (old.image != widget.image) _begin();
  }

  void _begin() {
    _wait?.cancel();
    _wait = null;
    // What the page already has shows at once: a turn scrolled back to.
    _future = ChatScope.of(context).heldImage(widget.image);
    if (_future == null) _wait = Timer(ChatSize.shotSettle, _ask);
  }

  void _ask() {
    _wait = null;
    final image = widget.image;
    // After the frame that is due: rows that came since are in it, and the
    // thumbnail may show another picture by then.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _future != null || _wait != null || widget.image != image) return;
      final scope = ChatScope.of(context);
      if (scope.handle.loadingOlder) {
        _wait = Timer(ChatSize.shotSettle, _ask);
        return;
      }
      setState(() {
        _future = scope.image(image, spaced: true);
      });
    });
    WidgetsBinding.instance.ensureVisualUpdate();
  }

  @override
  void dispose() {
    _wait?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final future = _future;
    if (future == null) {
      widget.spot?.shown = null;
      return const SizedBox.expand();
    }
    return ShotImage(future: future, fit: BoxFit.cover, bound: widget.bound, spot: widget.spot);
  }
}

/// A picture's bytes once they come; "cannot be shown" when they do not.
class ShotImage extends StatelessWidget {
  const ShotImage({super.key, required this.future, this.fit = BoxFit.contain, this.bound, this.spot});
  final Future<Uint8List?> future;
  final BoxFit fit;

  /// The thumbnail this draws, told what it shows.
  final PictureSpot? spot;

  /// Decoded to fit this many points a side, at the screen's density; null
  /// decodes it whole. A phone's screenshot decoded whole for a thumbnail
  /// is millions of pixels, and a few at once stall the page.
  final double? bound;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return FutureBuilder<Uint8List?>(
      future: future,
      builder: (context, snap) {
        final bytes = snap.data;
        if (bytes == null) spot?.shown = null;
        if (bytes != null) {
          final side = bound == null ? null : (bound! * MediaQuery.devicePixelRatioOf(context)).round();
          final ImageProvider image = side == null
              ? MemoryImage(bytes)
              : ResizeImage(MemoryImage(bytes), width: side, height: side, policy: ResizeImagePolicy.fit);
          spot?.shown = image;
          return Image(image: image, fit: fit, gaplessPlayback: true, errorBuilder: (_, _, _) => _failed(context, t));
        }
        if (snap.connectionState == ConnectionState.done) return _failed(context, t);
        return const SizedBox.expand();
      },
    );
  }

  static Widget _failed(BuildContext context, Tokens t) => Center(
    child: Text(L10n.of(context).chatImageFailed, style: t.caption.copyWith(color: t.color.textMuted)),
  );
}

/// Copy the reply, under it on the left.
class CopyRow extends StatelessWidget {
  const CopyRow({super.key, required this.text});
  final String text;

  /// The button is 40, its icon 17; it hangs into the gap above.
  static const inset = 8.0;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Align(
      alignment: Alignment.centerLeft,
      child: Transform.translate(
        offset: const Offset(-(40 - 17) / 2, 0),
        child: CopyButton(text: text, label: L10n.of(context).chatCopyReply, color: t.color.textMuted),
      ),
    );
  }
}
