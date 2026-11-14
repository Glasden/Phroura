import 'package:material_ui/material_ui.dart';
import 'package:phroura_core/phroura_core.dart';

import '../../l10n/app_localizations.dart';
import '../../theme/tokens.dart';
import '../../ui/icons.dart';
import '../../ui/widgets.dart';
import 'cards.dart';
import 'format.dart';
import 'scope.dart';
import 'turns.dart';

// The steps side (DESIGN-mobile §5.3, canvas D3): every step of a turn on a
// time line, the final reply at its foot. Read-only: tapping a step shows
// its output, tapping the reply goes back to it in the conversation.

/// One turn's steps.
class StepsTurnView extends StatelessWidget {
  const StepsTurnView({super.key, required this.turn, required this.last});
  final Turn turn;
  final bool last;

  @override
  Widget build(BuildContext context) {
    final scope = ChatScope.of(context);
    final tr = scope.transcript;
    final t = turn;
    final entries = <(DateTime?, Widget)>[];
    if (t.user != null) entries.add((t.user!.at, _UserEntry(row: t.user!)));
    if (t.notice != null) entries.add((t.notice!.at, _NoticeEntry(row: t.notice!)));
    for (var i = 0; i < t.process.length; i++) {
      final r = t.process[i];
      switch (r.kind) {
        case 'thinking':
          final next = i + 1 < t.process.length ? t.process[i + 1].at : null;
          entries.add((r.at, _ThinkingEntry(row: r, until: next)));
        case 'toolUse' when !tr.isWrapper(r, t):
          final agent = toolKind(r.tool) == ToolKind.agent
              ? tr.subagents.where((s) => s.toolId == r.toolId && s.parent == null).firstOrNull
              : null;
          entries.add((r.at, agent != null ? _SubagentEntry(use: r, agent: agent) : _ToolEntry(use: r, turn: t)));
        case 'text' when (r.text ?? '').trim().isNotEmpty:
          entries.add((r.at, _NoteEntry(row: r)));
        case 'notice' when r.notice == 'compacted' || r.notice == 'apiError':
          entries.add((r.at, _NoticeEntry(row: r)));
      }
    }
    final replyText = t.replyText.map((r) => r.text ?? '').join('\n\n').trim();
    if (replyText.isNotEmpty || t.ended) {
      final at = t.reply.isNotEmpty ? t.reply.first.at : null;
      if (replyText.isNotEmpty) entries.add((at, _ReplyEntry(turn: t, text: replyText)));
      for (final r in t.reply) {
        if (r.kind == 'notice' && (r.notice == 'apiError' || r.notice == 'compacted')) {
          entries.add((r.at, _NoticeEntry(row: r)));
        }
      }
    }
    String? lastTime;
    // The line runs through the turn and the gap under it, so the turns
    // join into one time line.
    return Stack(
      children: [
        Positioned(
          left: ChatSize.stepTime + ChatSize.stepGap + ChatSize.stepMark / 2 - .5,
          top: 0,
          bottom: 0,
          width: 1,
          child: ColoredBox(color: Tokens.of(context).color.border),
        ),
        Padding(
          padding: const EdgeInsets.only(bottom: ChatSize.turnGap),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (at, child) in entries)
                () {
                  final time = at == null ? null : hhmm(at);
                  final show = time != null && time != lastTime;
                  if (time != null) lastTime = time;
                  return _Lane(time: show ? time : null, child: child);
                }(),
            ],
          ),
        ),
      ],
    );
  }
}

