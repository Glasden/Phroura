import 'dart:math' show max;

import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import 'cards.dart';
import 'follow_list.dart';
import 'format.dart';
import 'markdown.dart';
import 'marks.dart';
import 'reveal.dart';
import 'scope.dart';
import 'turns.dart';

// The steps side (DESIGN-mobile §5.3, canvas D3): every step of a turn on a
// time line, the final reply at its foot. Read-only: tapping a step shows
// its output, tapping the reply goes back to it in the conversation.

final _itemsOf = Expando<({bool head, List<FollowItem> items})>();

/// A turn's steps, one item each: a turn of some hundred calls is built as
/// far as it shows, and a new step builds itself alone. The first one's id
/// is what to show for the turn.
///
/// Kept with the turn: a turn that shows something else is another object
/// (see [Transcript]), and everything here is read from the turn, and from
/// whether a turn comes before it: earlier rows can come and make it so.
List<FollowItem> stepItems(Transcript tr, Turn turn) {
  final head = turn.index > 0;
  final had = _itemsOf[turn];
  if (had != null && had.head == head) return had.items;
  final items = _stepItems(tr, turn, head: head);
  _itemsOf[turn] = (head: head, items: items);
  return items;
}

List<FollowItem> _stepItems(Transcript tr, Turn t, {required bool head}) {
  // Each entry: its row, what kind it is, what it is built from, itself.
  final entries = <(ChatRow, String, Object?, _Entry Function())>[];
  if (t.user case final row?) entries.add((row, 'user', null, () => _UserEntry(row: row)));
  if (t.notice case final row?) entries.add((row, 'notice', null, () => _NoticeEntry(row: row)));
  for (var i = 0; i < t.process.length; i++) {
    final r = t.process[i];
    switch (r.kind) {
      case 'thinking':
        final next = i + 1 < t.process.length ? t.process[i + 1].at : null;
        entries.add((r, 'thinking', next, () => _ThinkingEntry(row: r, until: next)));
      case 'toolUse' when !tr.isWrapper(r, t):
        final agent = toolKind(r.tool) == ToolKind.agent
            ? tr.subagents.where((s) => s.toolId == r.toolId && s.parent == null).firstOrNull
            : null;
        if (agent != null) {
          final notice = tr.noticeFor(agent.id);
          final took = subagentTook(tr, agent);
          entries.add((
            r,
            'agent',
            (agent, notice?.row, took),
            () => _SubagentEntry(use: r, agent: agent, steps: notice?.toolUses, took: took),
          ));
        } else {
          final result = tr.results[r.toolId];
          final running = r.script ? tr.scriptRuns(r, t) : result == null && !t.ended;
          entries.add((r, 'tool', (result, running), () => _ToolEntry(use: r, result: result, running: running)));
        }
      case 'text' when (r.text ?? '').trim().isNotEmpty:
        entries.add((r, 'note', null, () => _NoteEntry(row: r)));
      case 'notice' when isHandoff(r):
        entries.add((r, 'handoff', null, () => _HandoffEntry(row: r)));
      case 'notice' when r.notice == 'compacted' || r.notice == 'apiError':
        entries.add((r, 'notice', null, () => _NoticeEntry(row: r)));
    }
  }
  final replyText = t.replyText.map((r) => r.text ?? '').join('\n\n').trim();
  if (replyText.isNotEmpty) {
    int? sum(int? Function(FileChange c) of) {
      int? s;
      for (final c in t.changes) {
        final n = of(c);
        if (n != null) s = (s ?? 0) + n;
      }
      return s;
    }

    final id = t.id, took = t.ended ? t.took : null;
    final files = t.ended ? t.changes.length : 0;
    final added = files == 0 ? null : sum((c) => c.added), removed = files == 0 ? null : sum((c) => c.removed);
    entries.add((
      t.reply.first,
      'reply',
      (id, replyText, t.ended, took, files, added, removed),
      () => _ReplyEntry(
        turn: id,
        rows: [for (final r in t.replyText) (r.offset, r.index)],
        texts: [for (final r in t.replyText) r.text ?? ''],
        text: replyText,
        ended: t.ended,
        took: took,
        files: files,
        added: added,
        removed: removed,
      ),
    ));
  }
  if (replyText.isNotEmpty || t.ended) {
    for (final r in t.reply) {
      if (r.kind == 'notice' && (r.notice == 'apiError' || r.notice == 'compacted')) {
        entries.add((r, 'notice', null, () => _NoticeEntry(row: r)));
      }
    }
  }
  final first = t.first;
  // Nothing of it to show yet: its stretch of the line alone.
  if (entries.isEmpty) {
    return [
      FollowItem(
        id: 'step:${first.offset}:${first.index}:gap',
        token: (first, head),
        from: (first.offset, first.index),
        to: (first.offset, first.index),
        build: () => _Lane(time: null, head: head),
      ),
    ];
  }
  String? lastTime;
  return [
    for (var i = 0; i < entries.length; i++)
      () {
        final (row, kind, token, entry) = entries[i];
        final time = row.at == null ? null : hhmm(row.at!);
        // A time is written once, on the first entry of that minute.
        final shown = time != null && time != lastTime ? time : null;
        if (time != null) lastTime = time;
        final lead = head && i == 0;
        final at = (row.offset, row.index);
        return FollowItem(
          id: 'step:${row.offset}:${row.index}:$kind',
          token: (row, token, shown, lead),
          from: at,
          to: at,
          build: () => _Lane(time: shown, head: lead, child: entry()),
        );
      }(),
  ];
}

