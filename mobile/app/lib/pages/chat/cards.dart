import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart' show TextSafe;

import '../../l10n/app_localizations.dart';
import '../../state/models.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import 'format.dart';
import 'markdown.dart';
import 'review_state.dart';
import 'scope.dart';
import 'turns.dart';

// Subagents, workflows and delegations in the conversation (DESIGN-mobile
// §5.5, DESIGN §9.20, ADR-0044–0046). Solid, read-only: their buttons only do
// what the user does (AGENTS.md invariant 4). Cards are compact until
// tapped; the setting "完整显示卡片" shows them whole.

String agentStateWord(L10n l, String state) => switch (state) {
  'running' => l.chatAgentRunning,
  'done' => l.chatAgentDone,
  'failed' => l.chatAgentFailed,
  'stopped' => l.chatAgentStopped,
  'interrupted' => l.chatAgentInterrupted,
  _ => state,
};

/// The word, color and icon of a delegated round's verdict (DESIGN §9.2,
/// widget.SessionVerdict*): only "needs you" is kiln.
({String word, Color color, PhIcon? icon}) verdictLook(L10n l, Tokens t, RoundInfo r) {
  final c = t.color;
  if (r.verdict == 'claimed' && r.checks.isNotEmpty && r.checkResults.isEmpty) {
    return (word: l.chatDelegationAwaitingChecks, color: c.textSecondary, icon: null);
  }
  return switch (r.verdict) {
    'working' => (word: l.chatDelegationWorking, color: c.textSecondary, icon: null),
    'needs_user' => (word: l.chatVerdictNeedsUser, color: c.accentInk, icon: null),
    'checking' => (word: l.chatDelegationChecking, color: c.textSecondary, icon: null),
    'done' => (word: l.chatVerdictDone, color: c.success, icon: PhIcon.circleCheck),
    'unmet' => (word: l.chatVerdictUnmet, color: c.warning, icon: PhIcon.triangleAlert),
    'crashed' => (word: l.chatVerdictCrashed, color: c.danger, icon: PhIcon.circleX),
    'claimed' => (word: l.chatVerdictClaimed, color: c.text, icon: null),
    'partial' => (word: l.chatVerdictPartial, color: c.text, icon: null),
    'question' => (word: l.chatVerdictQuestion, color: c.text, icon: null),
    'failed' => (word: l.chatVerdictFailed, color: c.text, icon: null),
    'no_report' => (word: l.chatVerdictNoReport, color: c.text, icon: null),
    'no_reply' => (word: l.chatVerdictNoReply, color: c.textMuted, icon: null),
    'interrupted' => (word: l.chatVerdictInterrupted, color: c.textMuted, icon: null),
    'closed' => (word: l.chatVerdictClosed, color: c.textMuted, icon: null),
    _ => (word: r.verdict, color: c.textSecondary, icon: null),
  };
}

String effortWord(L10n l, String? e) => switch (e) {
  'low' => l.chatEffortLow,
  'medium' => l.chatEffortMedium,
  'high' => l.chatEffortHigh,
  'xhigh' => l.chatEffortXHigh,
  'max' => l.chatEffortMax,
  'auto' => l.chatEffortAuto,
  _ => e ?? '',
};

AgentKind _kind(String? k) => k == null ? AgentKind.other : AgentKind.of(k);

/// `+N −M` in their colors; either may be unknown.
List<InlineSpan> plusMinus(Tokens t, int? added, int? removed, {double size = 12}) {
  final mono = t.monoText(size, height: 1.3);
  return [
    if (added != null)
      TextSpan(
        text: '+$added',
        style: mono.copyWith(color: t.color.success),
      ),
    if (added != null && removed != null) const TextSpan(text: ' '),
    if (removed != null)
      TextSpan(
        text: '−$removed',
        style: mono.copyWith(color: t.color.danger),
      ),
  ];
}

