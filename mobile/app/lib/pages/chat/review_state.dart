import 'turns.dart';

enum ReviewStageKind { notApplicable, batch, awaiting, running, noConclusion, pass, fix, escalate }

class ReviewStage {
  const ReviewStage(this.kind, {this.review, this.reviewer, this.findings});

  final ReviewStageKind kind;

  /// The summary for a review round's batch verdict.
  final ReviewSummary? review;

  /// The review's name and number of findings for a block verdict.
  final String? reviewer;
  final int? findings;
}

bool _awaitingChecks(RoundInfo r) => r.verdict == 'claimed' && r.checks.isNotEmpty && r.checkResults.isEmpty;

bool held(RoundInfo r) =>
    r.reviewedBy?.isNotEmpty == true && (r.verdict == 'done' || r.verdict == 'claimed') && !_awaitingChecks(r);

/// The first review of this name to list the block and start once it ended.
RoundInfo? reviewOf(Iterable<RoundInfo> rounds, RoundInfo r) {
  final ended = r.settledAt;
  RoundInfo? best;
  DateTime? bestAt;
  for (final rv in rounds) {
    if (rv.name != r.reviewedBy || !rv.reviews.contains(r.name)) continue;
    final at = rv.startedAt;
    if (ended != null && at != null && at.isBefore(ended)) continue;
    // Like the desktop's zero time, a missing time sorts before a known one.
    if (best == null || (bestAt != null && (at == null || at.isBefore(bestAt)))) {
      best = rv;
      bestAt = at;
    }
  }
  return best;
}

/// The last round of this block held by the review by the time it started.
RoundInfo? blockOf(Iterable<RoundInfo> rounds, RoundInfo rv, String name) {
  final started = rv.startedAt;
  RoundInfo? best;
  DateTime? bestAt;
  for (final r in rounds) {
    if (r.name != name || r.reviewedBy != rv.name) continue;
    final at = r.settledAt;
    if (started != null && at != null && at.isAfter(started)) continue;
    if (best == null || (at != null && (bestAt == null || at.isAfter(bestAt)))) {
      best = r;
      bestAt = at;
    }
  }
  return best;
}

/// How the review affects the verdict shown for this delegation round.
ReviewStage reviewStage(Iterable<RoundInfo> rounds, RoundInfo r) {
  const notApplicable = ReviewStage(ReviewStageKind.notApplicable);
  if (r.reviews.isNotEmpty) {
    final review = r.review;
    return review == null ? notApplicable : ReviewStage(ReviewStageKind.batch, review: review);
  }
  if (!held(r)) return notApplicable;

  final rv = reviewOf(rounds, r);
  if (rv == null) return const ReviewStage(ReviewStageKind.awaiting);
  if (rv.working || rv.verdict.isEmpty || _awaitingChecks(rv)) return const ReviewStage(ReviewStageKind.running);
  final block = rv.review?.blocks.where((b) => b.name == r.name).firstOrNull;
  if (block == null) return const ReviewStage(ReviewStageKind.noConclusion);
  final kind = switch (block.verdict) {
    'pass' => ReviewStageKind.pass,
    'fix' => ReviewStageKind.fix,
    'escalate' => ReviewStageKind.escalate,
    _ => null,
  };
  return kind == null ? notApplicable : ReviewStage(kind, reviewer: rv.name, findings: block.findings);
}