/// The time line's columns: time, the line with a mark on it, the entry.
/// The line runs through the entry, the gap under it, and over a turn's
/// first entry through the gap between turns, so the entries join into one
/// time line. The gap is over the next turn, not under the last one: a step
/// that comes at the end changes nothing that was there.
class _Lane extends StatelessWidget {
  const _Lane({required this.time, required this.head, this.child});
  final String? time;

  /// The first of a turn after another: the gap between turns is over it.
  final bool head;
  final _Entry? child;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final entry = child;
    return Stack(
      children: [
        Positioned(
          left: ChatSize.stepTime + ChatSize.stepGap + ChatSize.stepMark / 2 - .5,
          top: 0,
          bottom: 0,
          width: 1,
          child: ColoredBox(color: t.color.border),
        ),
        Padding(
          padding: EdgeInsets.only(top: head ? ChatSize.turnGap : 0, bottom: entry == null ? 0 : 12),
          child: entry == null
              ? const SizedBox(width: double.infinity)
              : Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SizedBox(
                      width: ChatSize.stepTime,
                      child: Padding(
                        padding: const EdgeInsets.only(top: 2),
                        child: Text(time ?? '', style: t.monoText(11, height: 1.5).copyWith(color: t.color.textMuted)),
                      ),
                    ),
                    const SizedBox(width: ChatSize.stepGap),
                    SizedBox(
                      width: ChatSize.stepMark,
                      height: 20,
                      // A spinner that becomes a dot, or a mark, fades into it.
                      // The larger marks with their ring are wider than the
                      // slot: they keep their size, round on the line, and
                      // reach into the gaps beside it.
                      child: AnimatedSwitcher(
                        duration: ChatSize.markFade,
                        child: Builder(
                          key: ValueKey(_markKind(entry.mark(context))),
                          builder: (context) => OverflowBox(
                            maxWidth: double.infinity,
                            child: DecoratedBox(
                              decoration: BoxDecoration(color: t.page, shape: BoxShape.circle),
                              child: Padding(padding: const EdgeInsets.all(2), child: entry.mark(context)),
                            ),
                          ),
                        ),
                      ),
                    ),
                    const SizedBox(width: ChatSize.stepGap),
                    Expanded(child: entry),
                  ],
                ),
        ),
      ],
    );
  }
}

/// What a mark is, for telling when it turned into another.
Object _markKind(Widget mark) => mark is PhIconView ? (PhIconView, mark.icon) : mark.runtimeType;

/// An entry draws its own mark on the line.
abstract class _Entry extends StatelessWidget {
  const _Entry();
  Widget mark(BuildContext context);
}

class _UserEntry extends _Entry {
  const _UserEntry({required this.row});
  final ChatRow row;