/// One subagent: what it was asked, its kind, model, state and time; a
/// spinner while it runs, an arrow to its record otherwise (§5.5).
class SubagentRow extends StatelessWidget {
  const SubagentRow({super.key, required this.agent, this.indent = 0});
  final SubagentInfo agent;
  final int indent;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final running = agent.state == 'running';
    final took = _took(scope.transcript);
    final failed = agent.state == 'failed';
    final title = agent.label ?? agent.type ?? agent.id;
    return Semantics(
      button: true,
      hint: l.chatSubagentRecord,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onOpenAgent?.call(agent.id, title),
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: 48),
          child: Padding(
            padding: EdgeInsets.only(left: 16.0 * indent),
            child: Row(
              children: [
                PhIconView(PhIcon.bot, size: 18, color: t.color.textSecondary),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        title,
                        style: t.body.copyWith(fontSize: 14, color: t.color.textSecondary),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                      const SizedBox(height: 1),
                      Text.rich(
                        TextSpan(
                          children: [
                            TextSpan(text: [?agent.type, ?agent.model].map((s) => '$s · ').join()),
                            TextSpan(
                              text: agentStateWord(l, agent.state),
                              style: failed ? TextStyle(color: t.color.danger) : null,
                            ),
                            if (took != null) TextSpan(text: ' · ${spoken(l, took)}'),
                          ],
                        ),
                        style: t.tiny.copyWith(color: t.color.textMuted),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 8),
                if (running && scope.live)
                  spin(color: t.color.textMuted, label: agentStateWord(l, agent.state))
                else
                  PhIconView(PhIcon.chevronRight, size: 16, color: t.color.textMuted),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Duration? _took(Transcript tr) => subagentTook(tr, agent);
}

/// How long a subagent took: from its task's notice, else from the call to
/// its result; null while it runs.
Duration? subagentTook(Transcript tr, SubagentInfo agent) {
  if (agent.state == 'running') return null;
  final n = tr.noticeFor(agent.id);
  if (n?.durationMs != null) return Duration(milliseconds: n!.durationMs!);
  final use = agent.toolId == null ? null : tr.uses[agent.toolId];
  final res = agent.toolId == null ? null : tr.results[agent.toolId];
  if (use?.at != null && res?.at != null) return res!.at!.difference(use!.at!);
  return null;
}

/// lib/ui's spinner, with a label for screen readers.
Widget spin({double size = 13, Color? color, String? label}) {
  final s = Spinner(size: size, color: color);
  return label == null ? s : Semantics(label: label, child: s);
}

/// A card's frame: a Border line round, no fill (DESIGN §9.20's frame).
class CardFrame extends StatelessWidget {
  const CardFrame({super.key, required this.child, this.radius = ChatSize.cardRadius});
  final Widget child;
  final double radius;

  @override
  Widget build(BuildContext context) => Container(
    decoration: BoxDecoration(
      border: Border.all(color: Tokens.of(context).color.border),
      borderRadius: BorderRadius.circular(radius),
    ),
    child: ClipRRect(borderRadius: BorderRadius.circular(radius - 1), child: child),
  );
}

/// The small Surface box a card's icon sits in.
class IconBox extends StatelessWidget {
  const IconBox({super.key, required this.child, this.size = ChatSize.iconBox});
  final Widget child;
  final double size;

  @override
  Widget build(BuildContext context) => Container(
    width: size,
    height: size,
    alignment: Alignment.center,
    decoration: BoxDecoration(color: Tokens.of(context).surface, borderRadius: BorderRadius.circular(size * .28)),
    child: child,
  );
}

/// A card that folds: compact until tapped, whole with "收起" at its foot;
/// whole without it when the setting says so (§5.5).
class FoldingCard extends StatelessWidget {
  const FoldingCard({super.key, required this.id, required this.compact, required this.full, this.label});
  final String id;
  final Widget compact;
  final Widget Function(BuildContext context, VoidCallback? fold) full;
  final String? label;

  @override
  Widget build(BuildContext context) {
    final scope = ChatScope.of(context);
    final folds = scope.folds;
    final always = scope.fullCards;
    return ListenableBuilder(
      listenable: folds,
      builder: (context, _) {
        final open = always || folds.isOpen(id);
        final reduce = MediaQuery.disableAnimationsOf(context);
        final Widget child;
        if (open) {
          child = KeyedSubtree(
            key: const ValueKey('full'),
            child: full(context, always ? null : () => folds.toggle(id)),
          );
        } else {
          child = Semantics(
            key: const ValueKey('compact'),
            button: true,
            expanded: false,
            label: label,
            child: GestureDetector(behavior: HitTestBehavior.opaque, onTap: () => folds.toggle(id), child: compact),
          );
        }
        return AnimatedSize(
          duration: reduce ? Duration.zero : const Duration(milliseconds: 200),
          curve: Curves.easeOutCubic,
          alignment: Alignment.topCenter,
          child: child,
        );
      },
    );
  }
}

/// "收起" at a whole card's foot.
class FoldButton extends StatelessWidget {
  const FoldButton({super.key, required this.onTap});
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Semantics(
      button: true,
      expanded: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: onTap,
        child: Container(
          height: 40,
          alignment: Alignment.center,
          decoration: BoxDecoration(
            border: Border(top: BorderSide(color: t.color.hairline)),
          ),
          child: Text(
            L10n.of(context).chatFoldLess,
            style: t.callout.copyWith(fontSize: 13, color: t.color.textSecondary),
          ),
        ),
      ),
    );
  }
}

/// The compact card: an icon, the name and round, the state on the right,
/// and one muted line under it (§5.5).
class CompactCard extends StatelessWidget {
  const CompactCard({
    super.key,
    required this.icon,
    required this.name,
    this.round,
    required this.state,
    required this.line,
  });
  final Widget icon;
  final String name;
  final String? round;
  final Widget state;
  final InlineSpan line;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return CardFrame(
      radius: ChatSize.compactRadius,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        child: Row(
          children: [
            IconBox(size: ChatSize.compactIconBox, child: icon),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Row(
                          children: [
                            Flexible(
                              child: Text(
                                name,
                                style: t.body.copyWith(fontSize: 14, fontWeight: FontWeight.w600, height: 1.35),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ),
                            if (round != null) ...[
                              const SizedBox(width: 6),
                              Text(round!, style: t.tiny.copyWith(color: t.color.textMuted)),
                            ],
                          ],
                        ),
                      ),
                      const SizedBox(width: 8),
                      state,
                    ],
                  ),
                  const SizedBox(height: 1),
                  Text.rich(
                    line,
                    style: t.small.copyWith(color: t.color.textMuted),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// A whole card's head: an icon, the name and round, a muted line, and the
/// state on the right or on a line of its own.
class CardHead extends StatelessWidget {
  const CardHead({
    super.key,
    required this.icon,
    required this.name,
    this.round,
    this.line,
    this.state,
    this.stateBelow,
  });
  final Widget icon;
  final String name;
  final String? round, line;
  final Widget? state, stateBelow;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(14, 12, 14, 12),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          IconBox(child: icon),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.baseline,
                        textBaseline: TextBaseline.alphabetic,
                        children: [
                          Flexible(
                            child: Text(
                              name,
                              style: t.body.copyWith(fontSize: 14.5, fontWeight: FontWeight.w600),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                          if (round != null) ...[
                            const SizedBox(width: 6),
                            Text(round!, style: t.tiny.copyWith(color: t.color.textMuted)),
                          ],
                        ],
                      ),
                    ),
                    if (state != null) ...[const SizedBox(width: 8), state!],
                  ],
                ),
                if (line != null) ...[
                  const SizedBox(height: 2),
                  Text(
                    line!,
                    style: t.small.copyWith(color: t.color.textMuted),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
                if (stateBelow != null) ...[const SizedBox(height: 2), stateBelow!],
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// A state: a spinner or an icon before a word.
class StateWord extends StatelessWidget {
  const StateWord(this.word, {super.key, this.color, this.spinner = false, this.icon, this.dot, this.weight});
  final String word;
  final Color? color;
  final bool spinner;
  final PhIcon? icon;
  final Color? dot;
  final FontWeight? weight;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final c = color ?? t.color.textMuted;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (spinner) ...[Spinner(size: 11, color: c), const SizedBox(width: 5)],
        if (icon != null) ...[PhIconView(icon!, size: 13, color: c), const SizedBox(width: 5)],
        if (dot != null) ...[Dot(dot!, size: 7), const SizedBox(width: 6)],
        Text(
          word,
          style: t.small.copyWith(color: c, fontWeight: weight),
        ),
      ],
    );
  }
}

Widget _section(Tokens t, List<Widget> children, {EdgeInsets padding = const EdgeInsets.fromLTRB(14, 10, 14, 12)}) =>
    Container(
      width: double.infinity,
      padding: padding,
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: t.color.hairline)),
      ),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, mainAxisSize: MainAxisSize.min, children: children),
    );

