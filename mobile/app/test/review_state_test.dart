import 'package:flutter_test/flutter_test.dart';
import 'package:phroura/pages/chat/review_state.dart';
import 'package:phroura/pages/chat/turns.dart';

const _block = RoundInfo(id: 'b1', name: 'tags', round: 1, verdict: 'done', reviewedBy: 'audit');

RoundInfo _review({
  String verdict = 'done',
  ReviewSummary? summary,
  List<String> reviews = const ['tags'],
  List<String> checks = const [],
  DateTime? startedAt,
  int round = 1,
  String name = 'audit',
}) => RoundInfo(
  id: 'r$round',
  name: name,
  round: round,
  verdict: verdict,
  reviews: reviews,
  review: summary,
  startedAt: startedAt,
  checks: checks,
);

void main() {
  test('review fields decode independently of malformed entries', () {
    final round = RoundInfo.fromJson({
      'id': 'r1',
      'name': 'audit',
      'round': 1,
      'verdict': 'done',
      'reviews': ['tags', 1, 'seed', ''],
      'reviewedBy': 'another-review',
      'review': {
        'verdict': 'fix',
        'blocks': [
          {'name': 'tags', 'verdict': 'fix', 'findings': 2},
          {'name': 'seed', 'verdict': 'excluded', 'findings': 0},
          {'name': 'no-verdict', 'findings': 0},
          {'name': 'bad', 'verdict': true, 'findings': 1},
          {'name': 'bad-count', 'verdict': 'pass', 'findings': '0'},
          false,
        ],
        'cross': 1,
        'integration': {
          'applied': ['tags', 0],
          'error': 'Cannot apply seed',
        },
        'gates': [
          {'name': 'trees', 'ok': false},
          {'name': 'integration', 'ok': 'yes'},
          {'name': 2, 'ok': true},
        ],
      },
    })!;
    expect(round.reviews, ['tags', 'seed']);
    expect(round.reviewedBy, 'another-review');
    final summary = round.review!;
    expect(summary.verdict, 'fix');
    expect(summary.blocks.map((b) => (b.name, b.verdict, b.findings)), [
      ('tags', 'fix', 2),
      ('seed', 'excluded', 0),
      ('no-verdict', null, 0),
    ]);
    expect(summary.cross, 1);
    expect(summary.integration?.applied, ['tags']);
    expect(summary.integration?.error, 'Cannot apply seed');
    expect(summary.gates.map((g) => (g.name, g.ok)), [('trees', false)]);
  });

  test('optional fields remain optional and only a valid batch verdict makes a summary', () {
    for (final malformed in [
      null,
      [],
      {},
      {'verdict': false},
      {'verdict': 'excluded'},
    ]) {
      final round = RoundInfo.fromJson({
        'id': 'r1',
        'name': 'audit',
        'round': 1,
        'verdict': 'done',
        'reviews': 'tags',
        'reviewedBy': 2,
        'review': malformed,
      })!;
      expect(round.reviews, isEmpty);
      expect(round.reviewedBy, isNull);
      expect(round.review, isNull);
    }
    final summary = ReviewSummary.fromJson({
      'verdict': 'pass',
      'blocks': false,
      'cross': -1,
      'integration': true,
      'gates': 'wrong',
    })!;
    expect(summary.blocks, isEmpty);
    expect(summary.cross, 0);
    expect(summary.integration, isNull);
    expect(summary.gates, isEmpty);
  });

  test('a review displays its batch summary when present', () {
    const summary = ReviewSummary(verdict: 'fix');
    final review = _review(summary: summary);
    final stage = reviewStage([review], review);
    expect(stage.kind, ReviewStageKind.batch);
    expect(stage.review, same(summary));

    final pending = _review(verdict: 'working');
    expect(reviewStage([pending], pending).kind, ReviewStageKind.notApplicable);
  });

  test('only completed implementation rounds with a reviewer are held', () {
    const noReviewer = RoundInfo(id: 'b1', name: 'tags', round: 1, verdict: 'done');
    const unmet = RoundInfo(id: 'b2', name: 'tags', round: 2, verdict: 'unmet', reviewedBy: 'audit');
    const checking = RoundInfo(
      id: 'b3',
      name: 'tags',
      round: 3,
      verdict: 'claimed',
      reviewedBy: 'audit',
      checks: ['test'],
    );
    const checked = RoundInfo(
      id: 'b4',
      name: 'tags',
      round: 4,
      verdict: 'claimed',
      reviewedBy: 'audit',
      checks: ['test'],
      checkResults: [CheckResult(cmd: 'test', exit: 0)],
    );
    expect(held(_block), isTrue);
    expect(held(checked), isTrue);
    for (final r in [noReviewer, unmet, checking]) {
      expect(held(r), isFalse);
      expect(reviewStage([r], r).kind, ReviewStageKind.notApplicable);
    }
  });

  test('a held block awaits its own review', () {
    final rounds = [
      _block,
      _review(name: 'other-audit'),
      _review(reviews: ['other-block']),
    ];
    expect(reviewStage(rounds, _block).kind, ReviewStageKind.awaiting);
  });

  test('an unsettled review or one awaiting checks is running', () {
    for (final review in [
      _review(verdict: 'working'),
      _review(verdict: 'needs_user'),
      _review(verdict: ''),
      _review(verdict: 'claimed', checks: ['test']),
    ]) {
      expect(reviewStage([_block, review], _block).kind, ReviewStageKind.running);
    }
  });

  test('a settled review without a summary or without this block has no conclusion', () {
    for (final review in [_review(), _review(summary: const ReviewSummary(verdict: 'pass'))]) {
      expect(reviewStage([_block, review], _block).kind, ReviewStageKind.noConclusion);
    }
  });

  test('a block conclusion carries its own findings count and the reviewer name', () {
    for (final (verdict, kind, findings) in [
      ('pass', ReviewStageKind.pass, 0),
      ('fix', ReviewStageKind.fix, 2),
      ('escalate', ReviewStageKind.escalate, 3),
    ]) {
      final review = _review(
        summary: ReviewSummary(
          verdict: 'fix',
          blocks: [ReviewBlock(name: 'tags', verdict: verdict, findings: findings)],
        ),
      );
      final stage = reviewStage([_block, review], _block);
      expect(stage.kind, kind);
      expect(stage.reviewer, 'audit');
      expect(stage.findings, findings);
    }
  });

  test('excluded and unrecognized block verdicts leave the implementation verdict in place', () {
    for (final verdict in ['excluded', 'future', null]) {
      final review = _review(
        summary: ReviewSummary(
          verdict: 'escalate',
          blocks: [ReviewBlock(name: 'tags', verdict: verdict, findings: 0)],
        ),
      );
      expect(reviewStage([_block, review], _block).kind, ReviewStageKind.notApplicable);
    }
  });

  RoundInfo block(int round, DateTime ended) =>
      RoundInfo(id: 'b$round', name: 'tags', round: round, verdict: 'done', reviewedBy: 'audit', settledAt: ended);

  test('a recheck pairs with the correct implementation round regardless of iteration order', () {
    final first = block(1, DateTime.utc(2026, 11, 28, 12));
    final second = block(2, DateTime.utc(2026, 11, 28, 12, 30));
    final initialReview = _review(
      startedAt: first.settledAt,
      summary: const ReviewSummary(
        verdict: 'fix',
        blocks: [ReviewBlock(name: 'tags', verdict: 'fix', findings: 2)],
      ),
    );
    final recheck = _review(
      round: 2,
      startedAt: DateTime.utc(2026, 11, 28, 12, 40),
      summary: const ReviewSummary(
        verdict: 'pass',
        blocks: [ReviewBlock(name: 'tags', verdict: 'pass', findings: 0)],
      ),
    );
    final rounds = [recheck, second, initialReview, first];
    expect(reviewOf(rounds, first), same(initialReview));
    expect(reviewOf(rounds, second), same(recheck));
    expect(blockOf(rounds, initialReview, 'tags'), same(first));
    expect(blockOf(rounds, recheck, 'tags'), same(second));
    expect(blockOf(rounds, recheck, 'other-block'), isNull);
    expect(reviewStage(rounds, first).kind, ReviewStageKind.fix);
    expect(reviewStage(rounds, second).kind, ReviewStageKind.pass);
  });

  test('absent timestamps do not disqualify candidates and sort before known times', () {
    final dated = block(2, DateTime.utc(2026, 11, 28, 12));
    final review = _review(startedAt: DateTime.utc(2026, 11, 28, 12, 10));
    final undatedReview = _review(round: 2);
    expect(reviewOf([review], _block), same(review));
    expect(reviewOf([review, undatedReview], dated), same(undatedReview));
    expect(blockOf([_block], review, 'tags'), same(_block));
    expect(blockOf([_block, dated], undatedReview, 'tags'), same(dated));
  });
}