/// The time line's columns: time, the line with a mark on it, the entry.
class _Lane extends StatelessWidget {
  const _Lane({required this.time, required this.child});
  final String? time;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final entry = child is _Entry ? child as _Entry : null;
    return Stack(
      children: [
        Padding(
          padding: const EdgeInsets.only(bottom: 12),
          child: Row(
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
                child: Center(
                  child: DecoratedBox(
                    decoration: BoxDecoration(color: t.page, shape: BoxShape.circle),
                    child: Padding(padding: const EdgeInsets.all(2), child: entry?.mark(context) ?? const SizedBox()),
                  ),
                ),
              ),
              const SizedBox(width: ChatSize.stepGap),
              Expanded(child: child),
            ],
          ),
        ),
      ],
    );
  }
}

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
            child: Text(
              row.text ?? '',
              style: t.body.copyWith(fontSize: 14, height: 1.5),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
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
    return SizedBox(
      height: 20,
      child: Text(
        [l.chatStepThinking, if (took != null && took.inSeconds > 0) spoken(l, took)].join(' · '),
        style: t.callout.copyWith(color: t.color.textMuted, height: 1.45),
      ),
    );
  }
}

/// A tool call: its verb, what it worked on, and a result in a word; while
/// it runs, a spinner and a timer. Tapped, its output.
class _ToolEntry extends _Entry {
  const _ToolEntry({required this.use, required this.turn});
  final ChatRow use;
  final Turn turn;

  bool _running(ChatScope scope) => scope.transcript.results[use.toolId] == null && !turn.ended;