/// A workflow (ADR-0044): its phases and their agents; compact, its name,
/// state and each phase's progress.
class WorkflowCard extends StatelessWidget {
  const WorkflowCard({super.key, required this.workflow});
  final WorkflowInfo workflow;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final w = workflow;
    final name = w.name ?? l.chatWorkflow;
    final running = w.state == 'running';
    final failed = w.state == 'failed';
    final stateWord = failed ? l.chatWorkflowFailed : agentStateWord(l, w.state);
    Widget state() => StateWord(
      stateWord,
      color: failed ? t.color.danger : t.color.textMuted,
      spinner: running && scope.live,
      icon: failed ? PhIcon.circleX : null,
    );
    final phases = [...w.phases, if (w.agents.any((a) => a.phase == null || !w.phases.contains(a.phase))) null];
    final progress = [
      for (final p in phases)
        if (w.agentsOf(p).isNotEmpty || p != null)
          () {
            final agents = p == null
                ? w.agents.where((a) => a.phase == null || !w.phases.contains(a.phase)).toList()
                : w.agentsOf(p);
            final label = p ?? l.chatWorkflow;
            return agents.any((a) => a.state == 'running')
                ? l.chatWorkflowPhaseRunning(label, agents.length)
                : agents.isEmpty
                ? '$label ${l.chatWorkflowPhaseNone}'
                : l.chatWorkflowPhaseDone(label, agents.length);
          }(),
    ];
    return FoldingCard(
      id: 'wf:${w.run}',
      label: name,
      compact: CompactCard(
        icon: PhIconView(PhIcon.workflow, size: 15, color: t.color.textSecondary),
        name: name,
        state: state(),
        line: TextSpan(text: [l.chatWorkflow, ...progress].join(' · ')),
      ),
      full: (context, fold) => CardFrame(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            CardHead(
              icon: PhIconView(PhIcon.workflow, size: 16, color: t.color.textSecondary),
              name: name,
              line: w.summary,
              state: state(),
            ),
            _section(t, padding: const EdgeInsets.fromLTRB(14, 4, 14, 8), [
              for (final p in phases) ...[
                if (p != null || w.agentsOf(p).isNotEmpty)
                  SizedBox(
                    height: 30,
                    child: Row(
                      children: [
                        Expanded(
                          child: Text(p ?? l.chatWorkflow, style: t.small.copyWith(color: t.color.textMuted)),
                        ),
                        Text(_phaseEnd(l, w, p), style: t.small.copyWith(color: t.color.textMuted)),
                      ],
                    ),
                  ),
                for (final a
                    in (p == null
                        ? w.agents.where((a) => a.phase == null || !w.phases.contains(a.phase))
                        : w.agentsOf(p)))
                  _WorkflowAgentRow(agent: a),
              ],
            ]),
            if (!running && (w.tokens != null || w.toolCalls != null || w.durationMs != null))
              _section(t, padding: const EdgeInsets.fromLTRB(14, 8, 14, 10), [
                Text(
                  [
                    if (w.tokens != null) l.chatTokens(tokenCount(l, w.tokens!)),
                    if (w.toolCalls != null) l.chatToolCalls(w.toolCalls!),
                    if (w.durationMs != null) spoken(l, Duration(milliseconds: w.durationMs!)),
                  ].join(' · '),
                  style: t.small.copyWith(color: t.color.textMuted),
                ),
                if (failed && w.error != null) ...[
                  const SizedBox(height: 4),
                  Text(w.error!, style: t.small.copyWith(color: t.color.danger)),
                ],
              ]),
            if (fold != null) FoldButton(onTap: fold),
          ],
        ),
      ),
    );
  }

  static String _phaseEnd(L10n l, WorkflowInfo w, String? p) {
    final agents = w.agentsOf(p);
    if (agents.isEmpty) return l.chatWorkflowPhaseNone;
    final ended = agents.where((a) => a.state != 'running').length;
    if (w.state == 'running' && ended < agents.length) return l.chatWorkflowPhaseProgress(ended, agents.length);
    return l.chatWorkflowPhaseAgents(agents.length);
  }
}