  @override
  Widget mark(BuildContext context) => Container(
    width: 8,
    height: 8,
    decoration: BoxDecoration(color: Tokens.of(context).color.inverse, borderRadius: BorderRadius.circular(2)),
  );

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(L10n.of(context).chatStepYou, style: t.tiny.copyWith(color: t.color.textMuted, height: 1.65)),
        const SizedBox(height: 4),
        DecoratedBox(
          decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(14)),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            child: RowMark(
              rows: [(row.offset, row.index)],
              child: MarkedText(
                row.text ?? '',
                style: t.body.copyWith(fontSize: 14, height: 1.5),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class _ThinkingEntry extends _Entry {
  const _ThinkingEntry({required this.row, this.until});
  final ChatRow row;
  final DateTime? until;

  @override
  Widget mark(BuildContext context) => Container(
    width: 8,
    height: 8,
    decoration: BoxDecoration(
      shape: BoxShape.circle,
      border: Border.all(color: Tokens.of(context).color.textMuted, width: 1.5),
    ),
  );

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final from = row.at;
    final ms = row.raw['durationMs'];
    final took = ms is num
        ? Duration(milliseconds: ms.toInt())
        : from != null && until != null && until!.isAfter(from)
        ? until!.difference(from)
        : null;
    final head = SizedBox(
      height: 20,
      child: Text(
        [l.chatStepThinking, if (took != null && took.inSeconds > 0) spoken(l, took)].join(' · '),
        style: t.callout.copyWith(color: t.color.textMuted, height: 1.45),
      ),
    );
    final text = (row.text ?? '').trim();
    if (text.isEmpty) return head;
    // Its words, when the record has them: tapped, or a search's hit in
    // them (DESIGN-mobile §5.7).
    final scope = ChatScope.of(context);
    final id = 'thinking:${row.offset}:${row.index}';
    return ListenableBuilder(
      listenable: scope.folds,
      builder: (context, _) {
        final open = scope.folds.isOpen(id);
        return Semantics(
          button: true,
          expanded: open,
          child: GestureDetector(
            behavior: HitTestBehavior.opaque,
            onTap: () {
              FollowList.keep(context);
              scope.folds.toggle(id);
            },
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                head,
                Unfold(
                  open: open,
                  builder: (context) => Padding(
                    padding: const EdgeInsets.only(top: 4),
                    child: RowMark(rows: [(row.offset, row.index)], child: ChatMarkdown(text, small: true)),
                  ),
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}

/// A tool call: its verb, what it worked on, and a result in a word; while
/// it runs, a spinner and a timer. Tapped, its output.
///
/// Code (Claude Code Mode's `REPL`, Codex's scripts) shows while it runs
/// and until the calls it made come (Transcript.isWrapper): its own words,
/// as Claude Code shows it, or "code" and its first line. Tapped, the code,
/// or what went wrong.
class _ToolEntry extends _Entry {
  const _ToolEntry({required this.use, required this.result, required this.running});
  final ChatRow use;
  final ChatRow? result;

  /// It runs: no result yet in a turn that goes on, or code still waited on.
  final bool running;

  bool get _code => use.script || use.tool == 'REPL';

  @override
  Widget mark(BuildContext context) {
    final t = Tokens.of(context);
    if (running && ChatScope.of(context).live) return Spinner(size: 12, color: t.color.text);
    return Dot(result?.error ?? false ? t.color.danger : t.color.textMuted, size: 5);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final kind = toolKind(use.tool);
    final mono = t.monoText(12.5, height: 1.6);
    final id = 'step:${use.offset}:${use.index}';
    final verdict = _result(context, kind, result);
    final waitedOn = awaitedDelegation(use);
    final title = _code ? TextSafe.line(use.title ?? '', 0) : '';
    final String verb, object;
    if (waitedOn != null) {
      (verb, object) = (l.chatAwaitingDelegation, waitedOn);
    } else if (_code) {
      (verb, object) = title.isNotEmpty ? ('', '') : (l.chatVerbCode, (use.text ?? '').trim().split('\n').first);
    } else {
      (verb, object) = (toolVerb(l, kind, use.tool), toolObject(use, scope.cwd));
    }
    final res = result;
    return ListenableBuilder(
      listenable: scope.folds,
      builder: (context, _) {
        final open = scope.folds.isOpen(id);
        final detail = _detail(use, result);
        return RowMark(
          rows: [(use.offset, use.index), if (res != null) (res.offset, res.index)],
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Semantics(
                button: detail != null,
                expanded: detail != null ? open : null,
                child: GestureDetector(
                  behavior: HitTestBehavior.opaque,
                  onTap: detail == null
                      ? null
                      : () {
                          FollowList.keep(context);
                          scope.folds.toggle(id);
                        },
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(minHeight: 20),
                    child: Row(
                      children: [
                        if (title.isNotEmpty)
                          // Its own words, a phrase like a verb and its object.
                          Expanded(
                            child: MarkedText(
                              title,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: t.callout.copyWith(color: t.color.textSecondary, height: 1.45),
                            ),
                          )
                        else ...[
                          ConstrainedBox(
                            constraints: const BoxConstraints(minWidth: 28),
                            child: Text(verb, style: mono.copyWith(color: t.color.textMuted)),
                          ),
                          const SizedBox(width: 8),
                          Expanded(
                            child: MiddleEllipsis(object, style: mono.copyWith(color: t.color.textSecondary)),
                          ),
                        ],
                        if (running && use.at != null) ...[
                          const SizedBox(width: 8),
                          Elapsed(
                            since: use.at!,
                            style: t.monoText(12, height: 1.6).copyWith(color: t.color.textMuted),
                          ),
                        ] else if (verdict != null) ...[
                          const SizedBox(width: 8),
                          verdict,
                        ],
                      ],
                    ),
                  ),
                ),
              ),
              Unfold(
                open: open && detail != null,
                builder: (context) => Padding(
                  padding: const EdgeInsets.only(top: 6),
                  child: DecoratedBox(
                    decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(12)),
                    child: Padding(
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                      child: MarkedText(
                        detail ?? '',
                        style: t.monoText(11.5, height: 1.65).copyWith(color: t.color.textSecondary),
                      ),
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

  /// The result in a word or two (§5.3): lines read, matches found, lines
  /// changed, tests passed, or that it failed.
  Widget? _result(BuildContext context, ToolKind kind, ChatRow? result) {
    if (result == null) return null;
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final style = t.monoText(12, height: 1.6).copyWith(color: t.color.textMuted);
    if (result.error) return Text(l.chatStepFailed, style: style.copyWith(color: t.color.danger));
    switch (kind) {
      case ToolKind.read:
        final n = lineCount(result.text);
        return n == 0 ? null : Text(l.chatStepLines(n), style: style);
      case ToolKind.search:
        final n = lineCount(result.text);
        return Text(l.chatStepMatches(n), style: style);
      case ToolKind.edit || ToolKind.write:
        if (result.added == null && result.removed == null) return null;
        return Text.rich(TextSpan(children: plusMinus(t, result.added, result.removed)));
      case ToolKind.run:
        final passed = passedCount(result.text);
        return passed == null ? null : Text(l.chatStepPassed(passed), style: style.copyWith(color: t.color.success));
      default:
        return null;
    }
  }

  /// What tapping shows: the output's first lines; code's own, unless it
  /// failed.
  String? _detail(ChatRow use, ChatRow? result) {
    final shown = _code && !(result?.error ?? false) ? use : result;
    final text = (shown?.text ?? '').trimRight();
    if (text.isEmpty) return null;
    const most = 40;
    final lines = text.split('\n');
    return lines.length <= most ? text : '${lines.take(most).join('\n')}\n…';
  }
}

/// A subagent: its kind and model, what it was asked, how it ended; tapped,
/// its own record (ADR-0044).
class _SubagentEntry extends _Entry {
  const _SubagentEntry({required this.use, required this.agent, this.steps, this.took});
  final ChatRow use;
  final SubagentInfo agent;

  /// From its task's notice: how many calls it made, how long it took.
  final int? steps;
  final Duration? took;

  @override
  Widget mark(BuildContext context) {
    final t = Tokens.of(context);
    final scope = ChatScope.of(context);
    if (agent.state == 'running' && scope.live) return Spinner(size: 12, color: t.color.text);
    return PhIconView(PhIcon.bot, size: 14, color: t.color.textSecondary);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final title = agent.label ?? use.summary ?? agent.id;
    final head = [l.chatStepSubagent, ?agent.type, ?agent.model].join(' · ');
    final foot = [
      agentStateWord(l, agent.state),
      if (steps != null) l.chatStepSteps(steps!),
      if (took != null) spoken(l, took!),
    ].join(' · ');
    return Semantics(
      button: true,
      hint: l.chatSubagentRecord,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onOpenAgent?.call(agent.id, title),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(head, style: t.callout.copyWith(color: t.color.textSecondary, height: 1.45)),
                  const SizedBox(height: 2),
                  Text(
                    title,
                    style: t.body.copyWith(fontSize: 14, height: 1.5),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                  ),
                  const SizedBox(height: 2),
                  Text(
                    foot,
                    style: t.tiny.copyWith(color: agent.state == 'failed' ? t.color.danger : t.color.textMuted),
                  ),
                ],
              ),
            ),
            const SizedBox(width: 8),
            Padding(
              padding: const EdgeInsets.only(bottom: 2),
              child: PhIconView(PhIcon.chevronRight, size: 14, color: t.color.textMuted),
            ),
          ],
        ),
      ),
    );
  }
}

/// The start of some Markdown without its marks, for two lines of it.
String _plain(String md) => md
    .replaceAll(RegExp(r'^#{1,6}\s+', multiLine: true), '')
    .replaceAll(RegExp(r'^\s*[-*+]\s+', multiLine: true), '')
    .replaceAll(RegExp(r'\*\*|__|\x60'), '')
    .replaceAll(RegExp(r'\s*\n\s*'), ' ')
    .trim();

/// What the agent said between steps: its start, and tapped, all of it. The
/// conversation shows only the last of these while the turn runs and none
/// once it ended (§5.2), so this is where they are read.
class _NoteEntry extends _Entry {
  const _NoteEntry({required this.row});
  final ChatRow row;

  @override
  Widget mark(BuildContext context) => Dot(Tokens.of(context).color.textMuted, size: 5);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final scope = ChatScope.of(context);
    final text = (row.text ?? '').trim();
    final id = 'note:${row.offset}:${row.index}';
    final reduce = MediaQuery.disableAnimationsOf(context);
    return RowMark(
      rows: [(row.offset, row.index)],
      child: ListenableBuilder(
        listenable: scope.folds,
        builder: (context, _) {
          final open = scope.folds.isOpen(id);
          return Semantics(
            button: true,
            expanded: open,
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: () {
                FollowList.keep(context);
                scope.folds.toggle(id);
              },
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(L10n.of(context).chatStepNote, style: t.tiny.copyWith(color: t.color.textMuted, height: 1.65)),
                  const SizedBox(height: 2),
                  // Its two lines grow into all of it and back, the one
                  // fading into the other (§12).
                  AnimatedSize(
                    duration: reduce ? Duration.zero : ChatSize.unfold,
                    reverseDuration: reduce ? Duration.zero : ChatSize.fold,
                    curve: Curves.easeOutCubic,
                    alignment: Alignment.topCenter,
                    child: AnimatedSwitcher(
                      duration: ChatSize.saidFade,
                      layoutBuilder: _fadeOver,
                      child: open
                          ? KeyedSubtree(key: const ValueKey(true), child: ChatMarkdown(text, small: true))
                          : MarkedText(
                              _plain(text),
                              key: const ValueKey(false),
                              style: t.body.copyWith(fontSize: 14, height: 1.5, color: t.color.textSecondary),
                              maxLines: 2,
                              overflow: TextOverflow.ellipsis,
                            ),
                    ),
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }
}

/// A handoff between agy Orchestrator's two models (ADR-0112): who takes over,
/// then a hairline on to the edge, as the conversation's compaction. With the
/// report or the plan it opens in place to it as Markdown, as a note does.
class _HandoffEntry extends _Entry {
  const _HandoffEntry({required this.row});
  final ChatRow row;

  @override
  Widget mark(BuildContext context) => Dot(Tokens.of(context).color.textMuted, size: 5);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final text = (row.text ?? '').trim();
    final label = row.notice == 'toExecutor' ? l.chatToExecutor : l.chatToPlanner;
    final reduce = MediaQuery.disableAnimationsOf(context);
    Widget line({bool? open}) => SizedBox(
      height: 20,
      child: Row(
        children: [
          Text(label, style: t.tiny.copyWith(color: t.color.textMuted)),
          if (open != null) ...[
            const SizedBox(width: 4),
            AnimatedRotation(
              turns: open ? .5 : 0,
              duration: reduce ? Duration.zero : ChatSize.unfold,
              curve: Curves.easeOutCubic,
              child: PhIconView(PhIcon.chevronDown, size: 12, color: t.color.textMuted),
            ),
          ],
          const SizedBox(width: 8),
          Expanded(child: Container(height: 1, color: t.color.hairline)),
        ],
      ),
    );
    if (text.isEmpty) return RowMark(rows: [(row.offset, row.index)], child: line());
    final scope = ChatScope.of(context);
    final id = 'handoff:${row.offset}:${row.index}';
    return RowMark(
      rows: [(row.offset, row.index)],
      child: ListenableBuilder(
        listenable: scope.folds,
        builder: (context, _) {
          final open = scope.folds.isOpen(id);
          return Semantics(
            button: true,
            expanded: open,
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: () {
                FollowList.keep(context);
                scope.folds.toggle(id);
              },
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  line(open: open),
                  AnimatedSize(
                    duration: reduce ? Duration.zero : ChatSize.unfold,
                    reverseDuration: reduce ? Duration.zero : ChatSize.fold,
                    curve: Curves.easeOutCubic,
                    alignment: Alignment.topCenter,
                    child: AnimatedSwitcher(
                      duration: ChatSize.saidFade,
                      layoutBuilder: _fadeOver,
                      child: open
                          ? Padding(
                              key: const ValueKey(true),
                              padding: const EdgeInsets.only(top: 6),
                              child: ChatMarkdown(text, small: true),
                            )
                          : const SizedBox(key: ValueKey(false), width: double.infinity),
                    ),
                  ),
                ],
              ),
            ),
          );
        },
      ),
    );
  }
}

/// What fades out lies over what fades in and takes no room: the room is the
/// new one's, and what does not fit is cut where AnimatedSize is.
Widget _fadeOver(Widget? current, List<Widget> previous) => Stack(
  clipBehavior: Clip.none,
  children: [
    for (final p in previous) Positioned(left: 0, top: 0, right: 0, child: p),
    ?current,
  ],
);

/// The final reply, its start; tapped, back to it in the conversation. While
/// it holds a search's hit, all of it, so the hit shows (§5.7).
class _ReplyEntry extends _Entry {
  const _ReplyEntry({
    required this.turn,
    required this.rows,
    required this.texts,
    required this.text,
    required this.ended,
    this.took,
    this.files = 0,
    this.added,
    this.removed,
  });

  /// The turn's id.
  final String turn;

  /// The reply's rows, for a search's hit in them, and the text of each.
  final List<RowAt> rows;
  final List<String> texts;
  final String text;
  final bool ended;

  /// Of a turn that ended: how long it took, the files it changed and their
  /// lines.
  final Duration? took;
  final int files;
  final int? added, removed;

  @override
  Widget mark(BuildContext context) => PhIconView(PhIcon.check, size: 13, color: Tokens.of(context).color.text);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    return Semantics(
      button: true,
      hint: l.chatToggleChat,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onShowTurn?.call(turn),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              ended && took != null ? l.chatStepReply(clock(took!)) : l.chatStepReplyShort,
              style: t.tiny.copyWith(color: t.color.textMuted, height: 1.65),
            ),
            const SizedBox(height: 2),
            RowMark(
              rows: rows,
              child: Builder(
                builder: (context) {
                  final style = t.body.copyWith(fontSize: 14, height: 1.5);
                  final mark = TextMark.of(context);
                  if (mark == null) {
                    return Text(_plain(text), style: style, maxLines: 2, overflow: TextOverflow.ellipsis);
                  }
                  // The hit is its row's first match: the rows before it
                  // only underline theirs.
                  final i = max(0, rows.indexOf(mark.row ?? rows.first));
                  final head = _plain(texts.take(i).join('\n\n'));
                  final lead = head.isEmpty ? '' : '$head ';
                  return Text.rich(
                    TextSpan(
                      children: [
                        if (lead.isNotEmpty) ...markSpans(t, lead, mark, current: false),
                        ...markSpans(
                          t,
                          _plain(texts.skip(i).join('\n\n')),
                          mark,
                          current: true,
                          context: context,
                          at: lead.length,
                        ),
                      ],
                    ),
                    style: style,
                  );
                },
              ),
            ),
            if (files > 0) ...[
              const SizedBox(height: 4),
              Text.rich(
                TextSpan(
                  children: [
                    ...plusMinus(t, added, removed),
                    TextSpan(text: ' · ${l.chatStepFiles(files)}'),
                  ],
                ),
                style: t.tiny.copyWith(color: t.color.textMuted),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

/// A notice on the time line: compacted, an API error, a task's result.
class _NoticeEntry extends _Entry {
  const _NoticeEntry({required this.row});
  final ChatRow row;

  @override
  Widget mark(BuildContext context) {
    final t = Tokens.of(context);
    return switch (row.notice) {
      'apiError' => PhIconView(PhIcon.circleX, size: 13, color: t.color.danger),
      'task' => PhIconView(PhIcon.inbox, size: 13, color: t.color.textSecondary),
      _ => Dot(t.color.textMuted, size: 5),
    };
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final text = switch (row.notice) {
      'compacted' => row.at == null ? l.chatCompactedPlain : l.chatCompacted(hhmm(row.at!)),
      _ => row.text ?? row.summary ?? '',
    };
    return Text(
      text,
      style: t.callout.copyWith(color: row.notice == 'apiError' ? t.color.danger : t.color.textMuted, height: 1.45),
      maxLines: 3,
      overflow: TextOverflow.ellipsis,
    );
  }
}