  @override
  Widget mark(BuildContext context) {
    final t = Tokens.of(context);
    final scope = ChatScope.of(context);
    if (_running(scope) && scope.live) return Spinner(size: 12, color: t.color.text);
    final failed = scope.transcript.results[use.toolId]?.error ?? false;
    return Dot(failed ? t.color.danger : t.color.textMuted, size: 5);
  }

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final result = scope.transcript.results[use.toolId];
    final kind = toolKind(use.tool);
    final mono = t.monoText(12.5, height: 1.6);
    final object = _object(scope);
    final id = 'step:${use.offset}:${use.index}';
    final running = _running(scope);
    final verdict = _result(context, kind, result);
    final waitedOn = awaitedDelegation(use);
    return ListenableBuilder(
      listenable: scope.folds,
      builder: (context, _) {
        final open = scope.folds.isOpen(id);
        final detail = _detail(result);
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Semantics(
              button: detail != null,
              expanded: detail != null ? open : null,
              child: GestureDetector(
                behavior: HitTestBehavior.opaque,
                onTap: detail == null ? null : () => scope.folds.toggle(id),
                child: ConstrainedBox(
                  constraints: const BoxConstraints(minHeight: 20),
                  child: Row(
                    children: [
                      ConstrainedBox(
                        constraints: const BoxConstraints(minWidth: 28),
                        child: Text(
                          waitedOn != null ? l.chatAwaitingDelegation : _verb(l, kind),
                          style: mono.copyWith(color: t.color.textMuted),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: MiddleEllipsis(
                          waitedOn != null && waitedOn.isNotEmpty ? waitedOn : object,
                          style: mono.copyWith(color: t.color.textSecondary),
                        ),
                      ),
                      if (running && use.at != null) ...[
                        const SizedBox(width: 8),
                        Text(
                          clock(scope.now.difference(use.at!)),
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
            if (open && detail != null)
              Padding(
                padding: const EdgeInsets.only(top: 6),
                child: DecoratedBox(
                  decoration: BoxDecoration(color: t.surface, borderRadius: BorderRadius.circular(12)),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                    child: Text(detail, style: t.monoText(11.5, height: 1.65).copyWith(color: t.color.textSecondary)),
                  ),
                ),
              ),
          ],
        );
      },
    );
  }

  String _object(ChatScope scope) {
    final s = use.summary ?? (use.text ?? '').split('\n').first;
    final kind = toolKind(use.tool);
    if (kind == ToolKind.read || kind == ToolKind.edit || kind == ToolKind.write) return relPath(s, scope.cwd);
    return s;
  }

  static String _verb(L10n l, ToolKind k) => switch (k) {
    ToolKind.read => l.chatVerbRead,
    ToolKind.search => l.chatVerbSearch,
    ToolKind.edit => l.chatVerbEdit,
    ToolKind.write => l.chatVerbWrite,
    ToolKind.run => l.chatVerbRun,
    ToolKind.web => l.chatVerbWeb,
    ToolKind.agent => l.chatVerbAgent,
    ToolKind.workflow => l.chatVerbWorkflow,
    ToolKind.todo => l.chatVerbTodo,
    ToolKind.image => l.chatVerbImage,
    ToolKind.skill => l.chatVerbSkill,
    ToolKind.other => '',
  };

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

  /// What tapping shows: the output's first lines.
  String? _detail(ChatRow? result) {
    final text = (result?.text ?? '').trimRight();
    if (text.isEmpty) return null;
    const most = 40;
    final lines = text.split('\n');
    return lines.length <= most ? text : '${lines.take(most).join('\n')}\n…';
  }
}

/// A subagent: its kind and model, what it was asked, how it ended; tapped,
/// its own record (ADR-0044).
class _SubagentEntry extends _Entry {
  const _SubagentEntry({required this.use, required this.agent});
  final ChatRow use;
  final SubagentInfo agent;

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
    final notice = scope.transcript.noticeFor(agent.id);
    final title = agent.label ?? use.summary ?? agent.id;
    final took = subagentTook(scope.transcript, agent);
    final head = [l.chatStepSubagent, ?agent.type, ?agent.model].join(' · ');
    final foot = [
      agentStateWord(l, agent.state),
      if (notice?.toolUses != null) l.chatStepSteps(notice!.toolUses!),
      if (took != null) spoken(l, took),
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

/// What the agent said between steps.
class _NoteEntry extends _Entry {
  const _NoteEntry({required this.row});
  final ChatRow row;

  @override
  Widget mark(BuildContext context) => Dot(Tokens.of(context).color.textMuted, size: 5);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(L10n.of(context).chatStepNote, style: t.tiny.copyWith(color: t.color.textMuted, height: 1.65)),
        const SizedBox(height: 2),
        Text(
          (row.text ?? '').trim(),
          style: t.body.copyWith(fontSize: 14, height: 1.5, color: t.color.textSecondary),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
        ),
      ],
    );
  }
}

/// The final reply, its start; tapped, back to it in the conversation.
class _ReplyEntry extends _Entry {
  const _ReplyEntry({required this.turn, required this.text});
  final Turn turn;
  final String text;

  @override
  Widget mark(BuildContext context) => PhIconView(PhIcon.check, size: 13, color: Tokens.of(context).color.text);

  @override
  Widget build(BuildContext context) {
    final t = Tokens.of(context);
    final l = L10n.of(context);
    final scope = ChatScope.of(context);
    final took = turn.took;
    int? sum(int? Function(FileChange c) of) {
      int? s;
      for (final c in turn.changes) {
        final n = of(c);
        if (n != null) s = (s ?? 0) + n;
      }
      return s;
    }

    return Semantics(
      button: true,
      hint: l.chatToggleChat,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => scope.onShowTurn?.call(turn.index),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              turn.ended && took != null ? l.chatStepReply(clock(took)) : l.chatStepReplyShort,
              style: t.tiny.copyWith(color: t.color.textMuted, height: 1.65),
            ),
            const SizedBox(height: 2),
            Text(
              _plain(text),
              style: t.body.copyWith(fontSize: 14, height: 1.5),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
            if (turn.ended && turn.changes.isNotEmpty) ...[
              const SizedBox(height: 4),
              Text.rich(
                TextSpan(
                  children: [
                    ...plusMinus(t, sum((c) => c.added), sum((c) => c.removed)),
                    TextSpan(text: ' · ${l.chatStepFiles(turn.changes.length)}'),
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

  /// The reply's start without its Markdown marks.
  static String _plain(String md) => md
      .replaceAll(RegExp(r'^#{1,6}\s+', multiLine: true), '')
      .replaceAll(RegExp(r'^\s*[-*+]\s+', multiLine: true), '')
      .replaceAll(RegExp(r'\*\*|__|\x60'), '')
      .replaceAll(RegExp(r'\s*\n\s*'), ' ')
      .trim();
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