class _WorkflowAgentRow extends StatelessWidget {
  const _WorkflowAgentRow({required this.agent});
  final WorkflowAgent agent;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final running = agent.state == 'running';
    return Semantics(
      button: true,
      hint: l.chatSubagentRecord,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onOpenAgent?.call(agent.id, agent.label ?? agent.id),
        child: SizedBox(
          height: 34,
          child: Row(
            children: [
              Expanded(
                child: Text(
                  agent.label ?? agent.id,
                  style: t.callout.copyWith(color: t.color.textSecondary),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              if (agent.model != null) ...[
                const SizedBox(width: 8),
                Text(agent.model!, style: t.tiny.copyWith(color: t.color.textMuted)),
              ],
              const SizedBox(width: 8),
              if (running && scope.live)
                spin(size: 11, color: t.color.textMuted, label: l.chatAgentRunning)
              else
                Text(
                  agentStateWord(l, agent.state),
                  style: t.tiny.copyWith(color: agent.state == 'failed' ? t.color.danger : t.color.textMuted),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// The state of a delegated round in a card's head (§5.5): working with a
/// timer, needs you in kiln, checks, then the verdict.
Widget roundState(BuildContext context, RoundInfo r) {
  final t = Tokens.of(context);
  final l = L10n.of(context);
  final scope = ChatScope.of(context);
  if (r.verdict == 'working') {
    final since = r.startedAt;
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (scope.live) ...[Spinner(size: 11, color: t.color.textSecondary), const SizedBox(width: 5)],
        // Its own builder: the clock's tick rebuilds the words alone.
        Builder(
          builder: (context) {
            final secs = since == null ? r.seconds : ChatClock.of(context).difference(since).inSeconds;
            return Text.rich(
              TextSpan(
                children: [
                  TextSpan(text: l.chatDelegationWorking),
                  if (secs != null) ...[
                    const TextSpan(text: ' '),
                    TextSpan(
                      text: clock(Duration(seconds: secs)),
                      style: t.monoText(12, height: 1.3).copyWith(color: t.color.textSecondary),
                    ),
                  ],
                ],
              ),
              style: t.small.copyWith(color: t.color.textSecondary),
            );
          },
        ),
      ],
    );
  }
  if (r.verdict == 'needs_user') {
    return StateWord(l.chatVerdictNeedsUser, color: t.color.accentInk, dot: t.color.accentDot, weight: FontWeight.w500);
  }
  if (r.verdict == 'checking') {
    return StateWord(l.chatDelegationChecking, color: t.color.textSecondary, spinner: scope.live);
  }
  if (reviewLook(l, t, reviewStage(scope.transcript.rounds, r)) case final rv?) return rv.word(scope.live);
  final v = verdictLook(l, t, r);
  return StateWord(v.word, color: v.color, weight: FontWeight.w500);
}

/// How a review stands for a round (ADR-0129, DESIGN §9.20): a held block's
/// stage (awaiting its review, in review, then the review's verdict on it)
/// or a review round's verdict on the batch. Null when the review says
/// nothing about it: the round shows its own verdict.
ReviewLook? reviewLook(L10n l, Tokens t, ReviewStage s) {
  final c = t.color;
  ReviewLook verdict(String v) => switch (v) {
    'pass' => ReviewLook(l.chatReviewPassed, c.success, icon: PhIcon.circleCheck),
    'fix' => ReviewLook(l.chatReviewFix, c.warning, icon: PhIcon.wrench),
    _ => ReviewLook(l.chatReviewEscalate, c.warning, icon: PhIcon.triangleAlert),
  };
  return switch (s.kind) {
    ReviewStageKind.notApplicable => null,
    ReviewStageKind.batch => verdict(s.review!.verdict),
    ReviewStageKind.awaiting => ReviewLook(l.chatReviewAwaiting, c.textMuted, quiet: true),
    ReviewStageKind.running => ReviewLook(l.chatReviewRunning, c.textMuted, quiet: true, spin: true),
    ReviewStageKind.noConclusion => ReviewLook(l.chatReviewNone, c.warning),
    ReviewStageKind.pass => verdict('pass'),
    ReviewStageKind.fix => verdict('fix'),
    ReviewStageKind.escalate => verdict('escalate'),
  };
}

/// A review's word for a card's head: its color, the mark the card shows in
/// its square, and a spinner while the review runs.
class ReviewLook {
  const ReviewLook(this.text, this.color, {this.icon, this.spin = false, this.quiet = false});
  final String text;
  final Color color;
  final PhIcon? icon;
  final bool spin;

  /// A stage on the way, not a verdict: not in bold.
  final bool quiet;

  StateWord word(bool live) =>
      StateWord(text, color: color, spinner: spin && live, weight: quiet ? null : FontWeight.w500);
}

/// "1 passed · 1 to fix": a review's blocks by verdict, for a compact line.
List<InlineSpan> reviewCounts(L10n l, Tokens t, ReviewSummary review) {
  int n(String v) => review.blocks.where((b) => b.verdict == v).length;
  final parts = <InlineSpan>[
    if (n('pass') > 0) TextSpan(text: l.chatReviewCountPassed(n('pass'))),
    if (n('fix') > 0) TextSpan(text: l.chatReviewCountFix(n('fix'))),
    if (n('escalate') > 0) TextSpan(text: l.chatReviewCountEscalate(n('escalate'))),
    if (n('excluded') > 0)
      TextSpan(
        text: l.chatReviewCountExcluded(n('excluded')),
        style: TextStyle(color: t.color.textMuted),
      ),
    if (review.cross > 0)
      TextSpan(
        text: l.chatReviewCross(review.cross),
        style: TextStyle(color: t.color.warning),
      ),
  ];
  return [
    for (final (i, p) in parts.indexed) ...[if (i > 0) const TextSpan(text: ' · '), p],
  ];
}

String _preset(RoundInfo r) => [?r.kind, ?r.preset].join('/');

/// The card of a round a delegation started, where the command that started
/// it is (ADR-0045).
class DelegationTaskCard extends StatelessWidget {
  const DelegationTaskCard({super.key, required this.round});
  final RoundInfo round;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final r = round;
    final mark = AgentMark(_kind(r.kind), size: 15, color: t.color.textSecondary);
    final child = r.session != null && scope.sessions.contains(r.session) ? r.session : null;
    return FoldingCard(
      id: 'task:${r.id}',
      label: r.name,
      compact: CompactCard(
        icon: mark,
        name: r.name,
        round: l.chatRound(r.round),
        state: roundState(context, r),
        line: TextSpan(
          text: [
            if (r.reviews.isNotEmpty) l.chatReviewTag else l.chatDelegation,
            if (_preset(r).isNotEmpty) _preset(r),
            ?r.model,
            if (r.checks.isNotEmpty) l.chatDelegationChecksCount(r.checks.length),
          ].join(' · '),
        ),
      ),
      full: (context, fold) {
        final brief = _brief(r);
        final labelStyle = t.tiny.copyWith(color: t.color.textMuted);
        final value = t.monoText(12.5, height: 1.4).copyWith(color: t.color.textSecondary);
        return CardFrame(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              CardHead(
                icon: AgentMark(_kind(r.kind), size: 16, color: t.color.textSecondary),
                name: r.name,
                round: l.chatRound(r.round),
                line: [
                  if (r.reviews.isNotEmpty) l.chatReviewTag,
                  if (_preset(r).isNotEmpty) _preset(r),
                  if (r.model != null) [r.model!, if (r.effort != null) effortWord(l, r.effort)].join(' '),
                  ?r.session,
                ].join(' · '),
                stateBelow: roundState(context, r),
              ),
              _section(t, [
                if (brief.isNotEmpty) ...[
                  Text(
                    brief,
                    style: t.callout.copyWith(color: t.color.textSecondary, height: 1.5),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                  ),
                  const SizedBox(height: 8),
                ],
                // What the review reviews, or the review that holds the block
                // (ADR-0129).
                if (r.reviews.isNotEmpty) ...[
                  _contract(l.chatReviewBlocks, labelStyle, [Text(r.reviews.join(', '), style: value)]),
                  const SizedBox(height: 4),
                ],
                if (r.reviewedBy != null) ...[
                  _contract(l.chatReviewBy, labelStyle, [Text(r.reviewedBy!, style: value)]),
                  const SizedBox(height: 4),
                ],
                _contract(l.chatDelegationWrites, labelStyle, [
                  r.writes.isEmpty
                      ? Text(l.chatDelegationReadOnly, style: t.small.copyWith(color: t.color.textMuted))
                      : Text(r.writes.join(' '), style: value),
                ]),
                const SizedBox(height: 4),
                _contract(l.chatDelegationChecks, labelStyle, [
                  if (r.checks.isEmpty)
                    Text(l.chatDelegationNoChecks, style: t.small.copyWith(color: t.color.textMuted)),
                  for (final c in r.checks) _CheckLine(cmd: c, round: r),
                ]),
              ]),
              if (child != null)
                Padding(
                  padding: const EdgeInsets.fromLTRB(6, 0, 6, 6),
                  child: Align(
                    alignment: Alignment.centerRight,
                    child: GhostButton(l.chatDelegationOpenSession, onTap: () => scope.onOpenSession?.call(r.session!)),
                  ),
                ),
              if (fold != null) FoldButton(onTap: fold),
            ],
          ),
        );
      },
    );
  }

  static Widget _contract(String label, TextStyle style, List<Widget> values) => Row(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      SizedBox(
        width: 48,
        child: Padding(
          padding: const EdgeInsets.only(top: 1),
          child: Text(label, style: style),
        ),
      ),
      Expanded(
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: values),
      ),
    ],
  );

  /// The brief without a first heading that repeats the name.
  static String _brief(RoundInfo r) {
    var b = (r.brief ?? '').trim();
    final first = b.split('\n').first.trim();
    if (first.startsWith('# ') && first.substring(2).trim() == r.name) b = b.substring(b.indexOf('\n') + 1).trim();
    if (first == '# ' || b == first && first.startsWith('# ')) return '';
    return b;
  }
}

/// A check of a round: empty circle before it has run, a spinner while it
/// runs, then a check or a cross.
class _CheckLine extends StatelessWidget {
  const _CheckLine({required this.cmd, required this.round});
  final String cmd;
  final RoundInfo round;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final scope = ChatScope.of(context);
    final res = round.checkResults.where((c) => c.cmd == cmd).firstOrNull;
    final Widget mark;
    if (res != null) {
      mark = PhIconView(
        res.passed ? PhIcon.check : PhIcon.x,
        size: 13,
        color: res.passed ? t.color.success : t.color.danger,
      );
    } else if (round.verdict == 'checking' && scope.live) {
      mark = Spinner(size: 11, color: t.color.textMuted);
    } else {
      mark = PhIconView(PhIcon.circle, size: 13, color: t.color.textMuted);
    }
    return Row(
      children: [
        mark,
        const SizedBox(width: 6),
        Expanded(
          child: Text(
            cmd,
            style: t.monoText(12.5, height: 1.4).copyWith(color: t.color.textSecondary),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
          ),
        ),
      ],
    );
  }
}

/// A text button without a fill, at least 44 high.
class GhostButton extends StatelessWidget {
  const GhostButton(this.label, {super.key, this.onTap});
  final String label;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Target(
      onTap: onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12),
        child: Text(label, style: t.callout.copyWith(color: t.color.textSecondary)),
      ),
    );
  }
}

/// The result of a delegated round where the notice that brought it back
/// is, or under its task card when no notice did (ADR-0045). Its compact
/// line says only what Phroura measured (§5.5).
class DelegationResultCard extends StatelessWidget {
  const DelegationResultCard({super.key, required this.round});
  final RoundInfo round;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final r = round;
    final v = verdictLook(l, t, r);
    // A held block shows its review's stage, a review its verdict (ADR-0129).
    final rl = reviewLook(l, t, reviewStage(scope.transcript.rounds, r));
    final review = r.reviews.isNotEmpty ? r.review : null;
    final mark = rl == null ? v.icon : rl.icon;
    final markColor = rl == null ? v.color : rl.color;
    final icon = mark == null
        ? AgentMark(_kind(r.kind), size: 15, color: t.color.textSecondary)
        : PhIconView(mark, size: 16, color: markColor);
    final state = rl?.word(scope.live) ?? StateWord(v.word, color: v.color, weight: FontWeight.w500);
    int? sum(int? Function(RoundFile f) of) {
      int? s;
      for (final f in r.files) {
        final n = of(f);
        if (n != null) s = (s ?? 0) + n;
      }
      return s;
    }

    final added = sum((f) => f.added), deleted = sum((f) => f.deleted);
    final passed = r.checkResults.where((c) => c.passed).length;
    final took = r.seconds == null ? null : spoken(l, Duration(seconds: r.seconds!));
    final child = r.session != null && scope.sessions.contains(r.session) ? r.session : null;
    final changedCount = r.files.length + r.more;
    final line = TextSpan(
      children: [
        if (review != null) ...[...reviewCounts(l, t, review), const TextSpan(text: ' · ')],
        // What the whole card never folds away comes first (§5.5).
        if (r.outside > 0)
          TextSpan(
            text: '${l.chatDelegationOutside(r.outside)} · ',
            style: TextStyle(color: t.color.warning),
          ),
        if (r.changed) ...[
          TextSpan(text: '${l.chatDelegationChanged(changedCount)} '),
          ...plusMinus(t, added, deleted),
          const TextSpan(text: ' · '),
        ],
        if (r.checkResults.isNotEmpty) ...[
          TextSpan(text: l.chatDelegationChecksPassed(passed, r.checkResults.length)),
          const TextSpan(text: ' · '),
        ],
        if (took != null) TextSpan(text: took),
      ],
    );
    return FoldingCard(
      id: 'res:${r.id}',
      label: r.name,
      compact: CompactCard(icon: icon, name: r.name, round: l.chatRound(r.round), state: state, line: line),
      full: (context, fold) => CardFrame(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            CardHead(
              icon: icon,
              name: r.name,
              round: l.chatRound(r.round),
              state: state,
              line: [
                if (r.reviews.isNotEmpty) l.chatReviewTag,
                if (r.seconds != null) l.chatProcessDone(spoken(l, Duration(seconds: r.seconds!))).split(' · ').last,
                if (_preset(r).isNotEmpty) _preset(r),
                ?r.model,
              ].join(' · '),
            ),
            if (review != null) _ReviewSection(review: review, round: r),
            _section(t, padding: const EdgeInsets.fromLTRB(14, 10, 14, 10), [
              Text(l.chatDelegationClaimTitle, style: t.tiny.copyWith(color: t.color.textMuted)),
              const SizedBox(height: 4),
              if (r.claimStatus != null)
                Text('STATUS: ${r.claimStatus}', style: t.monoText(12.5).copyWith(color: t.color.textSecondary))
              else
                Text(l.chatDelegationNoStatus, style: t.small.copyWith(color: t.color.textMuted)),
              if (r.claimSummary != null) ...[
                const SizedBox(height: 4),
                Text(r.claimSummary!, style: t.callout.copyWith(color: t.color.textSecondary, height: 1.5)),
              ],
            ]),
            _section(t, padding: const EdgeInsets.fromLTRB(14, 10, 14, 6), [
              Text(l.chatDelegationFactsTitle, style: t.tiny.copyWith(color: t.color.textMuted)),
              const SizedBox(height: 4),
              for (final c in r.checkResults) _CheckResultRow(check: c),
              if (r.checkResults.isEmpty && r.checks.isNotEmpty)
                Text(
                  r.verdict == 'checking' ? l.chatDelegationChecking : l.chatDelegationAwaitingChecks,
                  style: t.small.copyWith(color: t.color.textMuted),
                ),
              SizedBox(
                height: 26,
                child: Row(
                  children: [
                    Expanded(
                      child: Text.rich(
                        TextSpan(
                          children: [
                            TextSpan(text: '${l.chatDelegationChanged(changedCount)} '),
                            ...plusMinus(t, added, deleted),
                            if (r.commits > 0) TextSpan(text: ' · ${l.chatDelegationCommits(r.commits)}'),
                          ],
                        ),
                        style: t.callout.copyWith(fontSize: 13),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    if (r.changed)
                      Text(
                        r.outside > 0 ? l.chatDelegationOutside(r.outside) : l.chatDelegationInScope,
                        style: t.callout.copyWith(
                          fontSize: 13,
                          color: r.outside > 0 ? t.color.warning : t.color.textMuted,
                        ),
                      ),
                  ],
                ),
              ),
              for (final f in r.files.take(f0(r))) _RoundFileRow(file: f),
              if (r.more > 0) Text(l.chatDelegationUnlisted(r.more), style: t.tiny.copyWith(color: t.color.textMuted)),
              if (r.shared) Text(l.chatDelegationShared, style: t.tiny.copyWith(color: t.color.textMuted)),
              if (r.dirtyAtStart > 0)
                Text(l.chatDelegationDirty(r.dirtyAtStart), style: t.tiny.copyWith(color: t.color.textMuted)),
            ]),
            Padding(
              padding: const EdgeInsets.fromLTRB(6, 0, 6, 6),
              child: Row(
                children: [
                  if (fold != null) GhostButton(l.chatFoldLess, onTap: fold),
                  const Spacer(),
                  if (child != null) ...[
                    GhostButton(l.chatDelegationReport, onTap: () => scope.onOpenSession?.call(r.session!)),
                    GhostButton(l.chatDelegationOpenSession, onTap: () => scope.onOpenSession?.call(r.session!)),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// Files listed before "show more": those outside its scope always.
  static int f0(RoundInfo r) => r.outside > ChatSize.changeFiles ? r.outside : ChatSize.changeFiles;
}

/// A review's verdict on its blocks, first in its result card (ADR-0129,
/// DESIGN §9.20): a row per block with what Phroura measured of it, then
/// the findings across blocks, the integration and the gates that failed.
class _ReviewSection extends StatelessWidget {
  const _ReviewSection({required this.review, required this.round});
  final ReviewSummary review;
  final RoundInfo round;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final rounds = ChatScope.of(context).transcript.rounds;
    final failed = [
      for (final g in review.gates)
        if (!g.ok)
          switch (g.name) {
            'verdict' => l.chatReviewGateVerdict,
            'trees' => l.chatReviewGateTrees,
            'integration' => l.chatReviewGateIntegration,
            _ => TextSafe.line(g.name, 64),
          },
    ];
    final note = t.small.copyWith(height: 1.5);
    final integration = review.integration;
    return _section(t, padding: const EdgeInsets.fromLTRB(14, 10, 14, 8), [
      Text(l.chatReviewTitle, style: t.tiny.copyWith(color: t.color.textMuted)),
      const SizedBox(height: 2),
      for (final b in review.blocks) _ReviewBlockRow(block: b, round: blockOf(rounds, round, b.name)),
      if (review.cross > 0) Text(l.chatReviewCross(review.cross), style: note.copyWith(color: t.color.warning)),
      if (integration != null)
        if (integration.error case final error?)
          Text(
            l.chatReviewIntegrationFailed(TextSafe.line(error, 240)),
            style: note.copyWith(color: t.color.warning),
            maxLines: 3,
            overflow: TextOverflow.ellipsis,
          )
        else
          Text(l.chatReviewApplied(integration.applied.length), style: note.copyWith(color: t.color.textSecondary)),
      if (failed.isNotEmpty) Text(l.chatReviewGates(failed.join(', ')), style: note.copyWith(color: t.color.warning)),
    ]);
  }
}

/// A block in a review's verdict: its name and verdict, and under them its
/// checks and changes as Phroura measured them, with the findings' count.
class _ReviewBlockRow extends StatelessWidget {
  const _ReviewBlockRow({required this.block, required this.round});
  final ReviewBlock block;

  /// The block's round the review held; null when the snapshot lost it.
  final RoundInfo? round;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final b = block;
    final kind = switch (b.verdict) {
      'pass' => ReviewStageKind.pass,
      'fix' => ReviewStageKind.fix,
      'escalate' => ReviewStageKind.escalate,
      _ => ReviewStageKind.notApplicable,
    };
    final look = reviewLook(l, t, ReviewStage(kind));
    final r = round;
    final passed = r?.checkResults.where((c) => c.passed).length ?? 0;
    final checks = r?.checkResults.length ?? 0;
    final changed = r == null ? 0 : r.files.length + r.more;
    int? sum(int? Function(RoundFile f) of) {
      int? s;
      for (final f in r?.files ?? const <RoundFile>[]) {
        final n = of(f);
        if (n != null) s = (s ?? 0) + n;
      }
      return s;
    }

    final facts = <List<InlineSpan>>[
      if (checks > 0)
        [
          TextSpan(
            text: l.chatReviewChecks(passed, checks),
            style: TextStyle(color: passed < checks ? t.color.warning : null),
          ),
        ],
      if (changed > 0)
        [
          TextSpan(text: '${l.chatDelegationChanged(changed)} '),
          ...plusMinus(t, sum((f) => f.added), sum((f) => f.deleted)),
        ],
      if (b.findings > 0) [TextSpan(text: l.chatReviewFindings(b.findings))],
    ];
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 5),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  TextSafe.line(b.name, 64),
                  style: t.callout.copyWith(color: t.color.textSecondary),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: 8),
              if (b.verdict == 'excluded')
                StateWord(l.chatReviewExcluded)
              else if (look != null)
                StateWord(look.text, color: look.color, icon: look.icon, weight: FontWeight.w500),
            ],
          ),
          if (facts.isNotEmpty)
            Text.rich(
              TextSpan(
                children: [
                  for (final (i, f) in facts.indexed) ...[if (i > 0) const TextSpan(text: ' · '), ...f],
                ],
              ),
              style: t.tiny.copyWith(color: t.color.textMuted),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
        ],
      ),
    );
  }
}

class _CheckResultRow extends StatelessWidget {
  const _CheckResultRow({required this.check});
  final CheckResult check;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final c = check;
    return SizedBox(
      height: 26,
      child: Row(
        children: [
          PhIconView(c.passed ? PhIcon.check : PhIcon.x, size: 14, color: c.passed ? t.color.success : t.color.danger),
          const SizedBox(width: 8),
          Expanded(
            child: Text(c.cmd, style: t.monoText(12.5), maxLines: 1, overflow: TextOverflow.ellipsis),
          ),
          const SizedBox(width: 8),
          Text(
            c.timedOut
                ? l.chatDelegationTimedOut
                : c.seconds == null
                ? ''
                : spoken(l, Duration(milliseconds: (c.seconds! * 1000).round())),
            style: t.monoText(12).copyWith(color: t.color.textMuted),
          ),
        ],
      ),
    );
  }
}

class _RoundFileRow extends StatelessWidget {
  const _RoundFileRow({required this.file});
  final RoundFile file;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return SizedBox(
      height: 26,
      child: Row(
        children: [
          Expanded(child: FilePath(file.path, size: 12.5)),
          if (file.outside) ...[
            const SizedBox(width: 6),
            PhIconView(PhIcon.triangleAlert, size: 13, color: t.color.warning),
          ],
          const SizedBox(width: 8),
          Text.rich(TextSpan(children: plusMinus(t, file.added, file.deleted))),
        ],
      ),
    );
  }
}

/// A path: its directory muted, its file name in Text, monospace, the
/// middle given up when too long.
class FilePath extends StatelessWidget {
  const FilePath(this.path, {super.key, this.size = 12.5});
  final String path;
  final double size;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final i = path.lastIndexOf('/');
    final dir = i < 0 ? '' : path.substring(0, i + 1);
    final name = i < 0 ? path : path.substring(i + 1);
    final mono = t.monoText(size, height: 1.3);
    return LayoutBuilder(
      builder: (context, box) {
        final p = TextPainter(
          text: TextSpan(text: path, style: mono),
          textDirection: Directionality.of(context),
          textScaler: MediaQuery.textScalerOf(context),
          maxLines: 1,
        )..layout();
        final fits = p.width <= box.maxWidth;
        p.dispose();
        if (!fits) return MiddleEllipsis(path, style: mono.copyWith(color: t.color.text));
        return Text.rich(
          TextSpan(
            children: [
              TextSpan(
                text: dir,
                style: TextStyle(color: t.color.textMuted),
              ),
              TextSpan(text: name),
            ],
          ),
          style: mono,
          maxLines: 1,
        );
      },
    );
  }
}

/// A native subagent's or a workflow's result, where its notice is
/// (ADR-0046).
class NativeResultCard extends StatelessWidget {
  const NativeResultCard({super.key, required this.head});
  final TurnHead head;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final (TaskNotice notice, String name, PhIcon icon, String kind) = switch (head) {
      SubagentResultHead(:final notice, :final agent) => (
        notice,
        agent?.label ?? notice.row.text ?? l.chatStepSubagent,
        PhIcon.bot,
        [?agent?.type, ?agent?.model].join(' · '),
      ),
      WorkflowResultHead(:final notice, :final workflow) => (
        notice,
        workflow.name ?? l.chatWorkflow,
        PhIcon.workflow,
        l.chatWorkflowPhaseAgents(workflow.agents.length),
      ),
      _ => throw ArgumentError(head),
    };
    final failed = notice.status == 'failed';
    final word = switch (notice.status) {
      'failed' => l.chatAgentFailed,
      'killed' => l.chatAgentStopped,
      _ => l.chatAgentDone,
    };
    final usage = [
      if (kind.isNotEmpty) kind,
      if (notice.tokens != null) l.chatTokens(tokenCount(l, notice.tokens!)),
      if (notice.toolUses != null) l.chatToolCalls(notice.toolUses!),
      if (notice.durationMs != null) spoken(l, Duration(milliseconds: notice.durationMs!)),
    ].join(' · ');
    final iconView = PhIconView(
      failed ? PhIcon.circleX : icon,
      size: 15,
      color: failed ? t.color.danger : t.color.textSecondary,
    );
    final state = StateWord(word, color: failed ? t.color.danger : t.color.textMuted, icon: failed ? PhIcon.x : null);
    final result = notice.result;
    return FoldingCard(
      id: 'native:${notice.row.offset}',
      label: name,
      compact: CompactCard(
        icon: iconView,
        name: name,
        state: state,
        line: TextSpan(text: usage),
      ),
      full: (context, fold) => CardFrame(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            CardHead(icon: iconView, name: name, line: usage, state: state),
            if (result != null)
              _section(t, [
                if (_json(result) case final pretty?)
                  Text(pretty, style: t.monoText(12).copyWith(color: t.color.textSecondary))
                else
                  ChatMarkdown(notice.resultTruncated ? '$result…' : result, small: true),
              ]),
            if (fold != null) FoldButton(onTap: fold),
          ],
        ),
      ),
    );
  }

  /// A workflow's JSON result, indented; null when it is not JSON.
  static String? _json(String s) {
    final trimmed = s.trimLeft();
    if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return null;
    try {
      return const JsonEncoder.withIndent('  ').convert(jsonDecode(trimmed));
    } catch (_) {
      return null;
    }
  }
}
